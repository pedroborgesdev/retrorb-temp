package emulation

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"os/exec"
	"strings"
	"sync"
	"time"

	"retromancy/api/internal/domain"
	"retromancy/api/internal/ports"
)

const maxCapturedLogLines = 120

// RetroArchCLIAdapter executes RetroArch cleanly via exec.Command (no shell) on Linux & Windows.
type RetroArchCLIAdapter struct{}

func NewRetroArchCLIAdapter() *RetroArchCLIAdapter {
	return &RetroArchCLIAdapter{}
}

func (a *RetroArchCLIAdapter) Engine() string {
	return "retroarch"
}

func (a *RetroArchCLIAdapter) SupportsEnvironment(env domain.EmulationEnvironment) bool {
	return env.Supported && (env.OS == "linux" || env.OS == "windows")
}

func (a *RetroArchCLIAdapter) Launch(spec ports.EmulatorLaunchSpec) (ports.EmulatorProcess, error) {
	if strings.TrimSpace(spec.RuntimePath) == "" || strings.TrimSpace(spec.CorePath) == "" ||
		strings.TrimSpace(spec.ConfigPath) == "" || strings.TrimSpace(spec.ContentPath) == "" {
		return nil, domain.BadRequest("Argumentos incompletos para iniciar o RetroArch.")
	}

	// Never assemble shell command strings; pass explicit discrete arguments to exec.Command.
	cmd := exec.Command(
		spec.RuntimePath,
		"-L", spec.CorePath,
		"--config", spec.ConfigPath,
		spec.ContentPath,
	)
	if strings.TrimSpace(spec.RuntimeDir) != "" {
		cmd.Dir = spec.RuntimeDir
	}
	configureDetachedProcess(cmd)

	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return nil, err
	}
	stderr, err := cmd.StderrPipe()
	if err != nil {
		return nil, err
	}

	if err := cmd.Start(); err != nil {
		return nil, fmt.Errorf("iniciar RetroArch: %w", err)
	}

	proc := &cliEmulatorProcess{
		cmd:    cmd,
		doneCh: make(chan struct{}),
	}
	go proc.consumePipesAndWait(stdout, stderr)
	return proc, nil
}

type cliEmulatorProcess struct {
	cmd      *exec.Cmd
	doneCh   chan struct{}
	mu       sync.Mutex
	logs     []string
	exitCode int
	waitErr  error
}

func (p *cliEmulatorProcess) PID() int {
	if p.cmd == nil || p.cmd.Process == nil {
		return 0
	}
	return p.cmd.Process.Pid
}

func (p *cliEmulatorProcess) appendLog(line string) {
	trimmed := strings.TrimSpace(line)
	if trimmed == "" {
		return
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	p.logs = append(p.logs, trimmed)
	if len(p.logs) > maxCapturedLogLines {
		p.logs = p.logs[len(p.logs)-maxCapturedLogLines:]
	}
}

func (p *cliEmulatorProcess) consumePipesAndWait(stdout, stderr io.ReadCloser) {
	var wg sync.WaitGroup
	readPipe := func(r io.ReadCloser) {
		defer wg.Done()
		sc := bufio.NewScanner(r)
		for sc.Scan() {
			p.appendLog(sc.Text())
		}
	}
	wg.Add(2)
	go readPipe(stdout)
	go readPipe(stderr)
	wg.Wait()

	err := p.cmd.Wait()
	code := 0
	if err != nil {
		var exitErr *exec.ExitError
		if errors.As(err, &exitErr) {
			code = exitErr.ExitCode()
		} else {
			code = -1
		}
	}
	p.mu.Lock()
	p.exitCode = code
	p.waitErr = err
	p.mu.Unlock()
	close(p.doneCh)
}

func (p *cliEmulatorProcess) Stop(ctx context.Context, force bool) error {
	if p.cmd == nil || p.cmd.Process == nil {
		return nil
	}
	select {
	case <-p.doneCh:
		return nil
	default:
	}

	if force {
		return p.cmd.Process.Kill()
	}

	_ = requestGracefulProcessStop(p.cmd)
	timer := time.NewTimer(4 * time.Second)
	defer timer.Stop()
	select {
	case <-p.doneCh:
		return nil
	case <-ctx.Done():
		return p.cmd.Process.Kill()
	case <-timer.C:
		return p.cmd.Process.Kill()
	}
}

func (p *cliEmulatorProcess) Wait() (int, []string, error) {
	<-p.doneCh
	p.mu.Lock()
	defer p.mu.Unlock()
	logsCopy := append([]string(nil), p.logs...)
	return p.exitCode, logsCopy, p.waitErr
}
