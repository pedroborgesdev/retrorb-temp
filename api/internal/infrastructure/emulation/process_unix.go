//go:build !windows

package emulation

import (
	"os/exec"
	"syscall"
)

func configureDetachedProcess(cmd *exec.Cmd) {

	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
}

func requestGracefulProcessStop(cmd *exec.Cmd) error {
	if cmd == nil || cmd.Process == nil {
		return nil
	}
	if err := syscall.Kill(-cmd.Process.Pid, syscall.SIGTERM); err == nil {
		return nil
	}
	return cmd.Process.Signal(syscall.SIGTERM)
}

func forceKillProcess(cmd *exec.Cmd) error {
	if cmd == nil || cmd.Process == nil {
		return nil
	}
	if err := syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL); err == nil {
		return nil
	}
	return cmd.Process.Kill()
}

func compatPathForRetroArch(path string, _ bool) string {
	return path
}

func prepareShortLaunchDir(gameDir string) (string, func()) {
	return gameDir, nil
}
