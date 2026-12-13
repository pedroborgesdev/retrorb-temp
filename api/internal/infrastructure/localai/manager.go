package localai

import (
	"context"
	"fmt"
	"log/slog"
	"os"
	"sync"
	"time"

	"retrorb/api/internal/domain"
	"retrorb/api/internal/ports"
)

var _ ports.LocalDescriptionGenerator = (*Manager)(nil)
var _ ports.LocalAIController = (*Manager)(nil)

type Manager struct {
	mu                           sync.Mutex
	opMu                         sync.Mutex
	installer                    *installer
	runtime                      engine
	logger                       *slog.Logger
	hardware                     func() domain.LocalAIHardware
	ctx                          context.Context
	cancel                       context.CancelFunc
	wake                         chan struct{}
	jobs                         map[string]*generationJob
	pending                      []*generationJob
	active                       *generationJob
	workerWG                     sync.WaitGroup
	installWG                    sync.WaitGroup
	installCancel                context.CancelFunc
	installing, removing, closed bool
	progress                     int
	stage, lastError             string
	pauseWhileGaming             bool
	pauseUntil                   time.Time
	gameRunning                  func() bool
}

func NewManager(cfg Config, logger *slog.Logger) *Manager {
	i := newInstaller(cfg.Dir)
	ctx, cancel := context.WithCancel(context.Background())
	m := &Manager{installer: i, runtime: newRuntime(i), logger: logger, hardware: DetectHardware, ctx: ctx, cancel: cancel, wake: make(chan struct{}, 1), jobs: map[string]*generationJob{}, pauseWhileGaming: true}
	m.workerWG.Add(1)
	go m.worker()
	return m
}

func (m *Manager) Version() string {
	return m.installer.artifacts.Model.ID + "/" + m.installer.artifacts.Model.SHA256 + "/" + m.installer.artifacts.RuntimeVersion + "/" + PromptVersion
}

func (m *Manager) WithGameRunningChecker(checker func() bool) *Manager {
	m.mu.Lock()
	m.gameRunning = checker
	m.mu.Unlock()
	return m
}

func (m *Manager) unavailable(reason string) domain.DescribeResponse {
	return domain.DescribeResponse{Model: m.installer.artifacts.Model.ID, Reason: reason}
}

func (m *Manager) Status() domain.LocalAIStatus {
	_, installed := m.installer.installed()
	m.mu.Lock()
	st := domain.LocalAIStatus{Installed: installed, Installing: m.installing, Progress: m.progress, Stage: m.stage, Error: m.lastError}
	pause := m.pauseWhileGaming
	m.mu.Unlock()
	st.Running = m.runtime.Running()
	st.Paused = m.isPaused(pause)
	st.Model = m.installer.artifacts.Model.ID
	st.ModelBytes = m.installer.artifacts.Model.Size
	st.RuntimeVersion = m.installer.artifacts.RuntimeVersion
	st.Hardware = m.hardware()
	return st
}

func (m *Manager) Install() error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.closed || m.removing {
		return fmt.Errorf("local AI is unavailable")
	}
	if m.installing {
		return nil
	}
	if !m.hardware().Compatible {
		return fmt.Errorf("this computer does not meet the local AI requirements")
	}
	if _, ok := m.installer.installed(); ok {
		return nil
	}
	ctx, cancel := context.WithCancel(m.ctx)
	m.installCancel = cancel
	m.installing = true
	m.progress = 0
	m.stage = "runtime"
	m.lastError = ""
	m.installWG.Add(1)
	go func() {
		defer m.installWG.Done()
		defer cancel()
		m.opMu.Lock()
		err := m.installer.install(ctx, func(stage string, p int) { m.mu.Lock(); m.stage = stage; m.progress = p; m.mu.Unlock() })
		m.opMu.Unlock()
		m.mu.Lock()
		m.installing = false
		m.installCancel = nil
		if err != nil {
			m.stage = "error"
			m.lastError = err.Error()
		}
		m.mu.Unlock()
	}()
	return nil
}

func (m *Manager) cancelJobs() {
	m.mu.Lock()
	for _, job := range m.jobs {
		job.cancel()
	}
	m.mu.Unlock()
}

func (m *Manager) Stop() error { m.cancelJobs(); return m.runtime.Stop() }

func (m *Manager) Configure(options domain.LocalAIOptions) error {
	options = normalizeOptions(options)
	m.mu.Lock()
	if m.closed || m.removing {
		m.mu.Unlock()
		return fmt.Errorf("local AI is unavailable")
	}
	m.pauseWhileGaming = *options.PauseWhileGaming
	m.mu.Unlock()
	// No active game-page request exists while the settings page is mounted.
	// Unloading also applies CPU/idle changes to the next process immediately.
	return m.Stop()
}

// BeforeGameLaunch is an optional generic lifecycle hook. The emulation module
// does not know whether AI exists. The short reservation covers process startup.
func (m *Manager) BeforeGameLaunch() {
	m.mu.Lock()
	pause := m.pauseWhileGaming
	if pause {
		m.pauseUntil = time.Now().Add(5 * time.Second)
	}
	m.mu.Unlock()
	if pause {
		_ = m.Stop()
	}
}

func (m *Manager) Uninstall() error {
	m.mu.Lock()
	if m.closed || m.removing {
		m.mu.Unlock()
		return fmt.Errorf("local AI is unavailable")
	}
	m.removing = true
	if m.installCancel != nil {
		m.installCancel()
	}
	m.mu.Unlock()
	m.installWG.Wait()
	_ = m.Stop()
	m.opMu.Lock()
	err := os.RemoveAll(m.installer.dir)
	m.runtime.ResetVerification()
	m.opMu.Unlock()
	m.mu.Lock()
	m.removing = false
	m.stage = ""
	m.lastError = ""
	m.progress = 0
	m.mu.Unlock()
	return err
}

func (m *Manager) Close() error {
	m.mu.Lock()
	if m.closed {
		m.mu.Unlock()
		return nil
	}
	m.closed = true
	m.cancel()
	if m.installCancel != nil {
		m.installCancel()
	}
	for _, job := range m.jobs {
		job.cancel()
	}
	m.mu.Unlock()
	m.workerWG.Wait()
	m.installWG.Wait()
	return m.runtime.Stop()
}
