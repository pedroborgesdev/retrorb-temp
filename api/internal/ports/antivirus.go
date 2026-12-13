package ports

import (
	"context"

	"retrorb/api/internal/domain"
)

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

type AntivirusScanRequest struct {
	FilePath string
	ROMCode  string
	OnUpdate func(domain.AntivirusReport)
}

type AntivirusService interface {
	Status() domain.AntivirusEngineStatus
	EnqueueScan(req AntivirusScanRequest)
	ScanNow(ctx context.Context, filePath, romCode string) (domain.AntivirusReport, error)
	RestoreQuarantined(quarantineID, destPath, allowedRoot string) error
	DeleteQuarantined(quarantineID string) error
	ReloadDatabase(ctx context.Context) error
	Close() error
}
