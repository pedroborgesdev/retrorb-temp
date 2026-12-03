package config

import (
	"os"
	"path/filepath"
	"testing"
)

func TestParseDotEnv(t *testing.T) {
	raw := `
# comment line
SOME_VALUE="quoted-secret"
export HF_TOKEN='hf-single-quoted'
API_PORT = 5055
EMPTY=
INVALID_LINE
`
	parsed := parseDotEnv(raw)
	if parsed["SOME_VALUE"] != "quoted-secret" {
		t.Fatalf("unexpected SOME_VALUE: %q", parsed["SOME_VALUE"])
	}
	if parsed["HF_TOKEN"] != "hf-single-quoted" {
		t.Fatalf("unexpected HF_TOKEN: %q", parsed["HF_TOKEN"])
	}
	if parsed["API_PORT"] != "5055" {
		t.Fatalf("unexpected API_PORT: %q", parsed["API_PORT"])
	}
	if v, ok := parsed["EMPTY"]; !ok || v != "" {
		t.Fatalf("expected EMPTY key to exist with empty string, got ok=%v val=%q", ok, v)
	}
}

func TestLoadFromDotEnvPaths_Precedence(t *testing.T) {
	dir := t.TempDir()
	apiEnv := filepath.Join(dir, "api.env")
	rootEnv := filepath.Join(dir, "root.env")

	if err := os.WriteFile(apiEnv, []byte("API_PORT=5001\n"), 0o600); err != nil {
		t.Fatalf("write api.env: %v", err)
	}
	if err := os.WriteFile(rootEnv, []byte("API_PORT=5002\nHF_TOKEN=from-root-env\n"), 0o600); err != nil {
		t.Fatalf("write root.env: %v", err)
	}

	t.Setenv("API_PORT", "5009")
	t.Setenv("HF_TOKEN", "")

	cfg := loadFromDotEnvPaths([]string{apiEnv, rootEnv})
	if cfg.APIPort != "5009" {
		t.Fatalf("expected process env API_PORT to override files, got %q", cfg.APIPort)
	}
	if cfg.HFToken != "from-root-env" {
		t.Fatalf("expected HF_TOKEN from root.env, got %q", cfg.HFToken)
	}
}

func TestResolveProviderManifestDir_RootAPIAndOverride(t *testing.T) {
	// Explicit override (even non-existent) is preserved verbatim.
	if got := resolveProviderManifestDir("/tmp/custom-providers-dir"); got != "/tmp/custom-providers-dir" {
		t.Fatalf("expected explicit override, got %q", got)
	}

	origWD, err := os.Getwd()
	if err != nil {
		t.Fatalf("getwd: %v", err)
	}
	t.Cleanup(func() { _ = os.Chdir(origWD) })

	// Launching from repository root resolves to api/providers.
	rootDir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(rootDir, "api", "providers"), 0o755); err != nil {
		t.Fatalf("mkdir root api/providers: %v", err)
	}
	if err := os.Chdir(rootDir); err != nil {
		t.Fatalf("chdir rootDir: %v", err)
	}
	if got := resolveProviderManifestDir(""); got != filepath.Join("api", "providers") {
		t.Fatalf("from repo root expected %q, got %q", filepath.Join("api", "providers"), got)
	}

	// Launching from api/ directory resolves to providers.
	apiDir := filepath.Join(rootDir, "api")
	if err := os.MkdirAll(filepath.Join(apiDir, "cmd", "server"), 0o755); err != nil {
		t.Fatalf("mkdir api/cmd/server: %v", err)
	}
	if err := os.Chdir(apiDir); err != nil {
		t.Fatalf("chdir apiDir: %v", err)
	}
	if got := resolveProviderManifestDir(""); got != "providers" {
		t.Fatalf("from api/ expected %q, got %q", "providers", got)
	}

	// Process env overrides .env file for PROVIDER_MANIFEST_DIR.
	envFile := filepath.Join(rootDir, ".env")
	if err := os.WriteFile(envFile, []byte("PROVIDER_MANIFEST_DIR=/from/dotenv\n"), 0o600); err != nil {
		t.Fatalf("write .env: %v", err)
	}
	t.Setenv("PROVIDER_MANIFEST_DIR", "")
	cfgFromFile := loadFromDotEnvPaths([]string{envFile})
	if cfgFromFile.ProviderManifestDir != "/from/dotenv" {
		t.Fatalf("expected .env PROVIDER_MANIFEST_DIR, got %q", cfgFromFile.ProviderManifestDir)
	}

	t.Setenv("PROVIDER_MANIFEST_DIR", "/from/env")
	cfgFromEnv := loadFromDotEnvPaths([]string{envFile})
	if cfgFromEnv.ProviderManifestDir != "/from/env" {
		t.Fatalf("expected process env PROVIDER_MANIFEST_DIR, got %q", cfgFromEnv.ProviderManifestDir)
	}
}
