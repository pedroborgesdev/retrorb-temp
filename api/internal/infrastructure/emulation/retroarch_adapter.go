package emulation

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"runtime"
	"strings"
	"sync"
	"time"

	"retrorb/api/internal/domain"
	"retrorb/api/internal/ports"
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
		return nil, domain.BadRequest("Incomplete arguments to launch RetroArch.")
	}

	// Never assemble shell command strings; pass explicit discrete arguments to exec.Command.
	args := make([]string, 0, 6)
	if spec.Fullscreen {
		args = append(args, "-f")
	}
	args = append(args,
		"-L", spec.CorePath,
		"--config", spec.ConfigPath,
		spec.ContentPath,
	)
	cmd := exec.Command(spec.RuntimePath, args...)
	if strings.TrimSpace(spec.RuntimeDir) != "" {
		cmd.Dir = spec.RuntimeDir
	}
	_, fuseErr := exec.LookPath("fusermount")
	if env := buildLaunchEnv(runtime.GOOS, spec.RuntimePath, os.Environ(), fuseErr == nil); env != nil {
		cmd.Env = env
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
		return nil, fmt.Errorf("launch RetroArch: %w", err)
	}

	proc := &cliEmulatorProcess{
		cmd:    cmd,
		doneCh: make(chan struct{}),
	}
	go proc.consumePipesAndWait(stdout, stderr)
	return proc, nil
}

// buildLaunchEnv prepares Linux-specific environment overrides for RetroArch (such as
// preferring XWayland over RetroArch's buggy native Wayland xdg_toplevel fullscreen init
// when DISPLAY is available, and enabling APPIMAGE_EXTRACT_AND_RUN when fusermount is absent).
func buildLaunchEnv(goos, runtimePath string, baseEnv []string, hasFusermount bool) []string {
	if goos != "linux" {
		return nil
	}

	envVal := func(key string) string {
		prefix := key + "="
		for _, entry := range baseEnv {
			if strings.HasPrefix(entry, prefix) {
				return strings.TrimPrefix(entry, prefix)
			}
		}
		return ""
	}

	forceXWayland := envVal("WAYLAND_DISPLAY") != "" &&
		envVal("DISPLAY") != "" &&
		envVal("RETRORB_ALLOW_WAYLAND") != "1"
	needSDLX11 := forceXWayland && envVal("SDL_VIDEODRIVER") == ""
	needAppImageExtract := strings.HasSuffix(strings.ToLower(runtimePath), ".appimage") &&
		envVal("APPIMAGE_EXTRACT_AND_RUN") == "" &&
		!hasFusermount

	if !forceXWayland && !needAppImageExtract {
		return nil
	}

	out := append([]string(nil), baseEnv...)
	setEnv := func(key, value string) {
		prefix := key + "="
		for i, entry := range out {
			if strings.HasPrefix(entry, prefix) {
				out[i] = prefix + value
				return
			}
		}
		out = append(out, prefix+value)
	}

	if forceXWayland {
		// Empty string makes libwayland's wl_display_connect fail immediately instead of falling back to wayland-0.
		setEnv("WAYLAND_DISPLAY", "")
		if needSDLX11 {
			setEnv("SDL_VIDEODRIVER", "x11")
		}
	}
	if needAppImageExtract {
		setEnv("APPIMAGE_EXTRACT_AND_RUN", "1")
	}
	return out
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

	forceAndWait := func() error {
		killErr := forceKillProcess(p.cmd)
		waitTimer := time.NewTimer(2 * time.Second)
		defer waitTimer.Stop()
		select {
		case <-p.doneCh:
			return nil
		case <-waitTimer.C:
			return killErr
		}
	}

	if force {
		return forceAndWait()
	}

	_ = requestGracefulProcessStop(p.cmd)
	timer := time.NewTimer(4 * time.Second)
	defer timer.Stop()
	select {
	case <-p.doneCh:
		return nil
	case <-ctx.Done():
		return forceAndWait()
	case <-timer.C:
		return forceAndWait()
	}
}

func (p *cliEmulatorProcess) Wait() (int, []string, error) {
	<-p.doneCh
	p.mu.Lock()
	defer p.mu.Unlock()
	logsCopy := append([]string(nil), p.logs...)
	return p.exitCode, logsCopy, p.waitErr
}
