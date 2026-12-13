package application

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"retrorb/api/internal/domain"
	"retrorb/api/internal/infrastructure/netsec"
	"retrorb/api/internal/infrastructure/romcode"
	"retrorb/api/internal/infrastructure/session"
	"retrorb/api/internal/ports"
)

const (
	manifestFilename    = "retrorb.json"
	manifestSchemaVer   = 1
	fallbackConsoleName = "Other"
)

// InstalledLibraryService organizes downloaded ROMs under ROMS/<CanonicalConsole>/<RO1-...>/
// with complete metadata and image cache references in retrorb.json.
type InstalledLibraryService struct {
	romsDir          string
	preserveSavesDir string
	catalogRepo      ports.ConsoleCatalogRepository
	registry         ports.ProviderRegistry
	downloads        ports.DownloadService
	engine           ports.DownloadEngine
	localCache       ports.LocalCache
	antivirus        ports.AntivirusService
	enricher         ports.MetadataEnricher
	logger           *slog.Logger
	enrichAttempted  sync.Map

	manifestMu   sync.Mutex
	mu           sync.Mutex
	tasks        map[string]*domain.ServerDownloadTask
	cancels      map[string]context.CancelFunc
	doneChs      map[string]chan struct{}
	retryEntries map[string]retryDownloadRecord
	cancelledIDs map[string]struct{}
	pausedIDs    map[string]struct{}
}

type retryDownloadRecord struct {
	prep        domain.InstallPrepareResponse
	req         domain.RegisterInstalledRequest
	captchaKey  string
	partialPath string
	statePath   string
}

// NewInstalledLibraryService constructs an InstalledLibraryService writing under romsDir.
func NewInstalledLibraryService(
	romsDir string,
	catalogRepo ports.ConsoleCatalogRepository,
	registry ports.ProviderRegistry,
	downloads ports.DownloadService,
	localCache ports.LocalCache,
) *InstalledLibraryService {
	cleanedRoot := strings.TrimSpace(romsDir)
	if cleanedRoot != "" {
		if abs, err := filepath.Abs(cleanedRoot); err == nil {
			cleanedRoot = abs
		}
	}
	return &InstalledLibraryService{
		romsDir:      cleanedRoot,
		catalogRepo:  catalogRepo,
		registry:     registry,
		downloads:    downloads,
		localCache:   localCache,
		tasks:        make(map[string]*domain.ServerDownloadTask),
		cancels:      make(map[string]context.CancelFunc),
		doneChs:      make(map[string]chan struct{}),
		retryEntries: make(map[string]retryDownloadRecord),
		cancelledIDs: make(map[string]struct{}),
		pausedIDs:    make(map[string]struct{}),
	}
}

// WithDownloadEngine attaches the adaptive parallel segmented download engine.
func (s *InstalledLibraryService) WithDownloadEngine(engine ports.DownloadEngine) *InstalledLibraryService {
	s.engine = engine
	return s
}

// WithAntivirus attaches a local AntivirusService to automatically scan newly finished downloads.
func (s *InstalledLibraryService) WithAntivirus(av ports.AntivirusService) *InstalledLibraryService {
	s.antivirus = av
	return s
}

// WithMetadataEnricher attaches a canonical metadata enricher (e.g. LaunchBox) to backfill missing artwork and metadata.
func (s *InstalledLibraryService) WithMetadataEnricher(enricher ports.MetadataEnricher) *InstalledLibraryService {
	s.enricher = enricher
	return s
}

// WithLogger attaches a structured logger to record library and download events.
func (s *InstalledLibraryService) WithLogger(logger *slog.Logger) *InstalledLibraryService {
	s.logger = logger
	return s
}

// WithPreservedSavesDir configures the backup directory used when uninstalling a game while preserving saves.
func (s *InstalledLibraryService) WithPreservedSavesDir(dir string) *InstalledLibraryService {
	cleaned := strings.TrimSpace(dir)
	if cleaned != "" {
		if abs, err := filepath.Abs(cleaned); err == nil {
			cleaned = abs
		}
	}
	s.preserveSavesDir = cleaned
	return s
}

// ROMSDir returns the canonical root directory containing installed games.
func (s *InstalledLibraryService) ROMSDir() string {
	return s.romsDir
}

// ResetEnrichmentCache clears memoized LaunchBox lookup markers after metadata database refreshes.
func (s *InstalledLibraryService) ResetEnrichmentCache() {
	s.enrichAttempted.Range(func(k, _ any) bool {
		s.enrichAttempted.Delete(k)
		return true
	})
}

// AntivirusStatus exposes the active antivirus engine configuration and availability.
func (s *InstalledLibraryService) AntivirusStatus() domain.AntivirusEngineStatus {
	if s.antivirus == nil {
		return domain.AntivirusEngineStatus{Enabled: false}
	}
	return s.antivirus.Status()
}

// PrepareInstall resolves the truth-table console directory and unique RO1- code for a game download.
func (s *InstalledLibraryService) PrepareInstall(_ context.Context, req domain.InstallPrepareRequest) (domain.InstallPrepareResponse, error) {
	if s.romsDir == "" {
		return domain.InstallPrepareResponse{}, domain.ServiceUnavailable("ROMS directory unavailable.", nil)
	}
	source := strings.TrimSpace(req.Source)
	if source == "" {
		return domain.InstallPrepareResponse{}, domain.BadRequest("Invalid source.")
	}
	rawFilename := req.Filename
	cleanFilename := netsec.SanitizeFilename(&rawFilename, "download.zip")
	rawConsole := ""
	if req.Console != nil {
		rawConsole = *req.Console
	}
	canonicalConsole := s.resolveCanonicalConsole(rawConsole)
	requestedCode := ""
	if req.Code != nil {
		requestedCode = *req.Code
	}
	code, err := s.resolveCode(source, strings.TrimSpace(req.GameURL), req.FileIndex, cleanFilename, requestedCode)
	if err != nil {
		return domain.InstallPrepareResponse{}, err
	}

	installDir, relDir, err := s.installPaths(canonicalConsole, code)
	if err != nil {
		return domain.InstallPrepareResponse{}, err
	}

	if s.logger != nil {
		s.logger.Info("prepared install path", "category", "library", "code", code, "console", canonicalConsole, "filename", cleanFilename)
	}
	return domain.InstallPrepareResponse{
		Code:        code,
		Console:     canonicalConsole,
		RelativeDir: relDir,
		InstallDir:  installDir,
		Filename:    cleanFilename,
	}, nil
}

// RegisterInstalled creates or updates retrorb.json inside ROMS/<Console>/<Code>/ for a downloaded ROM.
func (s *InstalledLibraryService) RegisterInstalled(
	ctx context.Context,
	req domain.RegisterInstalledRequest,
) (domain.InstalledGameManifest, error) {
	return s.registerAndScan(ctx, req, "")
}

func (s *InstalledLibraryService) registerAndScan(
	ctx context.Context,
	req domain.RegisterInstalledRequest,
	taskID string,
) (domain.InstalledGameManifest, error) {
	if s.romsDir == "" {
		return domain.InstalledGameManifest{}, domain.ServiceUnavailable("ROMS directory unavailable.", nil)
	}
	source := strings.TrimSpace(req.Source)
	if source == "" {
		return domain.InstalledGameManifest{}, domain.BadRequest("Invalid source.")
	}
	rawFilename := req.Filename
	cleanFilename := netsec.SanitizeFilename(&rawFilename, "download.zip")
	rawConsole := ""
	if req.Console != nil {
		rawConsole = *req.Console
	}
	canonicalConsole := s.resolveCanonicalConsole(rawConsole)
	code, err := s.resolveCode(source, strings.TrimSpace(req.GameURL), req.FileIndex, cleanFilename, req.Code)
	if err != nil {
		return domain.InstalledGameManifest{}, err
	}

	installDir, _, err := s.installPaths(canonicalConsole, code)
	if err != nil {
		return domain.InstalledGameManifest{}, err
	}
	if mkErr := os.MkdirAll(installDir, 0o755); mkErr != nil {
		return domain.InstalledGameManifest{}, fmt.Errorf("create install dir: %w", mkErr)
	}

	now := time.Now().UTC().Format(time.RFC3339)
	req.Game = s.enrichDetailsIfMissing(ctx, req.Game, req.Title, canonicalConsole, req.Icon)

	s.manifestMu.Lock()
	existing, hasExisting := readManifestFile(filepath.Join(installDir, manifestFilename))

	filePath := filepath.Join(installDir, cleanFilename)
	if cleaned := strings.TrimSpace(req.FilePath); cleaned != "" {
		if abs, absErr := filepath.Abs(cleaned); absErr == nil && isSubpath(s.romsDir, abs) {
			filePath = abs
			cleanFilename = filepath.Base(abs)
		}
	}
	sizeBytes := req.SizeBytes
	if sizeBytes <= 0 {
		if info, statErr := os.Stat(filePath); statErr == nil && !info.IsDir() {
			sizeBytes = info.Size()
		}
	}

	installedFile := domain.InstalledFile{
		Filename:     cleanFilename,
		Path:         filePath,
		SizeBytes:    sizeBytes,
		SizeLabel:    req.SizeLabel,
		DownloadedAt: now,
	}

	files := mergeInstalledFiles(existing.Files, installedFile)
	sourceLabel := strings.TrimSpace(req.SourceLabel)
	if sourceLabel == "" && s.registry != nil {
		if prov, ok := s.registry.Get(source); ok {
			sourceLabel = prov.Label()
		}
	}
	if sourceLabel == "" {
		sourceLabel = source
	}

	title := strings.TrimSpace(req.Title)
	if req.Game != nil && req.Game.Name != nil && strings.TrimSpace(*req.Game.Name) != "" {
		title = strings.TrimSpace(*req.Game.Name)
	}
	if title == "" {
		title = existing.Title
	}
	if title == "" {
		title = strings.TrimSuffix(cleanFilename, filepath.Ext(cleanFilename))
	}

	installedAt := now
	if hasExisting && strings.TrimSpace(existing.InstalledAt) != "" {
		installedAt = existing.InstalledAt
	}

	var gameURLPtr *string
	if trimmedURL := strings.TrimSpace(req.GameURL); trimmedURL != "" {
		gameURLPtr = &trimmedURL
	} else if hasExisting {
		gameURLPtr = existing.GameURL
	}

	meta := buildInstalledMetadata(req, existing.Metadata)
	if meta.AIDescription == nil && s.localCache != nil && title != "" {
		var cached domain.DescribeResponse
		cacheKey := aiCacheKey(nil, title, &canonicalConsole)
		if s.localCache.GetJSON(ctx, "ai_desc", cacheKey, &cached) && cached.Available && cached.Description != nil {
			if desc := strings.TrimSpace(*cached.Description); desc != "" {
				meta.AIDescription = &desc
				if model := strings.TrimSpace(cached.Model); model != "" {
					meta.AIModel = &model
				}
			}
		}
	} else if meta.AIDescription != nil && strings.TrimSpace(*meta.AIDescription) != "" && s.localCache != nil && title != "" {
		warmAIDescCache(ctx, s.localCache, title, canonicalConsole, *meta.AIDescription, meta.AIModel)
	}
	if meta.AccentColor != nil && s.localCache != nil && title != "" {
		warmAccentCache(ctx, s.localCache, title, canonicalConsole, *meta.AccentColor)
	} else if meta.AccentColor == nil && s.localCache != nil && title != "" {
		if cachedHex, ok := readAccentCache(ctx, s.localCache, title, canonicalConsole); ok {
			meta.AccentColor = &cachedHex
		}
	}
	images := s.mergeImageRefs(ctx, req.Game, req.Icon, existing.Images)

	var avReport *domain.AntivirusReport
	shouldScan := s.antivirus != nil
	if shouldScan {
		st := s.antivirus.Status()
		avReport = &domain.AntivirusReport{
			Status:          domain.AVStatusScanning,
			Engine:          st.Engine,
			EngineVersion:   st.EngineVersion,
			DatabaseVersion: st.DatabaseVersion,
			ScanComplete:    false,
		}
	} else if hasExisting {
		avReport = existing.Antivirus
	}

	manifest := domain.InstalledGameManifest{
		SchemaVersion:          manifestSchemaVer,
		Code:                   code,
		Console:                canonicalConsole,
		Source:                 source,
		SourceLabel:            sourceLabel,
		GameURL:                gameURLPtr,
		FileIndex:              req.FileIndex,
		Title:                  title,
		InstalledAt:            installedAt,
		UpdatedAt:              now,
		InstallDir:             installDir,
		PrimaryFile:            filePath,
		Files:                  files,
		Metadata:               meta,
		Images:                 images,
		Antivirus:              avReport,
		ActiveEmulationProfile: existing.ActiveEmulationProfile,
		EmulationEngine:        existing.EmulationEngine,
	}

	writeErr := writeManifestAtomic(installDir, manifest)
	s.manifestMu.Unlock()
	if writeErr != nil {
		if s.logger != nil {
			s.logger.ErrorContext(ctx, "failed to write game manifest", "category", "library", "code", code, "console", canonicalConsole, "error", writeErr)
		}
		return domain.InstalledGameManifest{}, fmt.Errorf("write retrorb.json: %w", writeErr)
	}
	if s.logger != nil {
		s.logger.InfoContext(ctx, "registered installed game", "category", "library", "code", code, "console", canonicalConsole, "title", title, "filename", cleanFilename, "av_scan", shouldScan)
	}

	if shouldScan {
		if taskID != "" {
			repCopy := *avReport
			s.updateTask(taskID, func(t *domain.ServerDownloadTask) {
				t.Status = "scanning"
				dest := filePath
				dir := installDir
				t.Destination = &dest
				t.InstallDir = &dir
				t.Antivirus = &repCopy
			})
		}
		s.antivirus.EnqueueScan(ports.AntivirusScanRequest{
			FilePath: filePath,
			ROMCode:  code,
			OnUpdate: func(rep domain.AntivirusReport) {
				s.applyAntivirusUpdate(installDir, code, taskID, rep)
			},
		})
	}
	return manifest, nil
}

// ListInstalled scans ROMS/<Console>/<Code>/retrorb.json and returns all installed games newest-first.
func (s *InstalledLibraryService) ListInstalled(ctx context.Context) (domain.InstalledGamesResponse, error) {
	if s.romsDir == "" {
		return domain.InstalledGamesResponse{}, domain.ServiceUnavailable("ROMS directory unavailable.", nil)
	}

	resp := domain.InstalledGamesResponse{
		ROMSDir: s.romsDir,
		Games:   make([]domain.InstalledGameManifest, 0),
	}

	consoleEntries, err := os.ReadDir(s.romsDir)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return resp, nil
		}
		return domain.InstalledGamesResponse{}, fmt.Errorf("read ROMS dir: %w", err)
	}

	for _, cEntry := range consoleEntries {
		if !cEntry.IsDir() || strings.HasPrefix(cEntry.Name(), ".") {
			continue
		}
		consoleDir := filepath.Join(s.romsDir, cEntry.Name())
		gameEntries, err := os.ReadDir(consoleDir)
		if err != nil {
			continue
		}
		for _, gEntry := range gameEntries {
			if !gEntry.IsDir() || strings.HasPrefix(gEntry.Name(), ".") {
				continue
			}
			gameDir := filepath.Join(consoleDir, gEntry.Name())
			manifest, ok := readManifestFile(filepath.Join(gameDir, manifestFilename))
			if !ok {
				continue
			}
			manifest = s.hydrateManifest(ctx, gameDir, cEntry.Name(), gEntry.Name(), manifest)
			resp.Games = append(resp.Games, manifest)
		}
	}

	sort.Slice(resp.Games, func(i, j int) bool {
		return resp.Games[i].InstalledAt > resp.Games[j].InstalledAt
	})
	return resp, nil
}

// GetInstalled loads a single installed game's manifest by its directory code.
func (s *InstalledLibraryService) GetInstalled(ctx context.Context, code string) (domain.InstalledGameManifest, error) {
	consoleSeg, cleanCode, gameDir, manifest, err := s.findGameByCode(code)
	if err != nil {
		return domain.InstalledGameManifest{}, err
	}
	return s.hydrateManifest(ctx, gameDir, consoleSeg, cleanCode, manifest), nil
}

// FindInstalledGame locates an installed game directory and its manifest on disk without triggering remote enrichment.
func (s *InstalledLibraryService) FindInstalledGame(code string) (string, domain.InstalledGameManifest, error) {
	consoleSeg, cleanCode, gameDir, manifest, err := s.findGameByCode(code)
	if err != nil {
		return "", domain.InstalledGameManifest{}, err
	}
	manifest.Code = cleanCode
	if strings.TrimSpace(manifest.Console) == "" {
		manifest.Console = consoleSeg
	}
	manifest.InstallDir = gameDir
	return gameDir, manifest, nil
}

// SetActiveEmulationProfile persists the selected active emulation profile and engine into retrorb.json.
func (s *InstalledLibraryService) SetActiveEmulationProfile(
	ctx context.Context,
	code, engine, profileID string,
) (domain.InstalledGameManifest, error) {
	consoleSeg, cleanCode, gameDir, _, err := s.findGameByCode(code)
	if err != nil {
		return domain.InstalledGameManifest{}, err
	}
	var updated domain.InstalledGameManifest
	s.manifestMu.Lock()
	diskManifest, ok := readManifestFile(filepath.Join(gameDir, manifestFilename))
	if !ok {
		s.manifestMu.Unlock()
		return domain.InstalledGameManifest{}, domain.NotFound("Installed game not found.")
	}
	diskManifest.EmulationEngine = strings.TrimSpace(engine)
	diskManifest.ActiveEmulationProfile = strings.TrimSpace(profileID)
	diskManifest.UpdatedAt = time.Now().UTC().Format(time.RFC3339)
	if writeErr := writeManifestAtomic(gameDir, diskManifest); writeErr != nil {
		s.manifestMu.Unlock()
		return domain.InstalledGameManifest{}, fmt.Errorf("write retrorb.json: %w", writeErr)
	}
	updated = diskManifest
	s.manifestMu.Unlock()
	return s.hydrateManifest(ctx, gameDir, consoleSeg, cleanCode, updated), nil
}

// SaveInstalledAccent persists a validated hex accent color in retrorb.json and local cache.
func (s *InstalledLibraryService) SaveInstalledAccent(ctx context.Context, code, accentColor string) (domain.InstalledGameManifest, error) {
	normalized := normalizeHexColor(&accentColor)
	if normalized == nil {
		return domain.InstalledGameManifest{}, domain.BadRequest("Invalid accent color. Use #rrggbb format.")
	}
	consoleSeg, cleanCode, gameDir, _, err := s.findGameByCode(code)
	if err != nil {
		return domain.InstalledGameManifest{}, err
	}

	var updated domain.InstalledGameManifest
	s.manifestMu.Lock()
	diskManifest, ok := readManifestFile(filepath.Join(gameDir, manifestFilename))
	if !ok {
		s.manifestMu.Unlock()
		return domain.InstalledGameManifest{}, domain.NotFound("Installed game not found.")
	}
	diskManifest.Metadata.AccentColor = normalized
	diskManifest.UpdatedAt = time.Now().UTC().Format(time.RFC3339)
	if writeErr := writeManifestAtomic(gameDir, diskManifest); writeErr != nil {
		s.manifestMu.Unlock()
		return domain.InstalledGameManifest{}, fmt.Errorf("write retrorb.json: %w", writeErr)
	}
	updated = diskManifest
	s.manifestMu.Unlock()

	if s.localCache != nil && strings.TrimSpace(updated.Title) != "" {
		warmAccentCache(ctx, s.localCache, updated.Title, updated.Console, *normalized)
	}
	return s.hydrateManifest(ctx, gameDir, consoleSeg, cleanCode, updated), nil
}

func (s *InstalledLibraryService) findGameByCode(code string) (consoleSeg, cleanCode, gameDir string, manifest domain.InstalledGameManifest, err error) {
	if s.romsDir == "" {
		return "", "", "", domain.InstalledGameManifest{}, domain.ServiceUnavailable("ROMS directory unavailable.", nil)
	}
	cleanCode, ok := sanitizeDirSegment(code)
	if !ok {
		return "", "", "", domain.InstalledGameManifest{}, domain.BadRequest("Invalid game code.")
	}

	consoleEntries, readErr := os.ReadDir(s.romsDir)
	if readErr != nil {
		if errors.Is(readErr, os.ErrNotExist) {
			return "", "", "", domain.InstalledGameManifest{}, domain.NotFound("Installed game not found.")
		}
		return "", "", "", domain.InstalledGameManifest{}, fmt.Errorf("read ROMS dir: %w", readErr)
	}

	for _, cEntry := range consoleEntries {
		if !cEntry.IsDir() || strings.HasPrefix(cEntry.Name(), ".") {
			continue
		}
		dir := filepath.Join(s.romsDir, cEntry.Name(), cleanCode)
		if m, exists := readManifestFile(filepath.Join(dir, manifestFilename)); exists {
			return cEntry.Name(), cleanCode, dir, m, nil
		}
	}
	return "", "", "", domain.InstalledGameManifest{}, domain.NotFound("Installed game not found.")
}

// StartDownload starts an asynchronous backend download directly into ROMS/<Console>/<RO1>/ and persists retrorb.json.
func (s *InstalledLibraryService) StartDownload(
	ctx context.Context,
	req domain.RegisterInstalledRequest,
) (domain.ServerDownloadTask, error) {
	if s.downloads == nil {
		return domain.ServerDownloadTask{}, domain.ServiceUnavailable("Download service unavailable.", nil)
	}
	prep, err := s.PrepareInstall(context.Background(), domain.InstallPrepareRequest{
		Source:    req.Source,
		GameURL:   req.GameURL,
		FileIndex: req.FileIndex,
		Filename:  req.Filename,
		Console:   req.Console,
		Code:      &req.Code,
	})
	if err != nil {
		return domain.ServerDownloadTask{}, err
	}

	id := newTaskID()
	now := time.Now().UTC().Format(time.RFC3339)
	title := strings.TrimSpace(req.Title)
	if req.Game != nil && req.Game.Name != nil && strings.TrimSpace(*req.Game.Name) != "" {
		title = strings.TrimSpace(*req.Game.Name)
	}
	if title == "" {
		title = prep.Filename
	}

	icon := req.Icon
	if icon == nil && req.Game != nil && req.Game.Icon != nil {
		icon = req.Game.Icon
	}

	captchaKey := session.CaptchaAPIKeyFromContext(ctx)
	taskCtx, cancel := context.WithCancel(context.Background())
	if captchaKey != "" {
		taskCtx = session.WithCaptchaAPIKey(taskCtx, captchaKey)
	}

	partialPath := filepath.Join(prep.InstallDir, fmt.Sprintf(".%s.part", prep.Filename))
	statePath := filepath.Join(prep.InstallDir, fmt.Sprintf(".%s.retrorb-download.json", prep.Filename))

	codeCopy := prep.Code
	consoleCopy := prep.Console
	installDirCopy := prep.InstallDir

	task := &domain.ServerDownloadTask{
		ID:            id,
		Source:        strings.TrimSpace(req.Source),
		GameURL:       strings.TrimSpace(req.GameURL),
		FileIndex:     req.FileIndex,
		Title:         title,
		Icon:          icon,
		Filename:      prep.Filename,
		Size:          req.SizeLabel,
		Status:        "queued",
		ReceivedBytes: 0,
		TotalBytes:    nil,
		StartedAt:     now,
		CompletedAt:   nil,
		Destination:   nil,
		Error:         nil,
		Platform:      "web",
		RomCode:       &codeCopy,
		ConsoleName:   &consoleCopy,
		InstallDir:    &installDirCopy,
	}

	rec := retryDownloadRecord{
		prep:        prep,
		req:         req,
		captchaKey:  captchaKey,
		partialPath: partialPath,
		statePath:   statePath,
	}

	doneCh := make(chan struct{})
	s.mu.Lock()
	s.tasks[id] = task
	s.cancels[id] = cancel
	s.doneChs[id] = doneCh
	s.retryEntries[id] = rec
	snapshot := cloneServerTask(task)
	s.mu.Unlock()

	go s.runServerDownload(taskCtx, id, rec, doneCh)
	if s.logger != nil {
		s.logger.InfoContext(ctx, "queued server download", "category", "download", "task_id", id, "code", codeCopy, "console", consoleCopy, "title", title, "provider", snapshot.Source, "filename", snapshot.Filename)
	}
	return snapshot, nil
}

// PauseDownload suspends an active download while keeping its partial file and segment metadata on disk
// so the user can resume from the exact downloaded offsets later.
func (s *InstalledLibraryService) PauseDownload(id string) (domain.ServerDownloadTask, error) {
	s.mu.Lock()
	task, ok := s.tasks[id]
	cancel := s.cancels[id]
	if !ok {
		s.mu.Unlock()
		return domain.ServerDownloadTask{}, domain.NotFound("Download not found.")
	}
	if task.Status != "queued" && task.Status != "downloading" {
		s.mu.Unlock()
		return domain.ServerDownloadTask{}, domain.Conflict("Only active downloads can be paused.")
	}
	s.pausedIDs[id] = struct{}{}
	if cancel != nil {
		cancel()
	}
	delete(s.cancels, id)
	task.Status = "paused"
	task.Error = nil
	task.SpeedBytesPerSec = nil
	task.ActiveConnections = nil
	snapshot := cloneServerTask(task)
	s.mu.Unlock()
	if s.logger != nil {
		s.logger.Info("paused download", "category", "download", "task_id", id, "title", snapshot.Title)
	}
	return snapshot, nil
}

// ResumeDownload resumes a paused or failed backend download from any preserved segment state on disk.
func (s *InstalledLibraryService) ResumeDownload(ctx context.Context, id string) (domain.ServerDownloadTask, error) {
	if s.downloads == nil {
		return domain.ServerDownloadTask{}, domain.ServiceUnavailable("Download service unavailable.", nil)
	}
	s.mu.Lock()
	task, ok := s.tasks[id]
	_, hasRec := s.retryEntries[id]
	if !ok || !hasRec {
		s.mu.Unlock()
		return domain.ServerDownloadTask{}, domain.NotFound("Download not found.")
	}
	if task.Status != "paused" && task.Status != "failed" {
		s.mu.Unlock()
		return domain.ServerDownloadTask{}, domain.Conflict("Only paused or failed downloads can be resumed.")
	}
	prevDone := s.doneChs[id]
	s.mu.Unlock()

	// Ensure the prior download worker finished flushing state and closing .part before restarting.
	if prevDone != nil {
		timer := time.NewTimer(5 * time.Second)
		select {
		case <-prevDone:
			timer.Stop()
		case <-ctx.Done():
			timer.Stop()
			return domain.ServerDownloadTask{}, ctx.Err()
		case <-timer.C:
		}
	}

	s.mu.Lock()
	task, ok = s.tasks[id]
	rec, hasRec := s.retryEntries[id]
	if !ok || !hasRec {
		s.mu.Unlock()
		return domain.ServerDownloadTask{}, domain.NotFound("Download not found.")
	}
	if task.Status != "paused" && task.Status != "failed" {
		s.mu.Unlock()
		return domain.ServerDownloadTask{}, domain.Conflict("Only paused or failed downloads can be resumed.")
	}

	if freshKey := session.CaptchaAPIKeyFromContext(ctx); freshKey != "" {
		rec.captchaKey = freshKey
		s.retryEntries[id] = rec
	}

	taskCtx, cancel := context.WithCancel(context.Background())
	if rec.captchaKey != "" {
		taskCtx = session.WithCaptchaAPIKey(taskCtx, rec.captchaKey)
	}
	doneCh := make(chan struct{})
	delete(s.cancelledIDs, id)
	delete(s.pausedIDs, id)
	s.cancels[id] = cancel
	s.doneChs[id] = doneCh
	task.Status = "queued"
	task.Error = nil
	task.CompletedAt = nil
	task.SpeedBytesPerSec = nil
	task.ActiveConnections = nil
	snapshot := cloneServerTask(task)
	s.mu.Unlock()

	go s.runServerDownload(taskCtx, id, rec, doneCh)
	if s.logger != nil {
		s.logger.InfoContext(ctx, "resumed download", "category", "download", "task_id", id, "title", snapshot.Title)
	}
	return snapshot, nil
}

// RetryDownload resumes or retries a previously paused or failed server-side download.
func (s *InstalledLibraryService) RetryDownload(ctx context.Context, id string) (domain.ServerDownloadTask, error) {
	return s.ResumeDownload(ctx, id)
}

// ListDownloads returns active and recent server-side download tasks newest-first.
func (s *InstalledLibraryService) ListDownloads() []domain.ServerDownloadTask {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]domain.ServerDownloadTask, 0, len(s.tasks))
	for _, t := range s.tasks {
		out = append(out, cloneServerTask(t))
	}
	sort.Slice(out, func(i, j int) bool {
		return out[i].StartedAt > out[j].StartedAt
	})
	return out
}

// CancelDownload aborts a running server-side download and cleans up temporary part files.
func (s *InstalledLibraryService) CancelDownload(id string) (domain.ServerDownloadTask, error) {
	s.mu.Lock()
	task, ok := s.tasks[id]
	cancel := s.cancels[id]
	prevDone := s.doneChs[id]
	rec, hasRec := s.retryEntries[id]
	if !ok {
		s.mu.Unlock()
		return domain.ServerDownloadTask{}, domain.NotFound("Download not found.")
	}
	s.cancelledIDs[id] = struct{}{}
	delete(s.pausedIDs, id)
	if cancel != nil {
		cancel()
	}
	now := time.Now().UTC().Format(time.RFC3339)
	task.Status = "cancelled"
	task.CompletedAt = &now
	task.Error = nil
	snapshot := cloneServerTask(task)
	delete(s.tasks, id)
	delete(s.cancels, id)
	delete(s.doneChs, id)
	delete(s.retryEntries, id)
	s.mu.Unlock()

	if prevDone != nil {
		timer := time.NewTimer(2 * time.Second)
		select {
		case <-prevDone:
			timer.Stop()
		case <-timer.C:
		}
	}
	if hasRec {
		_ = os.Remove(rec.partialPath)
		_ = os.Remove(rec.statePath)
	}
	if s.logger != nil {
		s.logger.Info("cancelled download", "category", "download", "task_id", id, "title", snapshot.Title)
	}
	return snapshot, nil
}

func (s *InstalledLibraryService) isDownloadCancelled(id string) bool {
	s.mu.Lock()
	_, ok := s.cancelledIDs[id]
	s.mu.Unlock()
	return ok
}

func (s *InstalledLibraryService) isDownloadPaused(id string) bool {
	s.mu.Lock()
	_, ok := s.pausedIDs[id]
	s.mu.Unlock()
	return ok
}

func (s *InstalledLibraryService) runServerDownload(
	ctx context.Context,
	id string,
	rec retryDownloadRecord,
	doneCh chan struct{},
) {
	defer close(doneCh)
	prep := rec.prep
	req := rec.req
	s.updateTask(id, func(t *domain.ServerDownloadTask) {
		if t.Status == "paused" || t.Status == "cancelled" {
			return
		}
		t.Status = "downloading"
		t.Error = nil
	})
	if s.isDownloadPaused(id) || s.isDownloadCancelled(id) {
		return
	}

	if mkErr := os.MkdirAll(prep.InstallDir, 0o755); mkErr != nil {
		s.failTask(id, "Could not create destination directory.")
		return
	}

	if s.engine != nil {
		if resolver, ok := s.downloads.(ports.DownloadTargetResolver); ok {
			s.runEngineDownload(ctx, id, rec, resolver)
			return
		}
	}
	s.runLegacyStreamDownload(ctx, id, prep, req, rec.partialPath)
}

func (s *InstalledLibraryService) runEngineDownload(
	ctx context.Context,
	id string,
	rec retryDownloadRecord,
	resolver ports.DownloadTargetResolver,
) {
	prep := rec.prep
	req := rec.req
	expected := prep.Filename
	target, err := resolver.ResolveTarget(ctx, req.Source, req.GameURL, req.FileIndex, &expected)
	if err != nil {
		if s.isDownloadCancelled(id) || s.isDownloadPaused(id) {
			return
		}
		if ctx.Err() != nil {
			s.failTask(id, "Download paused or interrupted before completion.")
			return
		}
		_, msg := domain.StatusFromError(err, "Could not start download.")
		s.failTask(id, msg)
		return
	}

	initialFilename := netsec.SanitizeFilename(&target.Filename, prep.Filename)
	initialDestPath := filepath.Join(prep.InstallDir, initialFilename)

	res, dlErr := s.engine.Download(ctx, ports.DownloadEngineRequest{
		Target: target,
		ResolveFreshTarget: func(refreshCtx context.Context) (domain.ResolvedDownloadTarget, error) {
			return resolver.ResolveTarget(refreshCtx, req.Source, req.GameURL, req.FileIndex, &expected)
		},
		DestinationPath: initialDestPath,
		PartialPath:     rec.partialPath,
		StatePath:       rec.statePath,
		OnProgress: func(prog ports.DownloadProgress) {
			s.updateTask(id, func(t *domain.ServerDownloadTask) {
				if t.Status == "paused" || t.Status == "cancelled" {
					return
				}
				if prog.Filename != "" {
					t.Filename = prog.Filename
				}
				t.ReceivedBytes = prog.ReceivedBytes
				if prog.TotalBytes != nil {
					tot := *prog.TotalBytes
					t.TotalBytes = &tot
				}
				spd := prog.SpeedBytesPerSec
				conns := prog.ActiveConnections
				seg := prog.Segmented
				resumed := prog.Resumed
				t.SpeedBytesPerSec = &spd
				t.ActiveConnections = &conns
				t.Segmented = &seg
				t.Resumed = &resumed
			})
		},
	})
	if dlErr != nil {
		if s.isDownloadCancelled(id) {
			_ = os.Remove(rec.partialPath)
			_ = os.Remove(rec.statePath)
			return
		}
		if s.isDownloadPaused(id) {
			return
		}
		if ctx.Err() != nil {
			s.failTask(id, "Download interrupted before completion.")
			return
		}
		_, msg := domain.StatusFromError(dlErr, "Download interrupted before completion.")
		s.failTask(id, msg)
		return
	}

	finalFilename := netsec.SanitizeFilename(&res.Filename, initialFilename)
	finalPath := filepath.Join(prep.InstallDir, finalFilename)
	if finalPath != res.FinalPath && res.FinalPath != "" {
		if renameErr := os.Rename(res.FinalPath, finalPath); renameErr == nil {
			res.FinalPath = finalPath
		} else {
			finalPath = res.FinalPath
			finalFilename = filepath.Base(finalPath)
		}
	}

	s.finishServerDownload(id, prep, req, finalFilename, finalPath, res.TotalBytes, res.SHA256, res.Segmented, res.Resumed)
}

func (s *InstalledLibraryService) runLegacyStreamDownload(
	ctx context.Context,
	id string,
	prep domain.InstallPrepareResponse,
	req domain.RegisterInstalledRequest,
	partialPath string,
) {
	expected := prep.Filename
	stream, err := s.downloads.OpenDownload(ctx, req.Source, req.GameURL, req.FileIndex, &expected, "")
	if err != nil {
		if s.isDownloadCancelled(id) || s.isDownloadPaused(id) || ctx.Err() != nil {
			return
		}
		_, msg := domain.StatusFromError(err, "Could not start download.")
		s.failTask(id, msg)
		return
	}
	defer stream.Body.Close()

	finalFilename := netsec.SanitizeFilename(&stream.Filename, prep.Filename)
	finalPath := filepath.Join(prep.InstallDir, finalFilename)

	var totalPtr *int64
	if rawCL := strings.TrimSpace(stream.Headers.Get("Content-Length")); rawCL != "" {
		if parsedCL, parseErr := strconv.ParseInt(rawCL, 10, 64); parseErr == nil && parsedCL > 0 {
			totalPtr = &parsedCL
		}
	}
	s.updateTask(id, func(t *domain.ServerDownloadTask) {
		t.Filename = finalFilename
		t.TotalBytes = totalPtr
	})

	outFile, err := os.OpenFile(partialPath, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o644)
	if err != nil {
		s.failTask(id, "Could not create local file.")
		return
	}

	cleanupPartial := func() {
		_ = outFile.Close()
		_ = os.Remove(partialPath)
	}

	buf := make([]byte, 64*1024)
	var received int64
	lastEmit := time.Now()

	for {
		n, readErr := stream.Body.Read(buf)
		if n > 0 {
			if _, wErr := outFile.Write(buf[:n]); wErr != nil {
				cleanupPartial()
				s.failTask(id, "Failed to write file to disk.")
				return
			}
			received += int64(n)
			if time.Since(lastEmit) >= 120*time.Millisecond {
				cur := received
				s.updateTask(id, func(t *domain.ServerDownloadTask) {
					t.ReceivedBytes = cur
				})
				lastEmit = time.Now()
			}
		}
		if errors.Is(readErr, io.EOF) {
			break
		}
		if readErr != nil {
			cleanupPartial()
			if ctx.Err() != nil || s.isDownloadCancelled(id) {
				return
			}
			s.failTask(id, "Download interrupted before completion.")
			return
		}
	}

	if totalPtr != nil && received < *totalPtr {
		cleanupPartial()
		s.failTask(id, "Download finished incomplete.")
		return
	}
	if err := outFile.Close(); err != nil {
		_ = os.Remove(partialPath)
		s.failTask(id, "Failed to finalize downloaded file.")
		return
	}
	if err := os.Rename(partialPath, finalPath); err != nil {
		_ = os.Remove(partialPath)
		s.failTask(id, "Failed to move file to destination folder.")
		return
	}

	s.finishServerDownload(id, prep, req, finalFilename, finalPath, received, "", false, false)
}

func (s *InstalledLibraryService) finishServerDownload(
	id string,
	prep domain.InstallPrepareResponse,
	req domain.RegisterInstalledRequest,
	finalFilename, finalPath string,
	received int64,
	sha256Hex string,
	segmented, resumed bool,
) {
	regReq := req
	regReq.Code = prep.Code
	regReq.Console = &prep.Console
	regReq.Filename = finalFilename
	regReq.FilePath = finalPath
	regReq.SizeBytes = received
	if _, regErr := s.registerAndScan(context.Background(), regReq, id); regErr != nil {
		s.failTask(id, "File downloaded, but failed to register retrorb.json.")
		return
	}
	if s.logger != nil {
		s.logger.Info("server download completed", "category", "download", "task_id", id, "code", prep.Code, "console", prep.Console, "filename", finalFilename, "bytes", received, "segmented", segmented, "resumed", resumed)
	}

	if s.antivirus == nil {
		now := time.Now().UTC().Format(time.RFC3339)
		s.updateTask(id, func(t *domain.ServerDownloadTask) {
			t.Status = "completed"
			t.Filename = finalFilename
			t.ReceivedBytes = received
			t.CompletedAt = &now
			dest := finalPath
			dir := prep.InstallDir
			t.Destination = &dest
			t.InstallDir = &dir
			t.SpeedBytesPerSec = nil
			t.ActiveConnections = nil
			t.Segmented = &segmented
			t.Resumed = &resumed
			if sha256Hex != "" {
				shaCopy := sha256Hex
				t.SHA256 = &shaCopy
			}
			t.Error = nil
		})
		s.mu.Lock()
		delete(s.cancels, id)
		delete(s.retryEntries, id)
		s.mu.Unlock()
	} else {
		s.updateTask(id, func(t *domain.ServerDownloadTask) {
			t.Filename = finalFilename
			t.ReceivedBytes = received
			t.SpeedBytesPerSec = nil
			t.ActiveConnections = nil
			t.Segmented = &segmented
			t.Resumed = &resumed
			if sha256Hex != "" {
				shaCopy := sha256Hex
				t.SHA256 = &shaCopy
			}
		})
	}
}

func (s *InstalledLibraryService) applyAntivirusUpdate(installDir, code, taskID string, rep domain.AntivirusReport) {
	now := time.Now().UTC().Format(time.RFC3339)
	s.manifestMu.Lock()
	if m, ok := readManifestFile(filepath.Join(installDir, manifestFilename)); ok {
		repCopy := rep
		m.Antivirus = &repCopy
		m.UpdatedAt = now
		_ = writeManifestAtomic(installDir, m)
	}
	s.manifestMu.Unlock()

	isTerminal := rep.Status != domain.AVStatusPending && rep.Status != domain.AVStatusScanning
	s.mu.Lock()
	for _, t := range s.tasks {
		matchByID := taskID != "" && t.ID == taskID
		matchByCode := t.RomCode != nil && *t.RomCode == code
		if !matchByID && !matchByCode {
			continue
		}
		repCopy := rep
		t.Antivirus = &repCopy
		if rep.QuarantinedPath != nil && *rep.QuarantinedPath != "" && (rep.Status == domain.AVStatusQuarantined) {
			qp := *rep.QuarantinedPath
			t.Destination = &qp
		} else if rep.Status == domain.AVStatusAcceptedRisk && rep.OriginalPath != nil && *rep.OriginalPath != "" {
			op := *rep.OriginalPath
			t.Destination = &op
		}
		if matchByID && isTerminal {
			t.Status = "completed"
			if t.CompletedAt == nil {
				t.CompletedAt = &now
			}
		}
	}
	if taskID != "" && isTerminal {
		delete(s.cancels, taskID)
		delete(s.retryEntries, taskID)
	}
	s.mu.Unlock()
	if s.logger != nil && isTerminal {
		if rep.Status == domain.AVStatusQuarantined || rep.Status == domain.AVStatusError {
			s.logger.Error("antivirus scan flagged or failed", "category", "antivirus", "code", code, "task_id", taskID, "status", rep.Status, "engine", rep.Engine, "threat", rep.ThreatName)
		} else {
			s.logger.Info("antivirus scan completed", "category", "antivirus", "code", code, "task_id", taskID, "status", rep.Status, "engine", rep.Engine)
		}
	}
}

// RescanInstalled executes an immediate local antivirus scan on an installed game's primary file.
func (s *InstalledLibraryService) RescanInstalled(ctx context.Context, code string) (domain.InstalledGameManifest, error) {
	if s.antivirus == nil {
		return domain.InstalledGameManifest{}, domain.ServiceUnavailable("Antivirus service unavailable.", nil)
	}
	manifest, err := s.GetInstalled(ctx, code)
	if err != nil {
		return domain.InstalledGameManifest{}, err
	}

	targetPath := manifest.PrimaryFile
	if _, statErr := os.Stat(targetPath); os.IsNotExist(statErr) && manifest.Antivirus != nil && manifest.Antivirus.QuarantinedPath != nil {
		targetPath = *manifest.Antivirus.QuarantinedPath
	}

	rep, scanErr := s.antivirus.ScanNow(ctx, targetPath, manifest.Code)
	s.applyAntivirusUpdate(manifest.InstallDir, manifest.Code, "", rep)
	if scanErr != nil {
		return s.GetInstalled(ctx, manifest.Code)
	}
	return s.GetInstalled(ctx, manifest.Code)
}

// KeepRiskyInstalled restores a quarantined file back to its ROMS folder after explicit user risk acceptance.
func (s *InstalledLibraryService) KeepRiskyInstalled(ctx context.Context, code string, acceptRisk bool) (domain.InstalledGameManifest, error) {
	if !acceptRisk {
		return domain.InstalledGameManifest{}, domain.BadRequest("Risk acceptance is required to keep this file.")
	}
	manifest, err := s.GetInstalled(ctx, code)
	if err != nil {
		return domain.InstalledGameManifest{}, err
	}

	if manifest.Antivirus != nil && manifest.Antivirus.QuarantineID != nil && *manifest.Antivirus.QuarantineID != "" && s.antivirus != nil {
		if restoreErr := s.antivirus.RestoreQuarantined(*manifest.Antivirus.QuarantineID, manifest.PrimaryFile, s.romsDir); restoreErr != nil {
			return domain.InstalledGameManifest{}, fmt.Errorf("restore risky file: %w", restoreErr)
		}
	}

	now := time.Now().UTC().Format(time.RFC3339)
	s.manifestMu.Lock()
	cur, ok := readManifestFile(filepath.Join(manifest.InstallDir, manifestFilename))
	if !ok {
		cur = manifest
	}
	if cur.Antivirus == nil {
		cur.Antivirus = &domain.AntivirusReport{}
	}
	repCopy := *cur.Antivirus
	repCopy.Status = domain.AVStatusAcceptedRisk
	repCopy.QuarantineID = nil
	repCopy.QuarantinedPath = nil
	orig := cur.PrimaryFile
	repCopy.OriginalPath = &orig
	cur.Antivirus = &repCopy
	cur.UpdatedAt = now
	writeErr := writeManifestAtomic(cur.InstallDir, cur)
	s.manifestMu.Unlock()
	if writeErr != nil {
		return domain.InstalledGameManifest{}, writeErr
	}
	s.applyAntivirusUpdate(cur.InstallDir, cur.Code, "", repCopy)
	return cur, nil
}

// DiscardQuarantinedInstalled permanently deletes a quarantined or unwanted game and removes its ROMS directory.
func (s *InstalledLibraryService) DiscardQuarantinedInstalled(ctx context.Context, code string) error {
	manifest, err := s.GetInstalled(ctx, code)
	if err != nil {
		return err
	}
	if manifest.Antivirus != nil && manifest.Antivirus.QuarantineID != nil && *manifest.Antivirus.QuarantineID != "" && s.antivirus != nil {
		_ = s.antivirus.DeleteQuarantined(*manifest.Antivirus.QuarantineID)
	}
	if isSubpath(s.romsDir, manifest.InstallDir) {
		if rmErr := os.RemoveAll(manifest.InstallDir); rmErr != nil {
			return fmt.Errorf("remove installed dir: %w", rmErr)
		}
	}
	return nil
}

// UninstallInstalled removes an installed game directory (and any quarantined artifact) from disk,
// and cleans up its parent console directory if it is now empty.
func (s *InstalledLibraryService) UninstallInstalled(ctx context.Context, code string) error {
	return s.UninstallInstalledWithOptions(ctx, code, false)
}

// UninstallInstalledWithOptions removes an installed game directory and optionally preserves
// per-profile saves, save states, configs, and retroarch.json manifests under preserveSavesDir.
func (s *InstalledLibraryService) UninstallInstalledWithOptions(ctx context.Context, code string, preserveSaves bool) error {
	manifest, err := s.GetInstalled(ctx, code)
	if err != nil {
		return err
	}
	if preserveSaves {
		if backupErr := s.backupGameProfilesBeforeUninstall(manifest); backupErr != nil {
			return backupErr
		}
	}
	if err := s.DiscardQuarantinedInstalled(ctx, code); err != nil {
		return err
	}
	parentDir := filepath.Dir(manifest.InstallDir)
	if isSubpath(s.romsDir, parentDir) && filepath.Clean(parentDir) != filepath.Clean(s.romsDir) {
		_ = os.Remove(parentDir)
	}
	if s.logger != nil {
		s.logger.InfoContext(ctx, "uninstalled game", "category", "library", "code", code, "title", manifest.Title, "console", manifest.Console, "preserve_saves", preserveSaves)
	}
	return nil
}

func (s *InstalledLibraryService) backupGameProfilesBeforeUninstall(manifest domain.InstalledGameManifest) error {
	baseRoot := s.preserveSavesDir
	if baseRoot == "" {
		baseRoot = filepath.Join(filepath.Dir(s.romsDir), "emulators", "retroarch", "preserved-saves")
	}
	entries, err := os.ReadDir(manifest.InstallDir)
	if err != nil {
		return fmt.Errorf("read game dir for save preservation: %w", err)
	}
	consoleSeg, okC := sanitizeDirSegment(manifest.Console)
	if !okC || consoleSeg == "" {
		consoleSeg = fallbackConsoleName
	}
	codeSeg, okK := sanitizeDirSegment(manifest.Code)
	if !okK || codeSeg == "" {
		codeSeg = "game"
	}
	destRoot := filepath.Join(baseRoot, consoleSeg, codeSeg)
	for _, entry := range entries {
		if !entry.IsDir() || strings.HasPrefix(entry.Name(), ".") {
			continue
		}
		profileDir := filepath.Join(manifest.InstallDir, entry.Name())
		if _, statErr := os.Stat(filepath.Join(profileDir, "retroarch.json")); statErr != nil {
			continue
		}
		targetProfileDir := filepath.Join(destRoot, entry.Name())
		if copyErr := copyDirTreeSimple(profileDir, targetProfileDir); copyErr != nil {
			return fmt.Errorf("preserve saves for %s: %w", entry.Name(), copyErr)
		}
	}
	return nil
}

func copyDirTreeSimple(srcDir, dstDir string) error {
	return filepath.WalkDir(srcDir, func(path string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.Type()&os.ModeSymlink != 0 {
			return fmt.Errorf("symbolic links are not allowed while preserving saves: %s", path)
		}
		rel, err := filepath.Rel(srcDir, path)
		if err != nil {
			return err
		}
		target := filepath.Join(dstDir, rel)
		if d.IsDir() {
			return os.MkdirAll(target, 0o755)
		}
		if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
			return err
		}
		in, err := os.Open(path)
		if err != nil {
			return err
		}
		defer in.Close()
		out, err := os.OpenFile(target, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o644)
		if err != nil {
			return err
		}
		if _, err := io.Copy(out, in); err != nil {
			_ = out.Close()
			return err
		}
		return out.Close()
	})
}

// OpenInstalledFolder opens the installed game's folder (or selects its primary file where supported)
// in the host operating system's file manager, returning the validated folder path.
func (s *InstalledLibraryService) OpenInstalledFolder(ctx context.Context, code string) (string, error) {
	manifest, err := s.GetInstalled(ctx, code)
	if err != nil {
		return "", err
	}
	if !isSubpath(s.romsDir, manifest.InstallDir) {
		return "", domain.BadRequest("Invalid installation path.")
	}
	info, statErr := os.Stat(manifest.InstallDir)
	if statErr != nil || !info.IsDir() {
		return "", domain.NotFound("Game folder not found on disk.")
	}

	primaryFile := ""
	if manifest.PrimaryFile != "" && isSubpath(s.romsDir, manifest.PrimaryFile) {
		if fInfo, err := os.Stat(manifest.PrimaryFile); err == nil && !fInfo.IsDir() {
			primaryFile = manifest.PrimaryFile
		}
	}

	if err := openPathInOSFileManager(manifest.InstallDir, primaryFile); err != nil {
		return "", fmt.Errorf("open installed folder: %w", err)
	}
	return manifest.InstallDir, nil
}

func openPathInOSFileManager(installDir, primaryFile string) error {
	var cmd *exec.Cmd
	switch runtime.GOOS {
	case "darwin":
		if primaryFile != "" {
			cmd = exec.Command("open", "-R", primaryFile)
		} else {
			cmd = exec.Command("open", installDir)
		}
	case "windows":
		if primaryFile != "" {
			cmd = exec.Command("explorer.exe", "/select,"+primaryFile)
		} else {
			cmd = exec.Command("explorer.exe", installDir)
		}
	default:
		cmd = exec.Command("xdg-open", installDir)
	}
	return cmd.Start()
}

func (s *InstalledLibraryService) updateTask(id string, fn func(*domain.ServerDownloadTask)) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if t, ok := s.tasks[id]; ok {
		fn(t)
	}
}

func (s *InstalledLibraryService) failTask(id, msg string) {
	now := time.Now().UTC().Format(time.RFC3339)
	var title, source string
	s.mu.Lock()
	if t, ok := s.tasks[id]; ok {
		t.Status = "failed"
		t.CompletedAt = &now
		m := msg
		t.Error = &m
		title = t.Title
		source = t.Source
	}
	delete(s.cancels, id)
	s.mu.Unlock()
	if s.logger != nil {
		s.logger.Error("server download failed", "category", "download", "task_id", id, "title", title, "provider", source, "error", msg)
	}
}

func (s *InstalledLibraryService) resolveCanonicalConsole(raw string) string {
	trimmed := strings.TrimSpace(raw)
	if trimmed != "" && s.catalogRepo != nil {
		if entry, err := s.catalogRepo.ResolveConsole(trimmed); err == nil && strings.TrimSpace(entry.Name) != "" {
			if seg, ok := sanitizeDirSegment(entry.Name); ok {
				return seg
			}
		}
	}
	if seg, ok := sanitizeDirSegment(trimmed); ok {
		return seg
	}
	return fallbackConsoleName
}

func (s *InstalledLibraryService) resolveCode(source, gameURL string, fileIndex int, filename, requestedCode string) (string, error) {
	if source != "" && gameURL != "" && fileIndex >= 0 {
		if encoded, err := romcode.Encode(source, gameURL, fileIndex, filename); err == nil && encoded != "" {
			if seg, ok := sanitizeDirSegment(encoded); ok {
				return seg, nil
			}
		}
	}
	if seg, ok := sanitizeDirSegment(requestedCode); ok && (strings.HasPrefix(seg, romcode.Prefix) || strings.HasPrefix(seg, romcode.PrefixV2)) {
		return seg, nil
	}
	sum := sha256.Sum256([]byte(fmt.Sprintf("%s\x00%s\x00%d\x00%s", source, gameURL, fileIndex, filename)))
	return romcode.Prefix + base64.RawURLEncoding.EncodeToString(sum[:12]), nil
}

func (s *InstalledLibraryService) installPaths(consoleSeg, codeSeg string) (string, string, error) {
	if _, ok := sanitizeDirSegment(consoleSeg); !ok {
		return "", "", domain.BadRequest("Invalid console name.")
	}
	if _, ok := sanitizeDirSegment(codeSeg); !ok {
		return "", "", domain.BadRequest("Invalid ROM code.")
	}
	installDir := filepath.Join(s.romsDir, consoleSeg, codeSeg)
	if !isSubpath(s.romsDir, installDir) {
		return "", "", domain.BadRequest("Invalid installation path.")
	}
	return installDir, filepath.Join(consoleSeg, codeSeg), nil
}

func (s *InstalledLibraryService) mergeImageRefs(
	ctx context.Context,
	game *domain.GameDetails,
	fallbackIcon *string,
	existing domain.InstalledImages,
) domain.InstalledImages {
	out := existing
	var rawIcon, rawOriginalIcon, rawBox3D, rawBg, rawLogo *string
	if game != nil {
		rawIcon = game.Icon
		rawOriginalIcon = game.OriginalIcon
		rawBox3D = game.Box3D
		rawBg = game.Background
		rawLogo = game.ClearLogo
	}
	if rawIcon == nil || strings.TrimSpace(*rawIcon) == "" {
		rawIcon = fallbackIcon
	}
	var chosenOriginal *string
	for _, candidate := range []*string{rawOriginalIcon, rawIcon, fallbackIcon} {
		if candidate == nil {
			continue
		}
		trimmed := strings.TrimSpace(*candidate)
		if trimmed == "" || isLaunchBoxImageURL(trimmed) {
			continue
		}
		val := trimmed
		chosenOriginal = &val
		break
	}

	if ref := s.makeImageRef(ctx, rawIcon, 360); ref != nil {
		out.Icon = ref
	} else if out.Icon != nil {
		out.Icon = s.refreshImageRef(ctx, out.Icon)
	}
	if ref := s.makeImageRef(ctx, chosenOriginal, 360); ref != nil {
		out.OriginalIcon = ref
	} else if out.OriginalIcon != nil {
		out.OriginalIcon = s.refreshImageRef(ctx, out.OriginalIcon)
	}
	if ref := s.makeImageRef(ctx, rawBox3D, 720); ref != nil {
		out.Box3D = ref
	} else if out.Box3D != nil {
		out.Box3D = s.refreshImageRef(ctx, out.Box3D)
	}
	if ref := s.makeImageRef(ctx, rawBg, 1280); ref != nil {
		out.Background = ref
	} else if out.Background != nil {
		out.Background = s.refreshImageRef(ctx, out.Background)
	}
	if ref := s.makeImageRef(ctx, rawLogo, 720); ref != nil {
		out.ClearLogo = ref
	} else if out.ClearLogo != nil {
		out.ClearLogo = s.refreshImageRef(ctx, out.ClearLogo)
	}

	if game != nil && len(game.Screenshots) > 0 {
		shots := make([]domain.InstalledImageRef, 0, len(game.Screenshots))
		seen := make(map[string]struct{}, len(game.Screenshots))
		for _, raw := range game.Screenshots {
			u := raw
			if ref := s.makeImageRef(ctx, &u, 720); ref != nil {
				if _, dup := seen[ref.URL]; dup {
					continue
				}
				seen[ref.URL] = struct{}{}
				shots = append(shots, *ref)
			}
		}
		if len(shots) > 0 {
			out.Screenshots = shots
		}
	} else if len(out.Screenshots) > 0 {
		for i := range out.Screenshots {
			ref := s.refreshImageRef(ctx, &out.Screenshots[i])
			out.Screenshots[i] = *ref
		}
	}
	return out
}

func (s *InstalledLibraryService) makeImageRef(ctx context.Context, raw *string, width int) *domain.InstalledImageRef {
	if raw == nil {
		return nil
	}
	normalized, cacheKey, _, err := normalizeImageTarget(*raw, width)
	if err != nil {
		return nil
	}
	ref := &domain.InstalledImageRef{
		URL:      normalized,
		CacheKey: cacheKey,
	}
	if s.localCache != nil {
		if path, ct, ok := s.localCache.GetThumb(ctx, cacheKey); ok {
			ref.CachePath = &path
			if ct != "" {
				ref.ContentType = &ct
			}
		}
	}
	return ref
}

func (s *InstalledLibraryService) refreshImageRef(ctx context.Context, existing *domain.InstalledImageRef) *domain.InstalledImageRef {
	if existing == nil {
		return nil
	}
	copyRef := *existing
	if s.localCache != nil && copyRef.CacheKey != "" && (copyRef.CachePath == nil || *copyRef.CachePath == "") {
		if path, ct, ok := s.localCache.GetThumb(ctx, copyRef.CacheKey); ok {
			copyRef.CachePath = &path
			if ct != "" {
				copyRef.ContentType = &ct
			}
		}
	}
	return &copyRef
}

func (s *InstalledLibraryService) hydrateManifest(
	ctx context.Context,
	gameDir, consoleSeg, codeSeg string,
	m domain.InstalledGameManifest,
) domain.InstalledGameManifest {
	if m.Code == "" {
		m.Code = codeSeg
	}
	if m.Console == "" {
		m.Console = consoleSeg
	}

	needsLaunchBoxBackfill := s.enricher != nil &&
		s.enricher.IsReady() &&
		(m.Metadata.LaunchBoxID == nil || (m.Images.Box3D == nil && m.Images.ClearLogo == nil && m.Images.Background == nil))
	if needsLaunchBoxBackfill && m.Code != "" {
		if _, seen := s.enrichAttempted.LoadOrStore(m.Code, struct{}{}); !seen {
			seed := manifestToGameDetailsSeed(m)
			var existingIcon *string
			if m.Images.Icon != nil && strings.TrimSpace(m.Images.Icon.URL) != "" {
				u := strings.TrimSpace(m.Images.Icon.URL)
				existingIcon = &u
			}
			var lbID int64
			if m.Metadata.LaunchBoxID != nil {
				lbID = *m.Metadata.LaunchBoxID
			}
			hint := ports.GameLookupHint{
				Title:       strings.TrimSpace(m.Title),
				Platform:    strings.TrimSpace(m.Console),
				LaunchBoxID: lbID,
			}
			enriched := s.enricher.EnrichGameDetails(ctx, seed, hint)
			if enriched.LaunchBoxID != nil && *enriched.LaunchBoxID > 0 {
				enrichedMeta := buildInstalledMetadata(domain.RegisterInstalledRequest{
					Title: m.Title,
					Game:  &enriched,
				}, m.Metadata)
				enrichedImages := s.mergeImageRefs(ctx, &enriched, existingIcon, m.Images)
				s.manifestMu.Lock()
				if diskManifest, ok := readManifestFile(filepath.Join(gameDir, manifestFilename)); ok {
					diskManifest.Metadata = enrichedMeta
					diskManifest.Images = enrichedImages
					diskManifest.UpdatedAt = time.Now().UTC().Format(time.RFC3339)
					_ = writeManifestAtomic(gameDir, diskManifest)
					m = diskManifest
				} else {
					m.Metadata = enrichedMeta
					m.Images = enrichedImages
				}
				s.manifestMu.Unlock()
			}
		}
	}

	m.InstallDir = gameDir
	if m.Code == "" {
		m.Code = codeSeg
	}
	if m.Console == "" {
		m.Console = consoleSeg
	}
	m = s.syncManifestAIDescription(ctx, gameDir, m)
	m = s.syncManifestAccentColor(ctx, gameDir, m)
	if m.Images.Icon != nil {
		m.Images.Icon = s.refreshImageRef(ctx, m.Images.Icon)
	}
	if m.Images.OriginalIcon != nil {
		m.Images.OriginalIcon = s.refreshImageRef(ctx, m.Images.OriginalIcon)
	}
	if m.Images.Box3D != nil {
		m.Images.Box3D = s.refreshImageRef(ctx, m.Images.Box3D)
	}
	if m.Images.Background != nil {
		m.Images.Background = s.refreshImageRef(ctx, m.Images.Background)
	}
	if m.Images.ClearLogo != nil {
		m.Images.ClearLogo = s.refreshImageRef(ctx, m.Images.ClearLogo)
	}
	for i := range m.Images.Screenshots {
		ref := s.refreshImageRef(ctx, &m.Images.Screenshots[i])
		m.Images.Screenshots[i] = *ref
	}
	return m
}

func buildInstalledMetadata(req domain.RegisterInstalledRequest, prev domain.InstalledMetadata) domain.InstalledMetadata {
	meta := prev
	if req.SizeLabel != nil && strings.TrimSpace(*req.SizeLabel) != "" {
		meta.Size = req.SizeLabel
	}
	if req.Downloads != nil {
		meta.Downloads = req.Downloads
	}
	if req.Game == nil {
		if meta.Name == nil && strings.TrimSpace(req.Title) != "" {
			t := strings.TrimSpace(req.Title)
			meta.Name = &t
		}
		return meta
	}
	g := req.Game
	if g.Name != nil && strings.TrimSpace(*g.Name) != "" {
		meta.Name = g.Name
	}
	if g.Description != nil && strings.TrimSpace(*g.Description) != "" {
		meta.Description = g.Description
	}
	if g.AIDescription != nil && strings.TrimSpace(*g.AIDescription) != "" {
		aiDesc := strings.TrimSpace(*g.AIDescription)
		meta.AIDescription = &aiDesc
	}
	if g.AIModel != nil && strings.TrimSpace(*g.AIModel) != "" {
		aiModel := strings.TrimSpace(*g.AIModel)
		meta.AIModel = &aiModel
	}
	if accent := normalizeHexColor(g.AccentColor); accent != nil {
		meta.AccentColor = accent
	}
	if g.ReleaseDate != nil && strings.TrimSpace(*g.ReleaseDate) != "" {
		meta.ReleaseDate = g.ReleaseDate
	}
	if g.ReviewsCount != nil {
		meta.ReviewsCount = g.ReviewsCount
	}
	if g.StarsRate != nil {
		meta.StarsRate = g.StarsRate
	}
	if g.Publisher != nil && strings.TrimSpace(*g.Publisher) != "" {
		meta.Publisher = g.Publisher
	}
	if g.Developer != nil && strings.TrimSpace(*g.Developer) != "" {
		meta.Developer = g.Developer
	}
	if len(g.Genres) > 0 {
		meta.Genres = append([]string(nil), g.Genres...)
	}
	if g.ESRB != nil && strings.TrimSpace(*g.ESRB) != "" {
		meta.ESRB = g.ESRB
	}
	if g.MaxPlayers != nil {
		meta.MaxPlayers = g.MaxPlayers
	}
	if g.Cooperative != nil {
		meta.Cooperative = g.Cooperative
	}
	if len(g.Regions) > 0 {
		meta.Regions = append([]string(nil), g.Regions...)
	}
	if g.LaunchBoxID != nil {
		meta.LaunchBoxID = g.LaunchBoxID
	}
	if g.MetadataSource != nil && strings.TrimSpace(*g.MetadataSource) != "" {
		meta.MetadataSource = g.MetadataSource
	}
	return meta
}

func mergeInstalledFiles(existing []domain.InstalledFile, incoming domain.InstalledFile) []domain.InstalledFile {
	out := make([]domain.InstalledFile, 0, len(existing)+1)
	replaced := false
	for _, f := range existing {
		if f.Filename == incoming.Filename || f.Path == incoming.Path {
			out = append(out, incoming)
			replaced = true
		} else {
			out = append(out, f)
		}
	}
	if !replaced {
		out = append(out, incoming)
	}
	return out
}

func readManifestFile(path string) (domain.InstalledGameManifest, bool) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return domain.InstalledGameManifest{}, false
	}
	var m domain.InstalledGameManifest
	if err := json.Unmarshal(raw, &m); err != nil || strings.TrimSpace(m.Code) == "" {
		return domain.InstalledGameManifest{}, false
	}
	return m, true
}

func writeManifestAtomic(dir string, manifest domain.InstalledGameManifest) error {
	encoded, err := json.MarshalIndent(manifest, "", "  ")
	if err != nil {
		return err
	}
	encoded = append(encoded, '\n')
	tmpPath := filepath.Join(dir, manifestFilename+".tmp")
	if err := os.WriteFile(tmpPath, encoded, 0o644); err != nil {
		return err
	}
	return os.Rename(tmpPath, filepath.Join(dir, manifestFilename))
}

func isLaunchBoxImageURL(raw string) bool {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil {
		return false
	}
	return strings.EqualFold(u.Hostname(), "images.launchbox-app.com")
}

func (s *InstalledLibraryService) enrichDetailsIfMissing(
	ctx context.Context,
	game *domain.GameDetails,
	title, console string,
	fallbackIcon *string,
) *domain.GameDetails {
	if s.enricher == nil || !s.enricher.IsReady() {
		return game
	}
	needsEnrich := game == nil ||
		game.LaunchBoxID == nil ||
		(game.Box3D == nil && game.ClearLogo == nil && game.Background == nil)
	if !needsEnrich {
		return game
	}
	var seed domain.GameDetails
	if game != nil {
		seed = *game
	}
	if seed.Icon == nil && fallbackIcon != nil {
		iconCopy := strings.TrimSpace(*fallbackIcon)
		if iconCopy != "" {
			seed.Icon = &iconCopy
		}
	}
	hint := ports.GameLookupHint{
		Platform: strings.TrimSpace(console),
	}
	if seed.LaunchBoxID != nil && *seed.LaunchBoxID > 0 {
		hint.LaunchBoxID = *seed.LaunchBoxID
	}
	if seed.Name != nil && strings.TrimSpace(*seed.Name) != "" {
		hint.Title = strings.TrimSpace(*seed.Name)
	} else {
		hint.Title = strings.TrimSpace(title)
	}
	if hint.LaunchBoxID <= 0 && hint.Title == "" {
		return game
	}
	enriched := s.enricher.EnrichGameDetails(ctx, seed, hint)
	return &enriched
}

func manifestToGameDetailsSeed(m domain.InstalledGameManifest) domain.GameDetails {
	d := domain.GameDetails{
		Name:           m.Metadata.Name,
		Description:    m.Metadata.Description,
		ReleaseDate:    m.Metadata.ReleaseDate,
		ReviewsCount:   m.Metadata.ReviewsCount,
		StarsRate:      m.Metadata.StarsRate,
		Publisher:      m.Metadata.Publisher,
		Regions:        append([]string(nil), m.Metadata.Regions...),
		Developer:      m.Metadata.Developer,
		Genres:         append([]string(nil), m.Metadata.Genres...),
		ESRB:           m.Metadata.ESRB,
		MaxPlayers:     m.Metadata.MaxPlayers,
		Cooperative:    m.Metadata.Cooperative,
		LaunchBoxID:    m.Metadata.LaunchBoxID,
		MetadataSource: m.Metadata.MetadataSource,
	}
	if m.Images.Icon != nil && strings.TrimSpace(m.Images.Icon.URL) != "" {
		u := strings.TrimSpace(m.Images.Icon.URL)
		d.Icon = &u
	}
	if m.Images.OriginalIcon != nil && strings.TrimSpace(m.Images.OriginalIcon.URL) != "" {
		u := strings.TrimSpace(m.Images.OriginalIcon.URL)
		d.OriginalIcon = &u
	}
	return d
}

func warmAIDescCache(ctx context.Context, localCache ports.LocalCache, title, consoleName, description string, model *string) {
	if localCache == nil {
		return
	}
	trimmedDesc := strings.TrimSpace(description)
	if trimmedDesc == "" || strings.TrimSpace(title) == "" {
		return
	}
	modelName := ""
	if model != nil {
		modelName = strings.TrimSpace(*model)
	}
	payload := domain.DescribeResponse{
		Available:   true,
		Description: &trimmedDesc,
		Model:       modelName,
	}
	fallbackKey := aiCacheKey(nil, title, &consoleName)
	localCache.SetJSON(ctx, "ai_desc", fallbackKey, payload, aiCacheTTL)
	if modelName != "" {
		modelKey := aiCacheKey(&modelName, title, &consoleName)
		if modelKey != fallbackKey {
			localCache.SetJSON(ctx, "ai_desc", modelKey, payload, aiCacheTTL)
		}
	}
}

func (s *InstalledLibraryService) syncManifestAIDescription(
	ctx context.Context,
	gameDir string,
	m domain.InstalledGameManifest,
) domain.InstalledGameManifest {
	if s.localCache == nil || strings.TrimSpace(m.Title) == "" {
		return m
	}
	consoleName := m.Console
	fallbackKey := aiCacheKey(nil, m.Title, &consoleName)
	var cached domain.DescribeResponse
	if s.localCache.GetJSON(ctx, "ai_desc", fallbackKey, &cached) && cached.Available && cached.Description != nil {
		newDesc := strings.TrimSpace(*cached.Description)
		newModel := strings.TrimSpace(cached.Model)
		curDesc := ""
		if m.Metadata.AIDescription != nil {
			curDesc = strings.TrimSpace(*m.Metadata.AIDescription)
		}
		curModel := ""
		if m.Metadata.AIModel != nil {
			curModel = strings.TrimSpace(*m.Metadata.AIModel)
		}
		if newDesc != "" && (newDesc != curDesc || (newModel != "" && newModel != curModel)) {
			s.manifestMu.Lock()
			if diskManifest, ok := readManifestFile(filepath.Join(gameDir, manifestFilename)); ok {
				diskManifest.Metadata.AIDescription = &newDesc
				if newModel != "" {
					diskManifest.Metadata.AIModel = &newModel
				}
				diskManifest.UpdatedAt = time.Now().UTC().Format(time.RFC3339)
				_ = writeManifestAtomic(gameDir, diskManifest)
				m = diskManifest
			} else {
				m.Metadata.AIDescription = &newDesc
				if newModel != "" {
					m.Metadata.AIModel = &newModel
				}
			}
			s.manifestMu.Unlock()
		}
		return m
	}

	if m.Metadata.AIDescription != nil && strings.TrimSpace(*m.Metadata.AIDescription) != "" {
		warmAIDescCache(ctx, s.localCache, m.Title, consoleName, *m.Metadata.AIDescription, m.Metadata.AIModel)
	}
	return m
}

func normalizeHexColor(raw *string) *string {
	if raw == nil {
		return nil
	}
	trimmed := strings.TrimSpace(*raw)
	if len(trimmed) != 7 || trimmed[0] != '#' {
		return nil
	}
	for i := 1; i < 7; i++ {
		c := trimmed[i]
		isHex := (c >= '0' && c <= '9') || (c >= 'a' && c <= 'f') || (c >= 'A' && c <= 'F')
		if !isHex {
			return nil
		}
	}
	lower := strings.ToLower(trimmed)
	return &lower
}

func accentCacheKey(title, consoleName string) string {
	return "accent|" + strings.ToLower(strings.TrimSpace(title)) + "|" + strings.ToLower(strings.TrimSpace(consoleName))
}

func warmAccentCache(ctx context.Context, localCache ports.LocalCache, title, consoleName, hexColor string) {
	if localCache == nil || strings.TrimSpace(title) == "" {
		return
	}
	normalized := normalizeHexColor(&hexColor)
	if normalized == nil {
		return
	}
	localCache.SetJSON(ctx, "game_meta", accentCacheKey(title, consoleName), *normalized, aiCacheTTL)
}

func readAccentCache(ctx context.Context, localCache ports.LocalCache, title, consoleName string) (string, bool) {
	if localCache == nil || strings.TrimSpace(title) == "" {
		return "", false
	}
	var cached string
	if !localCache.GetJSON(ctx, "game_meta", accentCacheKey(title, consoleName), &cached) {
		return "", false
	}
	normalized := normalizeHexColor(&cached)
	if normalized == nil {
		return "", false
	}
	return *normalized, true
}

func (s *InstalledLibraryService) syncManifestAccentColor(
	ctx context.Context,
	gameDir string,
	m domain.InstalledGameManifest,
) domain.InstalledGameManifest {
	if s.localCache == nil || strings.TrimSpace(m.Title) == "" {
		return m
	}
	if cur := normalizeHexColor(m.Metadata.AccentColor); cur != nil {
		warmAccentCache(ctx, s.localCache, m.Title, m.Console, *cur)
		return m
	}
	cachedHex, ok := readAccentCache(ctx, s.localCache, m.Title, m.Console)
	if !ok {
		return m
	}
	s.manifestMu.Lock()
	if diskManifest, exists := readManifestFile(filepath.Join(gameDir, manifestFilename)); exists {
		if normalizeHexColor(diskManifest.Metadata.AccentColor) == nil {
			diskManifest.Metadata.AccentColor = &cachedHex
			diskManifest.UpdatedAt = time.Now().UTC().Format(time.RFC3339)
			_ = writeManifestAtomic(gameDir, diskManifest)
		}
		m = diskManifest
	} else {
		m.Metadata.AccentColor = &cachedHex
	}
	s.manifestMu.Unlock()
	return m
}

func sanitizeDirSegment(value string) (string, bool) {
	trimmed := strings.TrimSpace(value)
	if trimmed == "" {
		return "", false
	}
	var b strings.Builder
	b.Grow(len(trimmed))
	for _, r := range trimmed {
		if r < 32 || r == 127 {
			continue
		}
		switch r {
		case '<', '>', ':', '"', '/', '\\', '|', '?', '*':
			b.WriteByte('_')
		default:
			b.WriteRune(r)
		}
	}
	cleaned := strings.Trim(b.String(), " .")
	if cleaned == "" || cleaned == "." || cleaned == ".." || len(cleaned) > 180 {
		return "", false
	}
	return cleaned, true
}

func isSubpath(root, target string) bool {
	rel, err := filepath.Rel(root, target)
	if err != nil {
		return false
	}
	return rel != "." && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
}

func cloneServerTask(t *domain.ServerDownloadTask) domain.ServerDownloadTask {
	c := *t
	return c
}

func newTaskID() string {
	var b [12]byte
	if _, err := rand.Read(b[:]); err != nil {
		return strconv.FormatInt(time.Now().UnixNano(), 36)
	}
	return "srv-" + hex.EncodeToString(b[:])
}

var _ = http.StatusOK
