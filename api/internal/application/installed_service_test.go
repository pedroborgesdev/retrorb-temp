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
	"testing"
	"time"

	"retromancy/api/internal/domain"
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
