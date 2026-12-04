package emulation

import (
	"context"
	"sync"
	"time"

	"retromancy/api/internal/domain"
	"retromancy/api/internal/ports"
)

type activeSession struct {
	status    domain.GameEmulationStatus
	proc      ports.EmulatorProcess
	startedAt time.Time
	savesDir  string
}

// ProcessManager tracks emulator launch preparation, running PIDs, logs, play time, and duplicate save-folder locks.
type ProcessManager struct {
	mu       sync.Mutex
	sessions map[string]*activeSession
	broker   *EventBroker
}

func NewProcessManager(broker *EventBroker) *ProcessManager {
	return &ProcessManager{
		sessions: make(map[string]*activeSession),
		broker:   broker,
	}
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
			return domain.Conflict("Este jogo já está em preparação ou execução.")
		}
	}
	if savesDir != "" {
		for otherCode, sess := range pm.sessions {
			if otherCode != code && sess.savesDir == savesDir &&
				(sess.status.State == "running" || sess.status.State == "launching" || sess.status.State == "stopping") {
				return domain.Conflict("Outra instância já está utilizando a mesma pasta de saves.")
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
	pm.mu.Lock()
	sess, ok := pm.sessions[code]
	if !ok {
		sess = &activeSession{status: domain.GameEmulationStatus{GameCode: code}}
		pm.sessions[code] = sess
	}
	sess.proc = proc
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
				st.Error = "O emulador encerrou com código inesperado."
			} else {
				st.State = "idle"
			}
		})
		pm.mu.Lock()
		if cur, exists := pm.sessions[code]; exists && cur.proc == proc {
			cur.proc = nil
		}
		pm.mu.Unlock()
		_ = finalSnap
	}()

	return snap
}

func (pm *ProcessManager) Stop(ctx context.Context, code string, force bool) (domain.GameEmulationStatus, error) {
	pm.mu.Lock()
	sess, ok := pm.sessions[code]
	if !ok || sess.proc == nil {
		pm.mu.Unlock()
		return domain.GameEmulationStatus{}, domain.NotFound("Nenhuma execução ativa encontrada para este jogo.")
	}
	proc := sess.proc
	pm.mu.Unlock()

	st := pm.UpdateStatus(code, func(s *domain.GameEmulationStatus) {
		s.State = "stopping"
	})
	if err := proc.Stop(ctx, force); err != nil {
		return st, err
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
