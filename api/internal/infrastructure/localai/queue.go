package localai

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"time"

	"retrorb/api/internal/domain"
)

type generationJob struct {
	key     string
	input   domain.DescriptionInput
	options domain.LocalAIOptions
	ctx     context.Context
	cancel  context.CancelFunc
	done    chan struct{}
	waiters int
	result  domain.DescribeResponse
	err     error
}

func (m *Manager) Generate(ctx context.Context, input domain.DescriptionInput, options domain.LocalAIOptions) (domain.DescribeResponse, error) {
	if err := ctx.Err(); err != nil {
		return domain.DescribeResponse{}, err
	}
	options = normalizeOptions(options)
	raw, _ := json.Marshal(struct {
		Input   domain.DescriptionInput
		Options domain.LocalAIOptions
	}{input, options})
	sum := sha256.Sum256(raw)
	key := hex.EncodeToString(sum[:])
	m.mu.Lock()
	if m.closed || m.removing {
		m.mu.Unlock()
		return m.unavailable("disabled"), nil
	}
	job := m.jobs[key]
	if job == nil || job.ctx.Err() != nil {
		if len(m.pending) >= 32 {
			m.mu.Unlock()
			return m.unavailable("busy"), nil
		}
		jobCtx, cancel := context.WithCancel(m.ctx)
		job = &generationJob{key: key, input: input, options: options, ctx: jobCtx, cancel: cancel, done: make(chan struct{})}
		m.jobs[key] = job
		m.pending = append(m.pending, job)
	} else {
		// The currently viewed game goes to the front of the pending work.
		for n, p := range m.pending {
			if p == job {
				m.pending = append(append(m.pending[:n], m.pending[n+1:]...), job)
				break
			}
		}
	}
	job.waiters++
	m.mu.Unlock()
	select {
	case m.wake <- struct{}{}:
	default:
	}
	defer func() {
		m.mu.Lock()
		job.waiters--
		if job.waiters == 0 {
			job.cancel()
		}
		m.mu.Unlock()
	}()
	select {
	case <-ctx.Done():
		return domain.DescribeResponse{}, ctx.Err()
	case <-job.ctx.Done():
		select {
		case <-job.done:
			return job.result, job.err
		default:
			return domain.DescribeResponse{}, job.ctx.Err()
		}
	case <-job.done:
		return job.result, job.err
	}
}

func (m *Manager) worker() {
	defer m.workerWG.Done()
	for {
		select {
		case <-m.ctx.Done():
			return
		case <-m.wake:
		}
		for {
			m.mu.Lock()
			if len(m.pending) == 0 {
				m.mu.Unlock()
				break
			}
			n := len(m.pending) - 1
			job := m.pending[n]
			m.pending = m.pending[:n]
			m.active = job
			if job.ctx.Err() == nil {
				m.pauseWhileGaming = *job.options.PauseWhileGaming
			}
			m.mu.Unlock()
			result, err := m.run(job)
			m.mu.Lock()
			job.result = result
			job.err = err
			m.active = nil
			if m.jobs[job.key] == job {
				delete(m.jobs, job.key)
			}
			close(job.done)
			m.mu.Unlock()
			job.cancel()
		}
	}
}

func (m *Manager) run(job *generationJob) (domain.DescribeResponse, error) {
	if err := job.ctx.Err(); err != nil {
		return domain.DescribeResponse{}, err
	}
	metadata, _ := json.Marshal(job.input.Metadata)
	if job.input.Description == "" && string(metadata) == "{}" {
		return m.unavailable("no_source"), nil
	}
	if m.isPaused(*job.options.PauseWhileGaming) {
		return m.unavailable("paused"), nil
	}
	if _, ok := m.installer.installed(); !ok {
		return m.unavailable("not_installed"), nil
	}
	h := m.hardware()
	if !h.Compatible {
		return m.unavailable(h.Reason), nil
	}
	if h.AvailableMemoryBytes < MinimumAvailableMemory {
		return m.unavailable("low_memory"), nil
	}
	m.opMu.Lock()
	defer m.opMu.Unlock()
	if err := job.ctx.Err(); err != nil {
		return domain.DescribeResponse{}, err
	}
	ctx, cancel := context.WithTimeout(job.ctx, GenerationTimeout)
	defer cancel()
	text, err := m.runtime.generate(ctx, job.input, job.options)
	if err != nil {
		if m.logger != nil {
			m.logger.Warn("local description unavailable", "category", "ai.local", "error", err)
		}
		if job.ctx.Err() != nil {
			return domain.DescribeResponse{}, job.ctx.Err()
		}
		if ctx.Err() != nil {
			return m.unavailable("timeout"), nil
		}
		return m.unavailable("generation_failed"), nil
	}
	return domain.DescribeResponse{Available: true, Description: &text, Model: m.installer.artifacts.Model.ID}, nil
}

func (m *Manager) isPaused(enabled bool) bool {
	if !enabled {
		return false
	}
	m.mu.Lock()
	checker := m.gameRunning
	until := m.pauseUntil
	m.mu.Unlock()
	return time.Now().Before(until) || (checker != nil && checker())
}
