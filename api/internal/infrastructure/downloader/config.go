package downloader

import (
	"os"
	"strconv"
	"strings"

	"retromancy/api/internal/ports"
)

const (
	defaultInitialConnections  = 2
	defaultMaxConnections      = 16
	defaultMinChunkSizeBytes   = int64(8 << 20) // 8 MB
	defaultRetryAttempts       = 8
	maxAllowedConnectionsLimit = 32
)

// DefaultConfig returns the recommended initial configuration for the adaptive download engine.
func DefaultConfig() ports.DownloadEngineConfig {
	return ports.DownloadEngineConfig{
		AdaptiveConcurrency:   true,
		InitialConnections:    defaultInitialConnections,
		MaxConnectionsPerHost: defaultMaxConnections,
		DynamicChunkSplitting: true,
		MinimumChunkSizeBytes: defaultMinChunkSizeBytes,
		ConnectionPooling:     true,
		ResumeEnabled:         true,
		RetryAttempts:         defaultRetryAttempts,
		RetryBackoff:          true,
		IntegrityCheck:        true,
		FallbackSequential:    true,
		MaxBytesPerSecond:     0,
	}
}

// NormalizeConfig validates and clamps engine tuning parameters to safe operating bounds.
func NormalizeConfig(cfg ports.DownloadEngineConfig) ports.DownloadEngineConfig {
	if cfg.MaxConnectionsPerHost <= 0 {
		cfg.MaxConnectionsPerHost = defaultMaxConnections
	}
	if cfg.MaxConnectionsPerHost > maxAllowedConnectionsLimit {
		cfg.MaxConnectionsPerHost = maxAllowedConnectionsLimit
	}
	if cfg.InitialConnections <= 0 {
		cfg.InitialConnections = defaultInitialConnections
	}
	if cfg.InitialConnections > cfg.MaxConnectionsPerHost {
		cfg.InitialConnections = cfg.MaxConnectionsPerHost
	}
	if cfg.MinimumChunkSizeBytes <= 0 {
		cfg.MinimumChunkSizeBytes = defaultMinChunkSizeBytes
	}
	if cfg.RetryAttempts < 0 {
		cfg.RetryAttempts = defaultRetryAttempts
	}
	if cfg.MaxBytesPerSecond < 0 {
		cfg.MaxBytesPerSecond = 0
	}
	return cfg
}

// ConfigFromEnv builds a DownloadEngineConfig starting from DefaultConfig with optional RETROMANCY_DL_* overrides.
func ConfigFromEnv() ports.DownloadEngineConfig {
	cfg := DefaultConfig()
	if raw, ok := envBool("RETROMANCY_DL_ADAPTIVE"); ok {
		cfg.AdaptiveConcurrency = raw
	}
	if raw, ok := envInt("RETROMANCY_DL_INITIAL_CONNS"); ok {
		cfg.InitialConnections = raw
	}
	if raw, ok := envInt("RETROMANCY_DL_MAX_CONNS"); ok {
		cfg.MaxConnectionsPerHost = raw
	}
	if raw, ok := envBool("RETROMANCY_DL_DYNAMIC_SPLIT"); ok {
		cfg.DynamicChunkSplitting = raw
	}
	if raw, ok := envInt64("RETROMANCY_DL_MIN_CHUNK_MB"); ok && raw > 0 {
		cfg.MinimumChunkSizeBytes = raw << 20
	}
	if raw, ok := envBool("RETROMANCY_DL_RESUME"); ok {
		cfg.ResumeEnabled = raw
	}
	if raw, ok := envInt("RETROMANCY_DL_RETRY_ATTEMPTS"); ok {
		cfg.RetryAttempts = raw
	}
	if raw, ok := envBool("RETROMANCY_DL_INTEGRITY_CHECK"); ok {
		cfg.IntegrityCheck = raw
	}
	if raw, ok := envInt64("RETROMANCY_DL_MAX_RATE_BPS"); ok {
		cfg.MaxBytesPerSecond = raw
	}
	return NormalizeConfig(cfg)
}

func envBool(key string) (bool, bool) {
	raw := strings.TrimSpace(os.Getenv(key))
	if raw == "" {
		return false, false
	}
	v, err := strconv.ParseBool(raw)
	if err != nil {
		return false, false
	}
	return v, true
}

func envInt(key string) (int, bool) {
	raw := strings.TrimSpace(os.Getenv(key))
	if raw == "" {
		return 0, false
	}
	v, err := strconv.Atoi(raw)
	if err != nil {
		return 0, false
	}
	return v, true
}

func envInt64(key string) (int64, bool) {
	raw := strings.TrimSpace(os.Getenv(key))
	if raw == "" {
		return 0, false
	}
	v, err := strconv.ParseInt(raw, 10, 64)
	if err != nil {
		return 0, false
	}
	return v, true
}
