package http_test

import (
	"bytes"
	"encoding/json"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"retrorb/api/internal/application"
	"retrorb/api/internal/config"
	"retrorb/api/internal/domain"
	"retrorb/api/internal/infrastructure/catalog"
	"retrorb/api/internal/infrastructure/providers"
	httptransport "retrorb/api/internal/transport/http"
	"retrorb/api/internal/transport/http/handler"
)

func buildManagementRouter(t *testing.T, manifestDir string) http.Handler {
	t.Helper()
	catPath := realCatalogPath(t)
	reg := providers.NewRegistry()
	defReg, err := providers.NewDefinitionRegistry(reg)
	if err != nil {
		t.Fatalf("NewDefinitionRegistry failed: %v", err)
	}
	repo := catalog.NewFileRepositoryForRegistry(catPath, reg)
	gameSvc := application.NewGameService(reg, nil)
	consoleSvc := application.NewConsoleServiceWithRegistry(repo, reg)
	providerSvc := application.NewProviderService(defReg).WithManagement(
		manifestDir,
		reg,
		defReg,
		repo,
		nil,
		gameSvc.ClearCache,
	)

	cfg := config.Config{
		APIPort:             "5000",
		CORSOrigins:         []string{"http://127.0.0.1:5173", "http://localhost:5173"},
		TrustedHosts:        []string{"localhost", "127.0.0.1", "::1"},
		ConsoleCatalogPath:  catPath,
		ProviderManifestDir: manifestDir,
	}

	return httptransport.NewRouter(httptransport.RouterDeps{
		Config:    cfg,
		Health:    handler.NewHealthHandler(),
		Consoles:  handler.NewConsoleHandler(consoleSvc, nil),
		Providers: handler.NewProviderHandler(providerSvc),
		Search:    handler.NewSearchHandler(application.NewSearchService(reg, repo, nil), nil),
		Game:      handler.NewGameHandler(gameSvc, nil),
		AI:        handler.NewAIHandler(application.NewAIService(nil, ""), nil),
		Download:  handler.NewDownloadHandler(application.NewDownloadService(reg, nil), nil),
	})
}

func TestProviderImportReloadDelete_Lifecycle(t *testing.T) {
	manifestDir := t.TempDir()
	router := buildManagementRouter(t, manifestDir)

	examplePath := filepath.Join("..", "..", "..", "..", "docs", "providers", "examples", "example-roms.yaml")
	exampleBytes, err := os.ReadFile(examplePath)
	if err != nil {
		t.Fatalf("read example-roms.yaml: %v", err)
	}

	// 1. Starts empty with import_dir exposed
	req := httptest.NewRequest(http.MethodGet, "/api/providers", nil)
	req.Host = "127.0.0.1:5000"
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /api/providers status=%d body=%s", rec.Code, rec.Body.String())
	}
	var initial domain.ProvidersResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &initial); err != nil {
		t.Fatalf("unmarshal initial: %v", err)
	}
	if len(initial.Providers) != 0 || initial.ImportDir != manifestDir {
		t.Fatalf("unexpected initial providers response: %+v", initial)
	}

	// 2. Import via multipart form upload
	var bodyBuf bytes.Buffer
	writer := multipart.NewWriter(&bodyBuf)
	part, err := writer.CreateFormFile("file", "custom.yaml")
	if err != nil {
		t.Fatalf("CreateFormFile: %v", err)
	}
	if _, err := part.Write(exampleBytes); err != nil {
		t.Fatalf("write part: %v", err)
	}
	if err := writer.Close(); err != nil {
		t.Fatalf("close writer: %v", err)
	}

	importReq := httptest.NewRequest(http.MethodPost, "/api/providers/import", &bodyBuf)
	importReq.Host = "127.0.0.1:5000"
	importReq.Header.Set("Content-Type", writer.FormDataContentType())
	importRec := httptest.NewRecorder()
	router.ServeHTTP(importRec, importReq)
	if importRec.Code != http.StatusCreated {
		t.Fatalf("POST /api/providers/import status=%d body=%s", importRec.Code, importRec.Body.String())
	}
	var imported domain.ProviderImportResponse
	if err := json.Unmarshal(importRec.Body.Bytes(), &imported); err != nil {
		t.Fatalf("unmarshal import: %v", err)
	}
	if imported.Imported.ID != "example_roms" || imported.SourceFile != "example_roms.yaml" || len(imported.Providers) != 1 {
		t.Fatalf("unexpected import response: %+v", imported)
	}
	if imported.Imported.LogoURL != "https://images.example.com/logo.png" || imported.Providers[0].LogoURL != imported.Imported.LogoURL {
		t.Fatalf("expected YAML logo URL in import response: %+v", imported)
	}
	if _, err := os.Stat(filepath.Join(manifestDir, "example_roms.yaml")); err != nil {
		t.Fatalf("expected persisted YAML file on disk: %v", err)
	}

	// 3. Console catalog dynamically includes example_roms overlay on Game Boy Advance
	conReq := httptest.NewRequest(http.MethodGet, "/api/consoles", nil)
	conReq.Host = "127.0.0.1:5000"
	conRec := httptest.NewRecorder()
	router.ServeHTTP(conRec, conReq)
	if conRec.Code != http.StatusOK {
		t.Fatalf("GET /api/consoles status=%d", conRec.Code)
	}
	var cat domain.ConsoleCatalog
	if err := json.Unmarshal(conRec.Body.Bytes(), &cat); err != nil {
		t.Fatalf("unmarshal catalog: %v", err)
	}
	foundGBA := false
	for _, c := range cat.Consoles {
		if c.Name == "Game Boy Advance" {
			for _, p := range c.Providers {
				if p.Name == "example_roms" {
					foundGBA = true
				}
			}
		}
	}
	if !foundGBA {
		t.Fatal("expected example_roms in /api/consoles Game Boy Advance providers after import")
	}

	// 4. Reject invalid JSON YAML import cleanly with 400 and leave active providers intact
	badJSON := `{"filename":"bad.yaml","yaml":"schema_version: 99\n"}`
	badReq := httptest.NewRequest(http.MethodPost, "/api/providers/import", strings.NewReader(badJSON))
	badReq.Host = "127.0.0.1:5000"
	badReq.Header.Set("Content-Type", "application/json")
	badRec := httptest.NewRecorder()
	router.ServeHTTP(badRec, badReq)
	if badRec.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 on invalid YAML import, got %d body=%s", badRec.Code, badRec.Body.String())
	}

	// 5. Reload directory
	reloadReq := httptest.NewRequest(http.MethodPost, "/api/providers/reload", nil)
	reloadReq.Host = "127.0.0.1:5000"
	reloadRec := httptest.NewRecorder()
	router.ServeHTTP(reloadRec, reloadReq)
	if reloadRec.Code != http.StatusOK {
		t.Fatalf("POST /api/providers/reload status=%d body=%s", reloadRec.Code, reloadRec.Body.String())
	}
	var reloaded domain.ProvidersResponse
	if err := json.Unmarshal(reloadRec.Body.Bytes(), &reloaded); err != nil {
		t.Fatalf("unmarshal reload: %v", err)
	}
	if len(reloaded.Providers) != 1 || reloaded.SourceFiles["example_roms"] != "example_roms.yaml" {
		t.Fatalf("unexpected reload response: %+v", reloaded)
	}
	if reloaded.Providers[0].LogoURL != imported.Imported.LogoURL {
		t.Fatalf("expected logo URL to survive reload: %+v", reloaded)
	}

	// 6. Delete provider and verify disk + runtime state are updated
	delReq := httptest.NewRequest(http.MethodDelete, "/api/providers/example_roms", nil)
	delReq.Host = "127.0.0.1:5000"
	delRec := httptest.NewRecorder()
	router.ServeHTTP(delRec, delReq)
	if delRec.Code != http.StatusOK {
		t.Fatalf("DELETE /api/providers/example_roms status=%d body=%s", delRec.Code, delRec.Body.String())
	}
	var afterDel domain.ProvidersResponse
	if err := json.Unmarshal(delRec.Body.Bytes(), &afterDel); err != nil {
		t.Fatalf("unmarshal delete: %v", err)
	}
	if len(afterDel.Providers) != 0 {
		t.Fatalf("expected 0 providers after delete, got %+v", afterDel.Providers)
	}
	if _, err := os.Stat(filepath.Join(manifestDir, "example_roms.yaml")); !os.IsNotExist(err) {
		t.Fatalf("expected example_roms.yaml to be deleted from disk, stat err=%v", err)
	}

	// 7. Deleting missing provider returns 404
	missReq := httptest.NewRequest(http.MethodDelete, "/api/providers/example_roms", nil)
	missReq.Host = "127.0.0.1:5000"
	missRec := httptest.NewRecorder()
	router.ServeHTTP(missRec, missReq)
	if missRec.Code != http.StatusNotFound {
		t.Fatalf("expected 404 for missing provider delete, got %d body=%s", missRec.Code, missRec.Body.String())
	}
}
