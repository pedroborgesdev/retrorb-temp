package emulation

import (
	"archive/zip"
	"context"
	"fmt"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"retrorb/api/internal/domain"
	"retrorb/api/internal/ports"
)

// EmulationManager orchestrates runtime, core catalog/versions, firmware, profiles,
// transactional save migration, CLI launch, and SSE events for Retrorb's emulation layer.
type EmulationManager struct {
	env       domain.EmulationEnvironment
	registry  *RegistryStore
	catalog   *CoreCatalog
	installer *ArtifactInstaller
	resolver  *VersionResolver
	runtimes  *RuntimeManager
	cores     *CoreManager
	firmware  *FirmwareManager
	config    *ConfigGenerator
	profiles  *GameProfileManager
	mig       *SaveMigrationManager
	pm        *ProcessManager
	broker    *EventBroker
	library   ports.InstalledLibraryService
	adapters  map[string]ports.EmulatorAdapter
	logger    *slog.Logger

	prepMu       sync.Mutex
	prepDones    map[string]chan struct{}
	beforeLaunch func()
}

// WithBeforeLaunch registers an optional resource-release hook, independent of AI.
func (m *EmulationManager) WithBeforeLaunch(fn func()) *EmulationManager {
	m.beforeLaunch = fn
	return m
}

// NewEmulationManager constructs a complete centralized RetroArch/emulation manager.
func NewEmulationManager(
	emulatorsDir string,
	library ports.InstalledLibraryService,
	dlEngine ports.DownloadEngine,
	httpClient ports.HTTPDoer,
	antivirus ports.AntivirusService,
	logger *slog.Logger,
) (*EmulationManager, error) {
	registry, err := NewRegistryStore(emulatorsDir)
	if err != nil {
		return nil, err
	}
	broker := NewEventBroker()
	catalog := NewCoreCatalog(httpClient)
	catalog.EnrichFromInfoDir(registry.CoreInfoDir())
	installer := NewArtifactInstaller(registry, dlEngine, httpClient, antivirus, broker)
	resolver := NewVersionResolver(registry)
	runtimes := NewRuntimeManager(registry, catalog, installer, resolver)
	cores := NewCoreManager(registry, catalog, installer, resolver)
	firmware := NewFirmwareManager(registry, catalog, antivirus)
	cfgGen := NewConfigGenerator(registry)
	profiles := NewGameProfileManager()
	mig := NewSaveMigrationManager(registry, catalog, resolver, profiles, cfgGen, firmware, library)
	pm := NewProcessManager(broker).WithLogger(logger)

	raAdapter := NewRetroArchCLIAdapter()
	adapters := map[string]ports.EmulatorAdapter{
		raAdapter.Engine(): raAdapter,
	}

	return &EmulationManager{
		env:       DetectEnvironment(),
		registry:  registry,
		catalog:   catalog,
		installer: installer,
		resolver:  resolver,
		runtimes:  runtimes,
		cores:     cores,
		firmware:  firmware,
		config:    cfgGen,
		profiles:  profiles,
		mig:       mig,
		pm:        pm,
		broker:    broker,
		library:   library,
		adapters:  adapters,
		logger:    logger,
		prepDones: make(map[string]chan struct{}),
	}, nil
}

// WithEnvironment overrides OS/architecture detection (used in tests).
func (m *EmulationManager) WithEnvironment(env domain.EmulationEnvironment) *EmulationManager {
	m.env = env
	return m
}

// WithCatalogURLs overrides Libretro stable/nightly/assets base URLs (used in tests).
func (m *EmulationManager) WithCatalogURLs(stableBase, nightlyBase, assetsBase string) *EmulationManager {
	m.catalog.WithBaseURLs(stableBase, nightlyBase, assetsBase)
	return m
}

// RegisterAdapter plugs in additional engines (e.g., future standalone emulators or Android intent runners).
func (m *EmulationManager) RegisterAdapter(adapter ports.EmulatorAdapter) {
	if adapter != nil {
		m.adapters[adapter.Engine()] = adapter
	}
}

func (m *EmulationManager) Environment() domain.EmulationEnvironment {
	return m.env
}

func (m *EmulationManager) SubscribeEvents(ctx context.Context) (<-chan domain.EmulationEvent, func()) {
	return m.broker.Subscribe(ctx)
}

func (m *EmulationManager) StorageSummary(_ context.Context) (domain.EmulationStorageResponse, error) {
	snap := m.registry.Snapshot()
	rtBytes := dirDiskUsage(m.registry.RuntimesDir())
	coresBytes := dirDiskUsage(m.registry.CoresDir())
	assetsBytes := dirDiskUsage(m.registry.AssetsDir()) +
		dirDiskUsage(m.registry.CoreInfoDir()) +
		dirDiskUsage(m.registry.AutoconfigDir()) +
		dirDiskUsage(m.registry.ShadersDir()) +
		dirDiskUsage(m.registry.OverlaysDir()) +
		dirDiskUsage(m.registry.DatabaseDir()) +
		dirDiskUsage(m.registry.CheatsDir())
	fwBytes := dirDiskUsage(m.registry.FirmwareDir())

	fwCount := 0
	if entries, err := os.ReadDir(m.registry.FirmwareDir()); err == nil {
		for _, e := range entries {
			if !e.IsDir() && !strings.HasPrefix(e.Name(), ".") {
				fwCount++
			}
		}
	}

	return domain.EmulationStorageResponse{
		EmulatorsDir:      m.registry.RootDir(),
		TotalBytes:        rtBytes + coresBytes + assetsBytes + fwBytes,
		RuntimesBytes:     rtBytes,
		CoresBytes:        coresBytes,
		AssetsConfigBytes: assetsBytes,
		FirmwareBytes:     fwBytes,
		RuntimeCount:      len(snap.Runtimes),
		CoreVersionCount:  len(snap.Cores),
		FirmwareCount:     fwCount,
	}, nil
}

func (m *EmulationManager) ListRuntimes(ctx context.Context) (domain.RuntimeStatusResponse, error) {
	byRuntime, _, _ := m.profiles.CollectDependencyMaps(m.library.ROMSDir())
	counts := make(map[string]int, len(byRuntime))
	for k, games := range byRuntime {
		counts[k] = len(games)
	}
	return m.runtimes.Status(ctx, m.env, counts), nil
}

func (m *EmulationManager) InstallRuntime(ctx context.Context, req domain.InstallRuntimeRequest) (domain.RuntimeVersionInfo, error) {
	if m.logger != nil {
		m.logger.InfoContext(ctx, "installing RetroArch runtime", "source", "emulation", "category", "emulation.runtime", "version", req.Version)
	}
	rt, err := m.runtimes.Install(ctx, m.env, req, nil)
	if err == nil {
		m.publishStorageUpdated()
		if m.logger != nil {
			m.logger.InfoContext(ctx, "installed RetroArch runtime", "source", "emulation", "category", "emulation.runtime", "version", rt.Version, "install_key", rt.InstallKey)
		}
	} else if m.logger != nil {
		m.logger.ErrorContext(ctx, "failed to install RetroArch runtime", "source", "emulation", "category", "emulation.runtime", "version", req.Version, "error", err)
	}
	return rt, err
}

func (m *EmulationManager) SetPreferredRuntime(_ context.Context, installKey string) (domain.RuntimeStatusResponse, error) {
	if err := m.runtimes.SetPreferred(m.env, installKey); err != nil {
		return domain.RuntimeStatusResponse{}, err
	}
	return m.ListRuntimes(context.Background())
}

func (m *EmulationManager) UninstallRuntime(_ context.Context, installKey string) error {
	byRuntime, _, _ := m.profiles.CollectDependencyMaps(m.library.ROMSDir())
	if err := m.runtimes.Uninstall(m.env, installKey, byRuntime[installKey]); err != nil {
		if m.logger != nil {
			m.logger.Error("failed to uninstall RetroArch runtime", "source", "emulation", "category", "emulation.runtime", "install_key", installKey, "error", err)
		}
		return err
	}
	if m.logger != nil {
		m.logger.Info("uninstalled RetroArch runtime", "source", "emulation", "category", "emulation.runtime", "install_key", installKey)
	}
	m.publishStorageUpdated()
	return nil
}

func (m *EmulationManager) ListCores(ctx context.Context, refresh bool) (domain.EmulationCoresResponse, error) {
	m.ensureCatalogEnrichedFromDisk()
	_, byCore, games := m.profiles.CollectDependencyMaps(m.library.ROMSDir())
	fwMap := m.firmware.MapByFilename(games)
	return m.cores.ListCores(ctx, m.env, refresh, byCore, fwMap), nil
}

func (m *EmulationManager) ListCoreVersions(ctx context.Context, coreID string, refresh bool) (domain.CoreVersionsResponse, error) {
	m.ensureCatalogEnrichedFromDisk()
	_, byCore, games := m.profiles.CollectDependencyMaps(m.library.ROMSDir())
	fwMap := m.firmware.MapByFilename(games)
	return m.cores.ListVersions(ctx, m.env, coreID, refresh, byCore[coreID], fwMap)
}

func (m *EmulationManager) InstallCore(ctx context.Context, coreID string, req domain.InstallCoreRequest) (domain.CoreVersionInfo, error) {
	if m.logger != nil {
		m.logger.InfoContext(ctx, "installing Libretro core", "source", "emulation", "category", "emulation.core", "core_id", coreID, "version", req.Version)
	}
	installed, err := m.cores.InstallCore(ctx, m.env, coreID, req, nil)
	if err == nil {
		m.publishStorageUpdated()
		if m.logger != nil {
			m.logger.InfoContext(ctx, "installed Libretro core", "source", "emulation", "category", "emulation.core", "core_id", coreID, "version", installed.Version, "install_key", installed.InstallKey)
		}
	} else if m.logger != nil {
		m.logger.ErrorContext(ctx, "failed to install Libretro core", "source", "emulation", "category", "emulation.core", "core_id", coreID, "error", err)
	}
	return installed, err
}

func (m *EmulationManager) SetPreferredCoreVersion(ctx context.Context, coreID, installKey string) (domain.CoreVersionsResponse, error) {
	if err := m.cores.SetPreferredVersion(m.env, coreID, installKey); err != nil {
		return domain.CoreVersionsResponse{}, err
	}
	return m.ListCoreVersions(ctx, coreID, false)
}

func (m *EmulationManager) ImportCoreBinary(ctx context.Context, coreID, filename string, reader io.Reader) (domain.CoreVersionInfo, error) {
	installed, err := m.cores.ImportCoreBinary(ctx, m.env, coreID, filename, reader)
	if err == nil {
		m.publishStorageUpdated()
	}
	return installed, err
}

func (m *EmulationManager) UninstallCoreVersion(_ context.Context, coreID, versionKey string) error {
	_, byCore, _ := m.profiles.CollectDependencyMaps(m.library.ROMSDir())
	var dependentGames []string
	if byVer, ok := byCore[coreID]; ok {
		dependentGames = byVer[versionKey]
	}
	if err := m.cores.UninstallVersion(m.env, coreID, versionKey, dependentGames); err != nil {
		return err
	}
	m.publishStorageUpdated()
	return nil
}

func (m *EmulationManager) CheckUpdates(ctx context.Context) (domain.EmulationUpdatesResponse, error) {
	checkedAt := time.Now().UTC().Format(time.RFC3339)
	if !m.env.Supported {
		return domain.EmulationUpdatesResponse{}, domain.BadRequest(m.env.UnsupportedNote)
	}
	snap := m.registry.Snapshot()

	var rtUpdate *domain.EmulationUpdateItem
	var offline bool
	remotesRT, rtErr := m.catalog.FetchRemoteRuntimes(ctx, m.env)
	if rtErr != nil {
		offline = true
	} else if len(remotesRT) > 0 {
		_ = m.registry.Update(func(reg *RegistryFile) error {
			reg.RemoteRuntimes = remotesRT
			return nil
		})
		latest := remotesRT[0]
		var currentRT *domain.RuntimeVersionInfo
		for i := range snap.Runtimes {
			r := &snap.Runtimes[i]
			if r.OS == m.env.OS && r.Arch == m.env.Arch && (r.InstallKey == snap.PreferredRuntimeKey || currentRT == nil) {
				currentRT = r
			}
		}
		if currentRT != nil {
			needsUpdate := true
			for _, r := range snap.Runtimes {
				if r.OS == m.env.OS && r.Arch == m.env.Arch && r.Version == latest.Version {
					needsUpdate = false
					break
				}
			}
			rtUpdate = &domain.EmulationUpdateItem{
				Kind:             "runtime",
				ID:               "retroarch",
				Name:             "RetroArch",
				CurrentVersion:   currentRT.Version,
				CurrentBuildID:   currentRT.BuildID,
				AvailableVersion: latest.Version,
				AvailableBuildID: latest.BuildID,
				DownloadURL:      latest.DownloadURL,
				UpdateAvailable:  needsUpdate,
			}
		}
	}

	var coreUpdates []domain.EmulationUpdateItem
	remotesCores, coresErr := m.catalog.FetchRemoteCores(ctx, m.env)
	if coresErr != nil {
		offline = true
	} else {
		_ = m.registry.Update(func(reg *RegistryFile) error {
			reg.RemoteCores = remotesCores
			reg.LastUpdateCheckAt = checkedAt
			return nil
		})
		remoteByID := make(map[string]domain.CoreVersionInfo, len(remotesCores))
		for _, rc := range remotesCores {
			remoteByID[rc.CoreID] = rc
		}

		// Only inspect cores the user has ACTUALLY installed (never auto-install unused cores!).
		installedByCore := make(map[string][]domain.CoreVersionInfo)
		for _, ic := range snap.Cores {
			if ic.OS == m.env.OS && ic.Arch == m.env.Arch {
				installedByCore[ic.CoreID] = append(installedByCore[ic.CoreID], ic)
			}
		}
		for coreID, list := range installedByCore {
			remote, ok := remoteByID[coreID]
			if !ok {
				continue
			}
			needsUpdate := true
			var current domain.CoreVersionInfo
			prefKey := snap.PreferredCoreKeys[coreID]
			for _, v := range list {
				if v.InstallKey == prefKey || current.CoreID == "" {
					current = v
				}
				if v.InstallKey == remote.InstallKey || (remote.BuildID != "" && v.BuildID == remote.BuildID) {
					needsUpdate = false
				}
			}
			displayName := coreID
			if entry, exists := m.catalog.GetCore(coreID); exists {
				displayName = entry.DisplayName
			}
			coreUpdates = append(coreUpdates, domain.EmulationUpdateItem{
				Kind:             "core",
				ID:               coreID,
				Name:             displayName,
				CurrentVersion:   current.Version,
				CurrentBuildID:   current.BuildID,
				AvailableVersion: remote.Version,
				AvailableBuildID: remote.BuildID,
				DownloadURL:      remote.DownloadURL,
				UpdateAvailable:  needsUpdate,
			})
		}
	}

	msg := "Catalog checked successfully."
	if offline {
		msg = "No connection to Libretro servers. Check completed using local cache."
	}

	return domain.EmulationUpdatesResponse{
		CheckedAt:     checkedAt,
		Offline:       offline,
		Message:       msg,
		RuntimeUpdate: rtUpdate,
		CoreUpdates:   coreUpdates,
	}, nil
}

func (m *EmulationManager) InstallUpdates(ctx context.Context, req domain.UpdateInstallRequest) (domain.EmulationUpdatesResponse, error) {
	checkRes, err := m.CheckUpdates(ctx)
	if err != nil {
		return domain.EmulationUpdatesResponse{}, err
	}
	if checkRes.Offline {
		return checkRes, domain.ServiceUnavailable("No internet access to download updates right now.", nil)
	}

	snapBefore := m.registry.Snapshot()
	preservedCount := len(snapBefore.Runtimes) + len(snapBefore.Cores)

	var installedRT *domain.RuntimeVersionInfo
	if req.IncludeRuntime && checkRes.RuntimeUpdate != nil && checkRes.RuntimeUpdate.UpdateAvailable {
		setPref := true
		rt, rtErr := m.runtimes.Install(ctx, m.env, domain.InstallRuntimeRequest{
			Version:      checkRes.RuntimeUpdate.AvailableVersion,
			BuildID:      checkRes.RuntimeUpdate.AvailableBuildID,
			SetPreferred: &setPref,
		}, nil)
		if rtErr != nil {
			return domain.EmulationUpdatesResponse{}, rtErr
		}
		installedRT = &rt
	}

	requestedSet := make(map[string]struct{}, len(req.CoreIDs))
	for _, id := range req.CoreIDs {
		requestedSet[strings.TrimSpace(id)] = struct{}{}
	}

	var updatedCores []domain.CoreVersionInfo
	for _, cu := range checkRes.CoreUpdates {
		if !cu.UpdateAvailable {
			continue
		}
		if len(requestedSet) > 0 {
			if _, ok := requestedSet[cu.ID]; !ok {
				continue
			}
		}
		setPref := true
		installed, cErr := m.cores.InstallCore(ctx, m.env, cu.ID, domain.InstallCoreRequest{
			Version:      cu.AvailableVersion,
			BuildID:      cu.AvailableBuildID,
			SetPreferred: &setPref,
		}, nil)
		if cErr != nil {
			return domain.EmulationUpdatesResponse{}, cErr
		}
		updatedCores = append(updatedCores, installed)
	}

	m.publishStorageUpdated()
	return domain.EmulationUpdatesResponse{
		CheckedAt:        time.Now().UTC().Format(time.RFC3339),
		Offline:          false,
		Message:          fmt.Sprintf("Update completed preserving %d previous version(s) and existing profiles.", preservedCount),
		RuntimeUpdate:    checkRes.RuntimeUpdate,
		CoreUpdates:      checkRes.CoreUpdates,
		InstalledRuntime: installedRT,
		InstalledCores:   updatedCores,
		PreservedCount:   preservedCount,
	}, nil
}

func (m *EmulationManager) ListFirmware(_ context.Context) (domain.FirmwareCatalogResponse, error) {
	m.ensureCatalogEnrichedFromDisk()
	_, _, games := m.profiles.CollectDependencyMaps(m.library.ROMSDir())
	return m.firmware.List(games), nil
}

func (m *EmulationManager) ImportFirmware(_ context.Context, filename, targetPath string, reader io.Reader) (domain.FirmwareRequirement, error) {
	m.ensureCatalogEnrichedFromDisk()
	fw, err := m.firmware.Import(filename, targetPath, reader)
	if err == nil {
		m.publishStorageUpdated()
	}
	return fw, err
}

func (m *EmulationManager) DeleteFirmware(_ context.Context, filename string) error {
	if err := m.firmware.Delete(filename); err != nil {
		return err
	}
	m.publishStorageUpdated()
	return nil
}

func (m *EmulationManager) ListSupportBundles(_ context.Context) (domain.SupportBundlesResponse, error) {
	return m.runtimes.ListSupportBundles(), nil
}

func (m *EmulationManager) InstallSupportBundle(ctx context.Context, bundleID string) (domain.SupportBundleInfo, error) {
	info, err := m.runtimes.InstallSupportBundle(ctx, m.env, bundleID, nil)
	if err == nil {
		m.publishStorageUpdated()
	}
	return info, err
}

func (m *EmulationManager) GetGameProfiles(ctx context.Context, code string) (domain.GameProfilesResponse, error) {
	gameDir, game, err := m.library.FindInstalledGame(code)
	if err != nil {
		return domain.GameProfilesResponse{}, err
	}

	mapping, hasMapping := m.catalog.ResolvePlatform(game.Console)
	supported := hasMapping && mapping.Engine == "retroarch"
	engine := "retroarch"
	var note, recCoreID string
	if hasMapping {
		engine = mapping.Engine
		note = mapping.Note
		recCoreID = mapping.PreferredCoreID
	} else {
		supported = false
		engine = "standalone"
		note = fmt.Sprintf("Plataforma %s sem core RetroArch configurado.", game.Console)
	}

	profiles := m.profiles.ListGameProfiles(gameDir, game.ActiveEmulationProfile, m.env, m.registry)
	coresResp, _ := m.ListCores(ctx, false)
	compatibleIDs := make(map[string]struct{})
	for _, entry := range m.catalog.CompatibleCoresForPlatform(game.Console) {
		compatibleIDs[entry.ID] = struct{}{}
	}
	var compatible []domain.CoreSummary
	for _, cs := range coresResp.Cores {
		if _, ok := compatibleIDs[cs.ID]; ok {
			compatible = append(compatible, cs)
		}
	}

	_, _, allGames := m.profiles.CollectDependencyMaps(m.library.ROMSDir())
	activeCore := recCoreID
	for _, p := range profiles {
		if p.Active && p.Manifest.Core.ID != "" {
			activeCore = p.Manifest.Core.ID
			break
		}
	}
	var missingFW []domain.FirmwareRequirement
	if activeCore != "" {
		missingFW = m.firmware.MissingForCoreAndPlatform(activeCore, game.Console, allGames)
	}

	return domain.GameProfilesResponse{
		GameCode:           game.Code,
		Title:              game.Title,
		Platform:           game.Console,
		EmulationSupported: supported,
		RecommendedEngine:  engine,
		EngineNote:         note,
		RecommendedCoreID:  recCoreID,
		ActiveProfileID:    game.ActiveEmulationProfile,
		Profiles:           profiles,
		CompatibleCores:    compatible,
		MissingFirmware:    missingFW,
	}, nil
}

func (m *EmulationManager) SwitchGameProfile(ctx context.Context, code string, req domain.SwitchGameProfileRequest) (domain.SwitchGameProfileResponse, error) {
	return m.mig.SwitchProfile(ctx, m.env, code, m.pm.IsRunning(code), req)
}

func (m *EmulationManager) LaunchGame(ctx context.Context, code string) (domain.GameEmulationStatus, error) {
	return m.LaunchGameWithOptions(ctx, code, domain.LaunchGameRequest{})
}

func (m *EmulationManager) LaunchGameWithOptions(_ context.Context, code string, req domain.LaunchGameRequest) (domain.GameEmulationStatus, error) {
	if !m.env.Supported {
		return domain.GameEmulationStatus{}, domain.BadRequest(m.env.UnsupportedNote)
	}
	gameDir, game, err := m.library.FindInstalledGame(code)
	if err != nil {
		return domain.GameEmulationStatus{}, err
	}

	mapping, ok := m.catalog.ResolvePlatform(game.Console)
	if !ok {
		return domain.GameEmulationStatus{}, domain.BadRequest(fmt.Sprintf("Platform %s does not have a configured emulation engine yet.", game.Console))
	}
	if mapping.Engine != "retroarch" {
		return domain.GameEmulationStatus{}, domain.BadRequest(firstNonEmpty(mapping.Note, fmt.Sprintf("%s requires a standalone emulator.", game.Console)))
	}
	adapter, ok := m.adapters[mapping.Engine]
	if !ok || !adapter.SupportsEnvironment(m.env) {
		return domain.GameEmulationStatus{}, domain.BadRequest(firstNonEmpty(m.env.UnsupportedNote, "Emulation engine unavailable on this system."))
	}

	// Reserve session to prevent duplicate runs of the same game/saves folder.
	savesCheckDir := ""
	if game.ActiveEmulationProfile != "" {
		savesCheckDir = filepath.Join(gameDir, game.ActiveEmulationProfile, "saves")
	}
	if err := m.pm.ReserveSession(game.Code, savesCheckDir, mapping.Engine); err != nil {
		return domain.GameEmulationStatus{}, err
	}

	needsDownload := m.needsDownloadForLaunch(game, gameDir, mapping.PreferredCoreID)
	if m.logger != nil {
		m.logger.Info("game launch requested", "source", "emulation", "category", "emulation.launch", "code", game.Code, "title", game.Title, "console", game.Console, "needs_download", needsDownload, "core", mapping.PreferredCoreID)
	}
	doneCh := make(chan struct{})
	m.prepMu.Lock()
	m.prepDones[game.Code] = doneCh
	m.prepMu.Unlock()

	if !needsDownload {
		defer close(doneCh)
		st, launchErr := m.executePrepareAndLaunch(context.Background(), gameDir, game, mapping, adapter, req, false)
		if launchErr != nil {
			return st, launchErr
		}
		return st, nil
	}

	// Initialize multi-step installation progress and download asynchronously so HTTP stays responsive.
	coreEntry, _ := m.catalog.GetCore(mapping.PreferredCoreID)
	coreTitle := firstNonEmpty(coreEntry.DisplayName, mapping.PreferredCoreID)
	initial := m.pm.UpdateStatus(game.Code, func(s *domain.GameEmulationStatus) {
		s.State = "preparing"
		s.Engine = mapping.Engine
		s.CoreID = mapping.PreferredCoreID
		s.CoreName = coreTitle
		s.ProgressPercent = 5
		s.CurrentStep = fmt.Sprintf("Compatible emulator identified: %s", coreTitle)
		s.Steps = buildLaunchSteps(coreTitle, "download_runtime", 5)
	})

	go func() {
		defer close(doneCh)
		_, _ = m.executePrepareAndLaunch(context.Background(), gameDir, game, mapping, adapter, req, true)
	}()
	return initial, nil
}

// WaitPreparation blocks until an async first-run launch preparation finishes (useful in tests).
func (m *EmulationManager) WaitPreparation(ctx context.Context, code string) error {
	m.prepMu.Lock()
	ch := m.prepDones[code]
	m.prepMu.Unlock()
	if ch == nil {
		return nil
	}
	select {
	case <-ch:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

func (m *EmulationManager) needsDownloadForLaunch(game domain.InstalledGameManifest, gameDir, recommendedCoreID string) bool {
	if _, err := m.resolver.ResolveInstalledRuntime(m.env, "", "", "", ""); err != nil {
		return true
	}
	if m.runtimes.HasMissingRequiredBundles() {
		return true
	}
	coreID := recommendedCoreID
	var activeManifest *domain.GameEmulationManifest
	if game.ActiveEmulationProfile != "" {
		if rm, ok := m.profiles.ReadManifest(filepath.Join(gameDir, game.ActiveEmulationProfile)); ok && rm.Core.ID != "" {
			coreID = rm.Core.ID
			activeManifest = &rm
			if _, err := m.resolver.ResolveInstalledRuntime(m.env, rm.Runtime.Version, rm.Runtime.BuildID, rm.Runtime.SHA256, ""); err != nil {
				return true
			}
			if _, err := m.resolver.ResolveInstalledCore(m.env, rm.Core.ID, rm.Core.Version, rm.Core.BuildID, rm.Core.SHA256, ""); err != nil {
				return true
			}
		}
	}
	if activeManifest == nil {
		if _, err := m.resolver.ResolveInstalledCore(m.env, coreID, "", "", "", ""); err != nil {
			return true
		}
	}
	if coreEntry, ok := m.catalog.GetCore(coreID); ok {
		fwDir := m.registry.FirmwareDir()
		for _, fw := range coreEntry.Firmware {
			if fw.Required && fw.AutoDownloadable && !m.firmware.inspectFirmwareFile(fw, fwDir, nil).Present {
				return true
			}
		}
		resolved, rErr := m.profiles.ResolveContentPath(gameDir, "", game, activeManifest)
		if rErr == nil {
			if archivePath := resolveSourceArchivePath(gameDir, game, resolved); archivePath != "" && shouldExtractArchiveForCore(coreEntry, archivePath) {
				existingPlayable := m.profiles.FindExtractedPlayableContent(gameDir, coreEntry.Extensions)
				if existingPlayable == "" || !m.profiles.IsExtractedContentComplete(context.Background(), archivePath, existingPlayable) {
					return true
				}
			}
		}
	}
	return false
}

func resolveSourceArchivePath(gameDir string, game domain.InstalledGameManifest, resolvedContent string) string {
	candidates := make([]string, 0, 4+len(game.Files)*2)
	if strings.TrimSpace(resolvedContent) != "" {
		candidates = append(candidates, resolvedContent)
	}
	if strings.TrimSpace(game.PrimaryFile) != "" {
		candidates = append(candidates, game.PrimaryFile, filepath.Join(gameDir, filepath.Base(game.PrimaryFile)))
	}
	for _, f := range game.Files {
		if strings.TrimSpace(f.Path) != "" {
			candidates = append(candidates, f.Path)
		}
		if strings.TrimSpace(f.Filename) != "" {
			candidates = append(candidates, filepath.Join(gameDir, filepath.Base(f.Filename)))
		}
	}
	for _, cand := range candidates {
		ext := strings.ToLower(filepath.Ext(cand))
		if ext != ".zip" && ext != ".7z" {
			continue
		}
		if info, err := os.Stat(cand); err == nil && !info.IsDir() {
			return cand
		}
	}
	return ""
}

func (m *EmulationManager) ensureCatalogEnrichedFromDisk() {
	if len(m.catalog.AllFirmware()) == 0 && dirHasFiles(m.registry.CoreInfoDir()) {
		m.catalog.EnrichFromInfoDir(m.registry.CoreInfoDir())
	}
}

func shouldExtractArchiveForCore(coreEntry CoreCatalogEntry, contentPath string) bool {
	ext := strings.ToLower(filepath.Ext(contentPath))
	if ext != ".zip" && ext != ".7z" {
		return false
	}
	if coreEntry.NeedsFullPath {
		return true
	}
	if ext == ".7z" {
		if containsFold(coreEntry.Extensions, "7z") {
			return false
		}
		if info, err := os.Stat(contentPath); err == nil && info.Size() > 32<<20 {
			return true
		}
		return false
	}
	// Fallback for cores whose .info omits needs_fullpath when the core does not support .zip directly
	// and the compressed package contains large disc/ISO media (>128 MiB uncompressed).
	if containsFold(coreEntry.Extensions, "zip") {
		return false
	}
	zr, err := zip.OpenReader(contentPath)
	if err != nil {
		return false
	}
	defer zr.Close()
	var total uint64
	for _, f := range zr.File {
		total += f.UncompressedSize64
		if total > 128<<20 {
			return true
		}
	}
	return false
}

func (m *EmulationManager) executePrepareAndLaunch(
	ctx context.Context,
	gameDir string,
	game domain.InstalledGameManifest,
	mapping PlatformMapping,
	adapter ports.EmulatorAdapter,
	req domain.LaunchGameRequest,
	asyncPrep bool,
) (domain.GameEmulationStatus, error) {
	failLaunch := func(err error, missingFW []domain.FirmwareRequirement) (domain.GameEmulationStatus, error) {
		msg := err.Error()
		if m.logger != nil {
			m.logger.Error("game launch failed", "source", "emulation", "category", "emulation.launch", "code", game.Code, "title", game.Title, "console", game.Console, "missing_firmware", len(missingFW), "error", err)
		}
		st := m.pm.UpdateStatus(game.Code, func(s *domain.GameEmulationStatus) {
			s.State = "failed"
			s.Error = msg
			s.MissingFirmware = missingFW
			for i := range s.Steps {
				if s.Steps[i].Status == "active" {
					s.Steps[i].Status = "error"
					s.Steps[i].Detail = msg
				}
			}
		})
		return st, err
	}

	snap := m.registry.Snapshot()
	profileID := strings.TrimSpace(game.ActiveEmulationProfile)
	var existingManifest domain.GameEmulationManifest
	var hasProfile bool
	if profileID != "" {
		existingManifest, hasProfile = m.profiles.ReadManifest(filepath.Join(gameDir, profileID))
	}

	targetCoreID := mapping.PreferredCoreID
	var reqRTVer, reqRTBuild, reqRTSHA string
	var reqCoreVer, reqCoreBuild, reqCoreSHA string
	if hasProfile {
		if existingManifest.Core.ID != "" {
			targetCoreID = existingManifest.Core.ID
		}
		reqRTVer = existingManifest.Runtime.Version
		reqRTBuild = existingManifest.Runtime.BuildID
		reqRTSHA = existingManifest.Runtime.SHA256
		reqCoreVer = existingManifest.Core.Version
		reqCoreBuild = existingManifest.Core.BuildID
		reqCoreSHA = existingManifest.Core.SHA256
	}

	coreEntry, _ := m.catalog.GetCore(targetCoreID)
	coreTitle := firstNonEmpty(coreEntry.DisplayName, targetCoreID)

	// Step 1: Resolve or install RetroArch runtime
	if asyncPrep {
		m.pm.UpdateStatus(game.Code, func(s *domain.GameEmulationStatus) {
			s.State = "downloading"
			s.CoreID = targetCoreID
			s.CoreName = coreTitle
			s.CurrentStep = "Checking RetroArch Runtime..."
			s.Steps = buildLaunchSteps(coreTitle, "download_runtime", 10)
		})
	}
	rt, rtDownloaded, err := m.runtimes.EnsureRuntimeAvailable(ctx, m.env, reqRTVer, reqRTBuild, reqRTSHA, "", func(pct int, _, _ int64) {
		overall := 10 + (pct*35)/100
		m.pm.UpdateStatus(game.Code, func(s *domain.GameEmulationStatus) {
			s.State = "downloading"
			s.ProgressPercent = overall
			s.CurrentStep = fmt.Sprintf("Downloading RetroArch Runtime (%d%%)", pct)
			s.Steps = buildLaunchSteps(coreTitle, "download_runtime", pct)
		})
	})
	if err != nil {
		return failLaunch(err, nil)
	}
	if rtDownloaded {
		m.publishStorageUpdated()
	}

	// Ensure mandatory frontend support bundles (assets.zip, autoconfig.zip, info.zip) exist locally;
	// tolerate offline gracefully once runtime & core are already present.
	if m.runtimes.HasMissingRequiredBundles() {
		_ = m.runtimes.EnsureRequiredBundles(ctx, m.env, func(pct int, spec supportBundleSpec) {
			overall := 45 + (pct*3)/100
			m.pm.UpdateStatus(game.Code, func(s *domain.GameEmulationStatus) {
				s.State = "downloading"
				s.RuntimeVersion = rt.Version
				s.ProgressPercent = overall
				s.CurrentStep = fmt.Sprintf("Downloading RetroArch assets (%s — %d%%)", spec.Name, pct)
				s.Steps = buildLaunchSteps(coreTitle, "download_runtime", 95)
			})
		})
		m.publishStorageUpdated()
	}

	// Step 2: Resolve or install Libretro core
	if asyncPrep {
		m.pm.UpdateStatus(game.Code, func(s *domain.GameEmulationStatus) {
			s.State = "downloading"
			s.RuntimeVersion = rt.Version
			s.ProgressPercent = 48
			s.CurrentStep = fmt.Sprintf("Checking %s core...", coreTitle)
			s.Steps = buildLaunchSteps(coreTitle, "download_core", 15)
		})
	}

	var core domain.CoreVersionInfo
	if resolvedCore, cErr := m.resolver.ResolveInstalledCore(m.env, targetCoreID, reqCoreVer, reqCoreBuild, reqCoreSHA, ""); cErr == nil {
		core = resolvedCore
	} else if hasProfile {
		// Try exact historical install before failing without silent fallback.
		installedCore, instErr := m.cores.InstallCore(ctx, m.env, targetCoreID, domain.InstallCoreRequest{
			Version: reqCoreVer,
			BuildID: reqCoreBuild,
		}, func(pct int, _, _ int64) {
			overall := 48 + (pct*35)/100
			m.pm.UpdateStatus(game.Code, func(s *domain.GameEmulationStatus) {
				s.State = "downloading"
				s.ProgressPercent = overall
				s.CurrentStep = fmt.Sprintf("Downloading %s %s (%d%%)", coreTitle, reqCoreVer, pct)
				s.Steps = buildLaunchSteps(coreTitle, "download_core", pct)
			})
		})
		if instErr != nil {
			return failLaunch(cErr, nil)
		}
		core = installedCore
		m.publishStorageUpdated()
	} else {
		installedCore, instErr := m.cores.InstallCore(ctx, m.env, targetCoreID, domain.InstallCoreRequest{}, func(pct int, _, _ int64) {
			overall := 48 + (pct*35)/100
			m.pm.UpdateStatus(game.Code, func(s *domain.GameEmulationStatus) {
				s.State = "downloading"
				s.ProgressPercent = overall
				s.CurrentStep = fmt.Sprintf("Downloading %s (%d%%)", coreTitle, pct)
				s.Steps = buildLaunchSteps(coreTitle, "download_core", pct)
			})
		})
		if instErr != nil {
			return failLaunch(instErr, nil)
		}
		core = installedCore
		m.publishStorageUpdated()
	}

	// Step 3: Refresh core-info metadata, fetch any auto-downloadable system packs, and check mandatory BIOS/firmware.
	m.ensureCatalogEnrichedFromDisk()
	if updatedEntry, ok := m.catalog.GetCore(core.CoreID); ok {
		coreEntry = updatedEntry
	}
	if fwErr := m.firmware.EnsureAutoDownloadable(ctx, core.CoreID, m.installer, func(pct int) {
		m.pm.UpdateStatus(game.Code, func(s *domain.GameEmulationStatus) {
			s.State = "downloading"
			s.ProgressPercent = 84 + (pct*4)/100
			s.CurrentStep = fmt.Sprintf("Downloading official system files (%d%%)...", pct)
			s.Steps = buildLaunchSteps(coreTitle, "prepare_config", 10)
		})
	}); fwErr != nil {
		return failLaunch(fwErr, nil)
	}
	_, _, allGames := m.profiles.CollectDependencyMaps(m.library.ROMSDir())
	missingFW := m.firmware.MissingForCoreAndPlatform(core.CoreID, game.Console, allGames)
	if len(missingFW) > 0 {
		names := make([]string, 0, len(missingFW))
		for _, item := range missingFW {
			names = append(names, item.Filename)
		}
		return failLaunch(domain.BadRequest(
			fmt.Sprintf("Missing required BIOS for %s: %s. Import the file in the RetroArch → BIOS & Firmware tab before playing.", coreTitle, strings.Join(names, ", ")),
		), missingFW)
	}

	// Step 4: Prepare profile directory, manifest, and retroarch.cfg
	m.pm.UpdateStatus(game.Code, func(s *domain.GameEmulationStatus) {
		s.State = "validating"
		s.CoreVersion = core.Version
		s.ProgressPercent = 88
		s.CurrentStep = "Preparing configuration files..."
		s.Steps = buildLaunchSteps(coreTitle, "prepare_config", 90)
	})

	if profileID == "" {
		hasCollision := countMatchingCoreVersions(snap.Cores, m.env, core.CoreID, core.Version) > 1
		profileID = makeProfileID(core.CoreID, core.Version, core.BuildID, hasCollision)
	}
	profileDir := filepath.Join(gameDir, profileID)
	if err := os.MkdirAll(profileDir, 0o755); err != nil {
		return failLaunch(err, nil)
	}

	manifest := existingManifest
	contentPath, err := m.profiles.ResolveContentPath(gameDir, profileDir, game, &manifest)
	if err != nil {
		return failLaunch(err, nil)
	}

	if archivePath := resolveSourceArchivePath(gameDir, game, contentPath); archivePath != "" && shouldExtractArchiveForCore(coreEntry, archivePath) {
		existingPlayable := m.profiles.FindExtractedPlayableContent(gameDir, coreEntry.Extensions)
		if existingPlayable != "" && m.profiles.IsExtractedContentComplete(ctx, archivePath, existingPlayable) {
			contentPath = existingPlayable
		} else {
			if existingPlayable != "" && m.logger != nil {
				m.logger.Warn("incomplete extracted ROM detected; re-extracting archive", "source", "emulation", "category", "emulation.extract", "code", game.Code, "file", filepath.Base(existingPlayable), "archive", filepath.Base(archivePath))
			}
			if m.logger != nil {
				m.logger.Info("extracting playable game archive", "source", "emulation", "category", "emulation.extract", "code", game.Code, "archive", filepath.Base(archivePath), "core", core.CoreID)
			}
			m.pm.UpdateStatus(game.Code, func(s *domain.GameEmulationStatus) {
				s.State = "extracting"
				s.CoreVersion = core.Version
				s.ProgressPercent = 88
				s.CurrentStep = "Extracting game image (ISO/ROM)..."
				s.Steps = buildLaunchSteps(coreTitle, "prepare_config", 10)
			})
			extractedPath, extErr := m.profiles.ExtractPlayableArchive(ctx, archivePath, gameDir, coreEntry.Extensions, func(pct int) {
				overall := 88 + (pct*7)/100
				stepPct := 10 + (pct*75)/100
				m.pm.UpdateStatus(game.Code, func(s *domain.GameEmulationStatus) {
					s.State = "extracting"
					s.ProgressPercent = overall
					s.CurrentStep = fmt.Sprintf("Extracting game image (%d%%)...", pct)
					s.Steps = buildLaunchSteps(coreTitle, "prepare_config", stepPct)
				})
			})
			if extErr != nil {
				return failLaunch(extErr, nil)
			}
			if m.logger != nil {
				m.logger.Info("extracted playable game archive", "source", "emulation", "category", "emulation.extract", "code", game.Code, "archive", filepath.Base(archivePath), "extracted_file", filepath.Base(extractedPath), "core", core.CoreID)
			}
			contentPath = extractedPath
			m.publishStorageUpdated()
		}
		if rel, relErr := filepath.Rel(profileDir, contentPath); relErr == nil {
			relSlash := filepath.ToSlash(rel)
			if manifest.Content.RelativePath != relSlash {
				manifest.Content.Filename = filepath.Base(contentPath)
				manifest.Content.RelativePath = relSlash
				manifest.Content.SHA256 = ""
				if info, statErr := os.Stat(contentPath); statErr == nil && !info.IsDir() && info.Size() <= 256*1024*1024 {
					manifest.Content.SHA256, _, _ = hashFileSHA256AndCRC32(contentPath)
				}
			}
		}
	}

	fwPresent := m.firmware.PresentForCore(core.CoreID, allGames)
	if !hasProfile {
		manifest = m.profiles.BuildProfileManifest(gameDir, game, contentPath, rt, core, coreTitle, m.env, fwPresent, nil)
	} else {
		manifest.Runtime = domain.GameManifestComponent{
			ID: "retroarch", Name: "RetroArch", Version: rt.Version, BuildID: rt.BuildID, SHA256: rt.SHA256,
		}
		manifest.Core = domain.GameManifestComponent{
			ID: core.CoreID, Name: coreTitle, Version: core.Version, BuildID: core.BuildID, SHA256: core.SHA256,
		}
		manifest.Firmware = fwPresent
	}

	if err := m.profiles.WriteManifest(profileDir, manifest); err != nil {
		return failLaunch(err, nil)
	}

	var welcomeSpec *welcomeOverlaySpec
	if strings.TrimSpace(req.WelcomeBannerPNG) != "" {
		specOverlay, overlayErr := prepareWelcomeOverlay(profileDir, req.WelcomeBannerPNG, req.ViewportAspect)
		if overlayErr != nil {
			if m.logger != nil {
				m.logger.Warn("prepare welcome overlay failed", "game", game.Code, "error", overlayErr)
			}
		} else {
			welcomeSpec = specOverlay
		}
	}

	cfgPath, err := m.config.GenerateWithExtras(profileDir, core, snap.Preferences, nil, welcomeSpec.configDirectives())
	if err != nil {
		return failLaunch(err, nil)
	}
	if game.ActiveEmulationProfile != profileID || game.EmulationEngine != "retroarch" {
		if _, setErr := m.library.SetActiveEmulationProfile(ctx, game.Code, "retroarch", profileID); setErr != nil {
			return failLaunch(setErr, nil)
		}
	}

	// Step 5: Launch detached CLI process
	m.pm.UpdateStatus(game.Code, func(s *domain.GameEmulationStatus) {
		s.State = "launching"
		s.ProfileID = profileID
		s.ProgressPercent = 96
		s.CurrentStep = "Launching game..."
		s.Steps = buildLaunchSteps(coreTitle, "launch", 100)
	})

	spec := ports.EmulatorLaunchSpec{
		Engine:        "retroarch",
		GameCode:      game.Code,
		ProfileID:     profileID,
		RuntimePath:   rt.BinaryPath,
		RuntimeDir:    rt.InstallDir,
		CorePath:      core.CorePath,
		ConfigPath:    cfgPath,
		ContentPath:   contentPath,
		SavesDir:      filepath.Join(profileDir, "saves"),
		SaveStatesDir: filepath.Join(profileDir, "states"),
		Fullscreen:    !snap.Preferences.WindowedMode,
	}
	if m.beforeLaunch != nil {
		m.beforeLaunch()
	}
	proc, err := adapter.Launch(spec)
	if err != nil {
		return failLaunch(err, nil)
	}
	if m.logger != nil {
		m.logger.Info("emulator process started", "source", "emulation", "category", "emulation.launch", "code", game.Code, "title", game.Title, "pid", proc.PID(), "core", core.CoreID, "core_version", core.Version, "runtime_version", rt.Version, "profile", profileID, "content_file", filepath.Base(contentPath), "fullscreen", spec.Fullscreen)
	}

	// Persist launch statistics on clean/unclean exit without blocking HTTP response.
	m.pm.UpdateStatus(game.Code, func(s *domain.GameEmulationStatus) {
		s.ProfileID = profileID
		s.CoreID = core.CoreID
		s.CoreName = coreTitle
		s.CoreVersion = core.Version
		s.RuntimeVersion = rt.Version
		s.TotalPlayTimeSeconds = manifest.Statistics.TotalPlayTimeSeconds
	})

	overlayStopCh := make(chan struct{})
	var overlayStopOnce sync.Once
	runningStatus := m.pm.AttachProcess(game.Code, spec.SavesDir, proc, func(startedAt time.Time, _ int, _ []string, _ error) {
		overlayStopOnce.Do(func() { close(overlayStopCh) })
		elapsed := int64(time.Since(startedAt).Seconds())
		if elapsed < 0 {
			elapsed = 0
		}
		if cur, ok := m.profiles.ReadManifest(profileDir); ok {
			cur.Statistics.LaunchCount++
			cur.Statistics.TotalPlayTimeSeconds += elapsed
			cur.LastPlayedAt = time.Now().UTC().Format(time.RFC3339)
			_ = m.profiles.WriteManifest(profileDir, cur)
		}
	})
	if welcomeSpec != nil {
		go scheduleWelcomeOverlayDismiss(welcomeSpec.UDPPort, overlayStopCh, 4500*time.Millisecond, 70*time.Millisecond)
	}
	return runningStatus, nil
}

func (m *EmulationManager) StopGame(ctx context.Context, code string, force bool) (domain.GameEmulationStatus, error) {
	return m.pm.Stop(ctx, code, force)
}

func (m *EmulationManager) GameStatus(code string) domain.GameEmulationStatus {
	st := m.pm.Status(code)
	if st.ProfileID == "" {
		if gameDir, game, err := m.library.FindInstalledGame(code); err == nil && game.ActiveEmulationProfile != "" {
			if rm, ok := m.profiles.ReadManifest(filepath.Join(gameDir, game.ActiveEmulationProfile)); ok {
				st.ProfileID = game.ActiveEmulationProfile
				st.Engine = game.EmulationEngine
				st.CoreID = rm.Core.ID
				st.CoreName = rm.Core.Name
				st.CoreVersion = rm.Core.Version
				st.RuntimeVersion = rm.Runtime.Version
				st.TotalPlayTimeSeconds = rm.Statistics.TotalPlayTimeSeconds
			}
		}
	}
	return st
}

func (m *EmulationManager) IsAnyGameRunning() bool {
	return m.pm.IsAnyRunning()
}

func (m *EmulationManager) publishStorageUpdated() {
	m.broker.Publish(domain.EmulationEvent{
		Type: "storage_updated",
	})
}

func buildLaunchSteps(coreName, activeID string, activePct int) []domain.EmulationStepStatus {
	order := []struct {
		id    string
		label string
	}{
		{id: "identify", label: "Compatible emulator identified"},
		{id: "download_runtime", label: "RetroArch Runtime installed"},
		{id: "download_core", label: "Downloading " + coreName},
		{id: "prepare_config", label: "Prepare configuration files"},
		{id: "launch", label: "Launch game"},
	}
	activeIdx := 0
	for i, step := range order {
		if step.id == activeID {
			activeIdx = i
			break
		}
	}
	steps := make([]domain.EmulationStepStatus, 0, len(order))
	for i, step := range order {
		status := "pending"
		pct := 0
		if i < activeIdx {
			status = "done"
			pct = 100
		} else if i == activeIdx {
			status = "active"
			pct = activePct
		}
		steps = append(steps, domain.EmulationStepStatus{
			ID:              step.id,
			Label:           step.label,
			Status:          status,
			ProgressPercent: pct,
		})
	}
	return steps
}
