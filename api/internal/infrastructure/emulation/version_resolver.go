package emulation

import (
	"fmt"
	"os"
	"strings"

	"retromancy/api/internal/domain"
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
		return domain.RuntimeVersionInfo{}, domain.NotFound("Nenhum runtime do RetroArch está instalado localmente.")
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
		return domain.RuntimeVersionInfo{}, domain.NotFound("Runtime do RetroArch instalado não encontrado em disco.")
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
				fmt.Sprintf("Runtime RetroArch %s (%s) registrado, mas o executável está ausente ou corrompido em disco.", rt.Version, rt.BuildID),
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
		fmt.Sprintf("A versão solicitada do RetroArch (%s) não está instalada localmente nem disponível para resolução exata.", targetLabel),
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
			fmt.Sprintf("O core %s não está instalado localmente.", coreID),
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
			fmt.Sprintf("O binário instalado do core %s está ausente em disco.", coreID),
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
				fmt.Sprintf("O binário do core %s (%s) está ausente em disco.", coreID, c.InstallKey),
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
		fmt.Sprintf("A versão histórica solicitada do core %s (%s) não está instalada localmente e não será substituída silenciosamente.", coreID, targetLabel),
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
