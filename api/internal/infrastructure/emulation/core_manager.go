package emulation

import (
	"context"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"retrorb/api/internal/domain"
)

// CoreManager handles installing, versioning, importing, and safely removing Libretro cores.
type CoreManager struct {
	registry  *RegistryStore
	catalog   *CoreCatalog
	installer *ArtifactInstaller
	resolver  *VersionResolver
}

func NewCoreManager(
	registry *RegistryStore,
	catalog *CoreCatalog,
	installer *ArtifactInstaller,
	resolver *VersionResolver,
) *CoreManager {
	return &CoreManager{
		registry:  registry,
		catalog:   catalog,
		installer: installer,
		resolver:  resolver,
	}
}

func (m *CoreManager) ListCores(
	ctx context.Context,
	env domain.EmulationEnvironment,
	refresh bool,
	linkedGamesByCoreVersion map[string]map[string][]string,
	firmwarePresent map[string]domain.FirmwareRequirement,
) domain.EmulationCoresResponse {
	snap := m.registry.Snapshot()
	var offlineNotice string

	remoteByCore := make(map[string]domain.CoreVersionInfo)
	if env.Supported {
		if refresh {
			if fetched, err := m.catalog.FetchRemoteCores(ctx, env); err == nil {
				_ = m.registry.Update(func(reg *RegistryFile) error {
					reg.RemoteCores = fetched
					reg.LastUpdateCheckAt = time.Now().UTC().Format(time.RFC3339)
					return nil
				})
				for _, rc := range fetched {
					remoteByCore[rc.CoreID] = rc
				}
			} else {
				offlineNotice = "Remote catalog temporarily unavailable; displaying cached data and local installations."
				for _, rc := range snap.RemoteCores {
					if rc.OS == env.OS && rc.Arch == env.Arch {
						remoteByCore[rc.CoreID] = rc
					}
				}
			}
		} else {
			for _, rc := range snap.RemoteCores {
				if rc.OS == env.OS && rc.Arch == env.Arch {
					remoteByCore[rc.CoreID] = rc
				}
			}
			if len(remoteByCore) == 0 {
				if fetched, err := m.catalog.FetchRemoteCores(ctx, env); err == nil {
					_ = m.registry.Update(func(reg *RegistryFile) error {
						reg.RemoteCores = fetched
						return nil
					})
					for _, rc := range fetched {
						remoteByCore[rc.CoreID] = rc
					}
				}
			}
		}
	}

	installedByCore := make(map[string][]domain.CoreVersionInfo)
	for _, c := range snap.Cores {
		if c.OS == env.OS && c.Arch == env.Arch {
			c.Preferred = c.InstallKey == snap.PreferredCoreKeys[c.CoreID]
			c.SizeBytes = dirDiskUsage(c.InstallDir)
			if linkedGamesByCoreVersion != nil {
				if byVer, ok := linkedGamesByCoreVersion[c.CoreID]; ok {
					codes := byVer[c.InstallKey]
					c.LinkedGames = len(codes)
					c.GameCodes = codes
				}
			}
			installedByCore[c.CoreID] = append(installedByCore[c.CoreID], c)
		}
	}

	catalogEntries := m.catalog.AllCores()
	summaries := make([]domain.CoreSummary, 0, len(catalogEntries))
	for _, entry := range catalogEntries {
		versions := installedByCore[entry.ID]
		var totalBytes int64
		linkedTotal := 0
		for _, v := range versions {
			totalBytes += v.SizeBytes
			linkedTotal += v.LinkedGames
		}

		remote, hasRemote := remoteByCore[entry.ID]
		latestVer := ""
		latestBuild := ""
		updateAvailable := false
		if hasRemote {
			latestVer = remote.Version
			latestBuild = remote.BuildID
			if len(versions) > 0 {
				updateAvailable = true
				for _, v := range versions {
					if v.InstallKey == remote.InstallKey || (remote.BuildID != "" && v.BuildID == remote.BuildID) {
						updateAvailable = false
						break
					}
				}
			}
		}

		fwList := make([]domain.FirmwareRequirement, 0, len(entry.Firmware))
		for _, fw := range entry.Firmware {
			coreReq := fw.Required
			if resolvedFW, ok := firmwarePresent[fw.Filename]; ok {
				fw = resolvedFW
				fw.Required = coreReq
			}
			fwList = append(fwList, fw)
		}
		reqFW, missingList := evaluateCoreFirmwareRequirements(fwList)
		missingFW := len(missingList) > 0

		savesFlag := entry.SupportsSaves
		statesFlag := entry.SupportsSavestates

		allVersions := append([]domain.CoreVersionInfo(nil), versions...)
		if hasRemote {
			alreadyListed := false
			for _, v := range versions {
				if v.InstallKey == remote.InstallKey {
					alreadyListed = true
					break
				}
			}
			if !alreadyListed {
				allVersions = append([]domain.CoreVersionInfo{remote}, allVersions...)
			}
		}

		summaries = append(summaries, domain.CoreSummary{
			ID:                  entry.ID,
			DisplayName:         entry.DisplayName,
			Description:         entry.Description,
			Platforms:           entry.Platforms,
			Extensions:          entry.Extensions,
			LatestVersion:       latestVer,
			LatestBuildID:       latestBuild,
			PreferredInstallKey: snap.PreferredCoreKeys[entry.ID],
			Installed:           len(versions) > 0,
			UpdateAvailable:     updateAvailable,
			InstalledCount:      len(versions),
			LinkedGames:         linkedTotal,
			DiskUsageBytes:      totalBytes,
			SupportsSaves:       &savesFlag,
			SupportsSavestates:  &statesFlag,
			RequiresFirmware:    reqFW,
			FirmwareMissing:     missingFW,
			Firmware:            fwList,
			OSSupported:         env.Supported,
			OSNote:              env.UnsupportedNote,
			Versions:            allVersions,
		})
	}

	sort.Slice(summaries, func(i, j int) bool {
		if summaries[i].Installed != summaries[j].Installed {
			return summaries[i].Installed
		}
		if summaries[i].LinkedGames != summaries[j].LinkedGames {
			return summaries[i].LinkedGames > summaries[j].LinkedGames
		}
		return summaries[i].DisplayName < summaries[j].DisplayName
	})

	return domain.EmulationCoresResponse{
		Environment:   env,
		Cores:         summaries,
		OfflineNotice: offlineNotice,
	}
}

func (m *CoreManager) ListVersions(
	ctx context.Context,
	env domain.EmulationEnvironment,
	coreID string,
	refresh bool,
	linkedGames map[string][]string,
	firmwarePresent map[string]domain.FirmwareRequirement,
) (domain.CoreVersionsResponse, error) {
	if _, ok := m.catalog.GetCore(coreID); !ok {
		return domain.CoreVersionsResponse{}, domain.NotFound(fmt.Sprintf("Core %s not found in catalog.", coreID))
	}
	var linkedMap map[string]map[string][]string
	if linkedGames != nil {
		linkedMap = map[string]map[string][]string{coreID: linkedGames}
	}
	res := m.ListCores(ctx, env, refresh, linkedMap, firmwarePresent)
	for _, summary := range res.Cores {
		if summary.ID == coreID {
			var installed, available []domain.CoreVersionInfo
			for _, v := range summary.Versions {
				if v.Installed {
					installed = append(installed, v)
				}
				if v.Available {
					available = append(available, v)
				}
			}
			return domain.CoreVersionsResponse{
				Core:                summary,
				InstalledVersions:   installed,
				AvailableVersions:   available,
				PreferredVersionKey: summary.PreferredInstallKey,
				OfflineNotice:       res.OfflineNotice,
			}, nil
		}
	}
	return domain.CoreVersionsResponse{}, domain.NotFound(fmt.Sprintf("Core %s not found.", coreID))
}

// InstallCore downloads and installs a core build into cores/<os>-<arch>/<coreId>/<installKey>/,
// always preserving older versions and distinguishing builds with matching nominal versions by buildId/hash.
func (m *CoreManager) InstallCore(
	ctx context.Context,
	env domain.EmulationEnvironment,
	coreID string,
	req domain.InstallCoreRequest,
	onProgress func(pct int, received, total int64),
) (domain.CoreVersionInfo, error) {
	if !env.Supported {
		return domain.CoreVersionInfo{}, domain.BadRequest(env.UnsupportedNote)
	}
	entry, ok := m.catalog.GetCore(coreID)
	if !ok {
		return domain.CoreVersionInfo{}, domain.NotFound(fmt.Sprintf("Core %s not found in catalog.", coreID))
	}

	snap := m.registry.Snapshot()
	remotes, remoteErr := m.catalog.FetchRemoteCores(ctx, env)
	if remoteErr != nil {
		remotes = snap.RemoteCores
	}

	var remoteTarget domain.CoreVersionInfo
	for _, rc := range remotes {
		if rc.CoreID != coreID {
			continue
		}
		if req.InstallKey != "" && rc.InstallKey != req.InstallKey {
			continue
		}
		if req.Version != "" && rc.Version != req.Version {
			continue
		}
		if req.BuildID != "" && rc.BuildID != req.BuildID {
			continue
		}
		remoteTarget = rc
		break
	}
	if remoteTarget.DownloadURL == "" {
		if req.Version != "" || req.InstallKey != "" {
			return domain.CoreVersionInfo{}, domain.NotFound(
				fmt.Sprintf("Version %s of core %s is no longer available in the remote catalog (buildbot only distributes recent builds). You can manually import the compatible binary.", firstNonEmpty(req.Version, req.InstallKey), entry.DisplayName),
			)
		}
		// Fallback to deterministic latest nightly URL for Libretro.
		baseDirURL := fmt.Sprintf("%s%s/%s/latest/", m.catalog.nightlyBaseURL, env.LibretroOS, env.LibretroArch)
		remoteTarget = domain.CoreVersionInfo{
			CoreID:      coreID,
			Version:     time.Now().UTC().Format("2006-01-02"),
			BuildID:     "latest",
			Channel:     "nightly",
			Available:   true,
			DownloadURL: fmt.Sprintf("%s%s_libretro%s.zip", baseDirURL, entry.LibretroName, env.CoreExtension),
			OS:          env.OS,
			Arch:        env.Arch,
		}
	}

	// Ensure same nominal version with a distinct build/CRC/SHA never collides with an existing directory.
	installKey := makeInstallKey(remoteTarget.Version, remoteTarget.BuildID)
	if existingSameKey, exists := findCoreByInstallKey(snap.Cores, coreID, env, installKey); exists {
		if existingSameKey.CRC32 != "" && remoteTarget.CRC32 != "" && !strings.EqualFold(existingSameKey.CRC32, remoteTarget.CRC32) {
			shortCRC := remoteTarget.CRC32
			if len(shortCRC) > 8 {
				shortCRC = shortCRC[:8]
			}
			installKey = makeInstallKey(remoteTarget.Version, shortCRC)
		}
	}

	destDir := filepath.Join(m.registry.CoresDir(), PlatformKey(env), coreID, installKey)
	expectedSuffix := "_libretro" + env.CoreExtension
	// Libretro nightly .index-extended entries carry build identifiers / uncompressed core CRCs that may
	// briefly lag behind latest/*.zip rebuilds; ZIP extraction still enforces entry CRC32, plus ELF/PE & AV checks.
	expectedCRC32 := remoteTarget.CRC32
	if strings.EqualFold(remoteTarget.Channel, "nightly") {
		expectedCRC32 = ""
	}
	artifactSHA, corePath, coreBinSHA, totalSize, err := m.installer.DownloadAndInstallArtifact(
		ctx,
		"core:"+PlatformKey(env)+":"+coreID+":"+installKey,
		"core",
		coreID,
		installKey,
		remoteTarget.DownloadURL,
		"",
		expectedCRC32,
		destDir,
		env,
		func(extracted string) (string, error) {
			var found string
			_ = filepath.WalkDir(extracted, func(p string, d os.DirEntry, walkErr error) error {
				if walkErr != nil || d.IsDir() {
					return nil
				}
				lower := strings.ToLower(d.Name())
				if strings.HasSuffix(lower, strings.ToLower(expectedSuffix)) || strings.HasSuffix(lower, strings.ToLower(env.CoreExtension)) {
					if found == "" || strings.HasPrefix(lower, strings.ToLower(entry.LibretroName)) {
						found = p
					}
				}
				return nil
			})
			if found == "" {
				return "", domain.BadGateway(fmt.Sprintf("Binary %s not found in core package %s.", expectedSuffix, coreID), nil)
			}
			return found, nil
		},
		onProgress,
	)
	if err != nil {
		return domain.CoreVersionInfo{}, err
	}

	buildID := firstNonEmpty(remoteTarget.BuildID, shortHex(coreBinSHA, 8))
	// Check again post-download in case same nominal version + same buildId actually produced a different binary hash.
	finalInstallKey := installKey
	if existingSameKey, exists := findCoreByInstallKey(snap.Cores, coreID, env, finalInstallKey); exists {
		if existingSameKey.SHA256 != "" && !strings.EqualFold(existingSameKey.SHA256, coreBinSHA) {
			buildID = shortHex(coreBinSHA, 8)
			finalInstallKey = makeInstallKey(remoteTarget.Version, buildID)
			newDestDir := filepath.Join(m.registry.CoresDir(), PlatformKey(env), coreID, finalInstallKey)
			if newDestDir != destDir {
				if copyErr := copyDirTree(destDir, newDestDir); copyErr == nil {
					corePath = filepath.Join(newDestDir, filepath.Base(corePath))
					_ = os.RemoveAll(destDir)
					destDir = newDestDir
				}
			}
		}
	}

	setPreferred := true
	if req.SetPreferred != nil {
		setPreferred = *req.SetPreferred
	}
	installed := domain.CoreVersionInfo{
		CoreID:      coreID,
		Version:     remoteTarget.Version,
		BuildID:     buildID,
		InstallKey:  finalInstallKey,
		Channel:     firstNonEmpty(remoteTarget.Channel, "nightly"),
		Installed:   true,
		Preferred:   setPreferred,
		Available:   true,
		DownloadURL: remoteTarget.DownloadURL,
		CorePath:    corePath,
		InstallDir:  destDir,
		SHA256:      firstNonEmpty(coreBinSHA, artifactSHA),
		CRC32:       remoteTarget.CRC32,
		SizeBytes:   totalSize,
		InstalledAt: time.Now().UTC().Format(time.RFC3339),
		ReleaseDate: remoteTarget.ReleaseDate,
		OS:          env.OS,
		Arch:        env.Arch,
	}
	if err := m.registry.RecordCore(installed, setPreferred); err != nil {
		return domain.CoreVersionInfo{}, err
	}
	return installed, nil
}

// ImportCoreBinary imports a user-provided local core binary (.so/.dll or .zip) into a distinct manual build folder.
func (m *CoreManager) ImportCoreBinary(
	ctx context.Context,
	env domain.EmulationEnvironment,
	coreID string,
	filename string,
	reader io.Reader,
) (domain.CoreVersionInfo, error) {
	if !env.Supported {
		return domain.CoreVersionInfo{}, domain.BadRequest(env.UnsupportedNote)
	}
	if _, ok := m.catalog.GetCore(coreID); !ok {
		return domain.CoreVersionInfo{}, domain.NotFound(fmt.Sprintf("Core %s not found in catalog.", coreID))
	}
	cleanName := filepath.Base(strings.TrimSpace(filename))
	lower := strings.ToLower(cleanName)
	if !strings.HasSuffix(lower, strings.ToLower(env.CoreExtension)) && !strings.HasSuffix(lower, ".zip") {
		return domain.CoreVersionInfo{}, domain.BadRequest(
			fmt.Sprintf("Invalid file. For this operating system, upload a %s binary or a compatible .zip package.", env.CoreExtension),
		)
	}

	tmpDir, err := os.MkdirTemp(m.registry.TempDir(), "import-core-*")
	if err != nil {
		return domain.CoreVersionInfo{}, err
	}
	defer os.RemoveAll(tmpDir)

	uploadPath := filepath.Join(tmpDir, cleanName)
	out, err := os.Create(uploadPath)
	if err != nil {
		return domain.CoreVersionInfo{}, err
	}
	if _, err := io.Copy(out, io.LimitReader(reader, 256*1024*1024)); err != nil {
		_ = out.Close()
		return domain.CoreVersionInfo{}, err
	}
	if err := out.Close(); err != nil {
		return domain.CoreVersionInfo{}, err
	}

	if m.installer.shouldScanWithAntivirus("core") {
		rep, scanErr := m.installer.antivirus.ScanNow(ctx, uploadPath, coreID+"_manual")
		if scanErr != nil {
			return domain.CoreVersionInfo{}, scanErr
		}
		if rep.Status == domain.AVStatusInfected || rep.Status == domain.AVStatusQuarantined {
			return domain.CoreVersionInfo{}, domain.BadRequest("Imported core rejected by antivirus.")
		}
	}

	extractDir := filepath.Join(tmpDir, "extracted")
	if err := os.MkdirAll(extractDir, 0o755); err != nil {
		return domain.CoreVersionInfo{}, err
	}
	if strings.HasSuffix(lower, ".zip") {
		if err := extractZipSafe(uploadPath, extractDir); err != nil {
			return domain.CoreVersionInfo{}, err
		}
	} else {
		if err := copyFileExact(uploadPath, filepath.Join(extractDir, cleanName), 0o755); err != nil {
			return domain.CoreVersionInfo{}, err
		}
	}

	var coreFile string
	_ = filepath.WalkDir(extractDir, func(p string, d os.DirEntry, walkErr error) error {
		if walkErr != nil || d.IsDir() {
			return nil
		}
		if strings.HasSuffix(strings.ToLower(d.Name()), strings.ToLower(env.CoreExtension)) && coreFile == "" {
			coreFile = p
		}
		return nil
	})
	if coreFile == "" {
		return domain.CoreVersionInfo{}, domain.BadRequest(fmt.Sprintf("No %s file found in import.", env.CoreExtension))
	}
	if err := ValidateExecutableBinary(env, coreFile); err != nil {
		return domain.CoreVersionInfo{}, domain.BadRequest(err.Error())
	}

	binSHA, binCRC, err := hashFileSHA256AndCRC32(coreFile)
	if err != nil {
		return domain.CoreVersionInfo{}, err
	}
	shortID := shortHex(binSHA, 8)
	version := "manual"
	installKey := makeInstallKey(version, shortID)
	destDir := filepath.Join(m.registry.CoresDir(), PlatformKey(env), coreID, installKey)
	if err := os.MkdirAll(destDir, 0o755); err != nil {
		return domain.CoreVersionInfo{}, err
	}
	finalCorePath := filepath.Join(destDir, filepath.Base(coreFile))
	if err := copyFileExact(coreFile, finalCorePath, 0o755); err != nil {
		return domain.CoreVersionInfo{}, err
	}

	installed := domain.CoreVersionInfo{
		CoreID:      coreID,
		Version:     version,
		BuildID:     shortID,
		InstallKey:  installKey,
		Channel:     "manual",
		Installed:   true,
		Manual:      true,
		CorePath:    finalCorePath,
		InstallDir:  destDir,
		SHA256:      binSHA,
		CRC32:       binCRC,
		SizeBytes:   dirDiskUsage(destDir),
		InstalledAt: time.Now().UTC().Format(time.RFC3339),
		OS:          env.OS,
		Arch:        env.Arch,
		Note:        "Manually imported (" + cleanName + ")",
	}
	if err := m.registry.RecordCore(installed, false); err != nil {
		return domain.CoreVersionInfo{}, err
	}
	return installed, nil
}

func (m *CoreManager) SetPreferredVersion(env domain.EmulationEnvironment, coreID, installKey string) error {
	return m.registry.Update(func(reg *RegistryFile) error {
		found := false
		for i := range reg.Cores {
			c := &reg.Cores[i]
			if c.CoreID == coreID && c.OS == env.OS && c.Arch == env.Arch {
				match := c.InstallKey == installKey || c.Version == installKey
				c.Preferred = match
				if match {
					found = true
					reg.PreferredCoreKeys[coreID] = c.InstallKey
				}
			}
		}
		if !found {
			return domain.NotFound(fmt.Sprintf("Version %s of core %s is not installed.", installKey, coreID))
		}
		return nil
	})
}

func (m *CoreManager) UninstallVersion(
	env domain.EmulationEnvironment,
	coreID, versionKey string,
	dependentGames []string,
) error {
	if len(dependentGames) > 0 {
		return domain.Conflict(fmt.Sprintf(
			"Cannot remove %s (%s) because the following games depend on this version: %s.",
			coreID, versionKey, strings.Join(dependentGames, ", "),
		))
	}
	var targetDir string
	err := m.registry.Update(func(reg *RegistryFile) error {
		filtered := reg.Cores[:0]
		found := false
		for _, c := range reg.Cores {
			if c.CoreID == coreID && c.OS == env.OS && c.Arch == env.Arch &&
				(c.InstallKey == versionKey || c.Version == versionKey) {
				targetDir = c.InstallDir
				found = true
				continue
			}
			filtered = append(filtered, c)
		}
		if !found {
			return domain.NotFound(fmt.Sprintf("Version %s of core %s not found.", versionKey, coreID))
		}
		reg.Cores = filtered
		if reg.PreferredCoreKeys[coreID] == versionKey {
			delete(reg.PreferredCoreKeys, coreID)
			for i := range reg.Cores {
				if reg.Cores[i].CoreID == coreID && reg.Cores[i].OS == env.OS && reg.Cores[i].Arch == env.Arch {
					reg.PreferredCoreKeys[coreID] = reg.Cores[i].InstallKey
					reg.Cores[i].Preferred = true
					break
				}
			}
		}
		return nil
	})
	if err != nil {
		return err
	}
	if targetDir != "" && isWithinDir(m.registry.CoresDir(), targetDir) {
		_ = os.RemoveAll(targetDir)
	}
	return nil
}

func findCoreByInstallKey(list []domain.CoreVersionInfo, coreID string, env domain.EmulationEnvironment, installKey string) (domain.CoreVersionInfo, bool) {
	for _, c := range list {
		if c.CoreID == coreID && c.OS == env.OS && c.Arch == env.Arch && c.InstallKey == installKey {
			return c, true
		}
	}
	return domain.CoreVersionInfo{}, false
}

func shortHex(s string, maxLen int) string {
	trimmed := strings.TrimSpace(s)
	if len(trimmed) > maxLen {
		return trimmed[:maxLen]
	}
	return trimmed
}
