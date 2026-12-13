package emulation

import (
	"fmt"
	"os"
	"strings"

	"retrorb/api/internal/domain"
)

// VersionResolver resolves exact installed or remote runtime and core builds without silent fallback.
type VersionResolver struct {
	registry *RegistryStore
}

func NewVersionResolver(registry *RegistryStore) *VersionResolver {
	return &VersionResolver{registry: registry}
}

// ResolveInstalledRuntime locates an installed RetroArch runtime matching version/build/sha256,
// or the preferred/latest local runtime when version is unspecified.
func (v *VersionResolver) ResolveInstalledRuntime(
	env domain.EmulationEnvironment,
	version, buildID, sha256Hex, installKey string,
) (domain.RuntimeVersionInfo, error) {
	if !env.Supported {
		return domain.RuntimeVersionInfo{}, domain.BadRequest(env.UnsupportedNote)
	}
	snap := v.registry.Snapshot()

	var candidates []domain.RuntimeVersionInfo
	for _, rt := range snap.Runtimes {
		if rt.OS == env.OS && rt.Arch == env.Arch {
			candidates = append(candidates, rt)
		}
	}
	if len(candidates) == 0 {
		return domain.RuntimeVersionInfo{}, domain.NotFound("No RetroArch runtime is installed locally.")
	}

	if installKey == "" && version == "" && buildID == "" && sha256Hex == "" {
		for _, rt := range candidates {
			if rt.InstallKey == snap.PreferredRuntimeKey || rt.Preferred {
				if runtimeFilesHealthy(rt) {
					return rt, nil
				}
			}
		}
		for _, rt := range candidates {
			if runtimeFilesHealthy(rt) {
				return rt, nil
			}
		}
		return domain.RuntimeVersionInfo{}, domain.NotFound("Installed RetroArch runtime not found on disk.")
	}

	for _, rt := range candidates {
		if installKey != "" && rt.InstallKey != installKey {
			continue
		}
		if sha256Hex != "" && rt.SHA256 != "" && !strings.EqualFold(rt.SHA256, sha256Hex) {
			continue
		}
		if version != "" && rt.Version != version {
			continue
		}
		if buildID != "" && rt.BuildID != buildID && installKey == "" {
			continue
		}
		if !runtimeFilesHealthy(rt) {
			return domain.RuntimeVersionInfo{}, domain.NotFound(
				fmt.Sprintf("RetroArch Runtime %s (%s) is registered, but the executable is missing or corrupted on disk.", rt.Version, rt.BuildID),
			)
		}
		return rt, nil
	}

	// Never silently switch to another runtime version when an exact historical version was requested.
	targetLabel := strings.TrimSpace(version)
	if installKey != "" {
		targetLabel = installKey
	}
	return domain.RuntimeVersionInfo{}, domain.NotFound(
		fmt.Sprintf("The requested RetroArch version (%s) is neither installed locally nor available for exact resolution.", targetLabel),
	)
}

// ResolveInstalledCore locates an installed core matching (coreID, version, buildID, sha256),
// never silently substituting a different version when an exact build was requested.
func (v *VersionResolver) ResolveInstalledCore(
	env domain.EmulationEnvironment,
	coreID, version, buildID, sha256Hex, installKey string,
) (domain.CoreVersionInfo, error) {
	if !env.Supported {
		return domain.CoreVersionInfo{}, domain.BadRequest(env.UnsupportedNote)
	}
	snap := v.registry.Snapshot()

	var candidates []domain.CoreVersionInfo
	for _, c := range snap.Cores {
		if c.CoreID == coreID && c.OS == env.OS && c.Arch == env.Arch {
			candidates = append(candidates, c)
		}
	}
	if len(candidates) == 0 {
		return domain.CoreVersionInfo{}, domain.NotFound(
			fmt.Sprintf("Core %s is not installed locally.", coreID),
		)
	}

	if installKey == "" && version == "" && buildID == "" && sha256Hex == "" {
		prefKey := snap.PreferredCoreKeys[coreID]
		for _, c := range candidates {
			if (prefKey != "" && c.InstallKey == prefKey) || c.Preferred {
				if coreFileHealthy(c) {
					return c, nil
				}
			}
		}
		for _, c := range candidates {
			if coreFileHealthy(c) {
				return c, nil
			}
		}
		return domain.CoreVersionInfo{}, domain.NotFound(
			fmt.Sprintf("The installed binary for core %s is missing on disk.", coreID),
		)
	}

	// Match exact build first (SHA-256 or InstallKey or Version+BuildID).
	for _, c := range candidates {
		if installKey != "" && c.InstallKey != installKey {
			continue
		}
		if sha256Hex != "" && c.SHA256 != "" && !strings.EqualFold(c.SHA256, sha256Hex) {
			continue
		}
		if version != "" && c.Version != version {
			continue
		}
		if buildID != "" && c.BuildID != buildID && installKey == "" {
			continue
		}
		if !coreFileHealthy(c) {
			return domain.CoreVersionInfo{}, domain.NotFound(
				fmt.Sprintf("The binary for core %s (%s) is missing on disk.", coreID, c.InstallKey),
			)
		}
		return c, nil
	}

	// Fallback if same version without buildId/sha match is impossible: return explicit historical error.
	targetLabel := strings.TrimSpace(version)
	if installKey != "" {
		targetLabel = installKey
	}
	if targetLabel == "" {
		targetLabel = coreID
	}
	return domain.CoreVersionInfo{}, domain.NotFound(
		fmt.Sprintf("The requested historical version of core %s (%s) is not installed locally and will not be silently replaced.", coreID, targetLabel),
	)
}

func runtimeFilesHealthy(rt domain.RuntimeVersionInfo) bool {
	if strings.TrimSpace(rt.BinaryPath) == "" {
		return false
	}
	info, err := os.Stat(rt.BinaryPath)
	return err == nil && !info.IsDir() && info.Size() > 0
}

func coreFileHealthy(c domain.CoreVersionInfo) bool {
	if strings.TrimSpace(c.CorePath) == "" {
		return false
	}
	info, err := os.Stat(c.CorePath)
	return err == nil && !info.IsDir() && info.Size() > 0
}
