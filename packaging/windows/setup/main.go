//go:build windows

package main

import (
	"context"
	"embed"
	"encoding/json"
	"flag"
	"fmt"
	"io/fs"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"
)

func init() {
	runtime.LockOSThread()
}

//go:embed all:ui-dist
var uiDistFS embed.FS

var embeddedVersion = "0.1.3"

type SetupContext struct {
	Mode               string `json:"mode"`
	Locale             string `json:"locale"`
	Version            string `json:"version"`
	PayloadSize        int64  `json:"payloadSize"`
	HasPayload         bool   `json:"hasPayload"`
	DefaultInstallDir  string `json:"defaultInstallDir"`
	ExistingInstallDir string `json:"existingInstallDir"`
	ExistingVersion    string `json:"existingVersion"`
	TargetDir          string `json:"targetDir"`
}

type InstallOptions struct {
	InstallDir        string `json:"installDir"`
	DesktopShortcut   bool   `json:"desktopShortcut"`
	StartMenuShortcut bool   `json:"startMenuShortcut"`
}

type UninstallOptions struct {
	RemoveUserData bool `json:"removeUserData"`
}

type FinishOptions struct {
	LaunchApp bool `json:"launchApp"`
}

type SetupEvent struct {
	Type       string  `json:"type"`
	Stage      string  `json:"stage,omitempty"`
	Percent    float64 `json:"percent,omitempty"`
	FilesDone  int     `json:"filesDone,omitempty"`
	FilesTotal int     `json:"filesTotal,omitempty"`
	Version    string  `json:"version,omitempty"`
	InstallDir string  `json:"installDir,omitempty"`
	Message    string  `json:"message,omitempty"`
}

type setupConfig struct {
	mode      string
	targetDir string
	version   string
	waitPID   int
	launch    bool
	quiet     bool
}

type setupRunner struct {
	cfg      setupConfig
	selfExe  string
	payload  EmbeddedPayloadInfo
	ctx      SetupContext
	mu       sync.Mutex
	busy     bool
	finalDir string
	wv       *framelessHost
}

func main() {
	var (
		flagUninstall = flag.Bool("uninstall", false, "run uninstaller")
		flagUpdate    = flag.Bool("update", false, "run updater")
		flagTarget    = flag.String("target", "", "target install directory")
		flagVersion   = flag.String("version", "", "target version")
		flagWaitPID   = flag.Int("wait-pid", 0, "pid to wait for exit")
		flagLaunch    = flag.Bool("launch", false, "launch app after update")
		flagQuiet     = flag.Bool("quiet", false, "quiet headless uninstall")
	)
	flag.Parse()

	selfExe, _ := os.Executable()
	payloadInfo, _ := InspectEmbeddedPayload(selfExe)

	resolvedVersion := strings.TrimSpace(*flagVersion)
	if resolvedVersion == "" {
		resolvedVersion = payloadInfo.Version
	}
	if resolvedVersion == "" {
		resolvedVersion = embeddedVersion
	}

	existingDir, existingVer := readExistingInstall()
	defDir := defaultInstallDir()

	mode := ResolveSetupMode(*flagUninstall, *flagUpdate, selfExe)

	targetDir := strings.TrimSpace(*flagTarget)
	if targetDir == "" {
		if mode == "uninstall" && selfExe != "" && isSafeInstallDirForRemoval(filepath.Dir(selfExe)) {
			targetDir = filepath.Dir(selfExe)
		} else if existingDir != "" {
			targetDir = existingDir
		} else if mode == "uninstall" && selfExe != "" {
			targetDir = filepath.Dir(selfExe)
		} else {
			targetDir = defDir
		}
	}

	cfg := setupConfig{
		mode:      mode,
		targetDir: targetDir,
		version:   resolvedVersion,
		waitPID:   *flagWaitPID,
		launch:    *flagLaunch,
		quiet:     *flagQuiet,
	}

	if cfg.mode == "uninstall" && cfg.quiet {
		_ = performUninstall(cfg.targetDir, false, nil)
		return
	}

	uiSub, err := fs.Sub(uiDistFS, "ui-dist")
	if err != nil {
		os.Exit(1)
	}
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		os.Exit(1)
	}
	srv := &http.Server{Handler: http.FileServer(http.FS(uiSub))}
	go func() { _ = srv.Serve(listener) }()
	defer srv.Close()

	wvDataDir, err := os.MkdirTemp("", "retrorb-setup-wv2-*")
	if err == nil {
		defer os.RemoveAll(wvDataDir)
	}

	winW := uint(700)
	winH := uint(540)
	title := "Retrorb Setup"
	if cfg.mode == "update" {
		winW = 460
		winH = 280
		title = "Retrorb"
	} else if cfg.mode == "uninstall" {
		winW = 620
		winH = 510
	}

	_ = os.Setenv("WEBVIEW2_DEFAULT_BACKGROUND_COLOR", "FF1B1C1E")

	wv, err := newFramelessHost(title, int(winW), int(winH), wvDataDir)
	if err != nil {
		os.Exit(1)
	}
	defer wv.Destroy()

	hwnd := wv.Window()

	var revealOnce sync.Once
	revealWindow := func() {
		revealOnce.Do(func() {
			wv.Dispatch(func() {
				wv.Show()
			})
		})
	}
	safetyRevealTimer := time.AfterFunc(1500*time.Millisecond, revealWindow)
	defer safetyRevealTimer.Stop()
	wv.onReady = func() {
		time.AfterFunc(120*time.Millisecond, revealWindow)
	}

	runner := &setupRunner{
		cfg:     cfg,
		selfExe: selfExe,
		payload: payloadInfo,
		wv:      wv,
		ctx: SetupContext{
			Mode:               cfg.mode,
			Locale:             detectSystemLocale(),
			Version:            resolvedVersion,
			PayloadSize:        payloadInfo.PayloadSize,
			HasPayload:         payloadInfo.HasPayload,
			DefaultInstallDir:  defDir,
			ExistingInstallDir: existingDir,
			ExistingVersion:    existingVer,
			TargetDir:          targetDir,
		},
	}

	_ = wv.Bind("setupGetContext", func() SetupContext {
		return runner.ctx
	})
	_ = wv.Bind("setupPickFolder", func(initial string) (string, error) {
		chosen, err := pickFolderDialog(hwnd, "Retrorb")
		if err != nil || chosen == "" {
			return initial, nil
		}
		base := filepath.Base(strings.TrimRight(chosen, `\/`))
		if !strings.EqualFold(base, "Retrorb") {
			chosen = filepath.Join(chosen, "Retrorb")
		}
		return chosen, nil
	})
	_ = wv.Bind("setupStartInstall", func(opts InstallOptions) error {
		runner.mu.Lock()
		if runner.busy {
			runner.mu.Unlock()
			return nil
		}
		runner.busy = true
		runner.mu.Unlock()
		go func() {
			defer func() {
				runner.mu.Lock()
				runner.busy = false
				runner.mu.Unlock()
			}()
			runner.runInstall(opts)
		}()
		return nil
	})
	_ = wv.Bind("setupStartUpdate", func() error {
		runner.mu.Lock()
		if runner.busy {
			runner.mu.Unlock()
			return nil
		}
		runner.busy = true
		runner.mu.Unlock()
		go func() {
			defer func() {
				runner.mu.Lock()
				runner.busy = false
				runner.mu.Unlock()
			}()
			runner.runUpdate()
		}()
		return nil
	})
	_ = wv.Bind("setupStartUninstall", func(opts UninstallOptions) error {
		runner.mu.Lock()
		if runner.busy {
			runner.mu.Unlock()
			return nil
		}
		runner.busy = true
		runner.mu.Unlock()
		go func() {
			defer func() {
				runner.mu.Lock()
				runner.busy = false
				runner.mu.Unlock()
			}()
			if err := performUninstall(runner.cfg.targetDir, opts.RemoveUserData, runner.emit); err != nil {
				runner.emit(SetupEvent{Type: "error", Message: err.Error()})
				return
			}
			runner.emit(SetupEvent{Type: "done", Percent: 100})
		}()
		return nil
	})
	_ = wv.Bind("setupFinish", func(opts FinishOptions) {
		if opts.LaunchApp {
			runner.mu.Lock()
			dir := runner.finalDir
			runner.mu.Unlock()
			if dir != "" {
				_ = launchRetrorb(filepath.Join(dir, "Retrorb.exe"))
			}
		}
		wv.Dispatch(func() {
			wv.Terminate()
		})
	})
	_ = wv.Bind("setupWindowDrag", func() {
		wv.Dispatch(func() {
			beginWindowDrag(hwnd)
		})
	})
	_ = wv.Bind("setupWindowMinimize", func() {
		wv.Dispatch(func() {
			minimizeWindow(hwnd)
		})
	})
	_ = wv.Bind("setupWindowClose", func() {
		wv.Dispatch(func() {
			wv.Terminate()
		})
	})
	_ = wv.Bind("setupWindowReady", func() {
		revealWindow()
	})

	wv.Navigate(fmt.Sprintf("http://%s/", listener.Addr().String()))
	wv.Run()
}

func (r *setupRunner) emit(ev SetupEvent) {
	raw, err := json.Marshal(ev)
	if err != nil || r.wv == nil {
		return
	}
	script := fmt.Sprintf("window.__setupEvent && window.__setupEvent(%s);", string(raw))
	r.wv.Dispatch(func() {
		r.wv.Eval(script)
	})
}

func (r *setupRunner) runInstall(opts InstallOptions) {
	if !r.payload.HasPayload {
		r.emit(SetupEvent{Type: "error", Message: "Este executável não contém o pacote do Retrorb embutido."})
		return
	}

	installDir := strings.TrimSpace(opts.InstallDir)
	if installDir == "" {
		installDir = r.ctx.DefaultInstallDir
	}
	absDir, err := filepath.Abs(installDir)
	if err != nil {
		r.emit(SetupEvent{Type: "error", Message: err.Error()})
		return
	}

	r.emit(SetupEvent{Type: "progress", Stage: "closing", Percent: 5})
	stopProcessesInDir(absDir)

	prevRec, _ := LoadInstallRecord(absDir)
	files, err := ExtractZip(context.Background(), r.selfExe, absDir, prevRec.Files, func(done, total int, _ string) {
		pct := 10.0
		if total > 0 {
			pct = 10.0 + (float64(done)/float64(total))*80.0
		}
		r.emit(SetupEvent{
			Type:       "progress",
			Stage:      "extracting",
			Percent:    pct,
			FilesDone:  done,
			FilesTotal: total,
		})
	})
	if err != nil {
		r.emit(SetupEvent{Type: "error", Message: err.Error()})
		return
	}

	r.emit(SetupEvent{Type: "progress", Stage: "finalizing", Percent: 94})

	uninstallerExe, err := CopyStubAsUninstaller(r.selfExe, absDir, r.payload.StubSize)
	if err != nil {
		r.emit(SetupEvent{Type: "error", Message: err.Error()})
		return
	}

	appExe := filepath.Join(absDir, "Retrorb.exe")
	if opts.DesktopShortcut {
		if dPath := desktopShortcutPath(); dPath != "" {
			_ = createShortcut(dPath, appExe, absDir, appExe+",0", "Retrorb")
		}
	}
	if opts.StartMenuShortcut {
		if sPath := startMenuShortcutPath(); sPath != "" {
			_ = createShortcut(sPath, appExe, absDir, appExe+",0", "Retrorb")
		}
	}

	_ = SaveInstallRecord(absDir, InstallRecord{
		Version:           r.cfg.version,
		InstallDir:        absDir,
		DesktopShortcut:   opts.DesktopShortcut,
		StartMenuShortcut: opts.StartMenuShortcut,
		Files:             files,
	})
	_ = registerUninstallEntry(absDir, r.cfg.version, uninstallerExe, computeDirectorySizeKB(absDir))

	r.mu.Lock()
	r.finalDir = absDir
	r.mu.Unlock()

	r.emit(SetupEvent{
		Type:       "done",
		Percent:    100,
		Version:    r.cfg.version,
		InstallDir: absDir,
	})
}

func (r *setupRunner) runUpdate() {
	if !r.payload.HasPayload {
		r.emit(SetupEvent{Type: "error", Message: "Este executável não contém o pacote de atualização embutido."})
		return
	}

	targetDir, err := filepath.Abs(r.cfg.targetDir)
	if err != nil {
		r.emit(SetupEvent{Type: "error", Message: err.Error()})
		return
	}

	r.emit(SetupEvent{Type: "progress", Stage: "waiting_app", Percent: 8})
	if r.cfg.waitPID > 0 {
		waitForProcessExit(r.cfg.waitPID, 15*time.Second)
	}
	stopProcessesInDir(targetDir)

	prevRec, _ := LoadInstallRecord(targetDir)
	files, err := ExtractZip(context.Background(), r.selfExe, targetDir, prevRec.Files, func(done, total int, _ string) {
		pct := 15.0
		if total > 0 {
			pct = 15.0 + (float64(done)/float64(total))*75.0
		}
		r.emit(SetupEvent{
			Type:       "progress",
			Stage:      "extracting",
			Percent:    pct,
			FilesDone:  done,
			FilesTotal: total,
		})
	})
	if err != nil {
		r.emit(SetupEvent{Type: "error", Message: err.Error()})
		return
	}

	r.emit(SetupEvent{Type: "progress", Stage: "finalizing", Percent: 95})
	uninstallerExe, err := CopyStubAsUninstaller(r.selfExe, targetDir, r.payload.StubSize)
	if err != nil {
		uninstallerExe = filepath.Join(targetDir, uninstallerBinaryName)
	}

	version := r.cfg.version
	if version == "" {
		version = prevRec.Version
	}
	_ = SaveInstallRecord(targetDir, InstallRecord{
		Version:           version,
		InstallDir:        targetDir,
		DesktopShortcut:   prevRec.DesktopShortcut,
		StartMenuShortcut: prevRec.StartMenuShortcut,
		Files:             files,
	})
	_ = registerUninstallEntry(targetDir, version, uninstallerExe, computeDirectorySizeKB(targetDir))

	if r.cfg.launch {
		r.emit(SetupEvent{Type: "progress", Stage: "launching", Percent: 99})
		_ = launchRetrorb(filepath.Join(targetDir, "Retrorb.exe"))
	}
	r.emit(SetupEvent{Type: "done", Percent: 100, Version: version, InstallDir: targetDir})
	time.Sleep(350 * time.Millisecond)
	r.wv.Dispatch(func() {
		r.wv.Terminate()
	})
}

func performUninstall(targetDir string, removeUserData bool, emit func(SetupEvent)) error {
	absDir, err := filepath.Abs(targetDir)
	if err != nil {
		return err
	}
	if emit != nil {
		emit(SetupEvent{Type: "progress", Stage: "closing", Percent: 15})
	}
	stopProcessesInDir(absDir)

	if emit != nil {
		emit(SetupEvent{Type: "progress", Stage: "removing", Percent: 45})
	}
	if dPath := desktopShortcutPath(); dPath != "" {
		_ = os.Remove(dPath)
	}
	if sPath := startMenuShortcutPath(); sPath != "" {
		_ = os.Remove(sPath)
	}
	_ = removeUninstallEntry()

	if removeUserData {
		for _, userDir := range defaultUserDataDirs() {
			if userDir != "" {
				_ = os.RemoveAll(userDir)
			}
		}
	}

	if isSafeInstallDirForRemoval(absDir) {
		selfExe, _ := os.Executable()
		absSelf, _ := filepath.Abs(selfExe)
		entries, _ := os.ReadDir(absDir)
		for _, entry := range entries {
			full := filepath.Join(absDir, entry.Name())
			if absSelf != "" && strings.EqualFold(full, absSelf) {
				continue
			}
			_ = os.RemoveAll(full)
		}
		if emit != nil {
			emit(SetupEvent{Type: "progress", Stage: "removing", Percent: 90})
		}
		if absSelf != "" && strings.HasPrefix(strings.ToLower(absSelf), strings.ToLower(absDir)+`\`) {
			scheduleSelfDelete(absDir, absSelf)
		} else {
			_ = os.RemoveAll(absDir)
		}
	}
	return nil
}
