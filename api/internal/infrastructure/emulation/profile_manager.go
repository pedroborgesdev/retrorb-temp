package emulation

import (
	"archive/zip"
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"retrorb/api/internal/domain"
)

const gameManifestSchemaVersion = 1
const retroArchManifestFilename = "retroarch.json"

// GameProfileManager manages per-game-version <profile>/retroarch.json manifests and directory discovery.
type GameProfileManager struct {
	mu sync.Mutex
}

func NewGameProfileManager() *GameProfileManager {
	return &GameProfileManager{}
}

// WriteManifest atomically writes retroarch.json inside profileDir.
func (p *GameProfileManager) WriteManifest(profileDir string, m domain.GameEmulationManifest) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.writeManifestLocked(profileDir, m)
}

func (p *GameProfileManager) writeManifestLocked(profileDir string, m domain.GameEmulationManifest) error {
	if err := os.MkdirAll(profileDir, 0o755); err != nil {
		return err
	}
	m.SchemaVersion = gameManifestSchemaVersion
	raw, err := json.MarshalIndent(m, "", "  ")
	if err != nil {
		return fmt.Errorf("marshal retroarch.json: %w", err)
	}
	tmp, err := os.CreateTemp(profileDir, ".retroarch-*.tmp")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	cleanup := func() { _ = os.Remove(tmpName) }
	if _, err := tmp.Write(raw); err != nil {
		_ = tmp.Close()
		cleanup()
		return err
	}
	if err := tmp.Close(); err != nil {
		cleanup()
		return err
	}
	if err := os.Rename(tmpName, filepath.Join(profileDir, retroArchManifestFilename)); err != nil {
		cleanup()
		return err
	}
	return nil
}

// ReadManifest reads <profileDir>/retroarch.json if present.
func (p *GameProfileManager) ReadManifest(profileDir string) (domain.GameEmulationManifest, bool) {
	raw, err := os.ReadFile(filepath.Join(profileDir, retroArchManifestFilename))
	if err != nil {
		return domain.GameEmulationManifest{}, false
	}
	var m domain.GameEmulationManifest
	if err := json.Unmarshal(raw, &m); err != nil {
		return domain.GameEmulationManifest{}, false
	}
	return m, true
}

// ListGameProfiles discovers all profile subfolders inside gameDir containing retroarch.json.
func (p *GameProfileManager) ListGameProfiles(
	gameDir string,
	activeProfileID string,
	env domain.EmulationEnvironment,
	registry *RegistryStore,
) []domain.GameProfileSummary {
	entries, err := os.ReadDir(gameDir)
	if err != nil {
		return nil
	}
	snap := registry.Snapshot()
	var summaries []domain.GameProfileSummary
	for _, entry := range entries {
		if !entry.IsDir() || strings.HasPrefix(entry.Name(), ".") {
			continue
		}
		profileDir := filepath.Join(gameDir, entry.Name())
		manifest, ok := p.ReadManifest(profileDir)
		if !ok {
			continue
		}
		saveFiles, saveBytes := countDirFilesAndBytes(filepath.Join(profileDir, "saves"))
		stateFiles, stateBytes := countDirFilesAndBytes(filepath.Join(profileDir, "states"))

		coreInstalled := hasInstalledCoreBuild(snap.Cores, env, manifest.Core)
		rtInstalled := hasInstalledRuntimeBuild(snap.Runtimes, env, manifest.Runtime)
		var missingNote string
		if !coreInstalled {
			missingNote = fmt.Sprintf("Core %s (%s) not installed locally.", manifest.Core.ID, manifest.Core.Version)
		} else if !rtInstalled {
			missingNote = fmt.Sprintf("RetroArch Runtime %s (%s) not installed locally.", manifest.Runtime.Version, manifest.Runtime.BuildID)
		}

		summaries = append(summaries, domain.GameProfileSummary{
			ProfileID:        entry.Name(),
			Active:           entry.Name() == activeProfileID,
			Manifest:         manifest,
			SaveFileCount:    saveFiles,
			SaveStateCount:   stateFiles,
			SavesBytes:       saveBytes + stateBytes,
			HasOwnSaves:      saveFiles > 0 || stateFiles > 0,
			CoreInstalled:    coreInstalled,
			RuntimeInstalled: rtInstalled,
			MissingNote:      missingNote,
		})
	}
	sort.Slice(summaries, func(i, j int) bool {
		if summaries[i].Active != summaries[j].Active {
			return summaries[i].Active
		}
		return summaries[i].Manifest.LastPlayedAt > summaries[j].Manifest.LastPlayedAt
	})
	return summaries
}

// BuildProfileManifest constructs a compliant Section 5 retroarch.json structure.
func (p *GameProfileManager) BuildProfileManifest(
	gameDir string,
	game domain.InstalledGameManifest,
	contentPath string,
	rt domain.RuntimeVersionInfo,
	core domain.CoreVersionInfo,
	coreDisplayName string,
	env domain.EmulationEnvironment,
	firmwareFiles []string,
	migration *domain.GameManifestMigration,
) domain.GameEmulationManifest {
	now := time.Now().UTC().Format(time.RFC3339)
	var contentSHA string
	if info, statErr := os.Stat(contentPath); statErr == nil && !info.IsDir() && info.Size() <= 256*1024*1024 {
		contentSHA, _, _ = hashFileSHA256AndCRC32(contentPath)
	}
	filename := filepath.Base(contentPath)
	if filename == "" || filename == "." {
		filename = filepath.Base(game.PrimaryFile)
	}
	relPath := filepath.ToSlash(filepath.Join("..", filename))

	if firmwareFiles == nil {
		firmwareFiles = []string{}
	}

	return domain.GameEmulationManifest{
		SchemaVersion:   gameManifestSchemaVersion,
		GameID:          game.Code,
		Platform:        game.Console,
		EmulationEngine: "retroarch",
		Content: domain.GameManifestContent{
			Filename:     filename,
			RelativePath: relPath,
			SHA256:       contentSHA,
		},
		Runtime: domain.GameManifestComponent{
			ID:      "retroarch",
			Name:    "RetroArch",
			Version: rt.Version,
			BuildID: rt.BuildID,
			SHA256:  rt.SHA256,
		},
		Core: domain.GameManifestComponent{
			ID:      core.CoreID,
			Name:    firstNonEmpty(coreDisplayName, core.CoreID),
			Version: core.Version,
			BuildID: core.BuildID,
			SHA256:  core.SHA256,
		},
		Environment: domain.GameManifestEnvironment{
			OS:           env.OS,
			Architecture: env.Arch,
		},
		Paths: domain.GameManifestPaths{
			Configuration: "./retroarch.cfg",
			Saves:         "./saves",
			SaveStates:    "./states",
			CoreOptions:   "./config",
		},
		Firmware:   firmwareFiles,
		Migration:  migration,
		Statistics: domain.GameManifestStats{},
		CreatedAt:  now,
	}
}

// ResolveContentPath dynamically locates the game's ROM content even if the game directory was moved on disk.
func (p *GameProfileManager) ResolveContentPath(
	gameDir string,
	profileDir string,
	game domain.InstalledGameManifest,
	manifest *domain.GameEmulationManifest,
) (string, error) {
	candidates := make([]string, 0, 4)
	if manifest != nil && strings.TrimSpace(manifest.Content.RelativePath) != "" && profileDir != "" {
		joined := filepath.Clean(filepath.Join(profileDir, filepath.FromSlash(manifest.Content.RelativePath)))
		candidates = append(candidates, joined)
	}
	if manifest != nil && strings.TrimSpace(manifest.Content.Filename) != "" {
		candidates = append(candidates, filepath.Join(gameDir, filepath.Base(manifest.Content.Filename)))
	}
	if strings.TrimSpace(game.PrimaryFile) != "" {
		candidates = append(candidates, game.PrimaryFile)
		candidates = append(candidates, filepath.Join(gameDir, filepath.Base(game.PrimaryFile)))
	}
	for _, f := range game.Files {
		if strings.TrimSpace(f.Filename) != "" {
			candidates = append(candidates, filepath.Join(gameDir, filepath.Base(f.Filename)))
		}
		if strings.TrimSpace(f.Path) != "" {
			candidates = append(candidates, f.Path)
		}
	}

	for _, cand := range candidates {
		if info, err := os.Stat(cand); err == nil && !info.IsDir() {
			if manifest != nil {
				rel, relErr := filepath.Rel(profileDir, cand)
				if relErr == nil && profileDir != "" {
					manifest.Content.Filename = filepath.Base(cand)
					manifest.Content.RelativePath = filepath.ToSlash(rel)
				}
			}
			return cand, nil
		}
	}

	// Last resort: scan gameDir for first ROM file excluding retrorb.json.
	if entries, err := os.ReadDir(gameDir); err == nil {
		for _, e := range entries {
			if e.IsDir() || strings.HasPrefix(e.Name(), ".") || strings.EqualFold(e.Name(), "retrorb.json") {
				continue
			}
			full := filepath.Join(gameDir, e.Name())
			if manifest != nil && profileDir != "" {
				manifest.Content.Filename = e.Name()
				manifest.Content.RelativePath = filepath.ToSlash(filepath.Join("..", e.Name()))
			}
			return full, nil
		}
	}

	return "", domain.NotFound("Game ROM file not found in the installation directory.")
}

// CollectDependencyMaps scans every game folder under romsDir to identify which runtime and core builds
// are referenced by ANY existing profile (active or historical) for uninstall protection and UI counts.
func (p *GameProfileManager) CollectDependencyMaps(
	romsDir string,
) (byRuntime map[string][]string, byCoreVersion map[string]map[string][]string, games []domain.InstalledGameManifest) {
	byRuntime = make(map[string][]string)
	byCoreVersion = make(map[string]map[string][]string)

	consoleEntries, err := os.ReadDir(romsDir)
	if err != nil {
		return byRuntime, byCoreVersion, nil
	}

	rtSeen := make(map[string]map[string]struct{})
	coreSeen := make(map[string]map[string]map[string]struct{})

	for _, cEntry := range consoleEntries {
		if !cEntry.IsDir() || strings.HasPrefix(cEntry.Name(), ".") {
			continue
		}
		cDir := filepath.Join(romsDir, cEntry.Name())
		gameEntries, gErr := os.ReadDir(cDir)
		if gErr != nil {
			continue
		}
		for _, gEntry := range gameEntries {
			if !gEntry.IsDir() || strings.HasPrefix(gEntry.Name(), ".") {
				continue
			}
			gameDir := filepath.Join(cDir, gEntry.Name())
			gm, ok := readInstalledManifestLocal(filepath.Join(gameDir, "retrorb.json"))
			if ok {
				if strings.TrimSpace(gm.Code) == "" {
					gm.Code = gEntry.Name()
				}
				if strings.TrimSpace(gm.Console) == "" {
					gm.Console = cEntry.Name()
				}
				games = append(games, gm)
			}
			gameLabel := gm.Title
			if strings.TrimSpace(gameLabel) == "" {
				gameLabel = gEntry.Name()
			}
			if gm.Code != "" {
				gameLabel = fmt.Sprintf("%s (%s)", gameLabel, gm.Code)
			}

			subEntries, sErr := os.ReadDir(gameDir)
			if sErr != nil {
				continue
			}
			for _, sub := range subEntries {
				if !sub.IsDir() || strings.HasPrefix(sub.Name(), ".") {
					continue
				}
				rm, exists := p.ReadManifest(filepath.Join(gameDir, sub.Name()))
				if !exists {
					continue
				}
				rtKey := makeInstallKey(rm.Runtime.Version, rm.Runtime.BuildID)
				if rtKey != "" {
					if rtSeen[rtKey] == nil {
						rtSeen[rtKey] = make(map[string]struct{})
					}
					if _, dup := rtSeen[rtKey][gameLabel]; !dup {
						rtSeen[rtKey][gameLabel] = struct{}{}
						byRuntime[rtKey] = append(byRuntime[rtKey], gameLabel)
					}
				}
				if rm.Core.ID != "" {
					cKey := makeInstallKey(rm.Core.Version, rm.Core.BuildID)
					if coreSeen[rm.Core.ID] == nil {
						coreSeen[rm.Core.ID] = make(map[string]map[string]struct{})
					}
					if coreSeen[rm.Core.ID][cKey] == nil {
						coreSeen[rm.Core.ID][cKey] = make(map[string]struct{})
					}
					if _, dup := coreSeen[rm.Core.ID][cKey][gameLabel]; !dup {
						coreSeen[rm.Core.ID][cKey][gameLabel] = struct{}{}
						if byCoreVersion[rm.Core.ID] == nil {
							byCoreVersion[rm.Core.ID] = make(map[string][]string)
						}
						byCoreVersion[rm.Core.ID][cKey] = append(byCoreVersion[rm.Core.ID][cKey], gameLabel)
					}
				}
			}
		}
	}
	return byRuntime, byCoreVersion, games
}

func readInstalledManifestLocal(path string) (domain.InstalledGameManifest, bool) {
	raw, err := os.ReadFile(path)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return domain.InstalledGameManifest{}, false
	}
	if len(raw) == 0 {
		return domain.InstalledGameManifest{}, false
	}
	var m domain.InstalledGameManifest
	if err := json.Unmarshal(raw, &m); err != nil {
		return domain.InstalledGameManifest{}, false
	}
	return m, true
}

func countDirFilesAndBytes(dir string) (int, int64) {
	var count int
	var total int64
	_ = filepath.WalkDir(dir, func(_ string, d os.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return nil
		}
		count++
		if info, sErr := d.Info(); sErr == nil {
			total += info.Size()
		}
		return nil
	})
	return count, total
}

func hasInstalledCoreBuild(cores []domain.CoreVersionInfo, env domain.EmulationEnvironment, comp domain.GameManifestComponent) bool {
	if comp.ID == "" {
		return false
	}
	reqKey := makeInstallKey(comp.Version, comp.BuildID)
	for _, c := range cores {
		if c.CoreID != comp.ID || c.OS != env.OS || c.Arch != env.Arch {
			continue
		}
		if (c.InstallKey == reqKey || (comp.SHA256 != "" && strings.EqualFold(c.SHA256, comp.SHA256))) && coreFileHealthy(c) {
			return true
		}
	}
	return false
}

func hasInstalledRuntimeBuild(runtimes []domain.RuntimeVersionInfo, env domain.EmulationEnvironment, comp domain.GameManifestComponent) bool {
	reqKey := makeInstallKey(comp.Version, comp.BuildID)
	for _, rt := range runtimes {
		if rt.OS != env.OS || rt.Arch != env.Arch {
			continue
		}
		if (rt.InstallKey == reqKey || (comp.SHA256 != "" && strings.EqualFold(rt.SHA256, comp.SHA256))) && runtimeFilesHealthy(rt) {
			return true
		}
	}
	return false
}

var discContentExtensionPriority = map[string]int{
	".m3u":  1,
	".cue":  2,
	".chd":  3,
	".cci":  4,
	".3ds":  5,
	".cxi":  6,
	".iso":  7,
	".rvz":  8,
	".cso":  9,
	".gcm":  10,
	".wbfs": 11,
	".cdi":  12,
	".gdi":  13,
	".pbp":  14,
	".bin":  15,
}

func normalizeSupportedExts(supportedExts []string) map[string]struct{} {
	m := make(map[string]struct{}, len(supportedExts))
	for _, ext := range supportedExts {
		e := strings.ToLower(strings.TrimSpace(ext))
		if e == "" {
			continue
		}
		if !strings.HasPrefix(e, ".") {
			e = "." + e
		}
		if e != ".zip" && e != ".7z" {
			m[e] = struct{}{}
		}
	}
	return m
}

// FindExtractedPlayableContent looks for an extracted ROM/disc image matching supportedExts
// directly inside gameDir (or one subdirectory deep, excluding profile folders).
func (p *GameProfileManager) FindExtractedPlayableContent(gameDir string, supportedExts []string) string {
	extSet := normalizeSupportedExts(supportedExts)
	if len(extSet) == 0 {
		return ""
	}
	entries, err := os.ReadDir(gameDir)
	if err != nil {
		return ""
	}

	var candidates []string
	considerDir := func(dir string, list []os.DirEntry) {
		for _, e := range list {
			if e.IsDir() || strings.HasPrefix(e.Name(), ".") || strings.EqualFold(e.Name(), "retrorb.json") {
				continue
			}
			ext := strings.ToLower(filepath.Ext(e.Name()))
			if _, ok := extSet[ext]; ok {
				candidates = append(candidates, filepath.Join(dir, e.Name()))
			}
		}
	}

	considerDir(gameDir, entries)
	for _, e := range entries {
		if !e.IsDir() || strings.HasPrefix(e.Name(), ".") {
			continue
		}
		subDir := filepath.Join(gameDir, e.Name())
		// Skip emulation profile folders containing retroarch.json.
		if _, hasManifest := os.Stat(filepath.Join(subDir, retroArchManifestFilename)); hasManifest == nil {
			continue
		}
		if subEntries, subErr := os.ReadDir(subDir); subErr == nil {
			considerDir(subDir, subEntries)
		}
	}

	if len(candidates) == 0 {
		return ""
	}
	sort.Slice(candidates, func(i, j int) bool {
		ei := strings.ToLower(filepath.Ext(candidates[i]))
		ej := strings.ToLower(filepath.Ext(candidates[j]))
		pi, okI := discContentExtensionPriority[ei]
		if !okI {
			pi = 99
		}
		pj, okJ := discContentExtensionPriority[ej]
		if !okJ {
			pj = 99
		}
		if pi != pj {
			return pi < pj
		}
		return candidates[i] < candidates[j]
	})
	return candidates[0]
}

// ExtractPlayableZip streams a compressed disc/ROM .zip archive safely into gameDir when a core
// requires direct filesystem access (needs_fullpath = true, e.g. PS2 ISO inside .zip).
func (p *GameProfileManager) ExtractPlayableZip(
	ctx context.Context,
	zipPath string,
	gameDir string,
	supportedExts []string,
	onProgress func(pct int),
) (string, error) {
	zr, err := zip.OpenReader(zipPath)
	if err != nil {
		return "", fmt.Errorf("open game archive: %w", err)
	}
	defer zr.Close()

	extSet := normalizeSupportedExts(supportedExts)
	var totalBytes uint64
	hasPlayable := false
	for _, f := range zr.File {
		norm := filepath.ToSlash(f.Name)
		if strings.Contains(norm, "..") || filepath.IsAbs(f.Name) || strings.HasPrefix(norm, "/") {
			return "", fmt.Errorf("unsafe path detected in game package: %s", f.Name)
		}
		if f.Mode()&os.ModeSymlink != 0 || f.FileInfo().IsDir() {
			continue
		}
		totalBytes += f.UncompressedSize64
		if _, ok := extSet[strings.ToLower(filepath.Ext(f.Name))]; ok {
			hasPlayable = true
		}
	}
	if !hasPlayable {
		return "", domain.BadRequest("The game .zip file does not contain a compatible image for extraction.")
	}

	if avail, diskErr := availableDiskBytes(gameDir); diskErr == nil {
		needed := totalBytes + 64<<20
		if avail < needed {
			return "", domain.BadRequest("Insufficient disk space to extract the game image before launching.")
		}
	}

	absGameDir, err := filepath.Abs(gameDir)
	if err != nil {
		return "", err
	}

	var writtenBytes uint64
	lastPct := -1
	if onProgress != nil {
		onProgress(0)
	}

	buf := make([]byte, 1024*1024)
	for _, f := range zr.File {
		if ctx.Err() != nil {
			return "", ctx.Err()
		}
		cleanRel := filepath.Clean(filepath.FromSlash(f.Name))
		if cleanRel == "." || cleanRel == ".." || strings.HasPrefix(cleanRel, ".."+string(filepath.Separator)) {
			return "", fmt.Errorf("unsafe path in zip archive: %s", f.Name)
		}
		dest := filepath.Join(absGameDir, cleanRel)
		if !isWithinDir(absGameDir, dest) {
			return "", fmt.Errorf("path outside game folder detected: %s", f.Name)
		}
		if f.Mode()&os.ModeSymlink != 0 {
			return "", fmt.Errorf("symbolic links are not allowed in game package: %s", f.Name)
		}
		if f.FileInfo().IsDir() {
			if err := os.MkdirAll(dest, 0o755); err != nil {
				return "", err
			}
			continue
		}
		if err := os.MkdirAll(filepath.Dir(dest), 0o755); err != nil {
			return "", err
		}
		if info, statErr := os.Stat(dest); statErr == nil && !info.IsDir() && uint64(info.Size()) == f.UncompressedSize64 {
			writtenBytes += f.UncompressedSize64
			continue
		}

		rc, openErr := f.Open()
		if openErr != nil {
			return "", openErr
		}
		tmpOut, createErr := os.CreateTemp(filepath.Dir(dest), ".extract-*")
		if createErr != nil {
			_ = rc.Close()
			return "", createErr
		}
		tmpPath := tmpOut.Name()
		cleanupTmp := func() { _ = os.Remove(tmpPath) }

		for {
			if ctx.Err() != nil {
				_ = tmpOut.Close()
				_ = rc.Close()
				cleanupTmp()
				return "", ctx.Err()
			}
			n, readErr := rc.Read(buf)
			if n > 0 {
				if _, wErr := tmpOut.Write(buf[:n]); wErr != nil {
					_ = tmpOut.Close()
					_ = rc.Close()
					cleanupTmp()
					return "", wErr
				}
				writtenBytes += uint64(n)
				if onProgress != nil && totalBytes > 0 {
					pct := int((writtenBytes * 100) / totalBytes)
					if pct > 99 {
						pct = 99
					}
					if pct != lastPct {
						lastPct = pct
						onProgress(pct)
					}
				}
			}
			if readErr == io.EOF {
				break
			}
			if readErr != nil {
				_ = tmpOut.Close()
				_ = rc.Close()
				cleanupTmp()
				return "", readErr
			}
		}
		if closeErr := tmpOut.Close(); closeErr != nil {
			_ = rc.Close()
			cleanupTmp()
			return "", closeErr
		}
		if closeErr := rc.Close(); closeErr != nil {
			cleanupTmp()
			return "", closeErr
		}
		if renErr := os.Rename(tmpPath, dest); renErr != nil {
			cleanupTmp()
			return "", renErr
		}
	}

	if onProgress != nil {
		onProgress(100)
	}
	playable := p.FindExtractedPlayableContent(gameDir, supportedExts)
	if playable == "" {
		return "", domain.BadRequest("No executable or playable file found after extracting the game package.")
	}
	return playable, nil
}

// ExtractPlayableArchive extracts supported compressed ROM packages (.zip or .7z) into gameDir
// when a core requires direct filesystem access (needs_fullpath = true).
func (p *GameProfileManager) ExtractPlayableArchive(
	ctx context.Context,
	archivePath string,
	gameDir string,
	supportedExts []string,
	onProgress func(pct int),
) (string, error) {
	switch strings.ToLower(filepath.Ext(archivePath)) {
	case ".zip":
		return p.ExtractPlayableZip(ctx, archivePath, gameDir, supportedExts, onProgress)
	case ".7z":
		return p.ExtractPlayable7z(ctx, archivePath, gameDir, supportedExts, onProgress)
	default:
		return "", domain.BadRequest("Compressed package format not supported for automatic extraction.")
	}
}

type sevenZipEntry struct {
	Path       string
	Size       uint64
	IsDir      bool
	Attributes string
	Mode       string
}

var sevenZipProgressRe = regexp.MustCompile(`(\d{1,3})%`)

func parse7zSltEntries(raw string) ([]sevenZipEntry, error) {
	inEntries := false
	var entries []sevenZipEntry
	var current sevenZipEntry
	hasFields := false

	flush := func() error {
		if !hasFields {
			return nil
		}
		defer func() {
			current = sevenZipEntry{}
			hasFields = false
		}()
		p := strings.TrimSpace(current.Path)
		if p == "" {
			return nil
		}
		norm := strings.ReplaceAll(p, "\\", "/")
		if strings.HasPrefix(norm, "/") || filepath.IsAbs(p) || (len(norm) >= 2 && norm[1] == ':') {
			return fmt.Errorf("unsafe path detected in game package: %s", p)
		}
		for _, seg := range strings.Split(norm, "/") {
			if seg == ".." {
				return fmt.Errorf("unsafe path detected in game package: %s", p)
			}
		}
		if strings.HasPrefix(strings.ToLower(strings.TrimSpace(current.Mode)), "l") ||
			strings.Contains(strings.ToUpper(current.Attributes), "L") {
			return fmt.Errorf("symbolic links are not allowed in game package: %s", p)
		}
		current.Path = p
		entries = append(entries, current)
		return nil
	}

	sc := bufio.NewScanner(strings.NewReader(raw))
	for sc.Scan() {
		line := strings.TrimRight(sc.Text(), "\r")
		trimmed := strings.TrimSpace(line)
		if !inEntries {
			if strings.HasPrefix(trimmed, "----------") {
				inEntries = true
			}
			continue
		}
		if trimmed == "" {
			if err := flush(); err != nil {
				return nil, err
			}
			continue
		}
		idx := strings.Index(line, " = ")
		if idx < 0 {
			if strings.HasSuffix(line, " =") {
				idx = len(line) - 2
			} else {
				continue
			}
		}
		key := strings.TrimSpace(line[:idx])
		val := strings.TrimSpace(line[idx+2:])
		hasFields = true
		switch key {
		case "Path":
			current.Path = val
		case "Size":
			if parsed, err := strconv.ParseUint(val, 10, 64); err == nil {
				current.Size = parsed
			}
		case "Folder":
			if val == "+" {
				current.IsDir = true
			}
		case "Attributes":
			current.Attributes = val
			if strings.HasPrefix(strings.ToUpper(val), "D") {
				current.IsDir = true
			}
		case "Mode":
			current.Mode = val
			if strings.HasPrefix(strings.ToLower(val), "d") {
				current.IsDir = true
			}
		}
	}
	if err := flush(); err != nil {
		return nil, err
	}
	return entries, nil
}

func scanLinesOrCR(data []byte, atEOF bool) (advance int, token []byte, err error) {
	if atEOF && len(data) == 0 {
		return 0, nil, nil
	}
	if i := bytes.IndexAny(data, "\r\n"); i >= 0 {
		return i + 1, data[:i], nil
	}
	if atEOF {
		return len(data), data, nil
	}
	return 0, nil, nil
}

// ExtractPlayable7z extracts a .7z ROM/disc package into gameDir using the system 7z/bsdtar extractor,
// validating paths, symlinks, free disk space, and streaming extraction progress.
func (p *GameProfileManager) ExtractPlayable7z(
	ctx context.Context,
	archivePath string,
	gameDir string,
	supportedExts []string,
	onProgress func(pct int),
) (string, error) {
	var sevenZipBin string
	for _, candidate := range []string{"7z", "7za", "7zz"} {
		if path, err := exec.LookPath(candidate); err == nil {
			sevenZipBin = path
			break
		}
	}
	var tarBin string
	if sevenZipBin == "" {
		for _, candidate := range []string{"bsdtar", "tar"} {
			if path, err := exec.LookPath(candidate); err == nil {
				tarBin = path
				break
			}
		}
	}
	if sevenZipBin == "" && tarBin == "" {
		return "", domain.ServiceUnavailable("No 7z extractor (7z/7za/7zz/bsdtar) available on the system to extract the game image.", nil)
	}

	extSet := normalizeSupportedExts(supportedExts)
	if sevenZipBin != "" {
		listCmd := exec.CommandContext(ctx, sevenZipBin, "l", "-slt", "--", archivePath)
		listOut, listErr := listCmd.CombinedOutput()
		if listErr != nil {
			return "", fmt.Errorf("inspect game .7z archive: %w (%s)", listErr, strings.TrimSpace(string(listOut)))
		}
		entries, parseErr := parse7zSltEntries(string(listOut))
		if parseErr != nil {
			return "", parseErr
		}
		var totalBytes uint64
		hasPlayable := false
		for _, entry := range entries {
			if entry.IsDir {
				continue
			}
			totalBytes += entry.Size
			if _, ok := extSet[strings.ToLower(filepath.Ext(entry.Path))]; ok {
				hasPlayable = true
			}
		}
		if !hasPlayable {
			return "", domain.BadRequest("The game .7z file does not contain a compatible image for extraction.")
		}
		if avail, diskErr := availableDiskBytes(gameDir); diskErr == nil {
			needed := totalBytes + 64<<20
			if avail < needed {
				return "", domain.BadRequest("Insufficient disk space to extract the game image before launching.")
			}
		}
	}

	absGameDir, err := filepath.Abs(gameDir)
	if err != nil {
		return "", err
	}
	stageDir, err := os.MkdirTemp(absGameDir, ".extract-7z-*")
	if err != nil {
		return "", err
	}
	defer func() {
		_ = os.RemoveAll(stageDir)
	}()

	if onProgress != nil {
		onProgress(0)
	}

	if sevenZipBin != "" {
		cmd := exec.CommandContext(ctx, sevenZipBin, "x", "-y", "-bsp1", "-o"+stageDir, "--", archivePath)
		stdout, pipeErr := cmd.StdoutPipe()
		if pipeErr != nil {
			return "", pipeErr
		}
		var stderrBuf bytes.Buffer
		cmd.Stderr = &stderrBuf
		if startErr := cmd.Start(); startErr != nil {
			return "", fmt.Errorf("start .7z extraction: %w", startErr)
		}

		var tailLines []string
		lastPct := -1
		sc := bufio.NewScanner(stdout)
		sc.Split(scanLinesOrCR)
		for sc.Scan() {
			line := strings.TrimSpace(sc.Text())
			if line == "" {
				continue
			}
			if onProgress != nil {
				if matches := sevenZipProgressRe.FindStringSubmatch(line); len(matches) == 2 {
					if pct, convErr := strconv.Atoi(matches[1]); convErr == nil {
						if pct < 0 {
							pct = 0
						} else if pct > 99 {
							pct = 99
						}
						if pct != lastPct {
							lastPct = pct
							onProgress(pct)
						}
						continue
					}
				}
			}
			tailLines = append(tailLines, line)
			if len(tailLines) > 12 {
				tailLines = tailLines[len(tailLines)-12:]
			}
		}

		waitErr := cmd.Wait()
		if ctx.Err() != nil {
			return "", ctx.Err()
		}
		if waitErr != nil {
			detail := strings.TrimSpace(stderrBuf.String())
			if detail == "" && len(tailLines) > 0 {
				detail = strings.Join(tailLines, " | ")
			}
			return "", fmt.Errorf("extract .7z with %s: %w (%s)", filepath.Base(sevenZipBin), waitErr, detail)
		}
	} else {
		if onProgress != nil {
			onProgress(5)
		}
		cmd := exec.CommandContext(ctx, tarBin, "-xf", archivePath, "-C", stageDir)
		out, runErr := cmd.CombinedOutput()
		if ctx.Err() != nil {
			return "", ctx.Err()
		}
		if runErr != nil {
			return "", fmt.Errorf("extract .7z with %s: %w (%s)", filepath.Base(tarBin), runErr, strings.TrimSpace(string(out)))
		}
	}

	if err := validateExtractedTree(stageDir); err != nil {
		return "", err
	}

	moveErr := filepath.WalkDir(stageDir, func(srcPath string, d os.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if srcPath == stageDir || d.IsDir() {
			return nil
		}
		rel, relErr := filepath.Rel(stageDir, srcPath)
		if relErr != nil {
			return relErr
		}
		dst := filepath.Join(absGameDir, rel)
		if !isWithinDir(absGameDir, dst) {
			return fmt.Errorf("path outside game folder detected: %s", rel)
		}
		if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
			return err
		}
		srcInfo, infoErr := d.Info()
		if infoErr == nil {
			if dstInfo, statErr := os.Stat(dst); statErr == nil && !dstInfo.IsDir() {
				if dstInfo.Size() == srcInfo.Size() {
					return nil
				}
				_ = os.Remove(dst)
			}
		}
		return os.Rename(srcPath, dst)
	})
	if moveErr != nil {
		return "", moveErr
	}

	if onProgress != nil {
		onProgress(100)
	}
	playable := p.FindExtractedPlayableContent(gameDir, supportedExts)
	if playable == "" {
		return "", domain.BadRequest("No executable or playable file found after extracting the game package.")
	}
	return playable, nil
}

// IsExtractedContentComplete verifies that extractedPath exists on disk, is non-empty,
// and matches the uncompressed byte size recorded in archivePath (.zip or .7z).
func (p *GameProfileManager) IsExtractedContentComplete(ctx context.Context, archivePath, extractedPath string) bool {
	info, err := os.Stat(extractedPath)
	if err != nil || info.IsDir() || info.Size() <= 0 {
		return false
	}

	ext := strings.ToLower(filepath.Ext(archivePath))
	if ext != ".zip" && ext != ".7z" {
		return true
	}

	baseLower := strings.ToLower(filepath.Base(extractedPath))
	relLower := ""
	if rel, relErr := filepath.Rel(filepath.Dir(archivePath), extractedPath); relErr == nil {
		slash := strings.ToLower(filepath.ToSlash(rel))
		if slash != "" && !strings.HasPrefix(slash, "..") {
			relLower = slash
		}
	}

	switch ext {
	case ".zip":
		zr, openErr := zip.OpenReader(archivePath)
		if openErr != nil {
			return true
		}
		defer zr.Close()
		var baseMatch *uint64
		for _, f := range zr.File {
			if f.FileInfo().IsDir() || f.UncompressedSize64 == 0 {
				continue
			}
			entrySlash := strings.ToLower(filepath.ToSlash(f.Name))
			if relLower != "" && entrySlash == relLower {
				return uint64(info.Size()) == f.UncompressedSize64
			}
			if baseMatch == nil && strings.ToLower(filepath.Base(filepath.FromSlash(f.Name))) == baseLower {
				sz := f.UncompressedSize64
				baseMatch = &sz
			}
		}
		if baseMatch != nil {
			return uint64(info.Size()) == *baseMatch
		}
		return true

	case ".7z":
		var sevenZipBin string
		for _, candidate := range []string{"7z", "7za", "7zz"} {
			if binPath, lookErr := exec.LookPath(candidate); lookErr == nil {
				sevenZipBin = binPath
				break
			}
		}
		if sevenZipBin == "" {
			return true
		}
		listCmd := exec.CommandContext(ctx, sevenZipBin, "l", "-slt", "--", archivePath)
		listOut, listErr := listCmd.CombinedOutput()
		if listErr != nil {
			return true
		}
		entries, parseErr := parse7zSltEntries(string(listOut))
		if parseErr != nil {
			return true
		}
		var baseMatch *uint64
		for _, entry := range entries {
			if entry.IsDir || entry.Size == 0 {
				continue
			}
			entrySlash := strings.ToLower(strings.ReplaceAll(entry.Path, "\\", "/"))
			if relLower != "" && entrySlash == relLower {
				return uint64(info.Size()) == entry.Size
			}
			if baseMatch == nil && strings.ToLower(filepath.Base(strings.ReplaceAll(entry.Path, "\\", "/"))) == baseLower {
				sz := entry.Size
				baseMatch = &sz
			}
		}
		if baseMatch != nil {
			return uint64(info.Size()) == *baseMatch
		}
		return true
	}

	return true
}
