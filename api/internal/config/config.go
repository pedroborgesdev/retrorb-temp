package config

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
)

// Config holds runtime HTTP, catalog, and external API settings loaded from environment variables.
type Config struct {
	APIPort               string
	CORSOrigins           []string
	TrustedHosts          []string
	HFToken               string
	GitHubToken           string
	ConsoleCatalogPath    string
	DataDir               string
	ProviderManifestDir   string
	LaunchBoxDataDir      string
	CacheDir              string
	LogsDir               string
	ROMSDir               string
	AntivirusDBDir        string
	QuarantineDir         string
	EmulatorsDir          string
	FlareSolverrBinary    string
	FlareSolverrAddress   string
	FlareSolverrAutostart bool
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

	dataDir := resolveDataDir(getEnv("RETRORB_DATA_DIR"))
	romsDir := resolveROMSDir(getEnv("RETRORB_ROMS_DIR"), dataDir)
	return Config{
		APIPort:               port,
		FlareSolverrBinary:    resolveFlareSolverrBinary(getEnv("FLARESOLVERR_BINARY"), dataDir),
		FlareSolverrAddress:   getEnv("FLARESOLVERR_ADDRESS"),
		FlareSolverrAutostart: !strings.EqualFold(getEnv("FLARESOLVERR_AUTOSTART"), "false"),
		CORSOrigins:           splitCSV(rawOrigins),
		TrustedHosts:          splitCSV(rawHosts),
		HFToken:               getEnv("HF_TOKEN"),
		GitHubToken:           getEnv("GITHUB_TOKEN"),
		ConsoleCatalogPath:    resolveCatalogPath(getEnv("CONSOLE_CATALOG_PATH")),
		DataDir:               dataDir,
		ProviderManifestDir:   resolveProviderManifestDir(getEnv("PROVIDER_MANIFEST_DIR"), dataDir),
		LaunchBoxDataDir:      resolveLaunchBoxDataDir(getEnv("LAUNCHBOX_DATA_DIR"), dataDir),
		CacheDir:              resolveCacheDir(getEnv("RETRORB_CACHE_DIR"), dataDir),
		LogsDir:               resolveLogsDir(getEnv("RETRORB_LOGS_DIR"), dataDir),
		ROMSDir:               romsDir,
		AntivirusDBDir:        resolveAntivirusDBDir(getEnv("RETRORB_ANTIVIRUS_DB_DIR"), dataDir),
		QuarantineDir:         resolveQuarantineDir(getEnv("RETRORB_QUARANTINE_DIR"), romsDir),
		EmulatorsDir:          resolveEmulatorsDir(getEnv("RETRORB_EMULATORS_DIR"), dataDir),
	}
}

func resolveFlareSolverrBinary(override, dataDir string) string {
	if strings.TrimSpace(override) != "" {
		return override
	}
	name := "flaresolverr"
	if runtime.GOOS == "windows" {
		name += ".exe"
	}
	managedPath := filepath.Join(dataDir, "resources", "flaresolverr", name)
	return managedPath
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
		filepath.Join("data", "consoles-definitive.json"),
		filepath.Join("..", "data", "consoles-definitive.json"),
	}
	for _, candidate := range candidates {
		if info, err := os.Stat(candidate); err == nil && !info.IsDir() {
			return candidate
		}
	}
	return candidates[0]
}

func resolveDataDir(override string) string {
	if override != "" {
		if abs, err := filepath.Abs(override); err == nil {
			return abs
		}
		return override
	}
	if base, err := os.UserConfigDir(); err == nil && strings.TrimSpace(base) != "" {
		return filepath.Join(base, "retrorb")
	}
	return filepath.Join(os.TempDir(), "retrorb")
}

func resolveProviderManifestDir(override, dataDir string) string {
	if override != "" {
		if abs, err := filepath.Abs(override); err == nil {
			return abs
		}
		return override
	}
	return filepath.Join(dataDir, "plugins")
}

func resolveLaunchBoxDataDir(override, dataDir string) string {
	if override != "" {
		return override
	}
	dbCandidates := []string{
		filepath.Join("api", "data", "launchbox"),
		filepath.Join("data", "launchbox"),
	}
	for _, dir := range dbCandidates {
		dbFile := filepath.Join(dir, "launchbox.db")
		if info, err := os.Stat(dbFile); err == nil && !info.IsDir() && info.Size() > 0 {
			return dir
		}
	}
	return filepath.Join(dataDir, "data", "launchbox")
}

func resolveCacheDir(override, dataDir string) string {
	if override != "" {
		if abs, err := filepath.Abs(override); err == nil {
			return abs
		}
		return override
	}
	return filepath.Join(dataDir, "cache")
}

func resolveLogsDir(override, dataDir string) string {
	if override != "" {
		if abs, err := filepath.Abs(override); err == nil {
			return abs
		}
		return override
	}
	return filepath.Join(dataDir, "logs")
}

func resolveROMSDir(override, dataDir string) string {
	if override != "" {
		if abs, err := filepath.Abs(override); err == nil {
			return abs
		}
		return override
	}
	return filepath.Join(dataDir, "roms")
}

func resolveAntivirusDBDir(override, dataDir string) string {
	if override != "" {
		return override
	}
	return filepath.Join(dataDir, "data", "antivirus")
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

func resolveEmulatorsDir(override, dataDir string) string {
	if override != "" {
		if abs, err := filepath.Abs(override); err == nil {
			return abs
		}
		return override
	}
	return filepath.Join(dataDir, "emulators")
}
