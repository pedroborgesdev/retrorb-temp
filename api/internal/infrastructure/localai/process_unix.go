//go:build !windows && !linux

package localai

import (
	"os/exec"
	"syscall"
)

func configureProcess(cmd *exec.Cmd)           { cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true} }
func containProcess(*exec.Cmd) (func(), error) { return func() {}, nil }
func killProcess(cmd *exec.Cmd) error {
	if cmd == nil || cmd.Process == nil {
		return nil
	}
	if err := syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL); err == nil {
		return nil
	}
	return cmd.Process.Kill()
}
