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
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"retromancy/api/internal/domain"
	"retromancy/api/internal/infrastructure/netsec"
	"retromancy/api/internal/infrastructure/romcode"
	"retromancy/api/internal/ports"
)

const (
	manifestFilename    = "retrorb.json"
	manifestSchemaVer   = 1
	fallbackConsoleName = "Outros"
)

// InstalledLibraryService organizes downloaded ROMs under ROMS/<CanonicalConsole>/<RO1-...>/
// with complete metadata and image cache references in retrorb.json.
type InstalledLibraryService struct {
	romsDir     string
	catalogRepo ports.ConsoleCatalogRepository
	registry    ports.ProviderRegistry
	downloads   ports.DownloadService
	localCache  ports.LocalCache

	mu      sync.Mutex
	tasks   map[string]*domain.ServerDownloadTask
	cancels map[string]context.CancelFunc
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
		romsDir:     cleanedRoot,
		catalogRepo: catalogRepo,
		registry:    registry,
		downloads:   downloads,
		localCache:  localCache,
		tasks:       make(map[string]*domain.ServerDownloadTask),
		cancels:     make(map[string]context.CancelFunc),
	}
}

// PrepareInstall resolves the truth-table console directory and unique RO1- code for a game download.
func (s *InstalledLibraryService) PrepareInstall(_ context.Context, req domain.InstallPrepareRequest) (domain.InstallPrepareResponse, error) {
	if s.romsDir == "" {
		return domain.InstallPrepareResponse{}, domain.ServiceUnavailable("Diretório de ROMs indisponível.", nil)
	}
	source := strings.TrimSpace(req.Source)
	if source == "" {
		return domain.InstallPrepareResponse{}, domain.BadRequest("Fonte inválida.")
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
	if s.romsDir == "" {
		return domain.InstalledGameManifest{}, domain.ServiceUnavailable("Diretório de ROMs indisponível.", nil)
	}
	source := strings.TrimSpace(req.Source)
	if source == "" {
		return domain.InstalledGameManifest{}, domain.BadRequest("Fonte inválida.")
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
	images := s.mergeImageRefs(ctx, req.Game, req.Icon, existing.Images)

	manifest := domain.InstalledGameManifest{
		SchemaVersion: manifestSchemaVer,
		Code:          code,
		Console:       canonicalConsole,
		Source:        source,
		SourceLabel:   sourceLabel,
		GameURL:       gameURLPtr,
		FileIndex:     req.FileIndex,
		Title:         title,
		InstalledAt:   installedAt,
		UpdatedAt:     now,
		InstallDir:    installDir,
		PrimaryFile:   filePath,
		Files:         files,
		Metadata:      meta,
		Images:        images,
	}

	if writeErr := writeManifestAtomic(installDir, manifest); writeErr != nil {
		return domain.InstalledGameManifest{}, fmt.Errorf("write retrorb.json: %w", writeErr)
	}
	return manifest, nil
}

// ListInstalled scans ROMS/<Console>/<Code>/retrorb.json and returns all installed games newest-first.
func (s *InstalledLibraryService) ListInstalled(ctx context.Context) (domain.InstalledGamesResponse, error) {
	if s.romsDir == "" {
		return domain.InstalledGamesResponse{}, domain.ServiceUnavailable("Diretório de ROMs indisponível.", nil)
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
	if s.romsDir == "" {
		return domain.InstalledGameManifest{}, domain.ServiceUnavailable("Diretório de ROMs indisponível.", nil)
	}
	cleanCode, ok := sanitizeDirSegment(code)
	if !ok {
		return domain.InstalledGameManifest{}, domain.BadRequest("Código de jogo inválido.")
	}

	consoleEntries, err := os.ReadDir(s.romsDir)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return domain.InstalledGameManifest{}, domain.NotFound("Jogo instalado não encontrado.")
		}
		return domain.InstalledGameManifest{}, fmt.Errorf("read ROMS dir: %w", err)
	}

	for _, cEntry := range consoleEntries {
		if !cEntry.IsDir() || strings.HasPrefix(cEntry.Name(), ".") {
			continue
		}
		gameDir := filepath.Join(s.romsDir, cEntry.Name(), cleanCode)
		if manifest, exists := readManifestFile(filepath.Join(gameDir, manifestFilename)); exists {
			return s.hydrateManifest(ctx, gameDir, cEntry.Name(), cleanCode, manifest), nil
		}
	}
	return domain.InstalledGameManifest{}, domain.NotFound("Jogo instalado não encontrado.")
}

// StartDownload starts an asynchronous backend download directly into ROMS/<Console>/<RO1>/ and persists retrorb.json.
func (s *InstalledLibraryService) StartDownload(
	_ context.Context,
	req domain.RegisterInstalledRequest,
) (domain.ServerDownloadTask, error) {
	if s.downloads == nil {
		return domain.ServerDownloadTask{}, domain.ServiceUnavailable("Serviço de download indisponível.", nil)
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

	taskCtx, cancel := context.WithCancel(context.Background())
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

	s.mu.Lock()
	s.tasks[id] = task
	s.cancels[id] = cancel
	snapshot := cloneServerTask(task)
	s.mu.Unlock()

	go s.runServerDownload(taskCtx, id, prep, req)
	return snapshot, nil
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
	if !ok {
		s.mu.Unlock()
		return domain.ServerDownloadTask{}, domain.NotFound("Download não encontrado.")
	}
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
	s.mu.Unlock()
	return snapshot, nil
}

func (s *InstalledLibraryService) runServerDownload(
	ctx context.Context,
	id string,
	prep domain.InstallPrepareResponse,
	req domain.RegisterInstalledRequest,
) {
	s.updateTask(id, func(t *domain.ServerDownloadTask) {
		t.Status = "downloading"
	})

	if mkErr := os.MkdirAll(prep.InstallDir, 0o755); mkErr != nil {
		s.failTask(id, "Não foi possível criar o diretório de destino.")
		return
	}

	expected := prep.Filename
	stream, err := s.downloads.OpenDownload(ctx, req.Source, req.GameURL, req.FileIndex, &expected, "")
	if err != nil {
		if ctx.Err() != nil {
			return
		}
		_, msg := domain.StatusFromError(err, "Não foi possível iniciar o download.")
		s.failTask(id, msg)
		return
	}
	defer stream.Body.Close()

	finalFilename := netsec.SanitizeFilename(&stream.Filename, prep.Filename)
	finalPath := filepath.Join(prep.InstallDir, finalFilename)
	partialPath := filepath.Join(prep.InstallDir, fmt.Sprintf(".%s.%s.part", finalFilename, id))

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
		s.failTask(id, "Não foi possível criar o arquivo local.")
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
				s.failTask(id, "Erro ao gravar arquivo no disco.")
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
			if ctx.Err() != nil {
				return
			}
			s.failTask(id, "Download interrompido antes da conclusão.")
			return
		}
	}

	if totalPtr != nil && received < *totalPtr {
		cleanupPartial()
		s.failTask(id, "O download terminou incompleto.")
		return
	}
	if err := outFile.Close(); err != nil {
		_ = os.Remove(partialPath)
		s.failTask(id, "Falha ao finalizar o arquivo baixado.")
		return
	}
	if err := os.Rename(partialPath, finalPath); err != nil {
		_ = os.Remove(partialPath)
		s.failTask(id, "Falha ao mover o arquivo para a pasta final.")
		return
	}

	regReq := req
	regReq.Code = prep.Code
	regReq.Console = &prep.Console
	regReq.Filename = finalFilename
	regReq.FilePath = finalPath
	regReq.SizeBytes = received
	if _, regErr := s.RegisterInstalled(context.Background(), regReq); regErr != nil {
		s.failTask(id, "Arquivo baixado, mas falhou ao registrar retrorb.json.")
		return
	}

	now := time.Now().UTC().Format(time.RFC3339)
	s.updateTask(id, func(t *domain.ServerDownloadTask) {
		t.Status = "completed"
		t.ReceivedBytes = received
		t.CompletedAt = &now
		dest := finalPath
		dir := prep.InstallDir
		t.Destination = &dest
		t.InstallDir = &dir
		t.Error = nil
	})
	s.mu.Lock()
	delete(s.cancels, id)
	s.mu.Unlock()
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
	s.mu.Lock()
	if t, ok := s.tasks[id]; ok {
		t.Status = "failed"
		t.CompletedAt = &now
		m := msg
		t.Error = &m
	}
	delete(s.cancels, id)
	s.mu.Unlock()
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
		return "", "", domain.BadRequest("Nome de console inválido.")
	}
	if _, ok := sanitizeDirSegment(codeSeg); !ok {
		return "", "", domain.BadRequest("Código de ROM inválido.")
	}
	installDir := filepath.Join(s.romsDir, consoleSeg, codeSeg)
	if !isSubpath(s.romsDir, installDir) {
		return "", "", domain.BadRequest("Caminho de instalação inválido.")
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
	var rawIcon, rawBox3D, rawBanner, rawBg, rawLogo *string
	if game != nil {
		rawIcon = game.Icon
		rawBox3D = game.Box3D
		rawBanner = game.Banner
		rawBg = game.Background
		rawLogo = game.ClearLogo
	}
	if rawIcon == nil || strings.TrimSpace(*rawIcon) == "" {
		rawIcon = fallbackIcon
	}

	if ref := s.makeImageRef(ctx, rawIcon, 360); ref != nil {
		out.Icon = ref
	} else if out.Icon != nil {
		out.Icon = s.refreshImageRef(ctx, out.Icon)
	}
	if ref := s.makeImageRef(ctx, rawBox3D, 720); ref != nil {
		out.Box3D = ref
	} else if out.Box3D != nil {
		out.Box3D = s.refreshImageRef(ctx, out.Box3D)
	}
	if ref := s.makeImageRef(ctx, rawBanner, 720); ref != nil {
		out.Banner = ref
	} else if out.Banner != nil {
		out.Banner = s.refreshImageRef(ctx, out.Banner)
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
	m.InstallDir = gameDir
	if m.Code == "" {
		m.Code = codeSeg
	}
	if m.Console == "" {
		m.Console = consoleSeg
	}
	if m.Images.Icon != nil {
		m.Images.Icon = s.refreshImageRef(ctx, m.Images.Icon)
	}
	if m.Images.Box3D != nil {
		m.Images.Box3D = s.refreshImageRef(ctx, m.Images.Box3D)
	}
	if m.Images.Banner != nil {
		m.Images.Banner = s.refreshImageRef(ctx, m.Images.Banner)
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
