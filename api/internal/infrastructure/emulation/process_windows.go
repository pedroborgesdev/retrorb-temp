//go:build windows

package emulation

import (
	"os/exec"
	"strconv"
	"syscall"
)

func configureDetachedProcess(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{
		CreationFlags: syscall.CREATE_NEW_PROCESS_GROUP,
	}
}

func requestGracefulProcessStop(cmd *exec.Cmd) error {
	if cmd == nil || cmd.Process == nil {
		return nil
	}
	// Send WM_CLOSE cleanly via taskkill without /F so RetroArch flushes saves before exiting.
	return exec.Command("taskkill", "/PID", strconv.Itoa(cmd.Process.Pid)).Run()
}

func forceKillProcess(cmd *exec.Cmd) error {
	if cmd == nil || cmd.Process == nil {
		return nil
	}
	return cmd.Process.Kill()
}
