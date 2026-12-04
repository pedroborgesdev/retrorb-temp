package ports

import (
	"context"

	"retromancy/api/internal/domain"
)

// AntivirusEngine abstracts a local virus/malware scanning backend (native libclamav CGO or pure-Go scanner).
type AntivirusEngine interface {
	Name() string
	Version() string
	DatabaseVersion() string
	Available() bool
	Initialize(ctx context.Context) error
	ScanFile(ctx context.Context, path string) (domain.AntivirusReport, error)
	ReloadDatabase(ctx context.Context) error
	Close() error
}

// AntivirusScanRequest enqueues a newly finished file for asynchronous verification.
type AntivirusScanRequest struct {
	FilePath string
	ROMCode  string
	OnUpdate func(domain.AntivirusReport)
}

// AntivirusService orchestrates worker queues, quarantine isolation, and explicit risk restoration.
type AntivirusService interface {
	Status() domain.AntivirusEngineStatus
	EnqueueScan(req AntivirusScanRequest)
	ScanNow(ctx context.Context, filePath, romCode string) (domain.AntivirusReport, error)
	RestoreQuarantined(quarantineID, destPath, allowedRoot string) error
	DeleteQuarantined(quarantineID string) error
	ReloadDatabase(ctx context.Context) error
	Close() error
}
