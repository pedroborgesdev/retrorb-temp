//go:build windows

package emulation

import (
	"crypto/sha256"
	"encoding/hex"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"unsafe"
)

const (
	winRetroArchMaxDirLen  = 160
	winRetroArchMaxFileLen = 220
	winMaxPathSafeLimit    = 248
)

var (
	kernel32DLL         = syscall.NewLazyDLL("kernel32.dll")
	procGetShortPathW   = kernel32DLL.NewProc("GetShortPathNameW")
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

	killCmd := exec.Command("taskkill", "/PID", strconv.Itoa(cmd.Process.Pid))
	killCmd.SysProcAttr = &syscall.SysProcAttr{
		HideWindow:    true,
		CreationFlags: 0x08000000,
	}
	return killCmd.Run()
}

func forceKillProcess(cmd *exec.Cmd) error {
	if cmd == nil || cmd.Process == nil {
		return nil
	}
	return cmd.Process.Kill()
}

func toExtendedWindowsPath(path string) string {
	clean := filepath.Clean(path)
	if strings.HasPrefix(clean, `\\?\`) {
		return clean
	}
	if strings.HasPrefix(clean, `\\`) {
		return `\\?\UNC\` + strings.TrimPrefix(clean, `\\`)
	}
	if abs, err := filepath.Abs(clean); err == nil {
		clean = abs
	}
	if len(clean) >= 2 && clean[1] == ':' {
		return `\\?\` + clean
	}
	return clean
}

func stripExtendedWindowsPath(path string) string {
	if strings.HasPrefix(path, `\\?\UNC\`) {
		return `\\` + strings.TrimPrefix(path, `\\?\UNC\`)
	}
	return strings.TrimPrefix(path, `\\?\`)
}

func windowsShortPath(path string) string {
	trimmed := strings.TrimSpace(path)
	if trimmed == "" {
		return path
	}
	query := trimmed
	if len(query) >= 240 {
		query = toExtendedWindowsPath(query)
	}
	inPtr, err := syscall.UTF16PtrFromString(query)
	if err != nil {
		return path
	}
	buf := make([]uint16, 1024)
	n, _, _ := procGetShortPathW.Call(
		uintptr(unsafe.Pointer(inPtr)),
		uintptr(unsafe.Pointer(&buf[0])),
		uintptr(len(buf)),
	)
	if n == 0 {
		return path
	}
	if int(n) >= len(buf) {
		buf = make([]uint16, n+1)
		n, _, _ = procGetShortPathW.Call(
			uintptr(unsafe.Pointer(inPtr)),
			uintptr(unsafe.Pointer(&buf[0])),
			uintptr(len(buf)),
		)
		if n == 0 || int(n) >= len(buf) {
			return path
		}
	}
	short := stripExtendedWindowsPath(syscall.UTF16ToString(buf[:n]))
	if short == "" {
		return path
	}
	return short
}

func compatPathForRetroArch(path string, isDir bool) string {
	trimmed := strings.TrimSpace(path)
	if trimmed == "" {
		return path
	}
	if isDir {
		if len(trimmed) < winRetroArchMaxDirLen {
			return trimmed
		}
		if short := windowsShortPath(trimmed); len(short) < len(trimmed) {
			return short
		}
		return trimmed
	}

	if len(trimmed) < winRetroArchMaxFileLen {
		return trimmed
	}
	dir := filepath.Dir(trimmed)
	base := filepath.Base(trimmed)
	if dir != "" && dir != "." {
		if shortDir := windowsShortPath(dir); len(shortDir) < len(dir) {
			candidate := filepath.Join(shortDir, base)
			if len(candidate) < winMaxPathSafeLimit {
				return candidate
			}
		}
	}
	if short := windowsShortPath(trimmed); len(short) < len(trimmed) {
		return short
	}
	return trimmed
}

func prepareShortLaunchDir(gameDir string) (string, func()) {
	shortDir := compatPathForRetroArch(gameDir, true)
	if len(shortDir) < winRetroArchMaxDirLen {
		return shortDir, nil
	}

	absTarget, err := filepath.Abs(gameDir)
	if err != nil {
		return shortDir, nil
	}
	sum := sha256.Sum256([]byte(strings.ToLower(absTarget)))
	linkRoot := filepath.Join(os.TempDir(), "rbl")
	if err := os.MkdirAll(linkRoot, 0o755); err != nil {
		return shortDir, nil
	}
	linkPath := filepath.Join(linkRoot, hex.EncodeToString(sum[:6]))
	if len(linkPath) >= len(shortDir) {
		return shortDir, nil
	}
	_ = os.Remove(linkPath)

	cmd := exec.Command("cmd", "/c", "mklink", "/J", linkPath, absTarget)
	cmd.SysProcAttr = &syscall.SysProcAttr{
		HideWindow:    true,
		CreationFlags: 0x08000000,
	}
	if err := cmd.Run(); err != nil {
		return shortDir, nil
	}
	if info, err := os.Stat(linkPath); err != nil || !info.IsDir() {
		_ = os.Remove(linkPath)
		return shortDir, nil
	}
	return linkPath, func() {
		_ = os.Remove(linkPath)
	}
}
