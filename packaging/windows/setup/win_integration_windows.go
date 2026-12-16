//go:build windows

package main

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"
)

const (
	uninstallRegistryKey = `Software\Microsoft\Windows\CurrentVersion\Uninstall\com.retrorb.app`
	swpFrameChanged      = 0x0020
	swpNoActivate        = 0x0010
	swHide               = 0
	swShowNormal         = 1
	swShow               = 5
	swMinimize           = 6
	wmNCLButtonDown      = 0x00A1
	htCaption            = 2
	spiGetWorkArea       = 0x0030
	wsPopup              = 0x80000000
	wsMinimizeBox        = 0x00020000
	wsSysMenu            = 0x00080000
	wsClipChildren       = 0x02000000
	gclpHbrBackground    = -10
	darkCanvasCOLORREF   = 0x001E1C1B
	dwmDarkMode          = 20
	dwmCornerPreference  = 33
	dwmRoundCorners      = 2
	bifReturnOnlyFSDirs  = 0x0001
	bifNewDialogStyle    = 0x0040
	coinitApartment      = 0x2
)

var (
	user32                  = windows.NewLazySystemDLL("user32.dll")
	gdi32                   = windows.NewLazySystemDLL("gdi32.dll")
	dwmapi                  = windows.NewLazySystemDLL("dwmapi.dll")
	shell32                 = windows.NewLazySystemDLL("shell32.dll")
	ole32                   = windows.NewLazySystemDLL("ole32.dll")
	kernel32                = windows.NewLazySystemDLL("kernel32.dll")
	procSetWindowLongPtrW   = user32.NewProc("SetWindowLongPtrW")
	procSetClassLongPtrW    = user32.NewProc("SetClassLongPtrW")
	procSetWindowPos        = user32.NewProc("SetWindowPos")
	procSystemParametersW   = user32.NewProc("SystemParametersInfoW")
	procShowWindow          = user32.NewProc("ShowWindow")
	procSetForegroundWindow = user32.NewProc("SetForegroundWindow")
	procReleaseCapture      = user32.NewProc("ReleaseCapture")
	procSendMessageW        = user32.NewProc("SendMessageW")
	procCreateSolidBrush    = gdi32.NewProc("CreateSolidBrush")
	procDwmSetWindowAttr    = dwmapi.NewProc("DwmSetWindowAttribute")
	procDwmExtendFrame      = dwmapi.NewProc("DwmExtendFrameIntoClientArea")
	procSHBrowseForFolderW  = shell32.NewProc("SHBrowseForFolderW")
	procSHGetPathFromIDList = shell32.NewProc("SHGetPathFromIDListW")
	procShellExecuteW       = shell32.NewProc("ShellExecuteW")
	procCoInitializeEx      = ole32.NewProc("CoInitializeEx")
	procCoUninitialize      = ole32.NewProc("CoUninitialize")
	procCoTaskMemFree       = ole32.NewProc("CoTaskMemFree")
	procGetLocaleName       = kernel32.NewProc("GetUserDefaultLocaleName")
)

type winRect struct {
	Left   int32
	Top    int32
	Right  int32
	Bottom int32
}

type dwmMargins struct {
	Left   int32
	Right  int32
	Top    int32
	Bottom int32
}

type browseInfoW struct {
	HwndOwner      uintptr
	PidlRoot       uintptr
	PszDisplayName *uint16
	LpszTitle      *uint16
	UlFlags        uint32
	Lpfn           uintptr
	LParam         uintptr
	IImage         int32
}

func styleFramelessWindow(hwnd uintptr, width, height int) {
	if hwnd == 0 {
		return
	}
	_, _, _ = procShowWindow.Call(hwnd, swHide)

	if brush, _, _ := procCreateSolidBrush.Call(darkCanvasCOLORREF); brush != 0 {
		gclBg := gclpHbrBackground
		_, _, _ = procSetClassLongPtrW.Call(hwnd, uintptr(gclBg), brush)
	}

	gwlStyle := -16
	style := uintptr(wsPopup | wsMinimizeBox | wsSysMenu | wsClipChildren)
	_, _, _ = procSetWindowLongPtrW.Call(hwnd, uintptr(gwlStyle), style)

	dark := uint32(1)
	_, _, _ = procDwmSetWindowAttr.Call(hwnd, dwmDarkMode, uintptr(unsafe.Pointer(&dark)), unsafe.Sizeof(dark))
	corner := uint32(dwmRoundCorners)
	_, _, _ = procDwmSetWindowAttr.Call(hwnd, dwmCornerPreference, uintptr(unsafe.Pointer(&corner)), unsafe.Sizeof(corner))
	margins := dwmMargins{Left: 1, Right: 1, Top: 1, Bottom: 1}
	_, _, _ = procDwmExtendFrame.Call(hwnd, uintptr(unsafe.Pointer(&margins)))

	var work winRect
	x := int32(120)
	y := int32(100)
	ret, _, _ := procSystemParametersW.Call(spiGetWorkArea, 0, uintptr(unsafe.Pointer(&work)), 0)
	if ret != 0 {
		workW := int(work.Right - work.Left)
		workH := int(work.Bottom - work.Top)
		x = work.Left + int32((workW-width)/2)
		y = work.Top + int32((workH-height)/2)
	}
	_, _, _ = procSetWindowPos.Call(
		hwnd,
		0,
		uintptr(x),
		uintptr(y),
		uintptr(width),
		uintptr(height),
		swpFrameChanged|swpNoActivate,
	)
}

func showWindow(hwnd uintptr) {
	if hwnd == 0 {
		return
	}
	_, _, _ = procShowWindow.Call(hwnd, swShow)
	_, _, _ = procSetForegroundWindow.Call(hwnd)
}

func beginWindowDrag(hwnd uintptr) {
	if hwnd == 0 {
		return
	}
	_, _, _ = procReleaseCapture.Call()
	_, _, _ = procSendMessageW.Call(hwnd, wmNCLButtonDown, htCaption, 0)
}

func minimizeWindow(hwnd uintptr) {
	if hwnd == 0 {
		return
	}
	_, _, _ = procShowWindow.Call(hwnd, swMinimize)
}

func pickFolderDialog(hwnd uintptr, title string) (string, error) {
	hr, _, _ := procCoInitializeEx.Call(0, coinitApartment)
	if hr == 0 || hr == 1 {
		defer procCoUninitialize.Call()
	}

	titlePtr, err := windows.UTF16PtrFromString(title)
	if err != nil {
		return "", err
	}
	displayBuf := make([]uint16, windows.MAX_PATH)
	bi := browseInfoW{
		HwndOwner:      hwnd,
		PszDisplayName: &displayBuf[0],
		LpszTitle:      titlePtr,
		UlFlags:        bifReturnOnlyFSDirs | bifNewDialogStyle,
	}
	pidl, _, _ := procSHBrowseForFolderW.Call(uintptr(unsafe.Pointer(&bi)))
	if pidl == 0 {
		return "", nil
	}
	defer procCoTaskMemFree.Call(pidl)

	pathBuf := make([]uint16, windows.MAX_PATH*2)
	ok, _, _ := procSHGetPathFromIDList.Call(pidl, uintptr(unsafe.Pointer(&pathBuf[0])))
	if ok == 0 {
		return "", nil
	}
	return windows.UTF16ToString(pathBuf), nil
}

func detectSystemLocale() string {
	buf := make([]uint16, 85)
	ret, _, _ := procGetLocaleName.Call(uintptr(unsafe.Pointer(&buf[0])), uintptr(len(buf)))
	if ret > 0 {
		name := strings.ToLower(windows.UTF16ToString(buf))
		switch {
		case strings.HasPrefix(name, "pt"):
			return "pt-BR"
		case strings.HasPrefix(name, "es"):
			return "es"
		case strings.HasPrefix(name, "de"):
			return "de"
		}
	}
	return "en"
}

func defaultInstallDir() string {
	localAppData := os.Getenv("LOCALAPPDATA")
	if strings.TrimSpace(localAppData) == "" {
		home, _ := os.UserHomeDir()
		localAppData = filepath.Join(home, "AppData", "Local")
	}
	return filepath.Join(localAppData, "Programs", "Retrorb")
}

func defaultUserDataDirs() []string {
	appData := os.Getenv("APPDATA")
	if strings.TrimSpace(appData) == "" {
		home, _ := os.UserHomeDir()
		appData = filepath.Join(home, "AppData", "Roaming")
	}
	return []string{
		filepath.Join(appData, "retrorb"),
		filepath.Join(appData, "RetroOrb"),
	}
}

func waitForProcessExit(pid int, timeout time.Duration) {
	if pid <= 0 {
		return
	}
	handle, err := windows.OpenProcess(windows.SYNCHRONIZE, false, uint32(pid))
	if err != nil {
		return
	}
	defer windows.CloseHandle(handle)

	ms := uint32(timeout.Milliseconds())
	if timeout <= 0 {
		ms = 10_000
	}
	_, _ = windows.WaitForSingleObject(handle, ms)
}

func stopProcessesInDir(installDir string) {
	absDir, err := filepath.Abs(installDir)
	if err != nil {
		return
	}
	prefix := strings.ToLower(strings.TrimRight(absDir, `\/`) + `\`)
	selfPID := uint32(os.Getpid())

	snap, err := windows.CreateToolhelp32Snapshot(windows.TH32CS_SNAPPROCESS, 0)
	if err != nil {
		return
	}
	defer windows.CloseHandle(snap)

	var entry windows.ProcessEntry32
	entry.Size = uint32(unsafe.Sizeof(entry))
	if err := windows.Process32First(snap, &entry); err != nil {
		return
	}

	var matched []uint32
	for {
		pid := entry.ProcessID
		if pid != 0 && pid != selfPID {
			name := strings.ToLower(windows.UTF16ToString(entry.ExeFile[:]))
			if name == "retrorb.exe" || name == "retrorb-api.exe" {
				if exePath := processImagePath(pid); exePath != "" {
					if strings.HasPrefix(strings.ToLower(exePath), prefix) {
						matched = append(matched, pid)
					}
				}
			}
		}
		if err := windows.Process32Next(snap, &entry); err != nil {
			break
		}
	}

	for _, pid := range matched {
		if h, err := windows.OpenProcess(windows.PROCESS_TERMINATE|windows.SYNCHRONIZE, false, pid); err == nil {
			_ = windows.TerminateProcess(h, 0)
			_, _ = windows.WaitForSingleObject(h, 3000)
			_ = windows.CloseHandle(h)
		}
	}
	if len(matched) > 0 {
		time.Sleep(250 * time.Millisecond)
	}
}

func processImagePath(pid uint32) string {
	h, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, pid)
	if err != nil {
		return ""
	}
	defer windows.CloseHandle(h)
	buf := make([]uint16, 1024)
	size := uint32(len(buf))
	if err := windows.QueryFullProcessImageName(h, 0, &buf[0], &size); err != nil {
		return ""
	}
	return windows.UTF16ToString(buf[:size])
}

func desktopShortcutPath() string {
	home, _ := os.UserHomeDir()
	return filepath.Join(home, "Desktop", "Retrorb.lnk")
}

func startMenuShortcutPath() string {
	appData := os.Getenv("APPDATA")
	if strings.TrimSpace(appData) == "" {
		home, _ := os.UserHomeDir()
		appData = filepath.Join(home, "AppData", "Roaming")
	}
	return filepath.Join(appData, "Microsoft", "Windows", "Start Menu", "Programs", "Retrorb.lnk")
}

func createShortcut(lnkPath, targetExe, workingDir, iconPath, description string) error {
	if err := os.MkdirAll(filepath.Dir(lnkPath), 0o755); err != nil {
		return err
	}
	script := `
$ws = New-Object -ComObject WScript.Shell
$s = $ws.CreateShortcut($env:RETRORB_LNK_PATH)
$s.TargetPath = $env:RETRORB_LNK_TARGET
$s.WorkingDirectory = $env:RETRORB_LNK_WORKDIR
$s.IconLocation = $env:RETRORB_LNK_ICON
$s.Description = $env:RETRORB_LNK_DESC
$s.Save()
`
	cmd := exec.Command("powershell.exe", "-NoProfile", "-NonInteractive", "-WindowStyle", "Hidden", "-Command", script)
	cmd.SysProcAttr = &syscall.SysProcAttr{
		HideWindow:    true,
		CreationFlags: windows.CREATE_NO_WINDOW,
	}
	cmd.Env = append(
		os.Environ(),
		"RETRORB_LNK_PATH="+lnkPath,
		"RETRORB_LNK_TARGET="+targetExe,
		"RETRORB_LNK_WORKDIR="+workingDir,
		"RETRORB_LNK_ICON="+iconPath,
		"RETRORB_LNK_DESC="+description,
	)
	if out, err := cmd.CombinedOutput(); err != nil {
		return fmt.Errorf("criar atalho %s: %v (%s)", lnkPath, err, strings.TrimSpace(string(out)))
	}
	return nil
}

func readExistingInstall() (string, string) {
	k, err := registry.OpenKey(registry.CURRENT_USER, uninstallRegistryKey, registry.QUERY_VALUE)
	if err != nil {
		return "", ""
	}
	defer k.Close()

	loc, _, _ := k.GetStringValue("InstallLocation")
	ver, _, _ := k.GetStringValue("DisplayVersion")
	if loc == "" {
		return "", ""
	}
	if _, statErr := os.Stat(filepath.Join(loc, "Retrorb.exe")); statErr != nil {
		return "", ""
	}
	return loc, ver
}

func registerUninstallEntry(installDir, version, uninstallerExe string, sizeKB uint32) error {
	k, _, err := registry.CreateKey(registry.CURRENT_USER, uninstallRegistryKey, registry.SET_VALUE)
	if err != nil {
		return err
	}
	defer k.Close()

	appExe := filepath.Join(installDir, "Retrorb.exe")
	_ = k.SetStringValue("DisplayName", "Retrorb")
	_ = k.SetStringValue("DisplayVersion", version)
	_ = k.SetStringValue("DisplayIcon", appExe+",0")
	_ = k.SetStringValue("Publisher", "Pedro Borges")
	_ = k.SetStringValue("InstallLocation", installDir)
	_ = k.SetStringValue("UninstallString", fmt.Sprintf(`"%s" --uninstall`, uninstallerExe))
	_ = k.SetStringValue("QuietUninstallString", fmt.Sprintf(`"%s" --uninstall --quiet`, uninstallerExe))
	_ = k.SetDWordValue("NoModify", 1)
	_ = k.SetDWordValue("NoRepair", 1)
	_ = k.SetDWordValue("EstimatedSize", sizeKB)
	return nil
}

func removeUninstallEntry() error {
	err := registry.DeleteKey(registry.CURRENT_USER, uninstallRegistryKey)
	if err == registry.ErrNotExist {
		return nil
	}
	return err
}

func launchRetrorb(exePath string) error {
	verbPtr, err := windows.UTF16PtrFromString("open")
	if err != nil {
		return err
	}
	filePtr, err := windows.UTF16PtrFromString(exePath)
	if err != nil {
		return err
	}
	dirPtr, err := windows.UTF16PtrFromString(filepath.Dir(exePath))
	if err != nil {
		return err
	}
	ret, _, _ := procShellExecuteW.Call(
		0,
		uintptr(unsafe.Pointer(verbPtr)),
		uintptr(unsafe.Pointer(filePtr)),
		0,
		uintptr(unsafe.Pointer(dirPtr)),
		swShowNormal,
	)
	if ret <= 32 {
		return fmt.Errorf("ShellExecuteW falhou com código %d", ret)
	}
	return nil
}

func isSafeInstallDirForRemoval(installDir string) bool {
	abs, err := filepath.Abs(installDir)
	if err != nil {
		return false
	}
	cleaned := filepath.Clean(abs)
	if len(cleaned) <= 3 {
		return false
	}
	if _, err := os.Stat(filepath.Join(cleaned, installRecordFilename)); err == nil {
		return true
	}
	if _, err := os.Stat(filepath.Join(cleaned, "Retrorb.exe")); err == nil {
		return true
	}
	return false
}

func scheduleSelfDelete(installDir, uninstallerExe string) {
	if !isSafeInstallDirForRemoval(installDir) {
		return
	}
	absDir, err := filepath.Abs(installDir)
	if err != nil {
		return
	}
	absExe, _ := filepath.Abs(uninstallerExe)
	cmdLine := fmt.Sprintf(`ping 127.0.0.1 -n 3 >nul & del /f /q "%s" >nul 2>&1 & rmdir /s /q "%s" >nul 2>&1`, absExe, absDir)
	cmd := exec.Command("cmd.exe", "/c", cmdLine)
	cmd.SysProcAttr = &syscall.SysProcAttr{
		HideWindow:    true,
		CreationFlags: windows.CREATE_NO_WINDOW,
	}
	_ = cmd.Start()
}
