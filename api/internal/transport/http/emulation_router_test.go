package http_test

import (
	"bytes"
	"encoding/json"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	"retrorb/api/internal/application"
	"retrorb/api/internal/config"
	"retrorb/api/internal/domain"
	"retrorb/api/internal/infrastructure/catalog"
	"retrorb/api/internal/infrastructure/emulation"
	"retrorb/api/internal/infrastructure/providers"
	httptransport "retrorb/api/internal/transport/http"
	"retrorb/api/internal/transport/http/handler"
)

func TestEmulationRouterEndpoints(t *testing.T) {
	root := t.TempDir()
	catPath := filepath.Join(root, "consoles.json")
	if err := os.WriteFile(catPath, []byte(`{"consoles":[{"name":"Game Boy Advance","correlative_names":["Game Boy Advance"],"providers":[]}]}`), 0o644); err != nil {
		t.Fatal(err)
	}
	catRepo := catalog.NewFileRepository(catPath)
	reg := providers.NewRegistry()
	libSvc := application.NewInstalledLibraryService(filepath.Join(root, "ROMS"), catRepo, reg, nil, nil)
	emuMgr, err := emulation.NewEmulationManager(filepath.Join(root, "emulators"), libSvc, nil, nil, nil, nil)
	if err != nil {
		t.Fatalf("NewEmulationManager: %v", err)
	}
	emuMgr.WithEnvironment(emulation.EnvironmentFor("linux", "amd64")).
		WithCatalogURLs("http://127.0.0.1:1/stable/", "http://127.0.0.1:1/nightly/", "http://127.0.0.1:1/assets/")

	router := httptransport.NewRouter(httptransport.RouterDeps{
		Config: config.Config{
			TrustedHosts: []string{"127.0.0.1", "localhost"},
			CORSOrigins:  []string{"http://localhost:5173"},
		},
		Health:    handler.NewHealthHandler(),
		Consoles:  handler.NewConsoleHandler(application.NewConsoleServiceWithRegistry(catRepo, reg), nil),
		Search:    handler.NewSearchHandler(application.NewSearchService(reg, catRepo, nil), nil),
		Game:      handler.NewGameHandler(application.NewGameService(reg, nil), nil),
		AI:        handler.NewAIHandler(application.NewAIService(nil, ""), nil),
		Download:  handler.NewDownloadHandler(application.NewDownloadService(reg, nil), nil),
		Installed: handler.NewInstalledHandler(libSvc),
		Emulation: handler.NewEmulationHandler(emuMgr),
	})

	// 1. Storage summary
	w := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/api/emulation/storage", nil)
	req.Host = "127.0.0.1:5000"
	router.ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("GET /api/emulation/storage = %d: %s", w.Code, w.Body.String())
	}

	// 2. Cores list
	w = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodGet, "/api/emulation/cores", nil)
	req.Host = "127.0.0.1:5000"
	router.ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("GET /api/emulation/cores = %d: %s", w.Code, w.Body.String())
	}
	var coresRes domain.EmulationCoresResponse
	if err := json.Unmarshal(w.Body.Bytes(), &coresRes); err != nil || len(coresRes.Cores) == 0 {
		t.Fatalf("unexpected /api/emulation/cores payload: %+v err=%v", coresRes, err)
	}

	// 3. Firmware catalog
	w = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodGet, "/api/emulation/firmware", nil)
	req.Host = "127.0.0.1:5000"
	router.ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("GET /api/emulation/firmware = %d", w.Code)
	}

	// 4. Uninstall non-existent game with keep_saves=true returns 404 cleanly
	w = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodDelete, "/api/library/installed/RO1-missing?keep_saves=true", nil)
	req.Host = "127.0.0.1:5000"
	router.ServeHTTP(w, req)
	if w.Code != http.StatusNotFound {
		t.Fatalf("DELETE missing installed game = %d, want 404", w.Code)
	}

	// 5. Switch profile on non-existent game returns 404
	w = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodPut, "/api/games/RO1-missing/emulation/profile", bytes.NewBufferString(`{"core_id":"mgba"}`))
	req.Host = "127.0.0.1:5000"
	req.Header.Set("Content-Type", "application/json")
	router.ServeHTTP(w, req)
	if w.Code != http.StatusNotFound {
		t.Fatalf("PUT missing game profile = %d, want 404", w.Code)
	}

	// 6. Targeted firmware import with target_path=pcsx2/bios + wildcard DELETE /api/emulation/firmware/pcsx2/bios
	var bodyBuf bytes.Buffer
	mw := multipart.NewWriter(&bodyBuf)
	_ = mw.WriteField("target_path", "pcsx2/bios")
	fwPart, _ := mw.CreateFormFile("file", "my_dump.bin")
	_, _ = fwPart.Write(bytes.Repeat([]byte{0xaa}, 128))
	_ = mw.Close()

	w = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodPost, "/api/emulation/firmware/import", &bodyBuf)
	req.Host = "127.0.0.1:5000"
	req.Header.Set("Content-Type", mw.FormDataContentType())
	router.ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("POST /api/emulation/firmware/import = %d: %s", w.Code, w.Body.String())
	}

	w = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodDelete, "/api/emulation/firmware/pcsx2/bios", nil)
	req.Host = "127.0.0.1:5000"
	router.ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("DELETE /api/emulation/firmware/pcsx2/bios = %d: %s", w.Code, w.Body.String())
	}

	// 7. Support bundles list endpoint
	w = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodGet, "/api/emulation/bundles", nil)
	req.Host = "127.0.0.1:5000"
	router.ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("GET /api/emulation/bundles = %d: %s", w.Code, w.Body.String())
	}
	var bundlesRes domain.SupportBundlesResponse
	if err := json.Unmarshal(w.Body.Bytes(), &bundlesRes); err != nil || len(bundlesRes.Bundles) == 0 || bundlesRes.Bundles[0].ID != "assets" {
		t.Fatalf("unexpected /api/emulation/bundles payload: %+v err=%v", bundlesRes, err)
	}
}
