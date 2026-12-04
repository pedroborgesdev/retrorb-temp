package ports

import (
	"context"

	"retromancy/api/internal/domain"
)

// DownloadEngineConfig tunes parallel segmented downloads, adaptive concurrency, chunk splitting, and resume behavior.
type DownloadEngineConfig struct {
	AdaptiveConcurrency   bool  `json:"adaptive_concurrency"`
	InitialConnections    int   `json:"initial_connections"`
	MaxConnectionsPerHost int   `json:"max_connections_per_host"`
	DynamicChunkSplitting bool  `json:"dynamic_chunk_splitting"`
	MinimumChunkSizeBytes int64 `json:"minimum_chunk_size_bytes"`
	ConnectionPooling     bool  `json:"connection_pooling"`
	ResumeEnabled         bool  `json:"resume_enabled"`
	RetryAttempts         int   `json:"retry_attempts"`
	RetryBackoff          bool  `json:"retry_backoff"`
	IntegrityCheck        bool  `json:"integrity_check"`
	FallbackSequential    bool  `json:"fallback_sequential"`
	MaxBytesPerSecond     int64 `json:"max_bytes_per_second"`
}

// DownloadProgress reports live progress and adaptive telemetry during an active download.
type DownloadProgress struct {
	Filename          string
	ReceivedBytes     int64
	TotalBytes        *int64
	SpeedBytesPerSec  float64
	ActiveConnections int
	Segmented         bool
	Resumed           bool
}

// DownloadEngineRequest describes one download execution handed to a DownloadEngine adapter.
type DownloadEngineRequest struct {
	Target             domain.ResolvedDownloadTarget
	ResolveFreshTarget func(ctx context.Context) (domain.ResolvedDownloadTarget, error)
	DestinationPath    string
	PartialPath        string
	StatePath          string
	ExpectedSHA256     string
	OnProgress         func(DownloadProgress)
}

// DownloadEngineResult summarizes the completed and integrity-checked download on disk.
type DownloadEngineResult struct {
	Filename          string
	FinalPath         string
	TotalBytes        int64
	SHA256            string
	Segmented         bool
	Resumed           bool
	PeakConnections   int
	AvgSpeedBytesSec  float64
}

// DownloadEngine abstracts the adaptive parallel download adapter from application services.
type DownloadEngine interface {
	Download(ctx context.Context, req DownloadEngineRequest) (DownloadEngineResult, error)
	Config() DownloadEngineConfig
}

// DownloadTargetResolver optionally resolves provider URLs, cookies, and host allowlists before streaming.
type DownloadTargetResolver interface {
	ResolveTarget(ctx context.Context, source, gameURL string, fileIndex int, expectedFilename *string) (domain.ResolvedDownloadTarget, error)
}
