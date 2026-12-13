package emulation

import (
	"context"
	"fmt"
	"log/slog"
	"strings"
	"sync"
	"time"

	"retrorb/api/internal/domain"
	"retrorb/api/internal/ports"
)

type activeSession struct {
	status     domain.GameEmulationStatus
	proc       ports.EmulatorProcess
	finishedCh chan struct{}
	startedAt  time.Time
	savesDir   string
}

// ProcessManager tracks emulator launch preparation, running PIDs, logs, play time, and duplicate save-folder locks.
type ProcessManager struct {
	mu       sync.Mutex
	sessions map[string]*activeSession
	broker   *EventBroker
	logger   *slog.Logger
}

func NewProcessManager(broker *EventBroker) *ProcessManager {
	return &ProcessManager{
		sessions: make(map[string]*activeSession),
		broker:   broker,
	}
}

func (pm *ProcessManager) WithLogger(logger *slog.Logger) *ProcessManager {
	pm.logger = logger
	return pm
}

func (pm *ProcessManager) IsRunning(code string) bool {
	pm.mu.Lock()
	defer pm.mu.Unlock()
	sess, ok := pm.sessions[code]
	if !ok {
		return false
	}
	switch sess.status.State {
	case "preparing", "downloading", "extracting", "validating", "launching", "running", "stopping":
		return true
	default:
		return false
	}
}

func (pm *ProcessManager) IsAnyRunning() bool {
	pm.mu.Lock()
	defer pm.mu.Unlock()
	for _, sess := range pm.sessions {
		if sess.status.State == "running" || sess.status.State == "launching" || sess.status.State == "stopping" {
			return true
		}
	}
	return false
}

// ReserveSession prevents two simultaneous emulator instances using the same game or saves directory.
func (pm *ProcessManager) ReserveSession(code, savesDir, engine string) error {
	pm.mu.Lock()
	defer pm.mu.Unlock()

	if existing, ok := pm.sessions[code]; ok {
		switch existing.status.State {
		case "preparing", "downloading", "extracting", "validating", "launching", "running", "stopping":
			return domain.Conflict("This game is already being prepared or running.")
		}
	}
	if savesDir != "" {
		for otherCode, sess := range pm.sessions {
			if otherCode != code && sess.savesDir == savesDir &&
				(sess.status.State == "running" || sess.status.State == "launching" || sess.status.State == "stopping") {
				return domain.Conflict("Another instance is already using the same saves folder.")
			}
		}
	}

	pm.sessions[code] = &activeSession{
		savesDir: savesDir,
		status: domain.GameEmulationStatus{
			GameCode: code,
			State:    "preparing",
			Engine:   engine,
		},
	}
	return nil
}

func (pm *ProcessManager) UpdateStatus(code string, fn func(*domain.GameEmulationStatus)) domain.GameEmulationStatus {
	pm.mu.Lock()
	sess, ok := pm.sessions[code]
	if !ok {
		sess = &activeSession{status: domain.GameEmulationStatus{GameCode: code, State: "idle"}}
		pm.sessions[code] = sess
	}
	fn(&sess.status)
	snap := cloneGameStatus(sess.status)
	pm.mu.Unlock()

	if pm.broker != nil {
		pm.broker.Publish(domain.EmulationEvent{
			Type:            "game_status",
			GameCode:        code,
			State:           snap.State,
			ProgressPercent: snap.ProgressPercent,
			Message:         snap.CurrentStep,
			GameStatus:      &snap,
			Error:           snap.Error,
		})
	}
	return snap
}

func (pm *ProcessManager) AttachProcess(code, savesDir string, proc ports.EmulatorProcess, onExit func(startedAt time.Time, exitCode int, logs []string, waitErr error)) domain.GameEmulationStatus {
	now := time.Now().UTC()
	done := make(chan struct{})
	pm.mu.Lock()
	sess, ok := pm.sessions[code]
	if !ok {
		sess = &activeSession{status: domain.GameEmulationStatus{GameCode: code}}
		pm.sessions[code] = sess
	}
	sess.proc = proc
	sess.finishedCh = done
	sess.savesDir = savesDir
	sess.startedAt = now
	sess.status.State = "running"
	sess.status.PID = proc.PID()
	sess.status.StartedAt = now.Format(time.RFC3339)
	sess.status.EndedAt = ""
	sess.status.ExitCode = nil
	sess.status.ProgressPercent = 100
	sess.status.Error = ""
	snap := cloneGameStatus(sess.status)
	pm.mu.Unlock()

	if pm.broker != nil {
		pm.broker.Publish(domain.EmulationEvent{
			Type:       "game_status",
			GameCode:   code,
			State:      "running",
			GameStatus: &snap,
		})
	}

	go func() {
		defer close(done)
		exitCode, logs, waitErr := proc.Wait()
		ended := time.Now().UTC()
		if onExit != nil {
			onExit(now, exitCode, logs, waitErr)
		}
		finalSnap := pm.UpdateStatus(code, func(st *domain.GameEmulationStatus) {
			st.EndedAt = ended.Format(time.RFC3339)
			st.ExitCode = &exitCode
			st.Logs = logs
			st.PID = 0
			elapsed := int64(ended.Sub(now).Seconds())
			if elapsed > 0 {
				st.TotalPlayTimeSeconds += elapsed
			}
			if exitCode != 0 && waitErr != nil && st.State != "stopping" {
				st.State = "failed"
				st.Error = summarizeEmulatorFailure(exitCode, logs)
			} else {
				st.State = "idle"
			}
		})
		pm.mu.Lock()
		if cur, exists := pm.sessions[code]; exists && cur.proc == proc {
			cur.proc = nil
		}
		pm.mu.Unlock()
		if pm.logger != nil {
			durationSec := int64(ended.Sub(now).Seconds())
			tailLogs := tailLogLines(logs, 12)
			if finalSnap.State == "failed" {
				attrs := []any{"source", "emulation", "category", "emulation.process", "code", code, "exit_code", exitCode, "duration_s", durationSec, "error", finalSnap.Error}
				if len(tailLogs) > 0 {
					attrs = append(attrs, "logs_tail", tailLogs)
				}
				pm.logger.Error("emulator process exited with error", attrs...)
			} else {
				attrs := []any{"source", "emulation", "category", "emulation.process", "code", code, "exit_code", exitCode, "duration_s", durationSec, "state", finalSnap.State}
				if len(tailLogs) > 0 {
					attrs = append(attrs, "logs_tail", tailLogs)
				}
				pm.logger.Info("emulator process exited", attrs...)
			}
		}
		_ = finalSnap
	}()

	return snap
}

func (pm *ProcessManager) Stop(ctx context.Context, code string, force bool) (domain.GameEmulationStatus, error) {
	pm.mu.Lock()
	sess, ok := pm.sessions[code]
	if !ok || sess.proc == nil {
		pm.mu.Unlock()
		return domain.GameEmulationStatus{}, domain.NotFound("No active run found for this game.")
	}
	proc := sess.proc
	finishedCh := sess.finishedCh
	pm.mu.Unlock()

	st := pm.UpdateStatus(code, func(s *domain.GameEmulationStatus) {
		s.State = "stopping"
	})
	if pm.logger != nil {
		pm.logger.InfoContext(ctx, "stopping emulator process", "source", "emulation", "category", "emulation.stop", "code", code, "pid", proc.PID(), "force", force)
	}
	if err := proc.Stop(ctx, force); err != nil {
		if pm.logger != nil {
			pm.logger.ErrorContext(ctx, "failed to stop emulator process", "source", "emulation", "category", "emulation.stop", "code", code, "pid", proc.PID(), "error", err)
		}
		return st, err
	}
	if finishedCh != nil {
		timer := time.NewTimer(2 * time.Second)
		defer timer.Stop()
		select {
		case <-finishedCh:
		case <-ctx.Done():
		case <-timer.C:
		}
	}
	return pm.Status(code), nil
}

func (pm *ProcessManager) Status(code string) domain.GameEmulationStatus {
	pm.mu.Lock()
	defer pm.mu.Unlock()
	sess, ok := pm.sessions[code]
	if !ok {
		return domain.GameEmulationStatus{
			GameCode: code,
			State:    "idle",
		}
	}
	return cloneGameStatus(sess.status)
}

func cloneGameStatus(in domain.GameEmulationStatus) domain.GameEmulationStatus {
	out := in
	out.Steps = append([]domain.EmulationStepStatus(nil), in.Steps...)
	out.Logs = append([]string(nil), in.Logs...)
	out.MissingFirmware = append([]domain.FirmwareRequirement(nil), in.MissingFirmware...)
	if in.ExitCode != nil {
		c := *in.ExitCode
		out.ExitCode = &c
	}
	return out
}

func tailLogLines(logs []string, maxLines int) []string {
	if maxLines <= 0 || len(logs) == 0 {
		return nil
	}
	cleaned := make([]string, 0, min(len(logs), maxLines))
	for _, line := range logs {
		if trimmed := strings.TrimSpace(line); trimmed != "" {
			cleaned = append(cleaned, trimmed)
		}
	}
	if len(cleaned) == 0 {
		return nil
	}
	if len(cleaned) > maxLines {
		cleaned = cleaned[len(cleaned)-maxLines:]
	}
	return cleaned
}

func extractRetroArchSetMessage(logs []string) string {
	for i := len(logs) - 1; i >= 0; i-- {
		line := strings.TrimSpace(logs[i])
		if idx := strings.Index(line, "SET_MESSAGE:"); idx >= 0 {
			if msg := strings.TrimSpace(line[idx+len("SET_MESSAGE:"):]); msg != "" {
				return msg
			}
		}
	}
	return ""
}

func summarizeEmulatorFailure(exitCode int, logs []string) string {
	for i := len(logs) - 1; i >= 0; i-- {
		line := strings.TrimSpace(logs[i])
		if line == "" {
			continue
		}
		lower := strings.ToLower(line)
		switch {
		case strings.Contains(lower, "fusermount") || strings.Contains(lower, "cannot mount appimage"):
			return fmt.Sprintf("Failed to run RetroArch AppImage (FUSE unavailable, code %d): %s", exitCode, line)
		case strings.Contains(lower, "bios"):
			return fmt.Sprintf("The emulator exited (code %d) due to missing or incompatible BIOS: %s", exitCode, line)
		case strings.Contains(lower, "failed to load content"):
			if setMsg := extractRetroArchSetMessage(logs); setMsg != "" {
				return fmt.Sprintf("Core failed to load content (code %d): %s", exitCode, setMsg)
			}
			return fmt.Sprintf("Core failed to load content (code %d): %s", exitCode, line)
		case strings.Contains(lower, "[error]") || strings.Contains(lower, "error:") || strings.Contains(lower, "fatal"):
			return fmt.Sprintf("The emulator exited with error (code %d): %s", exitCode, line)
		}
	}
	for i := len(logs) - 1; i >= 0; i-- {
		if line := strings.TrimSpace(logs[i]); line != "" {
			return fmt.Sprintf("The emulator exited unexpectedly (code %d): %s", exitCode, line)
		}
	}
	return fmt.Sprintf("The emulator exited with unexpected code (%d).", exitCode)
}
