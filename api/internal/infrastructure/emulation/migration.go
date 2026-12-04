package emulation

import (
	"context"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	"retromancy/api/internal/domain"
	"retromancy/api/internal/ports"
)

// SaveMigrationManager performs transactional copy-based save and state migrations
// between emulator versions, preserving source profiles and supporting rollback/conflict choices.
type SaveMigrationManager struct {
	registry *RegistryStore
	catalog  *CoreCatalog
	resolver *VersionResolver
	profiles *GameProfileManager
	config   *ConfigGenerator
	firmware *FirmwareManager
	library  ports.InstalledLibraryService
	copyHook func(src, dst string) error // optional hook for tests to simulate mid-migration failure
}

func NewSaveMigrationManager(
	registry *RegistryStore,
	catalog *CoreCatalog,
	resolver *VersionResolver,
	profiles *GameProfileManager,
	config *ConfigGenerator,
	firmware *FirmwareManager,
	library ports.InstalledLibraryService,
) *SaveMigrationManager {
	return &SaveMigrationManager{
		registry: registry,
		catalog:  catalog,
		resolver: resolver,
		profiles: profiles,
		config:   config,
		firmware: firmware,
		library:  library,
	}
}

// SwitchProfile switches a game's active emulator version/core, copying saves/states transactionally
// or resolving conflicts when the target version already contains existing saves.
func (s *SaveMigrationManager) SwitchProfile(
	ctx context.Context,
	env domain.EmulationEnvironment,
	code string,
	isGameRunning bool,
	req domain.SwitchGameProfileRequest,
) (domain.SwitchGameProfileResponse, error) {
	if isGameRunning {
		return domain.SwitchGameProfileResponse{}, domain.Conflict("Encerre o jogo antes de alterar a versão do emulador ou migrar saves.")
	}
	strategy := strings.TrimSpace(req.ConflictStrategy)
	if strategy == "cancel" {
		gameDir, game, err := s.library.FindInstalledGame(code)
		if err != nil {
			return domain.SwitchGameProfileResponse{}, err
		}
		_ = gameDir
		return domain.SwitchGameProfileResponse{
			Status:          "cancelled",
			ActiveProfileID: game.ActiveEmulationProfile,
		}, nil
	}

	if strings.TrimSpace(req.CoreID) == "" {
		return domain.SwitchGameProfileResponse{}, domain.BadRequest("Core de destino não informado.")
	}
	coreEntry, ok := s.catalog.GetCore(req.CoreID)
	if !ok {
		return domain.SwitchGameProfileResponse{}, domain.NotFound("Core de destino não encontrado no catálogo.")
	}

	gameDir, game, err := s.library.FindInstalledGame(code)
	if err != nil {
		return domain.SwitchGameProfileResponse{}, err
	}

	targetCore, err := s.resolver.ResolveInstalledCore(env, req.CoreID, req.CoreVersion, req.CoreBuildID, "", req.CoreInstallKey)
	if err != nil {
		return domain.SwitchGameProfileResponse{}, err
	}
	targetRuntime, err := s.resolver.ResolveInstalledRuntime(env, req.RuntimeVersion, "", "", req.RuntimeInstallKey)
	if err != nil {
		return domain.SwitchGameProfileResponse{}, err
	}

	snap := s.registry.Snapshot()
	existingProfiles := s.profiles.ListGameProfiles(gameDir, game.ActiveEmulationProfile, env, s.registry)
	var targetProfileID string
	for _, prof := range existingProfiles {
		c := prof.Manifest.Core
		if c.ID != targetCore.CoreID {
			continue
		}
		if (targetCore.SHA256 != "" && strings.EqualFold(c.SHA256, targetCore.SHA256)) ||
			(makeInstallKey(c.Version, c.BuildID) == targetCore.InstallKey) {
			targetProfileID = prof.ProfileID
			break
		}
	}
	if targetProfileID == "" {
		hasSameVerCollision := countMatchingCoreVersions(snap.Cores, env, targetCore.CoreID, targetCore.Version) > 1
		candidateID := makeProfileID(targetCore.CoreID, targetCore.Version, targetCore.BuildID, hasSameVerCollision)
		for _, prof := range existingProfiles {
			if prof.ProfileID == candidateID {
				candidateID = makeProfileID(targetCore.CoreID, targetCore.Version, targetCore.BuildID, true)
				break
			}
		}
		targetProfileID = candidateID
	}

	sourceProfileID := strings.TrimSpace(game.ActiveEmulationProfile)
	if targetProfileID == sourceProfileID {
		// Ensure config is up-to-date (still forcing savestate_auto_load=false).
		targetDir := filepath.Join(gameDir, targetProfileID)
		if _, err := s.config.Generate(targetDir, targetCore, snap.Preferences, nil); err != nil {
			return domain.SwitchGameProfileResponse{}, err
		}
		rm, _ := s.profiles.ReadManifest(targetDir)
		return domain.SwitchGameProfileResponse{
			Status:          "switched",
			ActiveProfileID: targetProfileID,
			Manifest:        domain.GameGameSwitchResult{ProfileID: targetProfileID, Manifest: rm},
		}, nil
	}

	var srcSavesCount, srcStatesCount int
	var srcSavesBytes int64
	var srcSavesDir, srcStatesDir string
	if sourceProfileID != "" {
		srcDir := filepath.Join(gameDir, sourceProfileID)
		srcSavesDir = filepath.Join(srcDir, "saves")
		srcStatesDir = filepath.Join(srcDir, "states")
		var b1, b2 int64
		srcSavesCount, b1 = countDirFilesAndBytes(srcSavesDir)
		srcStatesCount, b2 = countDirFilesAndBytes(srcStatesDir)
		srcSavesBytes = b1 + b2
	}

	// Verify available disk space with safety margin before creating staging folders.
	if avail, diskErr := availableDiskBytes(gameDir); diskErr == nil {
		needed := uint64(srcSavesBytes)*2 + 4*1024*1024
		if avail < needed {
			return domain.SwitchGameProfileResponse{}, domain.ServiceUnavailable("Espaço livre insuficiente em disco para migrar os saves com segurança.", nil)
		}
	}

	targetDir := filepath.Join(gameDir, targetProfileID)
	existingManifest, targetExists := s.profiles.ReadManifest(targetDir)
	dstSavesCount, dstB1 := countDirFilesAndBytes(filepath.Join(targetDir, "saves"))
	dstStatesCount, dstB2 := countDirFilesAndBytes(filepath.Join(targetDir, "states"))
	targetHasSaves := targetExists && (dstSavesCount > 0 || dstStatesCount > 0)

	// Return structured 409 conflict when returning to/switching to a profile that already has saves
	// unless user already picked a conflict resolution strategy.
	if targetHasSaves && strategy == "" {
		existingSummary := domain.GameProfileSummary{
			ProfileID:        targetProfileID,
			Active:           false,
			Manifest:         existingManifest,
			SaveFileCount:    dstSavesCount,
			SaveStateCount:   dstStatesCount,
			SavesBytes:       dstB1 + dstB2,
			HasOwnSaves:      true,
			CoreInstalled:    true,
			RuntimeInstalled: true,
		}
		conflict := domain.SaveConflictDetails{
			Conflict:          true,
			TargetProfileID:   targetProfileID,
			ExistingProfile:   existingSummary,
			SourceProfileID:   sourceProfileID,
			SourceSavesCount:  srcSavesCount,
			SourceStatesCount: srcStatesCount,
			DefaultStrategy:   "restore_existing",
			Message: fmt.Sprintf(
				"A versão %s já possui saves anteriores (%d save(s), %d save state(s)). Escolha restaurar o progresso anterior ou importar o progresso atual após backup.",
				targetProfileID, dstSavesCount, dstStatesCount,
			),
		}
		return domain.SwitchGameProfileResponse{
			Status:   "conflict",
			Conflict: &conflict,
		}, nil
	}

	contentPath, err := s.profiles.ResolveContentPath(gameDir, targetDir, game, nil)
	if err != nil {
		return domain.SwitchGameProfileResponse{}, err
	}
	_, _, allGames := s.profiles.CollectDependencyMaps(s.library.ROMSDir())
	fwPresent := s.firmware.PresentForCore(targetCore.CoreID, allGames)

	// Case 1: Restore existing saves in destination without overwriting anything.
	if targetExists && strategy == "restore_existing" {
		existingManifest.Runtime = domain.GameManifestComponent{
			ID: "retroarch", Name: "RetroArch", Version: targetRuntime.Version, BuildID: targetRuntime.BuildID, SHA256: targetRuntime.SHA256,
		}
		existingManifest.Core = domain.GameManifestComponent{
			ID: targetCore.CoreID, Name: coreEntry.DisplayName, Version: targetCore.Version, BuildID: targetCore.BuildID, SHA256: targetCore.SHA256,
		}
		if writeErr := s.profiles.WriteManifest(targetDir, existingManifest); writeErr != nil {
			return domain.SwitchGameProfileResponse{}, writeErr
		}
		if _, cfgErr := s.config.Generate(targetDir, targetCore, snap.Preferences, nil); cfgErr != nil {
			return domain.SwitchGameProfileResponse{}, cfgErr
		}
		if _, setErr := s.library.SetActiveEmulationProfile(ctx, code, "retroarch", targetProfileID); setErr != nil {
			return domain.SwitchGameProfileResponse{}, setErr
		}
		return domain.SwitchGameProfileResponse{
			Status:          "switched",
			ActiveProfileID: targetProfileID,
			Manifest:        domain.GameGameSwitchResult{ProfileID: targetProfileID, Manifest: existingManifest},
		}, nil
	}

	// Case 2: Import current saves/states over existing target saves after backing up target first,
	// OR Case 3: Create brand-new target profile via atomic temp staging directory.
	var backupDir string
	if targetExists && strategy == "import_current" {
		backupDir = filepath.Join(targetDir, "backups", time.Now().UTC().Format("20060102-150405"))
		if err := os.MkdirAll(backupDir, 0o755); err != nil {
			return domain.SwitchGameProfileResponse{}, fmt.Errorf("create backup dir: %w", err)
		}
		if _, bErr := copyVerifiedTree(filepath.Join(targetDir, "saves"), filepath.Join(backupDir, "saves"), nil); bErr != nil {
			return domain.SwitchGameProfileResponse{}, fmt.Errorf("backup destination saves: %w", bErr)
		}
		if _, bErr := copyVerifiedTree(filepath.Join(targetDir, "states"), filepath.Join(backupDir, "states"), nil); bErr != nil {
			return domain.SwitchGameProfileResponse{}, fmt.Errorf("backup destination states: %w", bErr)
		}
	}

	stageDir, err := os.MkdirTemp(gameDir, ".migrating-"+targetProfileID+"-*")
	if err != nil {
		return domain.SwitchGameProfileResponse{}, fmt.Errorf("create migration staging dir: %w", err)
	}
	committed := false
	defer func() {
		if !committed {
			_ = os.RemoveAll(stageDir)
		}
	}()

	var copiedSaves, copiedStates int
	if srcSavesDir != "" {
		copiedSaves, err = copyVerifiedTree(srcSavesDir, filepath.Join(stageDir, "saves"), s.copyHook)
		if err != nil {
			return domain.SwitchGameProfileResponse{}, fmt.Errorf("migração abortada ao copiar saves: %w", err)
		}
	} else {
		_ = os.MkdirAll(filepath.Join(stageDir, "saves"), 0o755)
	}
	if srcStatesDir != "" {
		copiedStates, err = copyVerifiedTree(srcStatesDir, filepath.Join(stageDir, "states"), s.copyHook)
		if err != nil {
			return domain.SwitchGameProfileResponse{}, fmt.Errorf("migração abortada ao copiar save states: %w", err)
		}
	} else {
		_ = os.MkdirAll(filepath.Join(stageDir, "states"), 0o755)
	}
	_ = os.MkdirAll(filepath.Join(stageDir, "config"), 0o755)

	var migrationMeta *domain.GameManifestMigration
	if sourceProfileID != "" {
		compat := "unknown"
		if existingSource, okSrc := s.profiles.ReadManifest(filepath.Join(gameDir, sourceProfileID)); okSrc && existingSource.Core.ID != targetCore.CoreID {
			compat = "low_cross_core"
		}
		migrationMeta = &domain.GameManifestMigration{
			SourceProfile:          sourceProfileID,
			CopiedSaves:            copiedSaves > 0,
			CopiedSaveStates:       copiedStates > 0,
			SaveStateCompatibility: compat,
			MigratedAt:             time.Now().UTC().Format(time.RFC3339),
		}
	}

	newManifest := s.profiles.BuildProfileManifest(
		gameDir, game, contentPath, targetRuntime, targetCore, coreEntry.DisplayName, env, fwPresent, migrationMeta,
	)
	if err := s.profiles.WriteManifest(stageDir, newManifest); err != nil {
		return domain.SwitchGameProfileResponse{}, err
	}
	if _, err := s.config.Generate(stageDir, targetCore, snap.Preferences, nil); err != nil {
		return domain.SwitchGameProfileResponse{}, err
	}

	// Preserve existing target config/backups when replacing an existing destination in import_current mode.
	if targetExists {
		// Copy existing backups if any into stageDir/backups so nothing historical is lost.
		if _, statErr := os.Stat(filepath.Join(targetDir, "backups")); statErr == nil {
			_, _ = copyVerifiedTree(filepath.Join(targetDir, "backups"), filepath.Join(stageDir, "backups"), nil)
		}
		prevOld := targetDir + ".replacing-tmp"
		_ = os.RemoveAll(prevOld)
		if renErr := os.Rename(targetDir, prevOld); renErr != nil {
			return domain.SwitchGameProfileResponse{}, fmt.Errorf("substituir pasta de destino: %w", renErr)
		}
		if renErr := os.Rename(stageDir, targetDir); renErr != nil {
			_ = os.Rename(prevOld, targetDir)
			return domain.SwitchGameProfileResponse{}, fmt.Errorf("commit da migração falhou: %w", renErr)
		}
		// Regenerate config so paths point to final targetDir rather than stageDir.
		if _, cfgErr := s.config.Generate(targetDir, targetCore, snap.Preferences, nil); cfgErr != nil {
			return domain.SwitchGameProfileResponse{}, cfgErr
		}
		_ = os.RemoveAll(prevOld)
	} else {
		if renErr := os.Rename(stageDir, targetDir); renErr != nil {
			return domain.SwitchGameProfileResponse{}, fmt.Errorf("commit da migração falhou: %w", renErr)
		}
		if _, cfgErr := s.config.Generate(targetDir, targetCore, snap.Preferences, nil); cfgErr != nil {
			return domain.SwitchGameProfileResponse{}, cfgErr
		}
	}
	committed = true

	// Activate new profile ONLY AFTER all files, manifests, and configs succeeded.
	if _, err := s.library.SetActiveEmulationProfile(ctx, code, "retroarch", targetProfileID); err != nil {
		return domain.SwitchGameProfileResponse{}, err
	}

	return domain.SwitchGameProfileResponse{
		Status:          "switched",
		ActiveProfileID: targetProfileID,
		Manifest:        domain.GameGameSwitchResult{ProfileID: targetProfileID, Manifest: newManifest},
		CopiedSaves:     copiedSaves,
		CopiedStates:    copiedStates,
		BackupDir:       backupDir,
	}, nil
}

func copyVerifiedTree(srcDir, dstDir string, hook func(src, dst string) error) (int, error) {
	if err := os.MkdirAll(dstDir, 0o755); err != nil {
		return 0, err
	}
	info, err := os.Stat(srcDir)
	if err != nil {
		if os.IsNotExist(err) {
			return 0, nil
		}
		return 0, err
	}
	if !info.IsDir() {
		return 0, nil
	}
	count := 0
	walkErr := filepath.WalkDir(srcDir, func(path string, d os.DirEntry, wErr error) error {
		if wErr != nil {
			return wErr
		}
		if d.Type()&os.ModeSymlink != 0 {
			return fmt.Errorf("link simbólico não permitido na migração de saves: %s", path)
		}
		rel, err := filepath.Rel(srcDir, path)
		if err != nil {
			return err
		}
		target := filepath.Join(dstDir, rel)
		if d.IsDir() {
			return os.MkdirAll(target, 0o755)
		}
		if hook != nil {
			if hookErr := hook(path, target); hookErr != nil {
				return hookErr
			}
		}
		if err := copyFileAndVerifySHA256(path, target); err != nil {
			return err
		}
		count++
		return nil
	})
	return count, walkErr
}

func copyFileAndVerifySHA256(src, dst string) error {
	srcSHA, _, err := hashFileSHA256AndCRC32(src)
	if err != nil {
		return err
	}
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
		return err
	}
	out, err := os.OpenFile(dst, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o644)
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, in); err != nil {
		_ = out.Close()
		return err
	}
	if err := out.Close(); err != nil {
		return err
	}
	dstSHA, _, err := hashFileSHA256AndCRC32(dst)
	if err != nil {
		return err
	}
	if !strings.EqualFold(srcSHA, dstSHA) {
		return fmt.Errorf("verificação SHA-256 divergente ao copiar %s", filepath.Base(src))
	}
	return nil
}

func countMatchingCoreVersions(cores []domain.CoreVersionInfo, env domain.EmulationEnvironment, coreID, version string) int {
	count := 0
	for _, c := range cores {
		if c.OS == env.OS && c.Arch == env.Arch && c.CoreID == coreID && c.Version == version {
			count++
		}
	}
	return count
}
