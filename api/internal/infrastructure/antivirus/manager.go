package antivirus

import (
	"context"
	"fmt"
	"log/slog"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"retrorb/api/internal/domain"
	"retrorb/api/internal/ports"
)

const (
	defaultWorkers     = 2
	defaultQueueBuffer = 128
	scanCacheNamespace = "antivirus_scan"
	scanCacheTTL       = 30 * 24 * time.Hour
)

// Manager runs bounded concurrent local antivirus scans, deduplicates pending files,
// caches clean/infected SHA-256 outcomes per DB version, and isolates threats to quarantine.
type Manager struct {
	engine     ports.AntivirusEngine
	engineMu   sync.RWMutex
	vault      *QuarantineVault
	localCache ports.LocalCache
	logger     *slog.Logger
	workers    int

	queue chan ports.AntivirusScanRequest

	mu      sync.Mutex
	pending map[string]struct{}
	closed  bool
	wg      sync.WaitGroup
	ctx     context.Context
	cancel  context.CancelFunc
}

// NewManager initializes the AntivirusEngine, creates the QuarantineVault, and starts worker goroutines.
func NewManager(
	engine ports.AntivirusEngine,
	quarantineDir string,
	localCache ports.LocalCache,
	logger *slog.Logger,
) *Manager {
	if engine == nil {
		engine = NewDefaultEngine("")
	}
	_ = engine.Initialize(context.Background())

	ctx, cancel := context.WithCancel(context.Background())
	m := &Manager{
		engine:     engine,
		vault:      NewQuarantineVault(quarantineDir),
		localCache: localCache,
		logger:     logger,
		workers:    defaultWorkers,
		queue:      make(chan ports.AntivirusScanRequest, defaultQueueBuffer),
		pending:    make(map[string]struct{}),
		ctx:        ctx,
		cancel:     cancel,
	}
	m.wg.Add(m.workers)
	for i := 0; i < m.workers; i++ {
		go m.worker()
	}
	return m
}

func (m *Manager) Status() domain.AntivirusEngineStatus {
	m.engineMu.RLock()
	defer m.engineMu.RUnlock()
	return domain.AntivirusEngineStatus{
		Enabled:         true,
		Engine:          m.engine.Name(),
		EngineVersion:   m.engine.Version(),
		DatabaseVersion: m.engine.DatabaseVersion(),
		Available:       m.engine.Available(),
		Workers:         m.workers,
		QuarantineDir:   m.vault.Dir(),
	}
}

func (m *Manager) EnqueueScan(req ports.AntivirusScanRequest) {
	absPath := cleanPath(req.FilePath)
	if absPath == "" {
		return
	}
	req.FilePath = absPath

	m.mu.Lock()
	if m.closed {
		m.mu.Unlock()
		return
	}
	if _, exists := m.pending[absPath]; exists {
		m.mu.Unlock()
		return
	}
	m.pending[absPath] = struct{}{}
	m.mu.Unlock()

	select {
	case m.queue <- req:
	default:
		// Fallback to executing asynchronously without dropping if queue temporarily saturates.
		go m.executeRequest(req)
	}
}

func (m *Manager) ScanNow(ctx context.Context, filePath, romCode string) (domain.AntivirusReport, error) {
	absPath := cleanPath(filePath)
	return m.scanAndQuarantine(ctx, absPath, romCode)
}

func (m *Manager) RestoreQuarantined(quarantineID, destPath, allowedRoot string) error {
	return m.vault.Restore(quarantineID, destPath, allowedRoot)
}

func (m *Manager) DeleteQuarantined(quarantineID string) error {
	return m.vault.Delete(quarantineID)
}

func (m *Manager) ReloadDatabase(ctx context.Context) error {
	m.engineMu.RLock()
	defer m.engineMu.RUnlock()
	return m.engine.ReloadDatabase(ctx)
}

// ReplaceEngine initializes and atomically activates a new scanner after in-flight scans finish.
func (m *Manager) ReplaceEngine(engine ports.AntivirusEngine) error {
	if engine == nil {
		return fmt.Errorf("antivirus engine is required")
	}
	m.engineMu.Lock()
	defer m.engineMu.Unlock()
	if err := engine.Initialize(context.Background()); err != nil {
		_ = engine.Close()
		return err
	}
	old := m.engine
	m.engine = engine
	if old != nil {
		return old.Close()
	}
	return nil
}

func (m *Manager) Close() error {
	m.mu.Lock()
	if !m.closed {
		m.closed = true
		m.cancel()
		close(m.queue)
	}
	m.mu.Unlock()
	m.wg.Wait()
	m.engineMu.Lock()
	defer m.engineMu.Unlock()
	return m.engine.Close()
}

func (m *Manager) worker() {
	defer m.wg.Done()
	for req := range m.queue {
		m.executeRequest(req)
	}
}

func (m *Manager) executeRequest(req ports.AntivirusScanRequest) {
	defer func() {
		m.mu.Lock()
		delete(m.pending, req.FilePath)
		m.mu.Unlock()
	}()

	if req.OnUpdate != nil {
		req.OnUpdate(domain.AntivirusReport{
			Status:          domain.AVStatusScanning,
			Engine:          m.engine.Name(),
			EngineVersion:   m.engine.Version(),
			DatabaseVersion: m.engine.DatabaseVersion(),
		})
	}

	report, _ := m.scanAndQuarantine(m.ctx, req.FilePath, req.ROMCode)
	if req.OnUpdate != nil {
		req.OnUpdate(report)
	}
}

func (m *Manager) scanAndQuarantine(ctx context.Context, filePath, romCode string) (domain.AntivirusReport, error) {
	m.engineMu.RLock()
	defer m.engineMu.RUnlock()
	sha, _, shaErr := computeFileSHA256(filePath)
	dbVer := m.engine.DatabaseVersion()

	if shaErr == nil && sha != "" && m.localCache != nil {
		cacheKey := m.engine.Name() + "|" + dbVer + "|" + sha
		var cached domain.AntivirusReport
		if m.localCache.GetJSON(ctx, scanCacheNamespace, cacheKey, &cached) && cached.ScanComplete {
			if cached.Status == domain.AVStatusClean {
				now := time.Now().UTC().Format(time.RFC3339)
				cached.ScannedAt = &now
				return cached, nil
			}
		}
	}

	report, err := m.engine.ScanFile(ctx, filePath)
	if report.Status == domain.AVStatusClean && report.ScanComplete && report.SHA256 != "" && m.localCache != nil {
		cacheKey := m.engine.Name() + "|" + report.DatabaseVersion + "|" + report.SHA256
		m.localCache.SetJSON(context.Background(), scanCacheNamespace, cacheKey, report, scanCacheTTL)
		return report, nil
	}

	if report.Status == domain.AVStatusInfected {
		threat := "Detected.Threat"
		if report.ThreatName != nil && *report.ThreatName != "" {
			threat = *report.ThreatName
		}
		origPath := filePath
		report.OriginalPath = &origPath
		rec, qErr := m.vault.Isolate(filePath, threat, report.SHA256, romCode)
		if qErr == nil {
			report.Status = domain.AVStatusQuarantined
			qID := rec.ID
			qPath := rec.QuarantinedPath
			report.QuarantineID = &qID
			report.QuarantinedPath = &qPath
		} else {
			errMsg := qErr.Error()
			report.Error = &errMsg
			if m.logger != nil {
				m.logger.Warn("antivirus quarantine failed", "file", filePath, "threat", threat, "error", qErr)
			}
		}
	}

	return report, err
}

func cleanPath(p string) string {
	trimmed := strings.TrimSpace(p)
	if trimmed == "" {
		return ""
	}
	if abs, err := filepath.Abs(trimmed); err == nil {
		return abs
	}
	return filepath.Clean(trimmed)
}
