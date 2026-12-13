package config

import (
	"os"
	"path/filepath"
	"runtime"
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

func TestResolveDataDirLayoutAndOverrides(t *testing.T) {
	dataDir := filepath.Join(t.TempDir(), "retrorb")

	// 1. Default layout puts roms/, emulators/, plugins/, and cache/ inside <dataDir>.
	if got := resolveProviderManifestDir("", dataDir); got != filepath.Join(dataDir, "plugins") {
		t.Fatalf("default plugins dir = %q, want %q", got, filepath.Join(dataDir, "plugins"))
	}
	if got := resolveROMSDir("", dataDir); got != filepath.Join(dataDir, "roms") {
		t.Fatalf("default roms dir = %q, want %q", got, filepath.Join(dataDir, "roms"))
	}
	if got := resolveEmulatorsDir("", dataDir); got != filepath.Join(dataDir, "emulators") {
		t.Fatalf("default emulators dir = %q, want %q", got, filepath.Join(dataDir, "emulators"))
	}
	if got := resolveCacheDir("", dataDir); got != filepath.Join(dataDir, "cache") {
		t.Fatalf("default cache dir = %q, want %q", got, filepath.Join(dataDir, "cache"))
	}
	if got := resolveLogsDir("", dataDir); got != filepath.Join(dataDir, "logs") {
		t.Fatalf("default logs dir = %q, want %q", got, filepath.Join(dataDir, "logs"))
	}

	// 2. RETRORB_DATA_DIR propagates to all child folders when explicit overrides are unset.
	t.Setenv("RETRORB_DATA_DIR", dataDir)
	t.Setenv("PROVIDER_MANIFEST_DIR", "")
	t.Setenv("RETRORB_ROMS_DIR", "")
	t.Setenv("RETRORB_EMULATORS_DIR", "")
	t.Setenv("RETRORB_CACHE_DIR", "")
	t.Setenv("RETRORB_LOGS_DIR", "")

	cfg := loadFromDotEnvPaths(nil)
	if cfg.DataDir != dataDir ||
		cfg.ROMSDir != filepath.Join(dataDir, "roms") ||
		cfg.EmulatorsDir != filepath.Join(dataDir, "emulators") ||
		cfg.ProviderManifestDir != filepath.Join(dataDir, "plugins") ||
		cfg.CacheDir != filepath.Join(dataDir, "cache") ||
		cfg.LogsDir != filepath.Join(dataDir, "logs") {
		t.Fatalf("unexpected layout from RETRORB_DATA_DIR=%q: %+v", dataDir, cfg)
	}

	// 3. Explicit overrides win over RETRORB_DATA_DIR and .env files.
	envDir := t.TempDir()
	envFile := filepath.Join(envDir, ".env")
	if err := os.WriteFile(envFile, []byte("PROVIDER_MANIFEST_DIR=/from/dotenv\n"), 0o600); err != nil {
		t.Fatalf("write .env: %v", err)
	}
	cfgFromFile := loadFromDotEnvPaths([]string{envFile})
	if cfgFromFile.ProviderManifestDir != "/from/dotenv" {
		t.Fatalf("expected .env PROVIDER_MANIFEST_DIR, got %q", cfgFromFile.ProviderManifestDir)
	}

	customPlugins := filepath.Join(envDir, "custom-plugins")
	customROMS := filepath.Join(envDir, "custom-roms")
	customEmulators := filepath.Join(envDir, "custom-emus")
	t.Setenv("PROVIDER_MANIFEST_DIR", customPlugins)
	t.Setenv("RETRORB_ROMS_DIR", customROMS)
	t.Setenv("RETRORB_EMULATORS_DIR", customEmulators)

	cfgFromEnv := loadFromDotEnvPaths([]string{envFile})
	if cfgFromEnv.ProviderManifestDir != customPlugins ||
		cfgFromEnv.ROMSDir != customROMS ||
		cfgFromEnv.EmulatorsDir != customEmulators {
		t.Fatalf("expected explicit env overrides to win, got %+v", cfgFromEnv)
	}
}

func TestResolveFlareSolverrBinary(t *testing.T) {
	dataDir := filepath.Join(t.TempDir(), "retrorb")
	name := "flaresolverr"
	if runtime.GOOS == "windows" {
		name += ".exe"
	}
	want := filepath.Join(dataDir, "resources", "flaresolverr", name)
	if got := resolveFlareSolverrBinary("", dataDir); got != want {
		t.Fatalf("default FlareSolverr path = %q, want %q", got, want)
	}
	custom := filepath.Join(t.TempDir(), "custom-flare")
	if got := resolveFlareSolverrBinary(custom, dataDir); got != custom {
		t.Fatalf("explicit FlareSolverr override = %q, want %q", got, custom)
	}
}
