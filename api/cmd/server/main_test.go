package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"retrorb/api/internal/config"
	"retrorb/api/internal/domain"
)

func testCatalogPath(t *testing.T) string {
	t.Helper()
	p := filepath.Join("..", "..", "..", "data", "consoles-definitive.json")
	if _, err := os.Stat(p); err != nil {
		t.Fatalf("missing catalog file: %v", err)
	}
	return p
}

func exampleManifestBytes(t *testing.T) []byte {
	t.Helper()
	p := filepath.Join("..", "..", "..", "docs", "providers", "examples", "example-roms.yaml")
	raw, err := os.ReadFile(p)
	if err != nil {
		t.Fatalf("read example manifest: %v", err)
	}
	return raw
}

func baseTestConfig(t *testing.T, manifestDir string) config.Config {
	t.Helper()
	return config.Config{
		APIPort:             "5000",
		CORSOrigins:         []string{"http://127.0.0.1:5173"},
		TrustedHosts:        []string{"localhost", "127.0.0.1", "::1"},
		ConsoleCatalogPath:  testCatalogPath(t),
		ProviderManifestDir: manifestDir,
	}
}

func TestBuildAppStartsWithoutFlareSolverrBinary(t *testing.T) {
	dir := t.TempDir()
	manifest := append(exampleManifestBytes(t), []byte("\ncaptcha:\n  required: false\n  solver: flaresolverr\n  type: cloudflare\n  challenge_statuses: [403, 503]\n")...)
	if err := os.WriteFile(filepath.Join(dir, "example.yaml"), manifest, 0o600); err != nil {
		t.Fatal(err)
	}
	cfg := baseTestConfig(t, dir)
	cfg.FlareSolverrAutostart = true
	cfg.FlareSolverrBinary = filepath.Join(dir, "missing-flaresolverr")
	router, cleanup, err := buildAppWithCleanup(cfg, nil)
	if err != nil {
		t.Fatalf("API should start without FlareSolverr: %v", err)
	}
	defer cleanup()
	req := httptest.NewRequest(http.MethodGet, "/api/health", nil)
	req.Host = "127.0.0.1:5000"
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("health status = %d: %s", rec.Code, rec.Body.String())
	}
}

func TestBuildApp_EmptyManifestDirStartsEmpty(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "custom-sources")
	router, err := buildApp(baseTestConfig(t, dir), nil)
	if err != nil {
		t.Fatalf("buildApp failed: %v", err)
	}

	if info, statErr := os.Stat(dir); statErr != nil || !info.IsDir() {
		t.Fatalf("expected missing manifest dir to be auto-created: err=%v", statErr)
	}

	req := httptest.NewRequest(http.MethodGet, "/api/providers", nil)
	req.Host = "127.0.0.1:5000"
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", rec.Code, rec.Body.String())
	}
	var resp domain.ProvidersResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if len(resp.Providers) != 0 {
		t.Fatalf("expected 0 built-in providers, got %+v", resp.Providers)
	}
	if resp.ImportDir != dir {
		t.Fatalf("expected import_dir=%q, got %q", dir, resp.ImportDir)
	}
}

func TestBuildApp_LoadsDeclarativeManifestAndOverlaysConsoles(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "example-roms.yaml"), exampleManifestBytes(t), 0o600); err != nil {
		t.Fatalf("write manifest: %v", err)
	}

	router, err := buildApp(baseTestConfig(t, dir), nil)
	if err != nil {
		t.Fatalf("buildApp failed: %v", err)
	}

	// 1. Verify /api/providers lists only example_roms (no built-in Go providers)
	req := httptest.NewRequest(http.MethodGet, "/api/providers", nil)
	req.Host = "127.0.0.1:5000"
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /api/providers status = %d", rec.Code)
	}
	var provResp domain.ProvidersResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &provResp); err != nil {
		t.Fatalf("unmarshal providers: %v", err)
	}
	if len(provResp.Providers) != 1 || provResp.Providers[0].ID != "example_roms" {
		t.Fatalf("unexpected providers list: %+v", provResp.Providers)
	}
	if provResp.SourceFiles["example_roms"] != "example-roms.yaml" {
		t.Fatalf("unexpected source_files: %+v", provResp.SourceFiles)
	}

	// 2. Verify /api/consoles includes example_roms overlay on Game Boy Advance
	conReq := httptest.NewRequest(http.MethodGet, "/api/consoles", nil)
	conReq.Host = "127.0.0.1:5000"
	conRec := httptest.NewRecorder()
	router.ServeHTTP(conRec, conReq)
	if conRec.Code != http.StatusOK {
		t.Fatalf("GET /api/consoles status = %d: %s", conRec.Code, conRec.Body.String())
	}
	var cat domain.ConsoleCatalog
	if err := json.Unmarshal(conRec.Body.Bytes(), &cat); err != nil {
		t.Fatalf("unmarshal consoles: %v", err)
	}
	foundGBA := false
	for _, c := range cat.Consoles {
		if c.Name == "Game Boy Advance" {
			for _, p := range c.Providers {
				if p.Name == "example_roms" && p.ConsoleName == "gba" {
					foundGBA = true
				}
			}
		}
	}
	if !foundGBA {
		t.Fatalf("expected example_roms overlay on Game Boy Advance in /api/consoles")
	}
}

func TestBuildApp_UserDataPluginsDirStartsEmptyWithoutSeeding(t *testing.T) {
	dataDir := filepath.Join(t.TempDir(), "retrorb")
	pluginsDir := filepath.Join(dataDir, "plugins")
	cfg := baseTestConfig(t, pluginsDir)
	cfg.DataDir = dataDir

	router, err := buildApp(cfg, nil)
	if err != nil {
		t.Fatalf("buildApp failed: %v", err)
	}

	entries, err := os.ReadDir(pluginsDir)
	if err != nil {
		t.Fatalf("readdir %q: %v", pluginsDir, err)
	}
	if len(entries) != 0 {
		t.Fatalf("expected empty user-data plugins dir with no .seeded or bundled manifests, got %d entries", len(entries))
	}

	req := httptest.NewRequest(http.MethodGet, "/api/providers", nil)
	req.Host = "127.0.0.1:5000"
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /api/providers status = %d", rec.Code)
	}

	var resp domain.ProvidersResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if len(resp.Providers) != 0 {
		t.Fatalf("expected 0 providers when user-data plugins dir is empty, got %+v", resp.Providers)
	}
}

func TestBuildApp_FailsAtomicallyOnCollisionOrInvalidManifest(t *testing.T) {
	t.Run("duplicate provider ID across manifests", func(t *testing.T) {
		dir := t.TempDir()
		raw := exampleManifestBytes(t)
		if err := os.WriteFile(filepath.Join(dir, "one.yaml"), raw, 0o600); err != nil {
			t.Fatalf("write manifest: %v", err)
		}
		if err := os.WriteFile(filepath.Join(dir, "two.yaml"), raw, 0o600); err != nil {
			t.Fatalf("write manifest: %v", err)
		}
		if _, err := buildApp(baseTestConfig(t, dir), nil); err == nil || !strings.Contains(err.Error(), "duplicate") {
			t.Fatalf("expected duplicate provider error, got %v", err)
		}
	})

	t.Run("unknown canonical console name", func(t *testing.T) {
		dir := t.TempDir()
		badConsole := strings.Replace(string(exampleManifestBytes(t)), "canonical_name: Game Boy Advance", "canonical_name: Fantasy Console 9000", 1)
		if err := os.WriteFile(filepath.Join(dir, "bad-console.yaml"), []byte(badConsole), 0o600); err != nil {
			t.Fatalf("write manifest: %v", err)
		}
		if _, err := buildApp(baseTestConfig(t, dir), nil); err == nil || !strings.Contains(err.Error(), "catalog overlay") {
			t.Fatalf("expected catalog overlay error, got %v", err)
		}
	})

	t.Run("invalid YAML manifest fails whole startup", func(t *testing.T) {
		dir := t.TempDir()
		if err := os.WriteFile(filepath.Join(dir, "a-valid.yaml"), exampleManifestBytes(t), 0o600); err != nil {
			t.Fatalf("write valid manifest: %v", err)
		}
		if err := os.WriteFile(filepath.Join(dir, "b-invalid.yaml"), []byte("schema_version: 99\n"), 0o600); err != nil {
			t.Fatalf("write invalid manifest: %v", err)
		}
		if _, err := buildApp(baseTestConfig(t, dir), nil); err == nil {
			t.Fatalf("expected atomic failure on invalid manifest, got nil")
		}
	})
}
