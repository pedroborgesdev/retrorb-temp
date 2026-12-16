//go:build !windows

package antivirus

import "os/exec"

func hideConsoleWindow(*exec.Cmd) {}
