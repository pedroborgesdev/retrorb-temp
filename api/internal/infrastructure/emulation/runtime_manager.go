package emulation

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"retrorb/api/internal/domain"
)

// RuntimeManager manages centralized RetroArch runtime installations, repairs, assets, and updates.
type RuntimeManager struct {
	registry  *RegistryStore
	catalog   *CoreCatalog
	installer *ArtifactInstaller
	resolver  *VersionResolver
}

func NewRuntimeManager(
	registry *RegistryStore,
	catalog *CoreCatalog,
	installer *ArtifactInstaller,
	resolver *VersionResolver,
) *RuntimeManager {
	return &RuntimeManager{
		registry:  registry,
		catalog:   catalog,
		installer: installer,
		resolver:  resolver,
	}
}

func (m *RuntimeManager) Status(ctx context.Context, env domain.EmulationEnvironment, linkedByRuntimeKey map[string]int) domain.RuntimeStatusResponse {
	snap := m.registry.Snapshot()

	var installed []domain.RuntimeVersionInfo
	var currentVer, lastUpdated string
	for _, rt := range snap.Runtimes {
		if rt.OS != env.OS || rt.Arch != env.Arch {
			continue
		}
		rt.Preferred = rt.InstallKey == snap.PreferredRuntimeKey
		rt.SizeBytes = dirDiskUsage(rt.InstallDir)
		rt.IsRepairable = !runtimeFilesHealthy(rt)
		if linkedByRuntimeKey != nil {
			rt.LinkedGames = linkedByRuntimeKey[rt.InstallKey]
		}
		installed = append(installed, rt)
		if rt.Preferred || currentVer == "" {
			currentVer = rt.Version
		}
		if rt.InstalledAt > lastUpdated {
			lastUpdated = rt.InstalledAt
		}
	}

	available := m.catalogAvailableRuntimes(ctx, env, snap, installed)
	latest := ""
	if len(available) > 0 {
		latest = available[0].Version
	}

	return domain.RuntimeStatusResponse{
		Environment:         env,
		CurrentVersion:      currentVer,
		PreferredVersionKey: snap.PreferredRuntimeKey,
		LatestAvailable:     latest,
		DiskUsageBytes:      dirDiskUsage(filepath.Join(m.registry.RuntimesDir(), PlatformKey(env))),
		LastUpdatedAt:       lastUpdated,
		LastCheckedAt:       snap.LastUpdateCheckAt,
		InstalledVersions:   installed,
		AvailableVersions:   available,
		AssetsInstalled:     snap.AssetsUpdatedAt != "" || dirHasFiles(m.registry.AssetsDir()),
		CoreInfoInstalled:   snap.CoreInfoUpdatedAt != "" || dirHasFiles(m.registry.CoreInfoDir()),
		AutoconfigInstalled: snap.AutoconfigUpdatedAt != "" || dirHasFiles(m.registry.AutoconfigDir()),
	}
}

func (m *RuntimeManager) catalogAvailableRuntimes(
	ctx context.Context,
	env domain.EmulationEnvironment,
	snap RegistryFile,
	installed []domain.RuntimeVersionInfo,
) []domain.RuntimeVersionInfo {
	var remotes []domain.RuntimeVersionInfo
	if env.Supported {
		if fetched, err := m.catalog.FetchRemoteRuntimes(ctx, env); err == nil && len(fetched) > 0 {
			remotes = fetched
			_ = m.registry.Update(func(reg *RegistryFile) error {
				reg.RemoteRuntimes = fetched
				return nil
			})
		} else {
			for _, cached := range snap.RemoteRuntimes {
				if cached.OS == env.OS && cached.Arch == env.Arch {
					remotes = append(remotes, cached)
				}
			}
		}
	}

	instByKey := make(map[string]domain.RuntimeVersionInfo, len(installed))
	for _, rt := range installed {
		instByKey[rt.InstallKey] = rt
	}
	for i := range remotes {
		if inst, ok := instByKey[remotes[i].InstallKey]; ok {
			remotes[i].Installed = true
			remotes[i].Preferred = inst.Preferred
			remotes[i].SizeBytes = inst.SizeBytes
			remotes[i].LinkedGames = inst.LinkedGames
		}
	}
	return remotes
}

// Install downloads and installs a specific or latest RetroArch runtime version without removing previous versions.
func (m *RuntimeManager) Install(
	ctx context.Context,
	env domain.EmulationEnvironment,
	req domain.InstallRuntimeRequest,
	onProgress func(pct int, received, total int64),
) (domain.RuntimeVersionInfo, error) {
	if !env.Supported {
		return domain.RuntimeVersionInfo{}, domain.BadRequest(env.UnsupportedNote)
	}

	snap := m.registry.Snapshot()
	// Check if already installed locally (unless Repair is requested).
	if !req.Repair && (req.Version != "" || req.InstallKey != "") {
		if existing, err := m.resolver.ResolveInstalledRuntime(env, req.Version, req.BuildID, "", req.InstallKey); err == nil {
			if req.SetPreferred == nil || *req.SetPreferred {
				_ = m.SetPreferred(env, existing.InstallKey)
				existing.Preferred = true
			}
			return existing, nil
		}
	}

	// Resolve remote download candidate.
	remotes, remoteErr := m.catalog.FetchRemoteRuntimes(ctx, env)
	if remoteErr != nil {
		remotes = snap.RemoteRuntimes
	}

	var target domain.RuntimeVersionInfo
	if len(remotes) == 0 && req.Version == "" && req.InstallKey == "" {
		if existing, err := m.resolver.ResolveInstalledRuntime(env, "", "", "", ""); err == nil && !req.Repair {
			return existing, nil
		}
		if remoteErr != nil {
			return domain.RuntimeVersionInfo{}, domain.BadGateway("Could not query RetroArch versions online.", remoteErr)
		}
		return domain.RuntimeVersionInfo{}, domain.NotFound("No compatible RetroArch version available for download.")
	}

	if req.InstallKey != "" || req.Version != "" {
		for _, r := range remotes {
			if (req.InstallKey != "" && r.InstallKey == req.InstallKey) || (req.Version != "" && r.Version == req.Version) {
				target = r
				break
			}
		}
		if target.DownloadURL == "" && req.Repair {
			for _, local := range snap.Runtimes {
				if local.OS == env.OS && local.Arch == env.Arch &&
					((req.InstallKey != "" && local.InstallKey == req.InstallKey) || (req.Version != "" && local.Version == req.Version)) {
					target = local
					break
				}
			}
		}
		if target.DownloadURL == "" {
			return domain.RuntimeVersionInfo{}, domain.NotFound(
				fmt.Sprintf("RetroArch version (%s) unavailable for download in the current catalog.", firstNonEmpty(req.Version, req.InstallKey)),
			)
		}
	} else {
		target = remotes[0]
	}

	installKey := makeInstallKey(target.Version, target.BuildID)
	destDir := filepath.Join(m.registry.RuntimesDir(), PlatformKey(env), installKey)
	downloadURL := m.catalog.ResolveRuntimeArtifactURL(ctx, env, target.Version)
	if strings.TrimSpace(downloadURL) == "" {
		downloadURL = target.DownloadURL
	}

	artifactSHA, binPath, binSHA, totalSize, err := m.installer.DownloadAndInstallArtifact(
		ctx,
		"runtime:"+PlatformKey(env)+":"+installKey,
		"runtime",
		"retroarch",
		installKey,
		downloadURL,
		target.SHA256,
		"",
		destDir,
		env,
		func(extracted string) (string, error) {
			return locateRetroArchBinary(env, extracted)
		},
		onProgress,
	)
	if err != nil {
		return domain.RuntimeVersionInfo{}, err
	}

	setPreferred := true
	if req.SetPreferred != nil {
		setPreferred = *req.SetPreferred
	}
	installed := domain.RuntimeVersionInfo{
		Version:     target.Version,
		BuildID:     firstNonEmpty(target.BuildID, "stable"),
		InstallKey:  installKey,
		Channel:     firstNonEmpty(target.Channel, "stable"),
		Installed:   true,
		Preferred:   setPreferred,
		Available:   true,
		DownloadURL: target.DownloadURL,
		BinaryPath:  binPath,
		InstallDir:  destDir,
		SHA256:      firstNonEmpty(binSHA, artifactSHA),
		SizeBytes:   totalSize,
		InstalledAt: time.Now().UTC().Format(time.RFC3339),
		OS:          env.OS,
		Arch:        env.Arch,
	}
	if err := m.registry.RecordRuntime(installed, setPreferred); err != nil {
		return domain.RuntimeVersionInfo{}, err
	}

	// Best-effort companion asset bundles (core-info & autoconfig) without failing runtime installation if offline/optional.
	m.EnsureSupportBundles(ctx, env)
	return installed, nil
}

// EnsureRuntimeAvailable guarantees a usable RetroArch runtime exists locally (offline reuse or first-run download).
func (m *RuntimeManager) EnsureRuntimeAvailable(
	ctx context.Context,
	env domain.EmulationEnvironment,
	requestedVersion, requestedBuildID, requestedSHA, requestedKey string,
	onProgress func(pct int, received, total int64),
) (domain.RuntimeVersionInfo, bool, error) {
	if existing, err := m.resolver.ResolveInstalledRuntime(env, requestedVersion, requestedBuildID, requestedSHA, requestedKey); err == nil {
		return existing, false, nil
	} else if requestedVersion != "" || requestedKey != "" || requestedSHA != "" {
		// Exact historical runtime requested: only attempt install of that exact version, never silently upgrade.
		installed, instErr := m.Install(ctx, env, InstallRuntimeRequestOr(requestedVersion, requestedBuildID, requestedKey), onProgress)
		if instErr != nil {
			return domain.RuntimeVersionInfo{}, false, err
		}
		return installed, true, nil
	}

	installed, err := m.Install(ctx, env, domain.InstallRuntimeRequest{}, onProgress)
	return installed, err == nil, err
}

func InstallRuntimeRequestOr(ver, buildID, key string) domain.InstallRuntimeRequest {
	setPref := false
	return domain.InstallRuntimeRequest{
		Version:      ver,
		BuildID:      buildID,
		InstallKey:   key,
		SetPreferred: &setPref,
	}
}

func (m *RuntimeManager) SetPreferred(env domain.EmulationEnvironment, installKey string) error {
	return m.registry.Update(func(reg *RegistryFile) error {
		found := false
		for i := range reg.Runtimes {
			if reg.Runtimes[i].OS == env.OS && reg.Runtimes[i].Arch == env.Arch {
				match := reg.Runtimes[i].InstallKey == installKey
				reg.Runtimes[i].Preferred = match
				if match {
					found = true
				}
			}
		}
		if !found {
			return domain.NotFound("RetroArch runtime version not found in local installations.")
		}
		reg.PreferredRuntimeKey = installKey
		return nil
	})
}

func (m *RuntimeManager) Uninstall(env domain.EmulationEnvironment, installKey string, dependentGames []string) error {
	if len(dependentGames) > 0 {
		return domain.Conflict(fmt.Sprintf(
			"Cannot remove this RetroArch version (%s) because it is linked to %d game(s): %s.",
			installKey, len(dependentGames), strings.Join(dependentGames, ", "),
		))
	}
	var targetDir string
	err := m.registry.Update(func(reg *RegistryFile) error {
		filtered := reg.Runtimes[:0]
		found := false
		for _, rt := range reg.Runtimes {
			if rt.OS == env.OS && rt.Arch == env.Arch && (rt.InstallKey == installKey || rt.Version == installKey) {
				targetDir = rt.InstallDir
				found = true
				continue
			}
			filtered = append(filtered, rt)
		}
		if !found {
			return domain.NotFound("RetroArch runtime version not found.")
		}
		reg.Runtimes = filtered
		if reg.PreferredRuntimeKey == installKey {
			reg.PreferredRuntimeKey = ""
			for _, rt := range reg.Runtimes {
				if rt.OS == env.OS && rt.Arch == env.Arch {
					reg.PreferredRuntimeKey = rt.InstallKey
					break
				}
			}
		}
		return nil
	})
	if err != nil {
		return err
	}
	if targetDir != "" && isWithinDir(m.registry.RuntimesDir(), targetDir) {
		_ = os.RemoveAll(targetDir)
	}
	return nil
}

// EnsureSupportBundles downloads required Libretro assets, autoconfig, and core-info archives if empty.
func (m *RuntimeManager) EnsureSupportBundles(ctx context.Context, env domain.EmulationEnvironment) {
	_ = m.EnsureRequiredBundles(ctx, env, nil)
}

type supportBundleSpec struct {
	ID           string
	Name         string
	Description  string
	Filename     string
	ApproxSizeMB int
	Required     bool
	TargetDir    func(*RegistryStore) string
	FlattenNames []string
}

var supportBundleSpecs = []supportBundleSpec{
	{
		ID:           "assets",
		Name:         "UI & Fonts (Assets)",
		Description:  "Icons, fonts, and graphic elements for RetroArch's Ozone menu.",
		Filename:     "assets.zip",
		ApproxSizeMB: 73,
		Required:     true,
		TargetDir:    func(r *RegistryStore) string { return r.AssetsDir() },
		FlattenNames: []string{"assets"},
	},
	{
		ID:           "autoconfig",
		Name:         "Controller Profiles (Autoconfig)",
		Description:  "Automatic mappings for Xbox, PlayStation, 8BitDo, and USB controllers.",
		Filename:     "autoconfig.zip",
		ApproxSizeMB: 1,
		Required:     true,
		TargetDir:    func(r *RegistryStore) string { return r.AutoconfigDir() },
		FlattenNames: []string{"autoconfig"},
	},
	{
		ID:           "core-info",
		Name:         "Core Metadata (Core Info)",
		Description:  "Official extension, save, and BIOS definitions required by each core.",
		Filename:     "info.zip",
		ApproxSizeMB: 1,
		Required:     true,
		TargetDir:    func(r *RegistryStore) string { return r.CoreInfoDir() },
		FlattenNames: []string{"info", "core-info"},
	},
	{
		ID:           "shaders_slang",
		Name:         "Shaders Slang",
		Description:  "Modern CRT/LCD visual filters recommended for Vulkan and OpenGL.",
		Filename:     "shaders_slang.zip",
		ApproxSizeMB: 53,
		Required:     false,
		TargetDir:    func(r *RegistryStore) string { return filepath.Join(r.ShadersDir(), "shaders_slang") },
		FlattenNames: []string{"shaders_slang"},
	},
	{
		ID:           "shaders_glsl",
		Name:         "Shaders GLSL",
		Description:  "Classic visual filters compatible with legacy OpenGL drivers.",
		Filename:     "shaders_glsl.zip",
		ApproxSizeMB: 26,
		Required:     false,
		TargetDir:    func(r *RegistryStore) string { return filepath.Join(r.ShadersDir(), "shaders_glsl") },
		FlattenNames: []string{"shaders_glsl"},
	},
	{
		ID:           "overlays",
		Name:         "Overlays & Bezels",
		Description:  "Touch controls and themed borders for handhelds and arcade consoles.",
		Filename:     "overlays.zip",
		ApproxSizeMB: 27,
		Required:     false,
		TargetDir:    func(r *RegistryStore) string { return r.OverlaysDir() },
		FlattenNames: []string{"overlays"},
	},
	{
		ID:           "database",
		Name:         "Game Database (RDB)",
		Description:  "Official RetroArch database for ROM identification, metadata, and playlists.",
		Filename:     "database-rdb.zip",
		ApproxSizeMB: 53,
		Required:     false,
		TargetDir:    func(r *RegistryStore) string { return r.DatabaseDir() },
		FlattenNames: []string{"rdb", "database-rdb"},
	},
	{
		ID:           "cheats",
		Name:         "Cheat Database",
		Description:  "Official community collection of GameShark/Action Replay codes.",
		Filename:     "cheats.zip",
		ApproxSizeMB: 38,
		Required:     false,
		TargetDir:    func(r *RegistryStore) string { return r.CheatsDir() },
		FlattenNames: []string{"cheats"},
	},
}

func findSupportBundleSpec(id string) (supportBundleSpec, bool) {
	trimmed := strings.TrimSpace(id)
	for _, spec := range supportBundleSpecs {
		if spec.ID == trimmed {
			return spec, true
		}
	}
	return supportBundleSpec{}, false
}

func (m *RuntimeManager) HasMissingRequiredBundles() bool {
	for _, spec := range supportBundleSpecs {
		if !spec.Required {
			continue
		}
		if !dirHasFiles(spec.TargetDir(m.registry)) {
			return true
		}
	}
	return false
}

func (m *RuntimeManager) ListSupportBundles() domain.SupportBundlesResponse {
	snap := m.registry.Snapshot()
	out := make([]domain.SupportBundleInfo, 0, len(supportBundleSpecs))
	for _, spec := range supportBundleSpecs {
		dir := spec.TargetDir(m.registry)
		installed := dirHasFiles(dir)
		var sizeBytes int64
		if installed {
			sizeBytes = dirDiskUsage(dir)
		}
		updatedAt := snap.BundleUpdatedAt[spec.ID]
		if updatedAt == "" {
			switch spec.ID {
			case "assets":
				updatedAt = snap.AssetsUpdatedAt
			case "core-info":
				updatedAt = snap.CoreInfoUpdatedAt
			case "autoconfig":
				updatedAt = snap.AutoconfigUpdatedAt
			}
		}
		out = append(out, domain.SupportBundleInfo{
			ID:           spec.ID,
			Name:         spec.Name,
			Description:  spec.Description,
			Filename:     spec.Filename,
			ApproxSizeMB: spec.ApproxSizeMB,
			Required:     spec.Required,
			Installed:    installed,
			SizeBytes:    sizeBytes,
			UpdatedAt:    updatedAt,
			Path:         dir,
		})
	}
	return domain.SupportBundlesResponse{Bundles: out}
}

func (m *RuntimeManager) EnsureRequiredBundles(ctx context.Context, env domain.EmulationEnvironment, onProgress func(pct int, spec supportBundleSpec)) error {
	if !env.Supported {
		return nil
	}
	var missing []supportBundleSpec
	for _, spec := range supportBundleSpecs {
		if spec.Required && !dirHasFiles(spec.TargetDir(m.registry)) {
			missing = append(missing, spec)
		}
	}
	if len(missing) == 0 {
		return nil
	}
	var firstErr error
	for idx, spec := range missing {
		if _, err := m.installBundleSpec(ctx, env, spec, func(pct int, _, _ int64) {
			if onProgress != nil {
				overall := (idx*100 + pct) / len(missing)
				onProgress(overall, spec)
			}
		}); err != nil && firstErr == nil {
			firstErr = err
		}
	}
	return firstErr
}

func (m *RuntimeManager) InstallSupportBundle(
	ctx context.Context,
	env domain.EmulationEnvironment,
	bundleID string,
	onProgress func(pct int, received, total int64),
) (domain.SupportBundleInfo, error) {
	if !env.Supported {
		return domain.SupportBundleInfo{}, domain.BadRequest(env.UnsupportedNote)
	}
	spec, ok := findSupportBundleSpec(bundleID)
	if !ok {
		return domain.SupportBundleInfo{}, domain.NotFound(fmt.Sprintf("Support bundle %s not found.", bundleID))
	}
	return m.installBundleSpec(ctx, env, spec, onProgress)
}

func (m *RuntimeManager) installBundleSpec(
	ctx context.Context,
	env domain.EmulationEnvironment,
	spec supportBundleSpec,
	onProgress func(pct int, received, total int64),
) (domain.SupportBundleInfo, error) {
	url := m.catalog.AssetsBundleURL(spec.ID)
	if url == "" {
		return domain.SupportBundleInfo{}, domain.BadRequest("Support bundle URL unavailable.")
	}
	destDir := spec.TargetDir(m.registry)
	if _, _, _, _, err := m.installer.DownloadAndInstallArtifact(
		ctx, "bundle:"+spec.ID, "assets", spec.ID, "latest", url, "", "", destDir, env, nil, onProgress,
	); err != nil {
		return domain.SupportBundleInfo{}, err
	}

	// Prevent duplicated root folders such as assets/assets/ or shaders_slang/shaders_slang/.
	_ = flattenNestedWrapperDir(destDir, spec.FlattenNames...)

	now := time.Now().UTC().Format(time.RFC3339)
	_ = m.registry.Update(func(reg *RegistryFile) error {
		if reg.BundleUpdatedAt == nil {
			reg.BundleUpdatedAt = make(map[string]string)
		}
		reg.BundleUpdatedAt[spec.ID] = now
		switch spec.ID {
		case "assets":
			reg.AssetsUpdatedAt = now
		case "core-info":
			reg.CoreInfoUpdatedAt = now
		case "autoconfig":
			reg.AutoconfigUpdatedAt = now
		}
		return nil
	})
	if spec.ID == "core-info" {
		m.catalog.EnrichFromInfoDir(m.registry.CoreInfoDir())
	}

	return domain.SupportBundleInfo{
		ID:           spec.ID,
		Name:         spec.Name,
		Description:  spec.Description,
		Filename:     spec.Filename,
		ApproxSizeMB: spec.ApproxSizeMB,
		Required:     spec.Required,
		Installed:    dirHasFiles(destDir),
		SizeBytes:    dirDiskUsage(destDir),
		UpdatedAt:    now,
		Path:         destDir,
	}, nil
}

func flattenNestedWrapperDir(destDir string, wrapperNames ...string) error {
	if len(wrapperNames) == 0 {
		return nil
	}
	entries, err := os.ReadDir(destDir)
	if err != nil || len(entries) != 1 || !entries[0].IsDir() {
		return nil
	}
	onlyName := entries[0].Name()
	matched := false
	for _, w := range wrapperNames {
		if strings.EqualFold(onlyName, w) {
			matched = true
			break
		}
	}
	if !matched {
		return nil
	}
	nestedDir := filepath.Join(destDir, onlyName)
	innerEntries, err := os.ReadDir(nestedDir)
	if err != nil {
		return err
	}
	// Guard against same-name child (e.g. wrapper/assets inside wrapper): temporarily rename wrapper.
	tempWrapper := filepath.Join(destDir, ".flatten-"+onlyName+"-tmp")
	_ = os.RemoveAll(tempWrapper)
	if err := os.Rename(nestedDir, tempWrapper); err != nil {
		return err
	}
	for _, inner := range innerEntries {
		src := filepath.Join(tempWrapper, inner.Name())
		dst := filepath.Join(destDir, inner.Name())
		if err := os.Rename(src, dst); err != nil {
			return err
		}
	}
	return os.RemoveAll(tempWrapper)
}

func locateRetroArchBinary(env domain.EmulationEnvironment, dir string) (string, error) {
	var candidates []string
	_ = filepath.WalkDir(dir, func(path string, d os.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return nil
		}
		lower := strings.ToLower(d.Name())
		switch env.OS {
		case "windows":
			if lower == "retroarch.exe" {
				candidates = append([]string{path}, candidates...)
			} else if strings.HasSuffix(lower, ".exe") && strings.Contains(lower, "retroarch") {
				candidates = append(candidates, path)
			}
		case "linux":
			if lower == "retroarch" || lower == "retroarch.appimage" || strings.HasSuffix(lower, ".appimage") {
				candidates = append([]string{path}, candidates...)
			}
		}
		return nil
	})
	if len(candidates) == 0 {
		return "", domain.BadGateway("RetroArch executable not found inside the downloaded package.", nil)
	}
	return candidates[0], nil
}

func dirHasFiles(dir string) bool {
	entries, err := os.ReadDir(dir)
	return err == nil && len(entries) > 0
}

func firstNonEmpty(vals ...string) string {
	for _, v := range vals {
		if strings.TrimSpace(v) != "" {
			return strings.TrimSpace(v)
		}
	}
	return ""
}
