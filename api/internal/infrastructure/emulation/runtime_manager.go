package emulation

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"retromancy/api/internal/domain"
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
			return domain.RuntimeVersionInfo{}, domain.BadGateway("Não foi possível consultar versões do RetroArch online.", remoteErr)
		}
		return domain.RuntimeVersionInfo{}, domain.NotFound("Nenhuma versão compatível do RetroArch disponível para download.")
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
				fmt.Sprintf("Versão do RetroArch (%s) indisponível para download no catálogo atual.", firstNonEmpty(req.Version, req.InstallKey)),
			)
		}
	} else {
		target = remotes[0]
	}

	installKey := makeInstallKey(target.Version, target.BuildID)
	destDir := filepath.Join(m.registry.RuntimesDir(), PlatformKey(env), installKey)

	artifactSHA, binPath, binSHA, totalSize, err := m.installer.DownloadAndInstallArtifact(
		ctx,
		"runtime:"+PlatformKey(env)+":"+installKey,
		"runtime",
		"retroarch",
		installKey,
		target.DownloadURL,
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
			return domain.NotFound("Versão do runtime RetroArch não encontrada nas instalações locais.")
		}
		reg.PreferredRuntimeKey = installKey
		return nil
	})
}

func (m *RuntimeManager) Uninstall(env domain.EmulationEnvironment, installKey string, dependentGames []string) error {
	if len(dependentGames) > 0 {
		return domain.Conflict(fmt.Sprintf(
			"Não é possível remover esta versão do RetroArch (%s), pois ela está vinculada a %d jogo(s): %s.",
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
			return domain.NotFound("Versão do runtime RetroArch não encontrada.")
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

// EnsureSupportBundles downloads Libretro core-info and autoconfig archives if empty.
func (m *RuntimeManager) EnsureSupportBundles(ctx context.Context, env domain.EmulationEnvironment) {
	if !env.Supported {
		return
	}
	if !dirHasFiles(m.registry.CoreInfoDir()) {
		if url := m.catalog.AssetsBundleURL("core-info"); url != "" {
			if _, _, _, _, err := m.installer.DownloadAndInstallArtifact(
				ctx, "bundle:core-info", "assets", "core-info", "latest", url, "", "", m.registry.CoreInfoDir(), env, nil, nil,
			); err == nil {
				_ = m.registry.Update(func(reg *RegistryFile) error {
					reg.CoreInfoUpdatedAt = time.Now().UTC().Format(time.RFC3339)
					return nil
				})
				m.catalog.EnrichFromInfoDir(m.registry.CoreInfoDir())
			}
		}
	}
	if !dirHasFiles(m.registry.AutoconfigDir()) {
		if url := m.catalog.AssetsBundleURL("autoconfig"); url != "" {
			if _, _, _, _, err := m.installer.DownloadAndInstallArtifact(
				ctx, "bundle:autoconfig", "assets", "autoconfig", "latest", url, "", "", m.registry.AutoconfigDir(), env, nil, nil,
			); err == nil {
				_ = m.registry.Update(func(reg *RegistryFile) error {
					reg.AutoconfigUpdatedAt = time.Now().UTC().Format(time.RFC3339)
					return nil
				})
			}
		}
	}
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
		return "", domain.BadGateway("Executável do RetroArch não encontrado dentro do pacote baixado.", nil)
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
