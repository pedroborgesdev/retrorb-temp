package emulation

import (
	"context"
	"crypto/md5"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"retromancy/api/internal/domain"
	"retromancy/api/internal/ports"
)

// FirmwareManager tracks required and optional BIOS/firmware files in emulators/retroarch/firmware/.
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

	gamesByCore := make(map[string][]string)
	for _, g := range installedGames {
		if m, ok := f.catalog.ResolvePlatform(g.Console); ok && m.Engine == "retroarch" {
			label := g.Title + " (" + g.Code + ")"
			gamesByCore[m.PreferredCoreID] = append(gamesByCore[m.PreferredCoreID], label)
			for _, alt := range m.AlternativeIDs {
				gamesByCore[alt] = append(gamesByCore[alt], label)
			}
		}
	}

	known := make(map[string]struct{}, len(defs))
	items := make([]domain.FirmwareRequirement, 0, len(defs))
	for _, def := range defs {
		known[strings.ToLower(def.Filename)] = struct{}{}
		item := f.inspectFirmwareFile(def, dir, gamesByCore)
		items = append(items, item)
	}

	// Include any extra user-imported firmware files in firmware/.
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
				Description:    "Firmware importado pelo usuário.",
				Required:       false,
				CustomImported: true,
			}
			items = append(items, f.inspectFirmwareFile(custom, dir, gamesByCore))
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
	cat := f.List(installedGames)
	var missing []domain.FirmwareRequirement
	for _, item := range cat.Items {
		if !item.Required || item.Present {
			continue
		}
		for _, cid := range item.CoreIDs {
			if cid == coreID {
				missing = append(missing, item)
				break
			}
		}
	}
	return missing
}

func (f *FirmwareManager) PresentForCore(coreID string, installedGames []domain.InstalledGameManifest) []string {
	cat := f.List(installedGames)
	var present []string
	for _, item := range cat.Items {
		if !item.Present {
			continue
		}
		for _, cid := range item.CoreIDs {
			if cid == coreID {
				present = append(present, item.Filename)
				break
			}
		}
	}
	return present
}

func (f *FirmwareManager) Import(filename string, r io.Reader) (domain.FirmwareRequirement, error) {
	cleanName := filepath.Base(strings.TrimSpace(filename))
	if cleanName == "" || cleanName == "." || cleanName == ".." || strings.ContainsAny(cleanName, `/\`) {
		return domain.FirmwareRequirement{}, domain.BadRequest("Nome de arquivo de firmware inválido.")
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
		return domain.FirmwareRequirement{}, domain.BadRequest("O arquivo de firmware está vazio.")
	}

	if f.av != nil {
		rep, scanErr := f.av.ScanNow(context.Background(), tmpName, "fw_"+cleanName)
		if scanErr == nil && (rep.Status == domain.AVStatusInfected || rep.Status == domain.AVStatusQuarantined) {
			cleanup()
			return domain.FirmwareRequirement{}, domain.BadRequest("Arquivo de firmware rejeitado pelo antivírus.")
		}
	}

	destPath := filepath.Join(destDir, cleanName)
	if !isWithinDir(destDir, destPath) {
		cleanup()
		return domain.FirmwareRequirement{}, domain.BadRequest("Caminho de destino inválido.")
	}
	if err := os.Rename(tmpName, destPath); err != nil {
		if copyErr := copyFileExact(tmpName, destPath, 0o644); copyErr != nil {
			cleanup()
			return domain.FirmwareRequirement{}, copyErr
		}
		cleanup()
	}

	baseDef := domain.FirmwareRequirement{
		ID:             cleanName,
		Filename:       cleanName,
		Description:    "Firmware importado pelo usuário.",
		CustomImported: true,
	}
	for _, d := range f.catalog.AllFirmware() {
		if strings.EqualFold(d.Filename, cleanName) {
			baseDef = d
			baseDef.Filename = cleanName
			break
		}
	}
	return f.inspectFirmwareFile(baseDef, destDir, nil), nil
}

func (f *FirmwareManager) Delete(filename string) error {
	cleanName := filepath.Base(strings.TrimSpace(filename))
	if cleanName == "" || cleanName == "." || cleanName == ".." {
		return domain.BadRequest("Nome de arquivo inválido.")
	}
	target := filepath.Join(f.registry.FirmwareDir(), cleanName)
	if !isWithinDir(f.registry.FirmwareDir(), target) {
		return domain.BadRequest("Caminho de firmware inválido.")
	}
	if err := os.Remove(target); err != nil {
		if os.IsNotExist(err) {
			return domain.NotFound("Arquivo de firmware não encontrado.")
		}
		return err
	}
	return nil
}

func (f *FirmwareManager) inspectFirmwareFile(
	def domain.FirmwareRequirement,
	dir string,
	gamesByCore map[string][]string,
) domain.FirmwareRequirement {
	out := def
	var deps []string
	seen := make(map[string]struct{})
	for _, cid := range def.CoreIDs {
		for _, g := range gamesByCore[cid] {
			if _, ok := seen[g]; !ok {
				seen[g] = struct{}{}
				deps = append(deps, g)
			}
		}
	}
	out.DependentGames = deps

	target := filepath.Join(dir, def.Filename)
	if _, err := os.Stat(target); err != nil {
		// Case-insensitive lookup for Linux filesystems when BIOS names vary in casing.
		if entries, readErr := os.ReadDir(dir); readErr == nil {
			for _, e := range entries {
				if !e.IsDir() && strings.EqualFold(e.Name(), def.Filename) {
					target = filepath.Join(dir, e.Name())
					break
				}
			}
		}
	}
	info, err := os.Stat(target)
	if err != nil || info.IsDir() {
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

func fmtQuoteCfg(val string) string {
	escaped := strings.ReplaceAll(val, `\`, `\\`)
	escaped = strings.ReplaceAll(escaped, `"`, `\"`)
	return fmt.Sprintf(`"%s"`, escaped)
}
