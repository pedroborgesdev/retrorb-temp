package emulation

import (
	"archive/zip"
	"context"
	"crypto/md5"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"

	"retrorb/api/internal/domain"
	"retrorb/api/internal/ports"
)

var regionalFirmwareDescRe = regexp.MustCompile(`(?i)\b(?:jp|us|eu|usa|eur|jap|ntsc|pal)\b`)

// FirmwareManager tracks required and optional BIOS/firmware paths parsed dynamically from
// Libretro core-info files inside emulators/retroarch/firmware/.
type FirmwareManager struct {
	registry *RegistryStore
	catalog  *CoreCatalog
	av       ports.AntivirusService
}

func NewFirmwareManager(registry *RegistryStore, catalog *CoreCatalog, av ports.AntivirusService) *FirmwareManager {
	return &FirmwareManager{
		registry: registry,
		catalog:  catalog,
		av:       av,
	}
}

func (f *FirmwareManager) List(installedGames []domain.InstalledGameManifest) domain.FirmwareCatalogResponse {
	dir := f.registry.FirmwareDir()
	defs := f.catalog.AllFirmware()

	known := make(map[string]struct{}, len(defs))
	items := make([]domain.FirmwareRequirement, 0, len(defs))
	for _, def := range defs {
		normKey := strings.ToLower(strings.TrimLeft(filepath.ToSlash(def.Filename), "/"))
		known[normKey] = struct{}{}
		items = append(items, f.inspectFirmwareFile(def, dir, installedGames))
	}

	// Include extra user-imported custom top-level files not listed in any .info file.
	if entries, err := os.ReadDir(dir); err == nil {
		for _, entry := range entries {
			if entry.IsDir() || strings.HasPrefix(entry.Name(), ".") {
				continue
			}
			if _, ok := known[strings.ToLower(entry.Name())]; ok {
				continue
			}
			custom := domain.FirmwareRequirement{
				ID:             entry.Name(),
				Filename:       entry.Name(),
				Description:    "User-imported firmware.",
				Required:       false,
				CustomImported: true,
			}
			items = append(items, f.inspectFirmwareFile(custom, dir, installedGames))
		}
	}

	sort.Slice(items, func(i, j int) bool {
		if items[i].Required != items[j].Required {
			return items[i].Required
		}
		return items[i].Filename < items[j].Filename
	})

	return domain.FirmwareCatalogResponse{
		FirmwareDir: dir,
		Items:       items,
		DiskBytes:   dirDiskUsage(dir),
	}
}

func (f *FirmwareManager) MissingForCore(coreID string, installedGames []domain.InstalledGameManifest) []domain.FirmwareRequirement {
	return f.MissingForCoreAndPlatform(coreID, "", installedGames)
}

func (f *FirmwareManager) MissingForCoreAndPlatform(coreID, platform string, installedGames []domain.InstalledGameManifest) []domain.FirmwareRequirement {
	entry, ok := f.catalog.GetCore(coreID)
	if !ok || len(entry.Firmware) == 0 {
		return nil
	}
	dir := f.registry.FirmwareDir()
	inspected := make([]domain.FirmwareRequirement, 0, len(entry.Firmware))
	for _, def := range entry.Firmware {
		if platform != "" && len(def.Platforms) > 0 && !containsFold(def.Platforms, platform) {
			continue
		}
		inspected = append(inspected, f.inspectFirmwareFile(def, dir, installedGames))
	}
	_, missing := evaluateCoreFirmwareRequirements(inspected)
	return missing
}

func evaluateCoreFirmwareRequirements(reqs []domain.FirmwareRequirement) (requiresFW bool, missing []domain.FirmwareRequirement) {
	var nonRegional []domain.FirmwareRequirement
	var regional []domain.FirmwareRequirement

	for _, item := range reqs {
		if !item.Required {
			continue
		}
		requiresFW = true
		if !item.IsDirectory && !item.AutoDownloadable && regionalFirmwareDescRe.MatchString(item.Description) {
			regional = append(regional, item)
		} else {
			nonRegional = append(nonRegional, item)
		}
	}

	for _, item := range nonRegional {
		if !item.Present {
			missing = append(missing, item)
		}
	}

	if len(regional) == 1 {
		if !regional[0].Present {
			missing = append(missing, regional[0])
		}
	} else if len(regional) > 1 {
		anyPresent := false
		for _, item := range regional {
			if item.Present {
				anyPresent = true
				break
			}
		}
		if !anyPresent {
			missing = append(missing, regional...)
		}
	}
	return requiresFW, missing
}

func (f *FirmwareManager) PresentForCore(coreID string, installedGames []domain.InstalledGameManifest) []string {
	entry, ok := f.catalog.GetCore(coreID)
	if !ok {
		return nil
	}
	dir := f.registry.FirmwareDir()
	var present []string
	for _, def := range entry.Firmware {
		if len(installedGames) > 0 && !containsFold(def.CoreIDs, coreID) {
			continue
		}
		inspected := f.inspectFirmwareFile(def, dir, nil)
		if inspected.Present {
			present = append(present, inspected.Filename)
		}
	}
	return present
}

// EnsureAutoDownloadable fetches open-source system packs declared via firmwareN_url in .info
// (such as Dolphin.zip or PPSSPP.zip) and extracts them non-destructively into firmware/.
func (f *FirmwareManager) EnsureAutoDownloadable(
	ctx context.Context,
	coreID string,
	installer *ArtifactInstaller,
	onProgress func(pct int),
) error {
	if installer == nil {
		return nil
	}
	entry, ok := f.catalog.GetCore(coreID)
	if !ok || len(entry.Firmware) == 0 {
		return nil
	}
	dir := f.registry.FirmwareDir()
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}

	var pending []domain.FirmwareRequirement
	seenURL := make(map[string]struct{})
	for _, def := range entry.Firmware {
		if !def.Required || !def.AutoDownloadable || strings.TrimSpace(def.DownloadURL) == "" {
			continue
		}
		if f.inspectFirmwareFile(def, dir, nil).Present {
			continue
		}
		if _, dup := seenURL[def.DownloadURL]; dup {
			continue
		}
		seenURL[def.DownloadURL] = struct{}{}
		pending = append(pending, def)
	}
	if len(pending) == 0 {
		return nil
	}

	for idx, req := range pending {
		tmpDir, err := os.MkdirTemp(f.registry.TempDir(), "fw-auto-*")
		if err != nil {
			return err
		}
		cleanupTmp := func() { _ = os.RemoveAll(tmpDir) }

		base := filepath.Base(strings.Split(req.DownloadURL, "?")[0])
		if base == "" || base == "." || base == "/" {
			base = sanitizeToken(coreID) + ".zip"
		}
		partialPath := filepath.Join(tmpDir, base+".part")
		archivePath := filepath.Join(tmpDir, base)

		_, dlErr := installer.downloadSimpleWithResume(ctx, req.DownloadURL, partialPath, archivePath, func(rec, tot int64) {
			if onProgress != nil && tot > 0 {
				pct := int((rec * 90) / tot)
				onProgress((idx*100 + pct) / len(pending))
			}
		})
		if dlErr != nil {
			cleanupTmp()
			return dlErr
		}

		if strings.HasSuffix(strings.ToLower(archivePath), ".zip") {
			stagingDir := filepath.Join(tmpDir, "unzipped")
			if err := os.MkdirAll(stagingDir, 0o755); err != nil {
				cleanupTmp()
				return err
			}
			if err := extractZipIntoExistingDirSafe(ctx, archivePath, stagingDir); err != nil {
				cleanupTmp()
				return err
			}
			mergeTarget := dir
			relExpected := normalizeRelativeFirmwarePath(req.Filename)
			if relExpected != "" {
				if _, stErr := os.Stat(filepath.Join(stagingDir, filepath.FromSlash(relExpected))); stErr != nil {
					if parts := strings.SplitN(relExpected, "/", 2); len(parts) == 2 {
						if _, innerErr := os.Stat(filepath.Join(stagingDir, filepath.FromSlash(parts[1]))); innerErr == nil {
							mergeTarget = filepath.Join(dir, filepath.FromSlash(parts[0]))
						}
					}
				}
			}
			if err := mergeDirTree(stagingDir, mergeTarget); err != nil {
				cleanupTmp()
				return err
			}
		} else {
			relDest := normalizeRelativeFirmwarePath(req.Filename)
			if relDest == "" {
				relDest = base
			}
			destPath := filepath.Join(dir, filepath.FromSlash(relDest))
			if !isWithinDir(dir, destPath) {
				cleanupTmp()
				return domain.BadRequest("Invalid destination path for firmware package.")
			}
			if err := os.MkdirAll(filepath.Dir(destPath), 0o755); err != nil {
				cleanupTmp()
				return err
			}
			if err := copyFileExact(archivePath, destPath, 0o644); err != nil {
				cleanupTmp()
				return err
			}
		}
		cleanupTmp()
		if onProgress != nil {
			onProgress(((idx + 1) * 100) / len(pending))
		}
	}
	return nil
}

func (f *FirmwareManager) Import(filename, targetPath string, r io.Reader) (domain.FirmwareRequirement, error) {
	cleanName := filepath.Base(strings.TrimSpace(filename))
	if cleanName == "" || cleanName == "." || cleanName == ".." || strings.ContainsAny(cleanName, `/\`) {
		return domain.FirmwareRequirement{}, domain.BadRequest("Invalid firmware filename.")
	}
	destDir := f.registry.FirmwareDir()
	if err := os.MkdirAll(destDir, 0o755); err != nil {
		return domain.FirmwareRequirement{}, err
	}
	tmp, err := os.CreateTemp(f.registry.TempDir(), ".fw-*")
	if err != nil {
		return domain.FirmwareRequirement{}, err
	}
	tmpName := tmp.Name()
	cleanup := func() { _ = os.Remove(tmpName) }

	written, err := io.Copy(tmp, io.LimitReader(r, 128*1024*1024))
	if closeErr := tmp.Close(); err == nil && closeErr != nil {
		err = closeErr
	}
	if err != nil {
		cleanup()
		return domain.FirmwareRequirement{}, err
	}
	if written == 0 {
		cleanup()
		return domain.FirmwareRequirement{}, domain.BadRequest("The firmware file is empty.")
	}

	if f.av != nil {
		rep, scanErr := f.av.ScanNow(context.Background(), tmpName, "fw_"+cleanName)
		if scanErr == nil && (rep.Status == domain.AVStatusInfected || rep.Status == domain.AVStatusQuarantined) {
			cleanup()
			return domain.FirmwareRequirement{}, domain.BadRequest("Firmware file rejected by antivirus.")
		}
	}

	allDefs := f.catalog.AllFirmware()
	relTarget := normalizeRelativeFirmwarePath(targetPath)
	if relTarget == "" {
		// If the user uploaded without selecting a card, route unambiguously to a matching .info target when unique.
		var matchedByBase []domain.FirmwareRequirement
		for _, d := range allDefs {
			if strings.EqualFold(d.Filename, cleanName) {
				matchedByBase = []domain.FirmwareRequirement{d}
				break
			}
			if !d.IsDirectory && strings.EqualFold(filepath.Base(d.Filename), cleanName) {
				matchedByBase = append(matchedByBase, d)
			}
		}
		if len(matchedByBase) == 1 {
			relTarget = normalizeRelativeFirmwarePath(matchedByBase[0].Filename)
		} else {
			relTarget = cleanName
		}
	}

	var matchedDef *domain.FirmwareRequirement
	for i := range allDefs {
		if strings.EqualFold(normalizeRelativeFirmwarePath(allDefs[i].Filename), relTarget) {
			matchedDef = &allDefs[i]
			break
		}
	}

	isDirTarget := filepath.Ext(relTarget) == "" || (matchedDef != nil && matchedDef.IsDirectory)
	if isDirTarget {
		targetDir := filepath.Join(destDir, filepath.FromSlash(relTarget))
		if !isWithinDir(destDir, targetDir) {
			cleanup()
			return domain.FirmwareRequirement{}, domain.BadRequest("Invalid destination path.")
		}
		if err := os.MkdirAll(targetDir, 0o755); err != nil {
			cleanup()
			return domain.FirmwareRequirement{}, err
		}
		if strings.HasSuffix(strings.ToLower(cleanName), ".zip") {
			if err := extractFlatFilesFromZipSafe(tmpName, targetDir); err != nil {
				cleanup()
				return domain.FirmwareRequirement{}, err
			}
			cleanup()
		} else {
			destPath := filepath.Join(targetDir, cleanName)
			if !isWithinDir(targetDir, destPath) {
				cleanup()
				return domain.FirmwareRequirement{}, domain.BadRequest("Invalid destination path.")
			}
			if err := moveOrCopyFile(tmpName, destPath, cleanup); err != nil {
				return domain.FirmwareRequirement{}, err
			}
		}
		if matchedDef != nil {
			return f.inspectFirmwareFile(*matchedDef, destDir, nil), nil
		}
		return f.inspectFirmwareFile(domain.FirmwareRequirement{
			ID:          relTarget,
			Filename:    relTarget,
			Description: "User-imported firmware folder.",
			IsDirectory: true,
		}, destDir, nil), nil
	}

	destPath := filepath.Join(destDir, filepath.FromSlash(relTarget))
	if !isWithinDir(destDir, destPath) {
		cleanup()
		return domain.FirmwareRequirement{}, domain.BadRequest("Invalid destination path.")
	}
	if err := os.MkdirAll(filepath.Dir(destPath), 0o755); err != nil {
		cleanup()
		return domain.FirmwareRequirement{}, err
	}
	if err := moveOrCopyFile(tmpName, destPath, cleanup); err != nil {
		return domain.FirmwareRequirement{}, err
	}

	if matchedDef != nil {
		return f.inspectFirmwareFile(*matchedDef, destDir, nil), nil
	}
	baseDef := domain.FirmwareRequirement{
		ID:             relTarget,
		Filename:       relTarget,
		Description:    "User-imported firmware.",
		CustomImported: true,
	}
	return f.inspectFirmwareFile(baseDef, destDir, nil), nil
}

func (f *FirmwareManager) Delete(targetPath string) error {
	rel := normalizeRelativeFirmwarePath(targetPath)
	if rel == "" {
		return domain.BadRequest("Invalid filename.")
	}
	dir := f.registry.FirmwareDir()
	target := filepath.Join(dir, filepath.FromSlash(rel))
	if !isWithinDir(dir, target) || target == dir {
		return domain.BadRequest("Invalid firmware path.")
	}

	info, err := os.Stat(target)
	if err != nil {
		if os.IsNotExist(err) {
			return domain.NotFound("Firmware file not found.")
		}
		return err
	}
	if info.IsDir() {
		entries, readErr := os.ReadDir(target)
		if readErr != nil {
			return readErr
		}
		removedAny := false
		for _, e := range entries {
			if e.IsDir() || strings.HasPrefix(e.Name(), ".") {
				continue
			}
			p := filepath.Join(target, e.Name())
			if isWithinDir(target, p) && os.Remove(p) == nil {
				removedAny = true
			}
		}
		if !removedAny {
			return domain.NotFound("Firmware file not found.")
		}
		return nil
	}
	if err := os.Remove(target); err != nil {
		if os.IsNotExist(err) {
			return domain.NotFound("Firmware file not found.")
		}
		return err
	}
	return nil
}

func (f *FirmwareManager) inspectFirmwareFile(
	def domain.FirmwareRequirement,
	dir string,
	installedGames []domain.InstalledGameManifest,
) domain.FirmwareRequirement {
	out := def
	var deps []string
	seen := make(map[string]struct{})
	for _, g := range installedGames {
		if len(def.Platforms) > 0 && !containsFold(def.Platforms, g.Console) {
			continue
		}
		coreMatch := false
		activeCore := ""
		if g.ActiveEmulationProfile != "" {
			for _, cid := range def.CoreIDs {
				if strings.HasPrefix(g.ActiveEmulationProfile, cid+"_") {
					activeCore = cid
					break
				}
			}
		}
		if activeCore != "" {
			coreMatch = containsFold(def.CoreIDs, activeCore)
		} else if m, ok := f.catalog.ResolvePlatform(g.Console); ok && m.Engine == "retroarch" {
			coreMatch = containsFold(def.CoreIDs, m.PreferredCoreID)
		}
		if !coreMatch {
			continue
		}
		label := g.Title + " (" + g.Code + ")"
		if _, ok := seen[label]; !ok {
			seen[label] = struct{}{}
			deps = append(deps, label)
		}
	}
	out.DependentGames = deps

	rel := normalizeRelativeFirmwarePath(def.Filename)
	if rel == "" {
		return out
	}
	target := filepath.Join(dir, filepath.FromSlash(rel))
	if !isWithinDir(dir, target) {
		return out
	}

	if def.IsDirectory {
		info, err := os.Stat(target)
		if err != nil || !info.IsDir() {
			return out
		}
		entries, readErr := os.ReadDir(target)
		if readErr != nil {
			return out
		}
		var totalSize int64
		var primaryPath string
		var primaryInfo os.FileInfo
		for _, e := range entries {
			if e.IsDir() || strings.HasPrefix(e.Name(), ".") {
				continue
			}
			fInfo, statErr := e.Info()
			if statErr != nil || fInfo.Size() <= 0 {
				continue
			}
			totalSize += fInfo.Size()
			if primaryInfo == nil || fInfo.Size() > primaryInfo.Size() {
				primaryPath = filepath.Join(target, e.Name())
				primaryInfo = fInfo
			}
		}
		if primaryPath == "" || primaryInfo == nil {
			return out
		}
		out.Present = true
		out.Path = primaryPath
		out.SizeBytes = totalSize
		out.ImportedAt = primaryInfo.ModTime().UTC().Format("2006-01-02T15:04:05Z")
		if shaHex, _, hashErr := hashFirmwareFile(primaryPath); hashErr == nil {
			out.ActualSHA256 = shaHex
		}
		return out
	}

	if _, err := os.Stat(target); err != nil {
		// Case-insensitive lookup inside parent directory for Linux filesystems.
		parentDir := filepath.Dir(target)
		wantBase := filepath.Base(target)
		if entries, readErr := os.ReadDir(parentDir); readErr == nil {
			for _, e := range entries {
				if !e.IsDir() && strings.EqualFold(e.Name(), wantBase) {
					target = filepath.Join(parentDir, e.Name())
					break
				}
			}
		}
	}
	info, err := os.Stat(target)
	if err != nil || info.IsDir() || info.Size() == 0 {
		return out
	}

	out.Present = true
	out.Path = target
	out.SizeBytes = info.Size()
	out.ImportedAt = info.ModTime().UTC().Format("2006-01-02T15:04:05Z")
	if shaHex, md5Hex, hashErr := hashFirmwareFile(target); hashErr == nil {
		out.ActualSHA256 = shaHex
		if out.ExpectedSHA256 != "" {
			match := strings.EqualFold(out.ExpectedSHA256, shaHex)
			out.HashMatch = &match
		} else if out.ExpectedMD5 != "" {
			match := strings.EqualFold(out.ExpectedMD5, md5Hex)
			out.HashMatch = &match
		}
	}
	return out
}

func normalizeRelativeFirmwarePath(raw string) string {
	trimmed := strings.TrimSpace(strings.ReplaceAll(raw, "\\", "/"))
	trimmed = strings.TrimLeft(trimmed, "/")
	if trimmed == "" || trimmed == "." || trimmed == ".." {
		return ""
	}
	cleaned := filepath.ToSlash(filepath.Clean(trimmed))
	if cleaned == "." || cleaned == ".." || strings.HasPrefix(cleaned, "../") || strings.Contains(cleaned, "/../") {
		return ""
	}
	return cleaned
}

func moveOrCopyFile(srcPath, destPath string, cleanup func()) error {
	if err := os.Rename(srcPath, destPath); err != nil {
		if copyErr := copyFileExact(srcPath, destPath, 0o644); copyErr != nil {
			cleanup()
			return copyErr
		}
		cleanup()
	}
	return nil
}

func extractFlatFilesFromZipSafe(zipPath, targetDir string) error {
	zr, err := zip.OpenReader(zipPath)
	if err != nil {
		return fmt.Errorf("open firmware zip: %w", err)
	}
	defer zr.Close()

	absTarget, err := filepath.Abs(targetDir)
	if err != nil {
		return err
	}
	extracted := 0
	for _, entry := range zr.File {
		if entry.FileInfo().IsDir() || entry.Mode()&os.ModeSymlink != 0 {
			continue
		}
		norm := filepath.ToSlash(entry.Name)
		if strings.HasPrefix(norm, "/") || strings.Contains(norm, "..") {
			return fmt.Errorf("unsafe path in firmware zip archive: %s", entry.Name)
		}
		base := filepath.Base(norm)
		if base == "" || base == "." || strings.HasPrefix(base, ".") {
			continue
		}
		dst := filepath.Join(absTarget, base)
		if !isWithinDir(absTarget, dst) {
			return fmt.Errorf("invalid destination path in zip: %s", entry.Name)
		}
		rc, openErr := entry.Open()
		if openErr != nil {
			return openErr
		}
		outFile, createErr := os.OpenFile(dst, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o644)
		if createErr != nil {
			_ = rc.Close()
			return createErr
		}
		_, copyErr := io.Copy(outFile, io.LimitReader(rc, 64*1024*1024))
		closeErr := outFile.Close()
		_ = rc.Close()
		if copyErr != nil {
			return copyErr
		}
		if closeErr != nil {
			return closeErr
		}
		extracted++
	}
	if extracted == 0 {
		return domain.BadRequest("No valid files found inside the uploaded .zip package.")
	}
	return nil
}

func extractZipIntoExistingDirSafe(ctx context.Context, archivePath, destDir string) error {
	zr, err := zip.OpenReader(archivePath)
	if err != nil {
		return fmt.Errorf("open system zip: %w", err)
	}
	defer zr.Close()

	absDest, err := filepath.Abs(destDir)
	if err != nil {
		return err
	}
	for _, entry := range zr.File {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		norm := filepath.ToSlash(entry.Name)
		if strings.Contains(norm, "..") || filepath.IsAbs(entry.Name) || strings.HasPrefix(norm, "/") {
			return fmt.Errorf("unsafe path in system package: %s", entry.Name)
		}
		if entry.Mode()&os.ModeSymlink != 0 {
			return fmt.Errorf("symbolic links are not allowed in package: %s", entry.Name)
		}
		dest := filepath.Join(absDest, filepath.FromSlash(norm))
		if !isWithinDir(absDest, dest) {
			return fmt.Errorf("path outside firmware directory: %s", entry.Name)
		}
		if entry.FileInfo().IsDir() {
			if err := os.MkdirAll(dest, 0o755); err != nil {
				return err
			}
			continue
		}
		if err := os.MkdirAll(filepath.Dir(dest), 0o755); err != nil {
			return err
		}
		rc, openErr := entry.Open()
		if openErr != nil {
			return openErr
		}
		out, createErr := os.OpenFile(dest, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o644)
		if createErr != nil {
			_ = rc.Close()
			return createErr
		}
		_, copyErr := io.Copy(out, io.LimitReader(rc, 256*1024*1024))
		closeErr := out.Close()
		_ = rc.Close()
		if copyErr != nil {
			return copyErr
		}
		if closeErr != nil {
			return closeErr
		}
	}
	return nil
}

func mergeDirTree(srcRoot, dstRoot string) error {
	return filepath.WalkDir(srcRoot, func(src string, d os.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		rel, err := filepath.Rel(srcRoot, src)
		if err != nil {
			return err
		}
		if rel == "." {
			return os.MkdirAll(dstRoot, 0o755)
		}
		dst := filepath.Join(dstRoot, rel)
		if !isWithinDir(dstRoot, dst) {
			return fmt.Errorf("caminho inseguro ao mesclar pacote: %s", rel)
		}
		if d.IsDir() {
			return os.MkdirAll(dst, 0o755)
		}
		if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
			return err
		}
		return copyFileExact(src, dst, 0o644)
	})
}

func hashFirmwareFile(path string) (string, string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", "", err
	}
	defer f.Close()
	hSHA := sha256.New()
	hMD5 := md5.New()
	if _, err := io.Copy(io.MultiWriter(hSHA, hMD5), f); err != nil {
		return "", "", err
	}
	return hex.EncodeToString(hSHA.Sum(nil)), hex.EncodeToString(hMD5.Sum(nil)), nil
}

func (f *FirmwareManager) MapByFilename(installedGames []domain.InstalledGameManifest) map[string]domain.FirmwareRequirement {
	res := f.List(installedGames)
	m := make(map[string]domain.FirmwareRequirement, len(res.Items))
	for _, it := range res.Items {
		m[it.Filename] = it
	}
	return m
}

func containsFold(list []string, target string) bool {
	trimmed := strings.TrimSpace(target)
	if trimmed == "" {
		return false
	}
	for _, item := range list {
		if strings.EqualFold(strings.TrimSpace(item), trimmed) {
			return true
		}
	}
	return false
}

func fmtQuoteCfg(val string) string {
	escaped := strings.ReplaceAll(val, `\`, `\\`)
	escaped = strings.ReplaceAll(escaped, `"`, `\"`)
	return fmt.Sprintf(`"%s"`, escaped)
}
