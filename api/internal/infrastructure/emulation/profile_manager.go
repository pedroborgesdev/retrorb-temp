package emulation

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"retromancy/api/internal/domain"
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
			missingNote = fmt.Sprintf("Core %s (%s) não instalado localmente.", manifest.Core.ID, manifest.Core.Version)
		} else if !rtInstalled {
			missingNote = fmt.Sprintf("Runtime RetroArch %s (%s) não instalado localmente.", manifest.Runtime.Version, manifest.Runtime.BuildID)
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
	contentSHA, _, _ := hashFileSHA256AndCRC32(contentPath)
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

	return "", domain.NotFound("Arquivo ROM do jogo não encontrado na pasta de instalação.")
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
