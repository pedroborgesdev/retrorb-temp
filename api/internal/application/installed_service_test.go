package application

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"retromancy/api/internal/domain"
	"retromancy/api/internal/infrastructure/antivirus"
	"retromancy/api/internal/infrastructure/cache"
	"retromancy/api/internal/infrastructure/catalog"
	"retromancy/api/internal/infrastructure/providers"
	"retromancy/api/internal/ports"
)

func TestInstalledLibraryService_PrepareRegisterListAndDownload(t *testing.T) {
	romsDir := filepath.Join(t.TempDir(), "ROMS")
	catPath := filepath.Join("..", "..", "..", "contexto", "consoles-definitive.json")
	catRepo := catalog.NewFileRepository(catPath)

	localCache, err := cache.Open(t.TempDir(), 10<<20)
	if err != nil {
		t.Fatalf("open cache: %v", err)
	}
	defer localCache.Close()

	boxURL := "https://images.launchbox-app.com/pokemon-firered-3d.png"
	_, boxCacheKey, _, err := normalizeImageTarget(boxURL, 720)
	if err != nil {
		t.Fatalf("normalize box url: %v", err)
	}
	cachedPath, err := localCache.PutThumb(context.Background(), boxCacheKey, "image/png", []byte{0x89, 0x50, 0x4e, 0x47}, time.Hour)
	if err != nil || cachedPath == "" {
		t.Fatalf("put thumb failed: path=%q err=%v", cachedPath, err)
	}

	dlPayload := []byte("ROM_BYTES_12345")
	gameURL := "https://romsfun.com/roms/game-boy-advance/pokemon-firered.html"
	prov := fakeProvider{
		id:     "romsfun",
		label:  "RomsFun",
		domain: "romsfun.com",
		detailsFn: func(_ context.Context, _ string) (domain.GameDetails, error) {
			fn := "Pokemon FireRed (USA).zip"
			u := "https://cdn.romsfun.com/pokemon-firered.zip"
			return domain.GameDetails{
				Downloads: []domain.DownloadDetails{{Filename: &fn, DownloadURL: &u}},
			}, nil
		},
	}
	reg := providers.NewRegistry(prov)
	opener := fakeDownloadOpener(func(_ context.Context, _ string, _ ports.OpenPinnedOptions) (io.ReadCloser, int, http.Header, error) {
		return io.NopCloser(bytes.NewReader(dlPayload)), http.StatusOK, http.Header{
			"Content-Length": []string{"15"},
			"Content-Type":   []string{"application/zip"},
		}, nil
	})
	dlSvc := NewDownloadService(reg, opener)
	svc := NewInstalledLibraryService(romsDir, catRepo, reg, dlSvc, localCache)

	// 1. Prepare resolves alias "GBA" from truth table -> "Game Boy Advance" and generates RO1- code.
	alias := "GBA"
	prep, err := svc.PrepareInstall(context.Background(), domain.InstallPrepareRequest{
		Source:    "romsfun",
		GameURL:   gameURL,
		FileIndex: 0,
		Filename:  "Pokemon FireRed (USA).zip",
		Console:   &alias,
	})
	if err != nil {
		t.Fatalf("PrepareInstall failed: %v", err)
	}
	if prep.Console != "Game Boy Advance" {
		t.Fatalf("expected canonical truth-table console 'Game Boy Advance', got %q", prep.Console)
	}
	if !strings.HasPrefix(prep.Code, "RO1-") {
		t.Fatalf("expected unified RO1- code prefix, got %q", prep.Code)
	}
	wantDir := filepath.Join(romsDir, "Game Boy Advance", prep.Code)
	if prep.InstallDir != wantDir {
		t.Fatalf("expected install dir %q, got %q", wantDir, prep.InstallDir)
	}

	// 2. StartDownload stores the ROM in ROMS/<Console>/<RO1>/ and writes retrorb.json with full metadata & image cache refs.
	desc := "Classic Kanto RPG remake."
	gameName := "Pokémon FireRed Version"
	dev := "Game Freak"
	pub := "Nintendo"
	iconURL := "https://images.launchbox-app.com/firered-front.jpg"
	bannerURL := "https://images.launchbox-app.com/firered-banner.jpg"
	bgURL := "https://images.launchbox-app.com/firered-bg.jpg"
	logoURL := "https://images.launchbox-app.com/firered-logo.png"
	shotURL := "https://images.launchbox-app.com/firered-shot1.png"
	sizeLabel := "16 MB"
	dlCount := 50000
	task, err := svc.StartDownload(context.Background(), domain.RegisterInstalledRequest{
		Code:        prep.Code,
		Console:     &alias,
		Source:      "romsfun",
		SourceLabel: "RomsFun",
		GameURL:     gameURL,
		FileIndex:   0,
		Title:       "Pokémon FireRed Version",
		Icon:        &iconURL,
		Filename:    "Pokemon FireRed (USA).zip",
		SizeLabel:   &sizeLabel,
		Downloads:   &dlCount,
		Game: &domain.GameDetails{
			Name:        &gameName,
			Description: &desc,
			Developer:   &dev,
			Publisher:   &pub,
			Icon:        &iconURL,
			Box3D:       &boxURL,
			Banner:      &bannerURL,
			Background:  &bgURL,
			ClearLogo:   &logoURL,
			Screenshots: []string{shotURL},
			Regions:     []string{"USA"},
			Genres:      []string{"Role-Playing"},
		},
	})
	if err != nil {
		t.Fatalf("StartDownload failed: %v", err)
	}

	deadline := time.Now().Add(3 * time.Second)
	var finalTask domain.ServerDownloadTask
	for time.Now().Before(deadline) {
		list := svc.ListDownloads()
		if len(list) == 1 && (list[0].Status == "completed" || list[0].Status == "failed") {
			finalTask = list[0]
			break
		}
		time.Sleep(15 * time.Millisecond)
	}
	if finalTask.Status != "completed" {
		t.Fatalf("expected download completed, got %+v (first task %+v)", finalTask, task)
	}
	wantFilePath := filepath.Join(wantDir, "Pokemon FireRed (USA).zip")
	if finalTask.Destination == nil || *finalTask.Destination != wantFilePath {
		t.Fatalf("expected destination %q, got %v", wantFilePath, finalTask.Destination)
	}
	gotBytes, err := os.ReadFile(wantFilePath)
	if err != nil || !bytes.Equal(gotBytes, dlPayload) {
		t.Fatalf("expected downloaded ROM bytes at %q, got err=%v", wantFilePath, err)
	}

	// Verify retrorb.json on disk & via GetInstalled / ListInstalled.
	rawJSON, err := os.ReadFile(filepath.Join(wantDir, "retrorb.json"))
	if err != nil {
		t.Fatalf("expected retrorb.json at %q: %v", wantDir, err)
	}
	var diskManifest domain.InstalledGameManifest
	if err := json.Unmarshal(rawJSON, &diskManifest); err != nil {
		t.Fatalf("invalid retrorb.json: %v", err)
	}
	if diskManifest.Images.Box3D == nil || diskManifest.Images.Box3D.CachePath == nil || *diskManifest.Images.Box3D.CachePath != cachedPath {
		t.Fatalf("expected box_3d cache path %q in retrorb.json, got %+v", cachedPath, diskManifest.Images.Box3D)
	}
	if diskManifest.Metadata.Developer == nil || *diskManifest.Metadata.Developer != "Game Freak" || len(diskManifest.Images.Screenshots) != 1 {
		t.Fatalf("expected full metadata & screenshots in retrorb.json, got %+v", diskManifest)
	}

	listed, err := svc.ListInstalled(context.Background())
	if err != nil || len(listed.Games) != 1 || listed.Games[0].Code != prep.Code {
		t.Fatalf("expected 1 installed game from ListInstalled, got %+v err=%v", listed, err)
	}
	single, err := svc.GetInstalled(context.Background(), prep.Code)
	if err != nil || single.PrimaryFile != wantFilePath {
		t.Fatalf("expected GetInstalled(%q) primary_file=%q, got %+v err=%v", prep.Code, wantFilePath, single, err)
	}
}

func TestInstalledLibraryService_AntivirusQuarantineAndAcceptRisk(t *testing.T) {
	romsDir := filepath.Join(t.TempDir(), "ROMS")
	quarantineDir := filepath.Join(romsDir, ".quarantine")
	catPath := filepath.Join("..", "..", "..", "contexto", "consoles-definitive.json")
	catRepo := catalog.NewFileRepository(catPath)

	eicarPayload := []byte("X5O!P%@AP[4\\PZX54(P^)7CC)7}$" + "EICAR-STANDARD-ANTIVIRUS-TEST-FILE!$H+H*")
	gameURL := "https://romsfun.com/roms/game-boy-advance/test-eicar.html"
	prov := fakeProvider{
		id:     "romsfun",
		label:  "RomsFun",
		domain: "romsfun.com",
		detailsFn: func(_ context.Context, _ string) (domain.GameDetails, error) {
			fn := "test-eicar.gba"
			u := "https://cdn.romsfun.com/test-eicar.gba"
			return domain.GameDetails{
				Downloads: []domain.DownloadDetails{{Filename: &fn, DownloadURL: &u}},
			}, nil
		},
	}
	reg := providers.NewRegistry(prov)
	opener := fakeDownloadOpener(func(_ context.Context, _ string, _ ports.OpenPinnedOptions) (io.ReadCloser, int, http.Header, error) {
		return io.NopCloser(bytes.NewReader(eicarPayload)), http.StatusOK, http.Header{
			"Content-Length": []string{"68"},
		}, nil
	})
	dlSvc := NewDownloadService(reg, opener)
	avMgr := antivirus.NewManager(antivirus.NewDefaultEngine(""), quarantineDir, nil, nil)
	defer avMgr.Close()

	svc := NewInstalledLibraryService(romsDir, catRepo, reg, dlSvc, nil).WithAntivirus(avMgr)

	gba := "Game Boy Advance"
	task, err := svc.StartDownload(context.Background(), domain.RegisterInstalledRequest{
		Console:   &gba,
		Source:    "romsfun",
		GameURL:   gameURL,
		FileIndex: 0,
		Title:     "Test EICAR",
		Filename:  "test-eicar.gba",
	})
	if err != nil {
		t.Fatalf("StartDownload failed: %v", err)
	}

	deadline := time.Now().Add(3 * time.Second)
	var finalTask domain.ServerDownloadTask
	for time.Now().Before(deadline) {
		list := svc.ListDownloads()
		if len(list) == 1 && list[0].Status == "completed" {
			finalTask = list[0]
			break
		}
		time.Sleep(15 * time.Millisecond)
	}
	if finalTask.Status != "completed" || finalTask.Antivirus == nil || finalTask.Antivirus.Status != domain.AVStatusQuarantined {
		t.Fatalf("expected antivirus quarantined completion for %q, got %+v", task.ID, finalTask)
	}

	code := *finalTask.RomCode
	manifest, err := svc.GetInstalled(context.Background(), code)
	if err != nil {
		t.Fatalf("GetInstalled failed: %v", err)
	}
	if manifest.Antivirus == nil || manifest.Antivirus.Status != domain.AVStatusQuarantined || manifest.Antivirus.ThreatName == nil {
		t.Fatalf("expected quarantined manifest, got %+v", manifest.Antivirus)
	}
	if _, statErr := os.Stat(manifest.PrimaryFile); !os.IsNotExist(statErr) {
		t.Fatalf("expected risky file moved out of ROMS folder during quarantine, stat=%v", statErr)
	}

	// Keep without accept_risk=true must fail.
	if _, err := svc.KeepRiskyInstalled(context.Background(), code, false); err == nil {
		t.Fatal("expected KeepRiskyInstalled(acceptRisk=false) to reject")
	}

	// Keep with accept_risk=true restores file to PrimaryFile and sets status=accepted_risk.
	kept, err := svc.KeepRiskyInstalled(context.Background(), code, true)
	if err != nil {
		t.Fatalf("KeepRiskyInstalled failed: %v", err)
	}
	if kept.Antivirus == nil || kept.Antivirus.Status != domain.AVStatusAcceptedRisk {
		t.Fatalf("expected accepted_risk status, got %+v", kept.Antivirus)
	}
	if _, statErr := os.Stat(kept.PrimaryFile); statErr != nil {
		t.Fatalf("expected restored primary file on disk, stat=%v", statErr)
	}
}

type fakeInstalledEnricher struct {
	ready bool
	calls int
}

func (f *fakeInstalledEnricher) IsReady() bool { return f.ready }

func (f *fakeInstalledEnricher) EnrichGroupedGames(_ context.Context, groups []domain.GroupedGame) []domain.GroupedGame {
	return groups
}

func (f *fakeInstalledEnricher) EnrichGameDetails(_ context.Context, details domain.GameDetails, _ ports.GameLookupHint) domain.GameDetails {
	f.calls++
	if details.OriginalIcon == nil && details.Icon != nil && !isLaunchBoxImageURL(*details.Icon) {
		orig := *details.Icon
		details.OriginalIcon = &orig
	}
	id := int64(888)
	src := "launchbox"
	lbIcon := "https://images.launchbox-app.com/downhill-icon.jpg"
	lbBox := "https://images.launchbox-app.com/downhill-box3d.png"
	lbLogo := "https://images.launchbox-app.com/downhill-logo.png"
	lbBanner := "https://images.launchbox-app.com/downhill-banner.jpg"
	lbBg := "https://images.launchbox-app.com/downhill-bg.jpg"
	details.LaunchBoxID = &id
	details.MetadataSource = &src
	details.Icon = &lbIcon
	details.Box3D = &lbBox
	details.ClearLogo = &lbLogo
	details.Banner = &lbBanner
	details.Background = &lbBg
	return details
}

func TestInstalledLibraryService_BackfillsLaunchBoxArtworkAndPreservesOriginalCover(t *testing.T) {
	romsDir := filepath.Join(t.TempDir(), "ROMS")
	catPath := filepath.Join("..", "..", "..", "contexto", "consoles-definitive.json")
	catRepo := catalog.NewFileRepository(catPath)

	enricher := &fakeInstalledEnricher{ready: true}
	svc := NewInstalledLibraryService(romsDir, catRepo, nil, nil, nil).
		WithMetadataEnricher(enricher)

	code := "RO1-downhillbackfill01"
	gameDir := filepath.Join(romsDir, "PlayStation 2", code)
	if err := os.MkdirAll(gameDir, 0o755); err != nil {
		t.Fatalf("mkdir gameDir: %v", err)
	}
	romPath := filepath.Join(gameDir, "Downhill Domination (USA).zip")
	if err := os.WriteFile(romPath, []byte("PS2DATA"), 0o644); err != nil {
		t.Fatalf("write rom: %v", err)
	}

	origURL := "https://romsfun.com/wp-content/uploads/2019/09/downhill-domination-box-art.jpg"
	seedManifest := domain.InstalledGameManifest{
		SchemaVersion: manifestSchemaVer,
		Code:          code,
		Console:       "PlayStation 2",
		Source:        "romsfun",
		SourceLabel:   "RomsFun",
		Title:         "Downhill Domination",
		InstalledAt:   "2026-12-03T15:36:48Z",
		UpdatedAt:     "2026-12-03T15:36:51Z",
		InstallDir:    gameDir,
		PrimaryFile:   romPath,
		Files: []domain.InstalledFile{{
			Filename:     "Downhill Domination (USA).zip",
			Path:         romPath,
			SizeBytes:    7,
			DownloadedAt: "2026-12-03T15:36:48Z",
		}},
		Images: domain.InstalledImages{
			Icon: &domain.InstalledImageRef{
				URL:      origURL,
				CacheKey: origURL + "|w=360",
			},
		},
	}
	if err := writeManifestAtomic(gameDir, seedManifest); err != nil {
		t.Fatalf("writeManifestAtomic: %v", err)
	}

	got, err := svc.GetInstalled(context.Background(), code)
	if err != nil {
		t.Fatalf("GetInstalled failed: %v", err)
	}
	if enricher.calls != 1 {
		t.Fatalf("expected 1 LaunchBox backfill call, got %d", enricher.calls)
	}
	if got.Images.OriginalIcon == nil || got.Images.OriginalIcon.URL != origURL {
		t.Fatalf("expected original_icon preserved as %q, got %+v", origURL, got.Images.OriginalIcon)
	}
	if got.Images.Box3D == nil || got.Images.ClearLogo == nil || got.Images.Banner == nil || got.Images.Background == nil {
		t.Fatalf("expected LaunchBox artwork populated, got %+v", got.Images)
	}
	if got.Metadata.LaunchBoxID == nil || *got.Metadata.LaunchBoxID != 888 {
		t.Fatalf("expected LaunchBoxID 888, got %v", got.Metadata.LaunchBoxID)
	}

	// Second call reads persisted manifest without re-calling LaunchBox enricher.
	if _, err := svc.GetInstalled(context.Background(), code); err != nil {
		t.Fatalf("second GetInstalled failed: %v", err)
	}
	if enricher.calls != 1 {
		t.Fatalf("expected persisted backfill to avoid repeated LaunchBox queries, got %d calls", enricher.calls)
	}
}

func TestInstalledLibraryService_SyncsAIDescriptionWithLocalCacheAndManifest(t *testing.T) {
	romsDir := filepath.Join(t.TempDir(), "ROMS")
	catPath := filepath.Join("..", "..", "..", "contexto", "consoles-definitive.json")
	catRepo := catalog.NewFileRepository(catPath)

	localCache, err := cache.Open(t.TempDir(), 10<<20)
	if err != nil {
		t.Fatalf("open cache: %v", err)
	}
	defer localCache.Close()

	svc := NewInstalledLibraryService(romsDir, catRepo, nil, nil, localCache)
	ctx := context.Background()

	// Pre-populate ai_desc cache as if user already viewed AI description on GamePage.
	cachedText := "## Sobre\nUm clássico de aventura no GBA."
	consoleName := "Game Boy Advance"
	cacheKey := aiCacheKey(nil, "Pokémon Emerald Version", &consoleName)
	localCache.SetJSON(ctx, "ai_desc", cacheKey, domain.DescribeResponse{
		Available:   true,
		Description: &cachedText,
		Model:       "openai/gpt-oss-120b",
	}, time.Hour)

	code := "RO1-aiemerald01"
	gameDir := filepath.Join(romsDir, consoleName, code)
	if err := os.MkdirAll(gameDir, 0o755); err != nil {
		t.Fatalf("mkdir gameDir: %v", err)
	}
	romPath := filepath.Join(gameDir, "Pokemon Emerald.zip")
	if err := os.WriteFile(romPath, []byte("GBADATA"), 0o644); err != nil {
		t.Fatalf("write rom: %v", err)
	}

	seedManifest := domain.InstalledGameManifest{
		SchemaVersion: manifestSchemaVer,
		Code:          code,
		Console:       consoleName,
		Source:        "vimm",
		Title:         "Pokémon Emerald Version",
		InstalledAt:   "2026-12-03T15:00:00Z",
		UpdatedAt:     "2026-12-03T15:00:00Z",
		InstallDir:    gameDir,
		PrimaryFile:   romPath,
		Files: []domain.InstalledFile{{
			Filename:     "Pokemon Emerald.zip",
			Path:         romPath,
			SizeBytes:    7,
			DownloadedAt: "2026-12-03T15:00:00Z",
		}},
	}
	if err := writeManifestAtomic(gameDir, seedManifest); err != nil {
		t.Fatalf("writeManifestAtomic: %v", err)
	}

	got, err := svc.GetInstalled(ctx, code)
	if err != nil {
		t.Fatalf("GetInstalled failed: %v", err)
	}
	if got.Metadata.AIDescription == nil || *got.Metadata.AIDescription != cachedText {
		t.Fatalf("expected AI description synced from cache, got %v", got.Metadata.AIDescription)
	}
	if got.Metadata.AIModel == nil || *got.Metadata.AIModel != "openai/gpt-oss-120b" {
		t.Fatalf("expected AI model synced, got %v", got.Metadata.AIModel)
	}

	// Verify persisted back into retrorb.json on disk.
	persisted, ok := readManifestFile(filepath.Join(gameDir, manifestFilename))
	if !ok || persisted.Metadata.AIDescription == nil || *persisted.Metadata.AIDescription != cachedText {
		t.Fatalf("expected AI description persisted to retrorb.json, got %+v", persisted.Metadata)
	}

	// Verify regenerating in ai_desc cache updates retrorb.json on next read.
	regenerated := "## Sobre\nVersão atualizada pela IA."
	localCache.SetJSON(ctx, "ai_desc", cacheKey, domain.DescribeResponse{
		Available:   true,
		Description: &regenerated,
		Model:       "meta-llama/Llama-3.3-70B-Instruct",
	}, time.Hour)
	updated, err := svc.GetInstalled(ctx, code)
	if err != nil {
		t.Fatalf("second GetInstalled failed: %v", err)
	}
	if updated.Metadata.AIDescription == nil || *updated.Metadata.AIDescription != regenerated {
		t.Fatalf("expected regenerated AI description synced into manifest, got %v", updated.Metadata.AIDescription)
	}
}

func TestInstalledLibraryService_SaveAccentPersistsAndSyncsCache(t *testing.T) {
	romsDir := filepath.Join(t.TempDir(), "ROMS")
	catPath := filepath.Join("..", "..", "..", "contexto", "consoles-definitive.json")
	catRepo := catalog.NewFileRepository(catPath)

	localCache, err := cache.Open(t.TempDir(), 10<<20)
	if err != nil {
		t.Fatalf("open cache: %v", err)
	}
	defer localCache.Close()

	svc := NewInstalledLibraryService(romsDir, catRepo, nil, nil, localCache)
	ctx := context.Background()

	code := "RO1-accentgame01"
	gameDir := filepath.Join(romsDir, "Game Boy Advance", code)
	if err := os.MkdirAll(gameDir, 0o755); err != nil {
		t.Fatalf("mkdir gameDir: %v", err)
	}
	romPath := filepath.Join(gameDir, "Ruby.zip")
	if err := os.WriteFile(romPath, []byte("GBA"), 0o644); err != nil {
		t.Fatalf("write rom: %v", err)
	}
	seed := domain.InstalledGameManifest{
		SchemaVersion: manifestSchemaVer,
		Code:          code,
		Console:       "Game Boy Advance",
		Source:        "vimm",
		Title:         "Pokémon Ruby Version",
		InstalledAt:   "2026-12-03T15:00:00Z",
		UpdatedAt:     "2026-12-03T15:00:00Z",
		InstallDir:    gameDir,
		PrimaryFile:   romPath,
		Files:         []domain.InstalledFile{{Filename: "Ruby.zip", Path: romPath, SizeBytes: 3, DownloadedAt: "2026-12-03T15:00:00Z"}},
	}
	if err := writeManifestAtomic(gameDir, seed); err != nil {
		t.Fatalf("writeManifestAtomic: %v", err)
	}

	// Invalid hex color must fail cleanly.
	if _, err := svc.SaveInstalledAccent(ctx, code, "not-a-color"); err == nil {
		t.Fatal("expected SaveInstalledAccent to reject invalid hex color")
	}

	// Valid hex color normalizes to lowercase, persists in retrorb.json, and warms localCache.
	saved, err := svc.SaveInstalledAccent(ctx, code, "#D93A2F")
	if err != nil {
		t.Fatalf("SaveInstalledAccent failed: %v", err)
	}
	if saved.Metadata.AccentColor == nil || *saved.Metadata.AccentColor != "#d93a2f" {
		t.Fatalf("expected normalized accent color #d93a2f, got %v", saved.Metadata.AccentColor)
	}
	persisted, ok := readManifestFile(filepath.Join(gameDir, manifestFilename))
	if !ok || persisted.Metadata.AccentColor == nil || *persisted.Metadata.AccentColor != "#d93a2f" {
		t.Fatalf("expected persisted accent_color in retrorb.json, got %+v", persisted.Metadata)
	}
	if cachedHex, hit := readAccentCache(ctx, localCache, "Pokémon Ruby Version", "Game Boy Advance"); !hit || cachedHex != "#d93a2f" {
		t.Fatalf("expected accent color warmed in localCache, hit=%v hex=%q", hit, cachedHex)
	}
}

func TestInstalledLibraryService_UninstallInstalledRemovesGameAndEmptyConsoleDir(t *testing.T) {
	romsDir := filepath.Join(t.TempDir(), "ROMS")
	catPath := filepath.Join("..", "..", "..", "contexto", "consoles-definitive.json")
	catRepo := catalog.NewFileRepository(catPath)
	svc := NewInstalledLibraryService(romsDir, catRepo, nil, nil, nil)
	ctx := context.Background()

	writeGame := func(code, title, romName string) string {
		gameDir := filepath.Join(romsDir, "Game Boy Advance", code)
		if err := os.MkdirAll(gameDir, 0o755); err != nil {
			t.Fatalf("mkdir gameDir: %v", err)
		}
		romPath := filepath.Join(gameDir, romName)
		if err := os.WriteFile(romPath, []byte("GBA"), 0o644); err != nil {
			t.Fatalf("write rom: %v", err)
		}
		seed := domain.InstalledGameManifest{
			SchemaVersion: manifestSchemaVer,
			Code:          code,
			Console:       "Game Boy Advance",
			Source:        "vimm",
			Title:         title,
			InstalledAt:   "2026-12-03T15:00:00Z",
			UpdatedAt:     "2026-12-03T15:00:00Z",
			InstallDir:    gameDir,
			PrimaryFile:   romPath,
			Files:         []domain.InstalledFile{{Filename: romName, Path: romPath, SizeBytes: 3, DownloadedAt: "2026-12-03T15:00:00Z"}},
		}
		if err := writeManifestAtomic(gameDir, seed); err != nil {
			t.Fatalf("writeManifestAtomic: %v", err)
		}
		return gameDir
	}

	dir1 := writeGame("RO1-uninstall01", "Game One", "One.zip")
	dir2 := writeGame("RO1-uninstall02", "Game Two", "Two.zip")
	consoleDir := filepath.Join(romsDir, "Game Boy Advance")

	// Uninstalling first game removes only its folder; console folder and sibling stay.
	if err := svc.UninstallInstalled(ctx, "RO1-uninstall01"); err != nil {
		t.Fatalf("UninstallInstalled(1) failed: %v", err)
	}
	if _, err := os.Stat(dir1); !os.IsNotExist(err) {
		t.Fatalf("expected dir1 removed, got stat err=%v", err)
	}
	if _, err := svc.GetInstalled(ctx, "RO1-uninstall01"); err == nil {
		t.Fatal("expected GetInstalled on uninstalled game to fail")
	}
	if _, err := os.Stat(dir2); err != nil {
		t.Fatalf("expected sibling dir2 intact, got %v", err)
	}

	// Uninstalling last game removes the empty console folder while keeping ROMS root intact.
	if err := svc.UninstallInstalled(ctx, "RO1-uninstall02"); err != nil {
		t.Fatalf("UninstallInstalled(2) failed: %v", err)
	}
	if _, err := os.Stat(consoleDir); !os.IsNotExist(err) {
		t.Fatalf("expected empty console dir removed, got err=%v", err)
	}
	if _, err := os.Stat(romsDir); err != nil {
		t.Fatalf("expected ROMS root kept intact, got %v", err)
	}
}

type fakeDownloadEngine struct {
	mu       sync.Mutex
	attempts int
	failOnce bool
	payload  []byte
}

func (f *fakeDownloadEngine) Config() ports.DownloadEngineConfig {
	return ports.DownloadEngineConfig{AdaptiveConcurrency: true, MaxConnectionsPerHost: 8}
}

func (f *fakeDownloadEngine) Download(
	_ context.Context,
	req ports.DownloadEngineRequest,
) (ports.DownloadEngineResult, error) {
	f.mu.Lock()
	f.attempts++
	attempt := f.attempts
	fail := f.failOnce && attempt == 1
	f.mu.Unlock()

	if fail {
		_ = os.WriteFile(req.PartialPath, f.payload[:len(f.payload)/2], 0o644)
		_ = os.WriteFile(req.StatePath, []byte(`{"total_size":64}`), 0o644)
		if req.OnProgress != nil {
			tot := int64(len(f.payload))
			req.OnProgress(ports.DownloadProgress{
				Filename:          req.Target.Filename,
				ReceivedBytes:     tot / 2,
				TotalBytes:        &tot,
				SpeedBytesPerSec:  1024 * 1024,
				ActiveConnections: 4,
				Segmented:         true,
			})
		}
		return ports.DownloadEngineResult{}, domain.BadGateway("Falha simulada no meio do download.", nil)
	}

	if err := os.WriteFile(req.DestinationPath, f.payload, 0o644); err != nil {
		return ports.DownloadEngineResult{}, err
	}
	_ = os.Remove(req.PartialPath)
	_ = os.Remove(req.StatePath)
	return ports.DownloadEngineResult{
		Filename:         req.Target.Filename,
		FinalPath:        req.DestinationPath,
		TotalBytes:       int64(len(f.payload)),
		SHA256:           "deadbeef",
		Segmented:        true,
		Resumed:          attempt > 1,
		PeakConnections:  4,
		AvgSpeedBytesSec: 2 * 1024 * 1024,
	}, nil
}

func TestInstalledLibraryService_EngineDownloadAndRetryResume(t *testing.T) {
	romsDir := filepath.Join(t.TempDir(), "ROMS")
	catPath := filepath.Join("..", "..", "..", "contexto", "consoles-definitive.json")
	catRepo := catalog.NewFileRepository(catPath)

	reg := providers.NewRegistry(fakeProvider{
		id: "vimm", label: "Vimm", domain: "vimm.net",
		detailsFn: func(_ context.Context, _ string) (domain.GameDetails, error) {
			fn := "Metroid Zero Mission.zip"
			u := "https://vimm.net/vault/123"
			return domain.GameDetails{
				Downloads: []domain.DownloadDetails{{
					Filename:    &fn,
					DownloadURL: &u,
				}},
			}, nil
		},
	})
	dlSvc := NewDownloadService(reg, fakeDownloadOpener(func(_ context.Context, _ string, _ ports.OpenPinnedOptions) (io.ReadCloser, int, http.Header, error) {
		return io.NopCloser(bytes.NewReader(nil)), http.StatusOK, make(http.Header), nil
	}))
	engine := &fakeDownloadEngine{
		failOnce: true,
		payload:  bytes.Repeat([]byte("M"), 64),
	}
	svc := NewInstalledLibraryService(romsDir, catRepo, reg, dlSvc, nil).WithDownloadEngine(engine)

	gba := "Game Boy Advance"
	task, err := svc.StartDownload(context.Background(), domain.RegisterInstalledRequest{
		Source:    "vimm",
		GameURL:   "https://vimm.net/vault/123",
		FileIndex: 0,
		Title:     "Metroid: Zero Mission",
		Console:   &gba,
		Filename:  "Metroid Zero Mission.zip",
	})
	if err != nil {
		t.Fatalf("StartDownload failed: %v", err)
	}

	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		list := svc.ListDownloads()
		if len(list) == 1 && list[0].Status == "failed" {
			break
		}
		time.Sleep(15 * time.Millisecond)
	}
	if list := svc.ListDownloads(); len(list) != 1 || list[0].Status != "failed" {
		t.Fatalf("expected failed status after simulated failure, got %+v", list)
	}

	if _, err := svc.RetryDownload(context.Background(), task.ID); err != nil {
		t.Fatalf("RetryDownload failed: %v", err)
	}

	var completed bool
	deadline = time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		list := svc.ListDownloads()
		if len(list) == 1 && list[0].Status == "completed" {
			completed = true
			if list[0].Resumed == nil || !*list[0].Resumed {
				t.Fatalf("expected Resumed=true after retry, got %+v", list[0].Resumed)
			}
			if list[0].SHA256 == nil || *list[0].SHA256 != "deadbeef" {
				t.Fatalf("expected SHA256 set, got %v", list[0].SHA256)
			}
			break
		}
		time.Sleep(15 * time.Millisecond)
	}
	if !completed {
		t.Fatalf("expected download to complete after retry, list=%+v", svc.ListDownloads())
	}

	installed, err := svc.GetInstalled(context.Background(), *task.RomCode)
	if err != nil {
		t.Fatalf("GetInstalled after retry failed: %v", err)
	}
	if installed.Title != "Metroid: Zero Mission" {
		t.Fatalf("unexpected title: %q", installed.Title)
	}
}

type pausableDownloadEngine struct {
	startedCh chan struct{}
	startOnce sync.Once
	payload   []byte
}

func (p *pausableDownloadEngine) Config() ports.DownloadEngineConfig {
	return ports.DownloadEngineConfig{AdaptiveConcurrency: true, MaxConnectionsPerHost: 4}
}

func (p *pausableDownloadEngine) Download(
	ctx context.Context,
	req ports.DownloadEngineRequest,
) (ports.DownloadEngineResult, error) {
	if _, err := os.Stat(req.StatePath); os.IsNotExist(err) {
		half := len(p.payload) / 2
		_ = os.WriteFile(req.PartialPath, p.payload[:half], 0o644)
		_ = os.WriteFile(req.StatePath, []byte(`{"total_size":64}`), 0o644)
		if req.OnProgress != nil {
			tot := int64(len(p.payload))
			req.OnProgress(ports.DownloadProgress{
				Filename:          req.Target.Filename,
				ReceivedBytes:     int64(half),
				TotalBytes:        &tot,
				SpeedBytesPerSec:  512 * 1024,
				ActiveConnections: 2,
				Segmented:         true,
			})
		}
		p.startOnce.Do(func() { close(p.startedCh) })
		<-ctx.Done()
		return ports.DownloadEngineResult{}, ctx.Err()
	}

	if err := os.WriteFile(req.DestinationPath, p.payload, 0o644); err != nil {
		return ports.DownloadEngineResult{}, err
	}
	_ = os.Remove(req.PartialPath)
	_ = os.Remove(req.StatePath)
	return ports.DownloadEngineResult{
		Filename:         req.Target.Filename,
		FinalPath:        req.DestinationPath,
		TotalBytes:       int64(len(p.payload)),
		SHA256:           "cafebabe",
		Segmented:        true,
		Resumed:          true,
		PeakConnections:  4,
		AvgSpeedBytesSec: 1024 * 1024,
	}, nil
}

func TestInstalledLibraryService_PauseAndResumeDownload(t *testing.T) {
	romsDir := filepath.Join(t.TempDir(), "ROMS")
	catPath := filepath.Join("..", "..", "..", "contexto", "consoles-definitive.json")
	catRepo := catalog.NewFileRepository(catPath)

	reg := providers.NewRegistry(fakeProvider{
		id: "vimm", label: "Vimm", domain: "vimm.net",
		detailsFn: func(_ context.Context, _ string) (domain.GameDetails, error) {
			fn := "Golden Sun.zip"
			u := "https://vimm.net/vault/999"
			return domain.GameDetails{
				Downloads: []domain.DownloadDetails{{
					Filename:    &fn,
					DownloadURL: &u,
				}},
			}, nil
		},
	})
	dlSvc := NewDownloadService(reg, fakeDownloadOpener(func(_ context.Context, _ string, _ ports.OpenPinnedOptions) (io.ReadCloser, int, http.Header, error) {
		return io.NopCloser(bytes.NewReader(nil)), http.StatusOK, make(http.Header), nil
	}))
	engine := &pausableDownloadEngine{
		startedCh: make(chan struct{}),
		payload:   bytes.Repeat([]byte("G"), 64),
	}
	svc := NewInstalledLibraryService(romsDir, catRepo, reg, dlSvc, nil).WithDownloadEngine(engine)

	gba := "Game Boy Advance"
	task, err := svc.StartDownload(context.Background(), domain.RegisterInstalledRequest{
		Source:    "vimm",
		GameURL:   "https://vimm.net/vault/999",
		FileIndex: 0,
		Title:     "Golden Sun",
		Console:   &gba,
		Filename:  "Golden Sun.zip",
	})
	if err != nil {
		t.Fatalf("StartDownload failed: %v", err)
	}

	select {
	case <-engine.startedCh:
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for download engine to start")
	}

	pausedTask, err := svc.PauseDownload(task.ID)
	if err != nil {
		t.Fatalf("PauseDownload failed: %v", err)
	}
	if pausedTask.Status != "paused" {
		t.Fatalf("expected status paused, got %q", pausedTask.Status)
	}

	// Ensure partial and state files remain on disk while paused.
	time.Sleep(40 * time.Millisecond)
	partPath := filepath.Join(*task.InstallDir, ".Golden Sun.zip.part")
	statePath := filepath.Join(*task.InstallDir, ".Golden Sun.zip.retrorb-download.json")
	if _, err := os.Stat(partPath); err != nil {
		t.Fatalf("expected partial file preserved when paused, got %v", err)
	}
	if _, err := os.Stat(statePath); err != nil {
		t.Fatalf("expected state file preserved when paused, got %v", err)
	}

	resumedTask, err := svc.ResumeDownload(context.Background(), task.ID)
	if err != nil {
		t.Fatalf("ResumeDownload failed: %v", err)
	}
	if resumedTask.Status != "queued" {
		t.Fatalf("expected queued right after ResumeDownload, got %q", resumedTask.Status)
	}

	var done bool
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		list := svc.ListDownloads()
		if len(list) == 1 && list[0].Status == "completed" {
			done = true
			if list[0].Resumed == nil || !*list[0].Resumed {
				t.Fatalf("expected Resumed=true after Pause+Resume, got %+v", list[0].Resumed)
			}
			break
		}
		time.Sleep(15 * time.Millisecond)
	}
	if !done {
		t.Fatalf("expected paused download to complete after ResumeDownload, list=%+v", svc.ListDownloads())
	}
}
