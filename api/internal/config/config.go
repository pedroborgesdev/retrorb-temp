package config

import (
	"os"
	"path/filepath"
	"strings"
)

// Config holds runtime HTTP, catalog, and external API settings loaded from environment variables.
type Config struct {
	APIPort             string
	CORSOrigins         []string
	TrustedHosts        []string
	HFToken             string
	ConsoleCatalogPath  string
	ProviderManifestDir string
	LaunchBoxDataDir    string
	CacheDir            string
	ROMSDir             string
	AntivirusDBDir      string
	QuarantineDir       string
	EmulatorsDir        string
}

const (
	defaultPort        = "5000"
	defaultCORSOrigins = "http://127.0.0.1:5173,http://localhost:5173,http://127.0.0.1:4173,http://localhost:4173"
	defaultTrustedHost = "localhost,127.0.0.1,::1,[::1]"
)

// Load reads environment variables (with fallback to .env files) and applies project defaults.
func Load() Config {
	return loadFromDotEnvPaths(defaultDotEnvPaths())
}

func loadFromDotEnvPaths(paths []string) Config {
	fileEnv := readDotEnvFiles(paths)
	getEnv := func(key string) string {
		if val, ok := os.LookupEnv(key); ok && strings.TrimSpace(val) != "" {
			return strings.TrimSpace(val)
		}
		return strings.TrimSpace(fileEnv[key])
	}

	port := getEnv("API_PORT")
	if port == "" {
		port = defaultPort
	}

	rawOrigins := getEnv("CORS_ORIGINS")
	if rawOrigins == "" {
		rawOrigins = defaultCORSOrigins
	}

	rawHosts := getEnv("TRUSTED_HOSTS")
	if rawHosts == "" {
		rawHosts = defaultTrustedHost
	}

	romsDir := resolveROMSDir(getEnv("RETROMANCY_ROMS_DIR"))
	return Config{
		APIPort:             port,
		CORSOrigins:         splitCSV(rawOrigins),
		TrustedHosts:        splitCSV(rawHosts),
		HFToken:             getEnv("HF_TOKEN"),
		ConsoleCatalogPath:  resolveCatalogPath(getEnv("CONSOLE_CATALOG_PATH")),
		ProviderManifestDir: resolveProviderManifestDir(getEnv("PROVIDER_MANIFEST_DIR")),
		LaunchBoxDataDir:    resolveLaunchBoxDataDir(getEnv("LAUNCHBOX_DATA_DIR")),
		CacheDir:            resolveCacheDir(getEnv("RETROMANCY_CACHE_DIR")),
		ROMSDir:             romsDir,
		AntivirusDBDir:      resolveAntivirusDBDir(getEnv("RETROMANCY_ANTIVIRUS_DB_DIR")),
		QuarantineDir:       resolveQuarantineDir(getEnv("RETROMANCY_QUARANTINE_DIR"), romsDir),
		EmulatorsDir:        resolveEmulatorsDir(getEnv("RETROMANCY_EMULATORS_DIR"), romsDir),
	}
}

// defaultDotEnvPaths returns candidate .env paths from lowest to highest precedence
// (api/.env -> root/.env), supporting launches from either the repo root or api/.
func defaultDotEnvPaths() []string {
	if info, err := os.Stat(filepath.Join("cmd", "server")); err == nil && info.IsDir() {
		return []string{".env", filepath.Join("..", ".env")}
	}
	return []string{filepath.Join("api", ".env"), ".env"}
}

func readDotEnvFiles(paths []string) map[string]string {
	merged := make(map[string]string)
	for _, path := range paths {
		raw, err := os.ReadFile(path)
		if err != nil {
			continue
		}
		for k, v := range parseDotEnv(string(raw)) {
			merged[k] = v
		}
	}
	return merged
}

func parseDotEnv(content string) map[string]string {
	out := make(map[string]string)
	for _, line := range strings.Split(content, "\n") {
		trimmed := strings.TrimSpace(line)
		if trimmed == "" || strings.HasPrefix(trimmed, "#") {
			continue
		}
		if strings.HasPrefix(trimmed, "export ") {
			trimmed = strings.TrimSpace(strings.TrimPrefix(trimmed, "export "))
		}
		eq := strings.IndexByte(trimmed, '=')
		if eq <= 0 {
			continue
		}
		key := strings.TrimSpace(trimmed[:eq])
		val := strings.TrimSpace(trimmed[eq+1:])
		if len(val) >= 2 && ((val[0] == '"' && val[len(val)-1] == '"') || (val[0] == '\'' && val[len(val)-1] == '\'')) {
			val = val[1 : len(val)-1]
		}
		if key != "" {
			out[key] = val
		}
	}
	return out
}

func splitCSV(value string) []string {
	parts := strings.Split(value, ",")
	out := make([]string, 0, len(parts))
	for _, part := range parts {
		if trimmed := strings.TrimSpace(part); trimmed != "" {
			out = append(out, trimmed)
		}
	}
	return out
}

func resolveCatalogPath(override string) string {
	if override != "" {
		return override
	}
	candidates := []string{
		filepath.Join("contexto", "consoles-definitive.json"),
		filepath.Join("..", "contexto", "consoles-definitive.json"),
	}
	for _, candidate := range candidates {
		if info, err := os.Stat(candidate); err == nil && !info.IsDir() {
			return candidate
		}
	}
	return candidates[0]
}

func resolveProviderManifestDir(override string) string {
	if override != "" {
		return override
	}
	if info, err := os.Stat(filepath.Join("cmd", "server")); err == nil && info.IsDir() {
		return "providers"
	}
	if info, err := os.Stat(filepath.Join("api", "providers")); err == nil && info.IsDir() {
		return filepath.Join("api", "providers")
	}
	if info, err := os.Stat("providers"); err == nil && info.IsDir() {
		return "providers"
	}
	return filepath.Join("api", "providers")
}

func resolveLaunchBoxDataDir(override string) string {
	if override != "" {
		return override
	}
	dbCandidates := []string{
		filepath.Join("contexto", "launchbox-metadata", "data"),
		filepath.Join("..", "contexto", "launchbox-metadata", "data"),
		filepath.Join("api", "data", "launchbox"),
		filepath.Join("data", "launchbox"),
	}
	for _, dir := range dbCandidates {
		dbFile := filepath.Join(dir, "launchbox.db")
		if info, err := os.Stat(dbFile); err == nil && !info.IsDir() && info.Size() > 0 {
			return dir
		}
	}
	if info, err := os.Stat(filepath.Join("cmd", "server")); err == nil && info.IsDir() {
		return filepath.Join("data", "launchbox")
	}
	return filepath.Join("api", "data", "launchbox")
}

func resolveCacheDir(override string) string {
	if override != "" {
		return override
	}
	if base, err := os.UserCacheDir(); err == nil && strings.TrimSpace(base) != "" {
		return filepath.Join(base, "retromancy")
	}
	return filepath.Join(os.TempDir(), "retromancy-cache")
}

func resolveROMSDir(override string) string {
	if override != "" {
		if abs, err := filepath.Abs(override); err == nil {
			return abs
		}
		return override
	}
	var candidate string
	if info, err := os.Stat(filepath.Join("cmd", "server")); err == nil && info.IsDir() {
		candidate = filepath.Join("..", "ROMS")
	} else {
		candidate = "ROMS"
	}
	if abs, err := filepath.Abs(candidate); err == nil {
		return abs
	}
	return candidate
}

func resolveAntivirusDBDir(override string) string {
	if override != "" {
		return override
	}
	if info, err := os.Stat(filepath.Join("cmd", "server")); err == nil && info.IsDir() {
		return filepath.Join("data", "antivirus")
	}
	return filepath.Join("api", "data", "antivirus")
}

func resolveQuarantineDir(override, romsDir string) string {
	if override != "" {
		if abs, err := filepath.Abs(override); err == nil {
			return abs
		}
		return override
	}
	return filepath.Join(romsDir, ".quarantine")
}

func resolveEmulatorsDir(override, romsDir string) string {
	if override != "" {
		if abs, err := filepath.Abs(override); err == nil {
			return abs
		}
		return override
	}
	return filepath.Join(filepath.Dir(romsDir), "emulators")
}
