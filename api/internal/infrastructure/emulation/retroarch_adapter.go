package emulation

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"

	"retrorb/api/internal/domain"
	"retrorb/api/internal/ports"
)

const (
	maxCapturedLogLines = 120
	maxReadLogFileBytes = 256 * 1024
)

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

	var logFilePath string
	if runtime.GOOS == "windows" {
		if f, err := os.CreateTemp("", "retrorb-retroarch-*.log"); err == nil {
			logFilePath = f.Name()
			_ = f.Close()
		}
	}

	launchSpec := spec
	launchSpec.CorePath = compatPathForRetroArch(spec.CorePath, false)
	launchSpec.ConfigPath = compatPathForRetroArch(spec.ConfigPath, false)
	launchSpec.ContentPath = compatPathForRetroArch(spec.ContentPath, false)

	args := buildRetroArchArgs(launchSpec, logFilePath)
	cmd := exec.Command(spec.RuntimePath, args...)
	if launchDir := resolveLaunchDir(spec.RuntimePath, spec.RuntimeDir); launchDir != "" {
		cmd.Dir = launchDir
	}
	_, fuseErr := exec.LookPath("fusermount")
	if env := buildLaunchEnv(runtime.GOOS, spec.RuntimePath, os.Environ(), fuseErr == nil); env != nil {
		cmd.Env = env
	}
	configureDetachedProcess(cmd)

	stdout, err := cmd.StdoutPipe()
	if err != nil {
		cleanupTempLogFile(logFilePath)
		return nil, err
	}
	stderr, err := cmd.StderrPipe()
	if err != nil {
		cleanupTempLogFile(logFilePath)
		return nil, err
	}

	if err := cmd.Start(); err != nil {
		cleanupTempLogFile(logFilePath)
		return nil, fmt.Errorf("launch RetroArch: %w", err)
	}

	proc := &cliEmulatorProcess{
		cmd:         cmd,
		doneCh:      make(chan struct{}),
		logFilePath: logFilePath,
	}
	go proc.consumePipesAndWait(stdout, stderr)
	return proc, nil
}

func buildRetroArchArgs(spec ports.EmulatorLaunchSpec, logFilePath string) []string {
	args := make([]string, 0, 9)
	if spec.Fullscreen {
		args = append(args, "-f")
	}
	if strings.TrimSpace(logFilePath) != "" {
		args = append(args, "--verbose", "--log-file", logFilePath)
	}
	args = append(args,
		"-L", spec.CorePath,
		"--config", spec.ConfigPath,
		spec.ContentPath,
	)
	return args
}

func resolveLaunchDir(runtimePath, runtimeDir string) string {
	binDir := filepath.Dir(strings.TrimSpace(runtimePath))
	rtDir := strings.TrimSpace(runtimeDir)
	if rtDir == "" {
		if binDir != "" && binDir != "." {
			return binDir
		}
		return ""
	}
	if binDir != "" && binDir != "." && isWithinDir(rtDir, binDir) {
		return binDir
	}
	return rtDir
}

func cleanupTempLogFile(path string) {
	if strings.TrimSpace(path) != "" {
		_ = os.Remove(path)
	}
}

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
	cmd         *exec.Cmd
	doneCh      chan struct{}
	logFilePath string
	mu          sync.Mutex
	logs        []string
	exitCode    int
	waitErr     error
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
	if p.logFilePath != "" {
		for _, line := range readTailLogFile(p.logFilePath, maxReadLogFileBytes) {
			p.appendLog(line)
		}
		cleanupTempLogFile(p.logFilePath)
	}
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

func readTailLogFile(path string, maxBytes int64) []string {
	f, err := os.Open(path)
	if err != nil {
		return nil
	}
	defer f.Close()

	info, err := f.Stat()
	if err != nil || info.IsDir() || info.Size() == 0 {
		return nil
	}

	var offset int64
	if maxBytes > 0 && info.Size() > maxBytes {
		offset = info.Size() - maxBytes
		if _, err := f.Seek(offset, io.SeekStart); err != nil {
			return nil
		}
	}

	raw, err := io.ReadAll(io.LimitReader(f, maxBytes))
	if err != nil || len(raw) == 0 {
		return nil
	}

	content := strings.TrimRight(strings.ReplaceAll(string(raw), "\r\n", "\n"), "\n")
	if content == "" {
		return nil
	}
	lines := strings.Split(content, "\n")
	if offset > 0 && len(lines) > 1 {
		lines = lines[1:]
	}

	out := make([]string, 0, len(lines))
	for _, line := range lines {
		if trimmed := strings.TrimSpace(line); trimmed != "" {
			out = append(out, trimmed)
		}
	}
	return out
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
