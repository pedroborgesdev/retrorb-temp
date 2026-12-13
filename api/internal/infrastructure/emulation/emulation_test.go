package emulation

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"hash/crc32"
	"image"
	"image/color"
	"image/png"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"retrorb/api/internal/application"
	"retrorb/api/internal/domain"
	"retrorb/api/internal/infrastructure/antivirus"
	"retrorb/api/internal/infrastructure/catalog"
	"retrorb/api/internal/ports"
)

type fakeProcess struct {
	pid      int
	doneCh   chan struct{}
	exitCode int
	logs     []string
	once     sync.Once
}

func newFakeProcess(pid int) *fakeProcess {
	return &fakeProcess{
		pid:    pid,
		doneCh: make(chan struct{}),
		logs:   []string{"RetroArch initialized cleanly"},
	}
}

func (p *fakeProcess) PID() int { return p.pid }

func (p *fakeProcess) Stop(_ context.Context, _ bool) error {
	p.once.Do(func() {
		close(p.doneCh)
	})
	return nil
}

func (p *fakeProcess) Wait() (int, []string, error) {
	<-p.doneCh
	return p.exitCode, p.logs, nil
}

type fakeAdapter struct {
	mu       sync.Mutex
	launches []ports.EmulatorLaunchSpec
	procs    []*fakeProcess
	autoExit bool
}

func (a *fakeAdapter) Engine() string { return "retroarch" }

func (a *fakeAdapter) SupportsEnvironment(env domain.EmulationEnvironment) bool {
	return env.Supported
}

func (a *fakeAdapter) Launch(spec ports.EmulatorLaunchSpec) (ports.EmulatorProcess, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.launches = append(a.launches, spec)
	proc := newFakeProcess(4100 + len(a.launches))
	a.procs = append(a.procs, proc)
	if a.autoExit {
		go func() {
			time.Sleep(20 * time.Millisecond)
			_ = proc.Stop(context.Background(), false)
		}()
	}
	return proc, nil
}

func buildTestZipBytes(t *testing.T, files map[string][]byte) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	for name, content := range files {
		w, err := zw.Create(name)
		if err != nil {
			t.Fatalf("zip create %s: %v", name, err)
		}
		if _, err := w.Write(content); err != nil {
			t.Fatalf("zip write %s: %v", name, err)
		}
	}
	if err := zw.Close(); err != nil {
		t.Fatalf("zip close: %v", err)
	}
	return buf.Bytes()
}

func validELFBytes(tag string) []byte {
	b := []byte{0x7f, 'E', 'L', 'F', 2, 1, 1, 0}
	return append(b, []byte(tag)...)
}

func validPEBytes(tag string) []byte {
	b := []byte{'M', 'Z', 0x90, 0x00}
	return append(b, []byte(tag)...)
}

func crc32Hex(data []byte) string {
	h := crc32.ChecksumIEEE(data)
	return strings.ToLower(strings.ReplaceAll(strings.TrimSpace(
		func() string {
			s := ""
			for i := 7; i >= 0; i-- {
				n := (h >> (i * 4)) & 0xf
				if n < 10 {
					s += string(rune('0' + n))
				} else {
					s += string(rune('a' + (n - 10)))
				}
			}
			return s
		}(),
	), " ", ""))
}

func setupCatalogFixtureDir(t *testing.T) string {
	t.Helper()
	catPath := filepath.Join(t.TempDir(), "consoles.json")
	payload := `{
  "consoles": [
    {"name": "Game Boy Advance", "correlative_names": ["Game Boy Advance"], "providers": []},
    {"name": "Nintendo DS", "correlative_names": ["Nintendo DS"], "providers": []},
    {"name": "PlayStation", "correlative_names": ["PlayStation"], "providers": []},
    {"name": "PlayStation 2", "correlative_names": ["PlayStation 2"], "providers": []},
    {"name": "Nintendo GameCube", "correlative_names": ["Nintendo GameCube"], "providers": []},
    {"name": "Xbox 360", "correlative_names": ["Xbox 360"], "providers": []}
  ]
}`
	if err := os.WriteFile(catPath, []byte(payload), 0o644); err != nil {
		t.Fatalf("write consoles.json: %v", err)
	}
	return catPath
}

func registerSampleGame(
	t *testing.T,
	svc *application.InstalledLibraryService,
	consoleName, code, title, romFilename string,
) domain.InstalledGameManifest {
	t.Helper()
	ctx := context.Background()
	prep, err := svc.PrepareInstall(ctx, domain.InstallPrepareRequest{
		Source:    "romsfun",
		GameURL:   "https://romsfun.com/roms/" + code + ".html",
		FileIndex: 0,
		Filename:  romFilename,
		Console:   &consoleName,
		Code:      &code,
	})
	if err != nil {
		t.Fatalf("PrepareInstall: %v", err)
	}
	if err := os.MkdirAll(prep.InstallDir, 0o755); err != nil {
		t.Fatalf("MkdirAll installDir: %v", err)
	}
	romPath := filepath.Join(prep.InstallDir, romFilename)
	if err := os.WriteFile(romPath, []byte("ROMDATA-"+code), 0o644); err != nil {
		t.Fatalf("WriteFile rom: %v", err)
	}
	manifest, err := svc.RegisterInstalled(ctx, domain.RegisterInstalledRequest{
		Code:      code,
		Console:   &consoleName,
		Source:    "romsfun",
		GameURL:   "https://romsfun.com/roms/" + code + ".html",
		FileIndex: 0,
		Title:     title,
		Filename:  romFilename,
		FilePath:  romPath,
		SizeBytes: 16,
	})
	if err != nil {
		t.Fatalf("RegisterInstalled: %v", err)
	}
	return manifest
}

type testLibretroFixture struct {
	mu             sync.Mutex
	runtimeVer     string
	mgbaVersion    string
	mgbaBuildTag   string
	downloadsCount map[string]int
	failNextCore   bool
	server         *httptest.Server
}

func newTestLibretroFixture(t *testing.T) *testLibretroFixture {
	t.Helper()
	f := &testLibretroFixture{
		runtimeVer:     "1.22.2",
		mgbaVersion:    "2026-12-01",
		mgbaBuildTag:   "mgba-build-1",
		downloadsCount: make(map[string]int),
	}

	mux := http.NewServeMux()
	mux.HandleFunc("/stable/", func(w http.ResponseWriter, r *http.Request) {
		f.mu.Lock()
		ver := f.runtimeVer
		f.mu.Unlock()
		if r.URL.Path == "/stable/" {
			_, _ = w.Write([]byte(`<a href="/stable/1.22.1/">1.22.1</a><a href="/stable/` + ver + `/">` + ver + `</a>`))
			return
		}
		if r.URL.Path == "/stable/"+ver+"/linux/x86_64/" {
			_, _ = w.Write([]byte(`<a href="/stable/` + ver + `/linux/x86_64/RetroArch.zip">RetroArch.zip</a>`))
			return
		}
		if strings.HasSuffix(r.URL.Path, "RetroArch.7z") || strings.HasSuffix(r.URL.Path, ".zip") {
			f.mu.Lock()
			f.downloadsCount["runtime:"+r.URL.Path]++
			f.mu.Unlock()
			payload := buildTestZipBytes(t, map[string][]byte{
				"RetroArch-Linux-x86_64/RetroArch.AppImage": validELFBytes("retroarch-" + ver),
			})
			w.Header().Set("Content-Type", "application/zip")
			_, _ = w.Write(payload)
			return
		}
		http.NotFound(w, r)
	})

	// Force zip extension on runtime download URL in test by overriding RuntimeArtifact via env if needed,
	// or serve zip bytes directly on RetroArch.7z while naming zip fallback inside installer? Wait:
	// installer inspects filename suffix (.zip vs .7z). Wait: let's support .zip test runtime OR wrap zip nicely!
	mux.HandleFunc("/nightly/", func(w http.ResponseWriter, r *http.Request) {
		f.mu.Lock()
		ver := f.mgbaVersion
		tag := f.mgbaBuildTag
		failCore := f.failNextCore
		f.mu.Unlock()

		mgbaBin := validELFBytes(tag)
		melondsBin := validELFBytes("melondsds-build-1")
		psxBin := validELFBytes("psx-build-1")
		pcsx2Bin := validELFBytes("pcsx2-build-1")
		dolphinBin := validELFBytes("dolphin-build-1")

		mgbaZip := buildTestZipBytes(t, map[string][]byte{
			"mgba_libretro.so": mgbaBin,
		})
		melondsZip := buildTestZipBytes(t, map[string][]byte{
			"melondsds_libretro.so": melondsBin,
		})
		psxZip := buildTestZipBytes(t, map[string][]byte{
			"mednafen_psx_hw_libretro.so": psxBin,
		})
		pcsx2Zip := buildTestZipBytes(t, map[string][]byte{
			"pcsx2_libretro.so": pcsx2Bin,
		})
		dolphinZip := buildTestZipBytes(t, map[string][]byte{
			"dolphin_libretro.so": dolphinBin,
		})

		switch {
		case strings.HasSuffix(r.URL.Path, "/.index-extended"):
			lines := []string{
				ver + " " + crc32Hex(mgbaBin) + " mgba_libretro.so.zip",
				"2026-12-01 " + crc32Hex(melondsBin) + " melondsds_libretro.so.zip",
				"2026-12-01 " + crc32Hex(psxBin) + " mednafen_psx_hw_libretro.so.zip",
				"2026-12-01 " + crc32Hex(pcsx2Bin) + " pcsx2_libretro.so.zip",
				"2026-12-01 " + crc32Hex(dolphinBin) + " dolphin_libretro.so.zip",
			}
			_, _ = w.Write([]byte(strings.Join(lines, "\n")))
		case strings.HasSuffix(r.URL.Path, "mgba_libretro.so.zip"):
			f.mu.Lock()
			f.downloadsCount["core:mgba"]++
			f.mu.Unlock()
			if failCore {
				w.WriteHeader(http.StatusBadGateway)
				return
			}
			_, _ = w.Write(mgbaZip)
		case strings.HasSuffix(r.URL.Path, "melondsds_libretro.so.zip"):
			f.mu.Lock()
			f.downloadsCount["core:melondsds"]++
			f.mu.Unlock()
			_, _ = w.Write(melondsZip)
		case strings.HasSuffix(r.URL.Path, "mednafen_psx_hw_libretro.so.zip"):
			f.mu.Lock()
			f.downloadsCount["core:mednafen_psx_hw"]++
			f.mu.Unlock()
			_, _ = w.Write(psxZip)
		case strings.HasSuffix(r.URL.Path, "pcsx2_libretro.so.zip"):
			f.mu.Lock()
			f.downloadsCount["core:pcsx2"]++
			f.mu.Unlock()
			_, _ = w.Write(pcsx2Zip)
		case strings.HasSuffix(r.URL.Path, "dolphin_libretro.so.zip"):
			f.mu.Lock()
			f.downloadsCount["core:dolphin"]++
			f.mu.Unlock()
			_, _ = w.Write(dolphinZip)
		default:
			http.NotFound(w, r)
		}
	})

	mux.HandleFunc("/assets/", func(w http.ResponseWriter, r *http.Request) {
		switch {
		case strings.HasSuffix(r.URL.Path, "info.zip"):
			z := buildTestZipBytes(t, map[string][]byte{
				"mgba_libretro.info":            []byte("display_name = \"mGBA (Info)\"\nsupported_extensions = \"gba|gb|gbc\"\nsavestate = \"true\"\nneeds_fullpath = \"false\"\nfirmware_count = 1\nfirmware0_desc = \"gba_bios.bin (GBA BIOS)\"\nfirmware0_path = \"gba_bios.bin\"\nfirmware0_opt = \"true\"\n"),
				"melondsds_libretro.info":       []byte("display_name = \"Nintendo - DS (melonDS DS)\"\nsupported_extensions = \"nds|ids|dsi\"\nneeds_fullpath = \"false\"\nfirmware_count = 1\nfirmware0_desc = \"bios7.bin (ARM7 BIOS)\"\nfirmware0_path = \"bios7.bin\"\nfirmware0_opt = \"true\"\n"),
				"mednafen_psx_hw_libretro.info": []byte("display_name = \"Beetle PSX HW\"\nsupported_extensions = \"cue|toc|m3u|pbp|chd|bin\"\nneeds_fullpath = \"true\"\nfirmware_count = 3\nfirmware0_desc = \"scph5500.bin (PS1 JP BIOS)\"\nfirmware0_path = \"scph5500.bin\"\nfirmware0_opt = \"false\"\nfirmware1_desc = \"scph5501.bin (PS1 US BIOS)\"\nfirmware1_path = \"scph5501.bin\"\nfirmware1_opt = \"false\"\nfirmware2_desc = \"scph5502.bin (PS1 EU BIOS)\"\nfirmware2_path = \"scph5502.bin\"\nfirmware2_opt = \"false\"\n"),
				"pcsx_rearmed_libretro.info":    []byte("display_name = \"PCSX ReARMed\"\nsupported_extensions = \"bin|cue|img|pbp|chd|iso\"\nneeds_fullpath = \"true\"\nfirmware_count = 1\nfirmware0_desc = \"scph5501.bin (PS1 US BIOS)\"\nfirmware0_path = \"scph5501.bin\"\nfirmware0_opt = \"true\"\n"),
				"pcsx2_libretro.info":           []byte("display_name = \"Sony - PlayStation 2 (LRPS2)\"\nsupported_extensions = \"elf|iso|cso|chd|bin\"\nneeds_fullpath = \"true\"\nfirmware_count = 2\nfirmware0_desc = \"'pcsx2/bios' folder\"\nfirmware0_path = \"pcsx2/bios\"\nfirmware0_opt = \"false\"\nfirmware1_desc = \"pcsx2/resources/GameIndex.yaml\"\nfirmware1_path = \"pcsx2/resources/GameIndex.yaml\"\nfirmware1_opt = \"true\"\n"),
				"dolphin_libretro.info":         []byte("display_name = \"Nintendo - GameCube / Wii (Dolphin)\"\nsupported_extensions = \"gcm|iso|wbfs|rvz\"\nneeds_fullpath = \"true\"\nfirmware_count = 1\nfirmware0_desc = \"Dolphin 'Sys' folder with dolphin-emu/Sys/codehandler.bin\"\nfirmware0_path = \"dolphin-emu/Sys/codehandler.bin\"\nfirmware0_opt = \"false\"\nfirmware0_url = \"Dolphin.zip\"\n"),
			})
			_, _ = w.Write(z)
		case strings.HasSuffix(r.URL.Path, "assets.zip"):
			_, _ = w.Write(buildTestZipBytes(t, map[string][]byte{
				"assets/ozone/png/icon.png": []byte("PNGICON"),
			}))
		case strings.HasSuffix(r.URL.Path, "shaders_slang.zip"):
			_, _ = w.Write(buildTestZipBytes(t, map[string][]byte{
				"shaders_slang/crt/crt-geom.slangp": []byte("shaders = 1"),
			}))
		case strings.HasSuffix(r.URL.Path, "/system/Dolphin.zip"):
			_, _ = w.Write(buildTestZipBytes(t, map[string][]byte{
				"dolphin-emu/Sys/codehandler.bin": []byte("DOLPHIN-SYS-OK"),
			}))
		default:
			_, _ = w.Write(buildTestZipBytes(t, map[string][]byte{"readme.txt": []byte("ok")}))
		}
	})

	f.server = httptest.NewServer(mux)
	t.Cleanup(f.server.Close)
	return f
}

func TestPlatformDetectionAndMacOSExclusion(t *testing.T) {
	linuxEnv := EnvironmentFor("linux", "amd64")
	if !linuxEnv.Supported || linuxEnv.LibretroOS != "linux" || linuxEnv.LibretroArch != "x86_64" || linuxEnv.CoreExtension != ".so" {
		t.Fatalf("unexpected linux env: %+v", linuxEnv)
	}
	winEnv := EnvironmentFor("windows", "amd64")
	if !winEnv.Supported || winEnv.LibretroOS != "windows" || winEnv.LibretroArch != "x86_64" || winEnv.CoreExtension != ".dll" {
		t.Fatalf("unexpected windows env: %+v", winEnv)
	}
	macEnv := EnvironmentFor("darwin", "arm64")
	if macEnv.Supported || !strings.Contains(strings.ToLower(macEnv.UnsupportedNote), "macos") {
		t.Fatalf("expected macOS to be explicitly unsupported for now: %+v", macEnv)
	}

	tmp := t.TempDir()
	elfPath := filepath.Join(tmp, "core.so")
	pePath := filepath.Join(tmp, "core.dll")
	badPath := filepath.Join(tmp, "bad.bin")
	_ = os.WriteFile(elfPath, validELFBytes("ok"), 0o644)
	_ = os.WriteFile(pePath, validPEBytes("ok"), 0o644)
	_ = os.WriteFile(badPath, []byte("not-a-binary"), 0o644)

	if err := ValidateExecutableBinary(linuxEnv, elfPath); err != nil {
		t.Fatalf("expected valid ELF: %v", err)
	}
	if err := ValidateExecutableBinary(linuxEnv, badPath); err == nil {
		t.Fatalf("expected invalid ELF rejection")
	}
	if err := ValidateExecutableBinary(winEnv, pePath); err != nil {
		t.Fatalf("expected valid PE: %v", err)
	}
	if err := ValidateExecutableBinary(winEnv, elfPath); err == nil {
		t.Fatalf("expected Linux ELF rejected under Windows environment")
	}
}

func TestZipSlipRejectedAndPartialCleanup(t *testing.T) {
	dest := t.TempDir()
	evilZipPath := filepath.Join(t.TempDir(), "evil.zip")
	evilBytes := buildTestZipBytes(t, map[string][]byte{
		"../../escaped.txt": []byte("pwned"),
	})
	if err := os.WriteFile(evilZipPath, evilBytes, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := extractZipSafe(evilZipPath, dest); err == nil || !strings.Contains(err.Error(), "Zip Slip") {
		t.Fatalf("expected Zip Slip rejection, got %v", err)
	}
}

func TestEmulationFullLifecycle_InstallReuseOfflineUpdateMigrationFirmwareAndUninstall(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	romsDir := filepath.Join(root, "ROMS")
	emulatorsDir := filepath.Join(root, "emulators")

	catPath := setupCatalogFixtureDir(t)
	catRepo := catalog.NewFileRepository(catPath)
	libSvc := application.NewInstalledLibraryService(romsDir, catRepo, nil, nil, nil).
		WithPreservedSavesDir(filepath.Join(emulatorsDir, "retroarch", "preserved-saves"))

	gba1 := registerSampleGame(t, libSvc, "Game Boy Advance", "RO1-gba001", "Pokemon Emerald", "Pokemon Emerald.gba")
	gba2 := registerSampleGame(t, libSvc, "Game Boy Advance", "RO1-gba002", "Metroid Fusion", "Metroid Fusion.gba")
	ds1 := registerSampleGame(t, libSvc, "Nintendo DS", "RO1-nds001", "Mario Kart DS", "Mario Kart DS.nds")
	psx1 := registerSampleGame(t, libSvc, "PlayStation", "RO1-psx001", "Castlevania SOTN", "Castlevania.chd")
	x360 := registerSampleGame(t, libSvc, "Xbox 360", "RO1-x36001", "Halo 3", "Halo 3.iso")

	fix := newTestLibretroFixture(t)
	mgr, err := NewEmulationManager(emulatorsDir, libSvc, nil, fix.server.Client(), nil, nil)
	if err != nil {
		t.Fatalf("NewEmulationManager: %v", err)
	}
	// Use linux x86_64 test env with .zip runtime artifact so stdlib archive/zip extracts cleanly without needing external 7z binary assumptions.
	testEnv := EnvironmentFor("linux", "amd64")
	testEnv.RuntimeArtifact = "RetroArch.zip"
	adapter := &fakeAdapter{}
	mgr.WithEnvironment(testEnv).
		WithCatalogURLs(fix.server.URL+"/stable/", fix.server.URL+"/nightly/", fix.server.URL+"/assets/").
		RegisterAdapter(adapter)

	// 1. Standalone platform check (Xbox 360) must explain standalone requirement instead of forcing RetroArch.
	if _, err := mgr.LaunchGame(ctx, x360.Code); err == nil || !strings.Contains(err.Error(), "standalone") {
		t.Fatalf("expected standalone requirement notice for Xbox 360, got %v", err)
	}

	// 2. Interrupted core download must NOT leave an incomplete installation in registry.
	fix.mu.Lock()
	fix.failNextCore = true
	fix.mu.Unlock()
	if _, err := mgr.InstallCore(ctx, "mgba", domain.InstallCoreRequest{}); err == nil {
		t.Fatalf("expected failed core download error")
	}
	coresResp, _ := mgr.ListCores(ctx, false)
	for _, cs := range coresResp.Cores {
		if cs.ID == "mgba" && cs.Installed {
			t.Fatalf("failed core download must not register mgba as installed")
		}
	}
	fix.mu.Lock()
	fix.failNextCore = false
	fix.mu.Unlock()

	// 3. Criterion: First GBA game downloads RetroArch and mGBA automatically.
	if _, err := mgr.LaunchGame(ctx, gba1.Code); err != nil {
		t.Fatalf("LaunchGame gba1: %v", err)
	}
	if err := mgr.WaitPreparation(ctx, gba1.Code); err != nil {
		t.Fatalf("WaitPreparation gba1: %v", err)
	}
	if st := mgr.GameStatus(gba1.Code); st.State != "running" || st.PID == 0 {
		t.Fatalf("expected gba1 running with PID, got %+v", st)
	}
	// Duplicate launch / same saves folder must be blocked while running.
	if _, err := mgr.LaunchGame(ctx, gba1.Code); err == nil {
		t.Fatalf("expected duplicate simultaneous run to fail with conflict")
	}
	// Stop gba1 gracefully and verify StopGame returns final idle state.
	stopSt, err := mgr.StopGame(ctx, gba1.Code, false)
	if err != nil {
		t.Fatalf("StopGame gba1: %v", err)
	}
	if stopSt.State != "idle" {
		t.Fatalf("expected StopGame to return idle state directly, got %q", stopSt.State)
	}

	// Verify retrorb.json, retroarch.json, and retroarch.cfg isolation rules.
	updatedGBA1, err := libSvc.GetInstalled(ctx, gba1.Code)
	if err != nil {
		t.Fatalf("GetInstalled gba1: %v", err)
	}
	if updatedGBA1.ActiveEmulationProfile == "" || updatedGBA1.EmulationEngine != "retroarch" {
		t.Fatalf("expected activeEmulationProfile persisted in retrorb.json, got %+v", updatedGBA1)
	}
	profile1Dir := filepath.Join(updatedGBA1.InstallDir, updatedGBA1.ActiveEmulationProfile)
	cfgBytes, err := os.ReadFile(filepath.Join(profile1Dir, "retroarch.cfg"))
	if err != nil {
		t.Fatalf("read retroarch.cfg: %v", err)
	}
	cfgStr := string(cfgBytes)
	if !strings.Contains(cfgStr, `savestate_auto_load = "false"`) ||
		!strings.Contains(cfgStr, `video_fullscreen = "true"`) ||
		!strings.Contains(cfgStr, `video_windowed_fullscreen = "true"`) ||
		!strings.Contains(cfgStr, `video_window_show_decorations = "false"`) ||
		!strings.Contains(cfgStr, `video_window_save_positions = "false"`) ||
		!strings.Contains(cfgStr, `menu_driver = "ozone"`) ||
		!strings.Contains(cfgStr, `menu_show_settings = "true"`) ||
		!strings.Contains(cfgStr, `kiosk_mode_enable = "false"`) ||
		!strings.Contains(cfgStr, filepath.Join(emulatorsDir, "retroarch", "assets")) ||
		!strings.Contains(cfgStr, filepath.Join(profile1Dir, "saves")) ||
		!strings.Contains(cfgStr, filepath.Join(profile1Dir, "states")) {
		t.Fatalf("retroarch.cfg missing required isolation, ozone menu, or savestate_auto_load=false:\n%s", cfgStr)
	}
	if _, err := os.Stat(filepath.Join(emulatorsDir, "retroarch", "assets", "ozone", "png", "icon.png")); err != nil {
		t.Fatalf("expected flattened assets.zip contents under retroarch/assets/ozone/png/icon.png: %v", err)
	}
	if _, err := os.Stat(filepath.Join(emulatorsDir, "retroarch", "assets", "assets")); !os.IsNotExist(err) {
		t.Fatalf("expected nested duplicate assets/assets directory to be flattened away")
	}

	// Verify optional support bundle installation & flattened structure.
	if bInfo, err := mgr.InstallSupportBundle(ctx, "shaders_slang"); err != nil || !bInfo.Installed {
		t.Fatalf("InstallSupportBundle shaders_slang failed: info=%+v err=%v", bInfo, err)
	}
	if _, err := os.Stat(filepath.Join(emulatorsDir, "retroarch", "shaders", "shaders_slang", "crt", "crt-geom.slangp")); err != nil {
		t.Fatalf("expected flattened shaders_slang contents: %v", err)
	}

	// 4. Criterion: Second GBA game reuses already installed RetroArch & mGBA without re-downloading
	// or emitting spurious downloading SSE events on the fast path.
	rtDownloadsBefore := fix.downloadsCount["runtime:/stable/1.22.2/linux/x86_64/RetroArch.zip"]
	mgbaDownloadsBefore := fix.downloadsCount["core:mgba"]
	subCtx, subCancel := context.WithCancel(ctx)
	eventsCh, unsubEvents := mgr.SubscribeEvents(subCtx)
	if st2, err := mgr.LaunchGame(ctx, gba2.Code); err != nil || st2.State != "running" {
		subCancel()
		unsubEvents()
		t.Fatalf("expected second GBA game to reuse local runtime & core immediately, got st=%+v err=%v", st2, err)
	}
	subCancel()
	for evt := range eventsCh {
		if evt.GameCode == gba2.Code && evt.State == "downloading" {
			unsubEvents()
			t.Fatalf("unexpected downloading SSE event during fast-path launch: %+v", evt)
		}
	}
	unsubEvents()
	_, _ = mgr.StopGame(ctx, gba2.Code, false)
	if fix.downloadsCount["core:mgba"] != mgbaDownloadsBefore ||
		fix.downloadsCount["runtime:/stable/1.22.2/linux/x86_64/RetroArch.zip"] != rtDownloadsBefore {
		t.Fatalf("expected zero extra downloads when launching second GBA game")
	}

	// 5. Criterion: First DS game downloads ONLY melonDS DS (reusing compatible RetroArch runtime).
	if _, err := mgr.LaunchGame(ctx, ds1.Code); err != nil {
		t.Fatalf("LaunchGame ds1: %v", err)
	}
	_ = mgr.WaitPreparation(ctx, ds1.Code)
	_, _ = mgr.StopGame(ctx, ds1.Code, false)
	if fix.downloadsCount["core:melondsds"] != 1 {
		t.Fatalf("expected melondsds download count=1, got %d", fix.downloadsCount["core:melondsds"])
	}
	if fix.downloadsCount["runtime:/stable/1.22.2/linux/x86_64/RetroArch.zip"] != rtDownloadsBefore {
		t.Fatalf("expected DS game to reuse compatible runtime without re-downloading")
	}

	// 6. Criterion: Update mGBA (including SAME nominal version date 2026-12-01 with different build hash!).
	fix.mu.Lock()
	fix.mgbaBuildTag = "mgba-build-2-new-hash"
	fix.mu.Unlock()
	updatesRes, err := mgr.InstallUpdates(ctx, domain.UpdateInstallRequest{CoreIDs: []string{"mgba"}})
	if err != nil {
		t.Fatalf("InstallUpdates mgba: %v", err)
	}
	if len(updatesRes.InstalledCores) != 1 || updatesRes.PreservedCount < 2 {
		t.Fatalf("unexpected update result: %+v", updatesRes)
	}
	versRes, err := mgr.ListCoreVersions(ctx, "mgba", false)
	if err != nil {
		t.Fatalf("ListCoreVersions mgba: %v", err)
	}
	if len(versRes.InstalledVersions) != 2 {
		t.Fatalf("expected both mGBA builds preserved (even with same date version), got %d: %+v", len(versRes.InstalledVersions), versRes.InstalledVersions)
	}
	// Existing game GBA1 MUST keep its previous profile unchanged!
	stillGBA1, _ := libSvc.GetInstalled(ctx, gba1.Code)
	if stillGBA1.ActiveEmulationProfile != updatedGBA1.ActiveEmulationProfile {
		t.Fatalf("core update must NEVER alter existing game's active profile (%s vs %s)", stillGBA1.ActiveEmulationProfile, updatedGBA1.ActiveEmulationProfile)
	}

	// 7. Create saves & states in GBA1 v1, then test failed migration rollback, then successful migration.
	saveFile1 := filepath.Join(profile1Dir, "saves", "Pokemon Emerald.sav")
	stateFile1 := filepath.Join(profile1Dir, "states", "Pokemon Emerald.state1")
	_ = os.WriteFile(saveFile1, []byte("SAVE-V1-PROGRESS"), 0o644)
	_ = os.WriteFile(stateFile1, []byte("STATE-V1-PROGRESS"), 0o644)

	newestBuild := versRes.InstalledVersions[0]
	for _, v := range versRes.InstalledVersions {
		if v.InstallKey == versRes.PreferredVersionKey {
			newestBuild = v
			break
		}
	}

	// Simulate migration failure mid-copy: active profile MUST stay on v1.
	mgr.mig.copyHook = func(_, _ string) error { return errors.New("simulated disk write failure") }
	if _, err := mgr.SwitchGameProfile(ctx, gba1.Code, domain.SwitchGameProfileRequest{
		CoreID:         "mgba",
		CoreInstallKey: newestBuild.InstallKey,
	}); err == nil {
		t.Fatalf("expected simulated migration failure")
	}
	mgr.mig.copyHook = nil
	afterFailGBA1, _ := libSvc.GetInstalled(ctx, gba1.Code)
	if afterFailGBA1.ActiveEmulationProfile != updatedGBA1.ActiveEmulationProfile {
		t.Fatalf("failed migration altered active profile unexpectedly")
	}

	// Now run successful transactional migration to newestBuild.
	swRes, err := mgr.SwitchGameProfile(ctx, gba1.Code, domain.SwitchGameProfileRequest{
		CoreID:         "mgba",
		CoreInstallKey: newestBuild.InstallKey,
	})
	if err != nil || swRes.Status != "switched" || swRes.CopiedSaves != 1 || swRes.CopiedStates != 1 {
		t.Fatalf("expected clean migration to v2 copying save+state, got res=%+v err=%v", swRes, err)
	}
	profile2Dir := filepath.Join(updatedGBA1.InstallDir, swRes.ActiveProfileID)
	v2SaveBytes, err := os.ReadFile(filepath.Join(profile2Dir, "saves", "Pokemon Emerald.sav"))
	if err != nil || string(v2SaveBytes) != "SAVE-V1-PROGRESS" {
		t.Fatalf("copied save content mismatch: %q err=%v", string(v2SaveBytes), err)
	}
	// Modify v2 save so rollback conflict detects distinct destination progress.
	_ = os.WriteFile(filepath.Join(profile2Dir, "saves", "Pokemon Emerald.sav"), []byte("SAVE-V2-NEWER"), 0o644)

	// 8. Criterion: Returning to older version with existing saves triggers conflict -> supports restore_existing & import_current.
	olderBuild := versRes.InstalledVersions[1]
	if olderBuild.InstallKey == newestBuild.InstallKey {
		olderBuild = versRes.InstalledVersions[0]
	}
	conflictRes, err := mgr.SwitchGameProfile(ctx, gba1.Code, domain.SwitchGameProfileRequest{
		CoreID:         "mgba",
		CoreInstallKey: olderBuild.InstallKey,
	})
	if err != nil || conflictRes.Status != "conflict" || conflictRes.Conflict == nil || conflictRes.Conflict.DefaultStrategy != "restore_existing" {
		t.Fatalf("expected save conflict defaulting to restore_existing, got res=%+v err=%v", conflictRes, err)
	}
	// Restore previous progress (keeps SAVE-V1-PROGRESS intact).
	restoreRes, err := mgr.SwitchGameProfile(ctx, gba1.Code, domain.SwitchGameProfileRequest{
		CoreID:           "mgba",
		CoreInstallKey:   olderBuild.InstallKey,
		ConflictStrategy: "restore_existing",
	})
	if err != nil || restoreRes.Status != "switched" {
		t.Fatalf("restore_existing failed: res=%+v err=%v", restoreRes, err)
	}
	restoredBytes, _ := os.ReadFile(saveFile1)
	if string(restoredBytes) != "SAVE-V1-PROGRESS" {
		t.Fatalf("expected original v1 save untouched after restore_existing, got %q", string(restoredBytes))
	}
	// Switch back to v2 importing current saves -> must create backup in v2/backups/!
	importRes, err := mgr.SwitchGameProfile(ctx, gba1.Code, domain.SwitchGameProfileRequest{
		CoreID:           "mgba",
		CoreInstallKey:   newestBuild.InstallKey,
		ConflictStrategy: "import_current",
	})
	if err != nil || importRes.Status != "switched" || importRes.BackupDir == "" {
		t.Fatalf("expected import_current backup dir, got res=%+v err=%v", importRes, err)
	}
	backupSave, _ := os.ReadFile(filepath.Join(importRes.BackupDir, "saves", "Pokemon Emerald.sav"))
	if string(backupSave) != "SAVE-V2-NEWER" {
		t.Fatalf("expected pre-import backup of destination save, got %q", string(backupSave))
	}

	// 9. Criterion: Uninstall core version in use MUST be blocked even for historical profiles.
	if err := mgr.UninstallCoreVersion(ctx, "mgba", olderBuild.InstallKey); err == nil {
		t.Fatalf("expected uninstall of mGBA version referenced by historical profile to fail")
	}

	// 10. Criterion: Offline execution works even when Libretro remote endpoints are shut down.
	fix.server.Close()
	if stOffline, err := mgr.LaunchGame(ctx, gba1.Code); err != nil || stOffline.State != "running" {
		t.Fatalf("expected offline launch of configured GBA1 to succeed cleanly, got st=%+v err=%v", stOffline, err)
	}
	_, _ = mgr.StopGame(ctx, gba1.Code, false)
	time.Sleep(25 * time.Millisecond)

	// 11. Criterion: Moving game folder on disk re-resolves ROM relative paths dynamically.
	movedDir := filepath.Join(romsDir, "Game Boy Advance", "RO1-moved01")
	if err := os.Rename(updatedGBA1.InstallDir, movedDir); err != nil {
		t.Fatalf("rename game dir to simulate move: %v", err)
	}
	// Wait a tiny bit, update manifest code on moved folder to RO1-moved01 or inspect ResolveContentPath directly.
	var movedRetro domain.GameEmulationManifest
	rawMoved, _ := os.ReadFile(filepath.Join(movedDir, importRes.ActiveProfileID, "retroarch.json"))
	_ = json.Unmarshal(rawMoved, &movedRetro)
	resolvedMovedROM, err := mgr.profiles.ResolveContentPath(
		movedDir,
		filepath.Join(movedDir, importRes.ActiveProfileID),
		domain.InstalledGameManifest{PrimaryFile: "/old/stale/path/Pokemon Emerald.gba"},
		&movedRetro,
	)
	if err != nil || resolvedMovedROM != filepath.Join(movedDir, "Pokemon Emerald.gba") {
		t.Fatalf("expected ResolveContentPath to locate moved ROM, got %q err=%v", resolvedMovedROM, err)
	}

	// 12. Dynamic .info firmware check: NES/Mega Drive/pcsx_rearmed require ZERO manual BIOS,
	// while pcsx2 and mednafen_psx_hw dynamically report their .info requirements.
	if nesMissing := mgr.firmware.MissingForCoreAndPlatform("mesen", "Nintendo Entertainment System", nil); len(nesMissing) != 0 {
		t.Fatalf("expected NES/mesen to require zero BIOS, got %+v", nesMissing)
	}
	if mdMissing := mgr.firmware.MissingForCoreAndPlatform("genesis_plus_gx", "Sega Genesis / Mega Drive", nil); len(mdMissing) != 0 {
		t.Fatalf("expected Mega Drive/genesis_plus_gx to require zero BIOS, got %+v", mdMissing)
	}
	if ps2Missing := mgr.firmware.MissingForCoreAndPlatform("pcsx2", "PlayStation 2", nil); len(ps2Missing) == 0 || ps2Missing[0].Filename != "pcsx2/bios" {
		t.Fatalf("expected pcsx2 dynamic .info to require pcsx2/bios, got %+v", ps2Missing)
	}

	pcsxCoreDir := filepath.Join(emulatorsDir, "retroarch", "cores", PlatformKey(testEnv), "pcsx_rearmed", "2026-12-01")
	_ = os.MkdirAll(pcsxCoreDir, 0o755)
	pcsxBinPath := filepath.Join(pcsxCoreDir, "pcsx_rearmed_libretro.so")
	pcsxBinBytes := validELFBytes("pcsx-hle")
	_ = os.WriteFile(pcsxBinPath, pcsxBinBytes, 0o755)
	pcsxSum := sha256.Sum256(pcsxBinBytes)
	_ = mgr.registry.RecordCore(domain.CoreVersionInfo{
		CoreID: "pcsx_rearmed", Version: "2026-12-01", BuildID: "hle1", InstallKey: "2026-12-01-hle1",
		CorePath: pcsxBinPath, InstallDir: pcsxCoreDir, SHA256: hex.EncodeToString(pcsxSum[:]),
		OS: testEnv.OS, Arch: testEnv.Arch,
	}, true)

	if stHLE, err := mgr.LaunchGame(ctx, psx1.Code); err != nil || stHLE.State != "running" {
		t.Fatalf("expected default PS1 (pcsx_rearmed HLE) launch to succeed with zero BIOS, got st=%+v err=%v", stHLE, err)
	}
	_, _ = mgr.StopGame(ctx, psx1.Code, false)
	time.Sleep(25 * time.Millisecond)

	// Pre-seed mednafen_psx_hw, switch PS1 to it, verify missing scph5501.bin check, then import BIOS and launch.
	psxCoreDir := filepath.Join(emulatorsDir, "retroarch", "cores", PlatformKey(testEnv), "mednafen_psx_hw", "2026-12-01")
	_ = os.MkdirAll(psxCoreDir, 0o755)
	psxBinPath := filepath.Join(psxCoreDir, "mednafen_psx_hw_libretro.so")
	psxBinBytes := validELFBytes("psx-local")
	_ = os.WriteFile(psxBinPath, psxBinBytes, 0o755)
	psxSum := sha256.Sum256(psxBinBytes)
	_ = mgr.registry.RecordCore(domain.CoreVersionInfo{
		CoreID: "mednafen_psx_hw", Version: "2026-12-01", BuildID: "local1", InstallKey: "2026-12-01-local1",
		CorePath: psxBinPath, InstallDir: psxCoreDir, SHA256: hex.EncodeToString(psxSum[:]),
		OS: testEnv.OS, Arch: testEnv.Arch,
	}, true)
	if _, err := mgr.SwitchGameProfile(ctx, psx1.Code, domain.SwitchGameProfileRequest{
		CoreID:         "mednafen_psx_hw",
		CoreInstallKey: "2026-12-01-local1",
	}); err != nil {
		t.Fatalf("SwitchGameProfile psx1 -> mednafen_psx_hw: %v", err)
	}

	stBIOS, err := mgr.LaunchGame(ctx, psx1.Code)
	if err == nil || len(stBIOS.MissingFirmware) == 0 || !strings.Contains(err.Error(), "scph5501.bin") {
		t.Fatalf("expected launch to fail cleanly before running due to missing scph5501.bin on mednafen_psx_hw, got st=%+v err=%v", stBIOS, err)
	}
	if _, err := mgr.ImportFirmware(ctx, "scph5501.bin", "", bytes.NewReader([]byte("PS1-BIOS-DATA"))); err != nil {
		t.Fatalf("ImportFirmware: %v", err)
	}
	// Regional BIOS rule: importing only scph5501.bin (US) satisfies Beetle PSX HW even without scph5500/scph5502!
	if stPSX, err := mgr.LaunchGame(ctx, psx1.Code); err != nil || stPSX.State != "running" {
		t.Fatalf("expected PS1 launch after importing one regional required BIOS to succeed, got st=%+v err=%v", stPSX, err)
	}
	_, _ = mgr.StopGame(ctx, psx1.Code, false)
	time.Sleep(25 * time.Millisecond)

	// 13. Verify uninstall preserving saves moves per-profile saves to preserved-saves/.
	if err := libSvc.UninstallInstalledWithOptions(ctx, gba2.Code, true); err != nil {
		t.Fatalf("UninstallInstalledWithOptions keep_saves=true: %v", err)
	}
	if _, err := os.Stat(filepath.Join(emulatorsDir, "retroarch", "preserved-saves", "Game Boy Advance", gba2.Code)); err != nil {
		t.Fatalf("expected preserved saves directory after uninstall: %v", err)
	}
}

func TestRetroArchCLIAdapter_DetachedExecution(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX echo smoke check runs on Linux/Unix")
	}
	echoPath, err := exec.LookPath("echo")
	if err != nil {
		t.Skip("echo binary unavailable")
	}
	tmp := t.TempDir()
	romPath := filepath.Join(tmp, "game.gba")
	cfgPath := filepath.Join(tmp, "retroarch.cfg")
	corePath := filepath.Join(tmp, "mgba_libretro.so")
	_ = os.WriteFile(romPath, []byte("rom"), 0o644)
	_ = os.WriteFile(cfgPath, []byte(""), 0o644)
	_ = os.WriteFile(corePath, []byte("core"), 0o644)

	adapter := NewRetroArchCLIAdapter()
	procFS, err := adapter.Launch(ports.EmulatorLaunchSpec{
		Engine:      "retroarch",
		GameCode:    "RO1-cli01",
		ProfileID:   "mgba_1",
		RuntimePath: echoPath,
		RuntimeDir:  tmp,
		CorePath:    corePath,
		ConfigPath:  cfgPath,
		ContentPath: romPath,
		Fullscreen:  true,
	})
	if err != nil {
		t.Fatalf("Launch via CLI adapter (fullscreen): %v", err)
	}
	code, logs, waitErr := procFS.Wait()
	if waitErr != nil || code != 0 {
		t.Fatalf("expected exit 0, got code=%d err=%v", code, waitErr)
	}
	joinedFS := strings.Join(logs, "\n")
	if !strings.Contains(joinedFS, "-f -L "+corePath+" --config "+cfgPath+" "+romPath) {
		t.Fatalf("unexpected fullscreen CLI args echoed: %q", joinedFS)
	}

	procWin, err := adapter.Launch(ports.EmulatorLaunchSpec{
		Engine:      "retroarch",
		GameCode:    "RO1-cli01",
		ProfileID:   "mgba_1",
		RuntimePath: echoPath,
		RuntimeDir:  tmp,
		CorePath:    corePath,
		ConfigPath:  cfgPath,
		ContentPath: romPath,
		Fullscreen:  false,
	})
	if err != nil {
		t.Fatalf("Launch via CLI adapter (windowed): %v", err)
	}
	code, logs, waitErr = procWin.Wait()
	if waitErr != nil || code != 0 {
		t.Fatalf("expected exit 0, got code=%d err=%v", code, waitErr)
	}
	joinedWin := strings.Join(logs, "\n")
	if strings.Contains(joinedWin, "-f ") || !strings.Contains(joinedWin, "-L "+corePath+" --config "+cfgPath+" "+romPath) {
		t.Fatalf("unexpected windowed CLI args echoed: %q", joinedWin)
	}
}

func TestBuildLaunchEnv_LinuxWaylandFallback(t *testing.T) {
	findEnv := func(env []string, key string) (string, bool) {
		prefix := key + "="
		count := 0
		var val string
		for _, item := range env {
			if strings.HasPrefix(item, prefix) {
				if count == 0 {
					val = strings.TrimPrefix(item, prefix)
				}
				count++
			}
		}
		if count > 1 {
			t.Fatalf("expected single %s entry, got %d in %v", key, count, env)
		}
		return val, count == 1
	}

	// 1. Linux + Wayland + XWayland (DISPLAY): forces empty WAYLAND_DISPLAY and SDL_VIDEODRIVER=x11.
	env1 := buildLaunchEnv("linux", "/opt/retroarch", []string{"WAYLAND_DISPLAY=wayland-0", "DISPLAY=:0"}, true)
	if env1 == nil {
		t.Fatal("expected XWayland override env when WAYLAND_DISPLAY and DISPLAY are set")
	}
	if v, ok := findEnv(env1, "WAYLAND_DISPLAY"); !ok || v != "" {
		t.Fatalf("expected WAYLAND_DISPLAY='', got (%q, %v)", v, ok)
	}
	if v, ok := findEnv(env1, "SDL_VIDEODRIVER"); !ok || v != "x11" {
		t.Fatalf("expected SDL_VIDEODRIVER='x11', got (%q, %v)", v, ok)
	}

	// 2. Pure Wayland without DISPLAY: keep native Wayland intact.
	if env2 := buildLaunchEnv("linux", "/opt/retroarch", []string{"WAYLAND_DISPLAY=wayland-0"}, true); env2 != nil {
		t.Fatalf("expected nil env when DISPLAY is absent, got %v", env2)
	}

	// 3. Explicit opt-out via RETRORB_ALLOW_WAYLAND=1: keep native Wayland intact.
	if env3 := buildLaunchEnv("linux", "/opt/retroarch", []string{"WAYLAND_DISPLAY=wayland-0", "DISPLAY=:0", "RETRORB_ALLOW_WAYLAND=1"}, true); env3 != nil {
		t.Fatalf("expected nil env when RETRORB_ALLOW_WAYLAND=1, got %v", env3)
	}

	// 4. AppImage without fusermount + Wayland + XWayland: sets XWayland overrides + APPIMAGE_EXTRACT_AND_RUN=1.
	env4 := buildLaunchEnv("linux", "/opt/RetroArch-Linux-x86_64.AppImage", []string{"WAYLAND_DISPLAY=wayland-0", "DISPLAY=:0"}, false)
	if env4 == nil {
		t.Fatal("expected non-nil env for AppImage without fusermount")
	}
	if v, ok := findEnv(env4, "WAYLAND_DISPLAY"); !ok || v != "" {
		t.Fatalf("expected WAYLAND_DISPLAY='', got (%q, %v)", v, ok)
	}
	if v, ok := findEnv(env4, "SDL_VIDEODRIVER"); !ok || v != "x11" {
		t.Fatalf("expected SDL_VIDEODRIVER='x11', got (%q, %v)", v, ok)
	}
	if v, ok := findEnv(env4, "APPIMAGE_EXTRACT_AND_RUN"); !ok || v != "1" {
		t.Fatalf("expected APPIMAGE_EXTRACT_AND_RUN='1', got (%q, %v)", v, ok)
	}
}

func TestEmulationStorageSummary(t *testing.T) {
	root := t.TempDir()
	catRepo := catalog.NewFileRepository(setupCatalogFixtureDir(t))
	libSvc := application.NewInstalledLibraryService(filepath.Join(root, "ROMS"), catRepo, nil, nil, nil)
	mgr, err := NewEmulationManager(filepath.Join(root, "emulators"), libSvc, nil, nil, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	_ = os.WriteFile(filepath.Join(mgr.registry.FirmwareDir(), "gba_bios.bin"), bytes.Repeat([]byte("a"), 2048), 0o644)
	summary, err := mgr.StorageSummary(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if summary.FirmwareCount != 1 || summary.FirmwareBytes != 2048 || summary.TotalBytes < 2048 {
		t.Fatalf("unexpected storage summary: %+v", summary)
	}
}

func TestInstallerAndCoreCRC32Semantics(t *testing.T) {
	ctx := context.Background()
	env := EnvironmentFor("linux", "amd64")

	binBytes := validELFBytes("melondsds-crc-test")
	zipBytes := buildTestZipBytes(t, map[string][]byte{
		"melondsds_libretro.so": binBytes,
	})
	binCRC := crc32Hex(binBytes)
	zipCRC := crc32Hex(zipBytes)
	if binCRC == zipCRC {
		t.Fatalf("expected binary CRC %s and zip CRC %s to differ", binCRC, zipCRC)
	}

	var indexCRC atomic.Value
	indexCRC.Store(binCRC)

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case strings.HasSuffix(r.URL.Path, "/.index-extended"):
			c, _ := indexCRC.Load().(string)
			_, _ = w.Write([]byte("2026-12-01 " + c + " melondsds_libretro.so.zip\n"))
		case strings.HasSuffix(r.URL.Path, "melondsds_libretro.so.zip"):
			_, _ = w.Write(zipBytes)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	// 1 & 2. CoreManager.InstallCore succeeds when .index-extended carries uncompressed binary CRC32
	// AND when .index-extended lags behind latest/*.zip.
	root := t.TempDir()
	cat := NewCoreCatalog(srv.Client()).
		WithBaseURLs(srv.URL+"/stable/", srv.URL+"/nightly/", srv.URL+"/assets/")
	reg, err := NewRegistryStore(filepath.Join(root, "emulators"))
	if err != nil {
		t.Fatal(err)
	}
	installer := NewArtifactInstaller(reg, nil, srv.Client(), nil, nil)
	coreMgr := NewCoreManager(reg, cat, installer, NewVersionResolver(reg))

	installed1, err := coreMgr.InstallCore(ctx, env, "melondsds", domain.InstallCoreRequest{}, nil)
	if err != nil {
		t.Fatalf("InstallCore with uncompressed binary CRC32 in index failed: %v", err)
	}
	if installed1.CRC32 != binCRC {
		t.Fatalf("expected recorded CRC32 %s, got %s", binCRC, installed1.CRC32)
	}

	// Simulate lagging .index-extended whose CRC32 doesn't match either the zip or binary.
	indexCRC.Store("deadbeef")
	installed2, err := coreMgr.InstallCore(ctx, env, "melondsds", domain.InstallCoreRequest{Version: "2026-12-01", BuildID: "deadbeef"}, nil)
	if err != nil {
		t.Fatalf("InstallCore nightly with lagging .index-extended CRC32 failed: %v", err)
	}
	if installed2.CRC32 != "deadbeef" {
		t.Fatalf("expected recorded lagging CRC32 deadbeef, got %s", installed2.CRC32)
	}

	// 3. Direct ArtifactInstaller strict expectedCRC32 accepts extracted binary CRC32 or archive CRC32,
	// and rejects a mismatch with the expected error while removing partial state.
	findCore := func(extracted string) (string, error) {
		return filepath.Join(extracted, "melondsds_libretro.so"), nil
	}
	destBinCRC := filepath.Join(root, "direct-bin-crc")
	if _, _, _, _, err := installer.DownloadAndInstallArtifact(
		ctx, "test:bin", "core", "melondsds", "bin",
		srv.URL+"/nightly/linux/x86_64/latest/melondsds_libretro.so.zip",
		"", binCRC, destBinCRC, env, findCore, nil,
	); err != nil {
		t.Fatalf("expected DownloadAndInstallArtifact with extracted binary CRC32 to succeed: %v", err)
	}

	destZipCRC := filepath.Join(root, "direct-zip-crc")
	if _, _, _, _, err := installer.DownloadAndInstallArtifact(
		ctx, "test:zip", "core", "melondsds", "zip",
		srv.URL+"/nightly/linux/x86_64/latest/melondsds_libretro.so.zip",
		"", zipCRC, destZipCRC, env, findCore, nil,
	); err != nil {
		t.Fatalf("expected DownloadAndInstallArtifact with archive CRC32 to succeed: %v", err)
	}

	destBad := filepath.Join(root, "direct-bad-crc")
	_, _, _, _, err = installer.DownloadAndInstallArtifact(
		ctx, "test:bad", "core", "melondsds", "bad",
		srv.URL+"/nightly/linux/x86_64/latest/melondsds_libretro.so.zip",
		"", "cafebabe", destBad, env, findCore, nil,
	)
	if err == nil || !strings.Contains(err.Error(), "CRC32 validation failed for the downloaded component.") {
		t.Fatalf("expected CRC32 validation failure message, got: %v", err)
	}
	partialBad := filepath.Join(reg.TempDir(), "partials", sanitizeToken("test:bad_bad")+".part")
	if _, statErr := os.Stat(partialBad); !os.IsNotExist(statErr) {
		t.Fatalf("expected failed CRC32 check to remove partial file %s", partialBad)
	}
}

func TestEmulationBuiltinAntivirusSkipsNativeCoresButScansFirmware(t *testing.T) {
	ctx := context.Background()
	env := EnvironmentFor("linux", "amd64")

	binBytes := validELFBytes("melondsds-av-test")
	zipBytes := buildTestZipBytes(t, map[string][]byte{
		"melondsds_libretro.so": binBytes,
	})
	binCRC := crc32Hex(binBytes)

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case strings.HasSuffix(r.URL.Path, "/.index-extended"):
			_, _ = w.Write([]byte("2026-12-01 " + binCRC + " melondsds_libretro.so.zip\n"))
		case strings.HasSuffix(r.URL.Path, "melondsds_libretro.so.zip"):
			_, _ = w.Write(zipBytes)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	root := t.TempDir()
	avMgr := antivirus.NewManager(antivirus.NewBuiltinEngine(""), filepath.Join(root, "quarantine"), nil, nil)
	defer avMgr.Close()

	reg, err := NewRegistryStore(filepath.Join(root, "emulators"))
	if err != nil {
		t.Fatal(err)
	}
	cat := NewCoreCatalog(srv.Client()).
		WithBaseURLs(srv.URL+"/stable/", srv.URL+"/nightly/", srv.URL+"/assets/")
	installer := NewArtifactInstaller(reg, nil, srv.Client(), avMgr, nil)
	coreMgr := NewCoreManager(reg, cat, installer, NewVersionResolver(reg))
	fwMgr := NewFirmwareManager(reg, cat, avMgr)

	// 1. Remote .so.zip core download must NOT be falsely quarantined by retrorb-av.
	installed, err := coreMgr.InstallCore(ctx, env, "melondsds", domain.InstallCoreRequest{}, nil)
	if err != nil {
		t.Fatalf("expected InstallCore with builtin retrorb-av to succeed, got: %v", err)
	}
	if !installed.Installed || installed.CorePath == "" {
		t.Fatalf("expected installed core metadata, got %+v", installed)
	}

	// 2. Local manual .so core import must NOT be falsely quarantined by retrorb-av.
	imported, err := coreMgr.ImportCoreBinary(ctx, env, "mgba", "mgba_libretro.so", bytes.NewReader(validELFBytes("mgba-manual-av")))
	if err != nil {
		t.Fatalf("expected ImportCoreBinary with builtin retrorb-av to succeed, got: %v", err)
	}
	if !imported.Installed || imported.CorePath == "" {
		t.Fatalf("expected imported core metadata, got %+v", imported)
	}

	// 3. Firmware import with EICAR signature MUST still be rejected/quarantined by retrorb-av.
	eicarTest := "X5O!P%@AP[4\\PZX54(P^)7CC)7}$" + "EICAR-STANDARD-ANTIVIRUS-TEST-FILE!$H+H*"
	if _, err := fwMgr.Import("bios7.bin", "", strings.NewReader(eicarTest)); err == nil || !strings.Contains(err.Error(), "antivirus") {
		t.Fatalf("expected EICAR firmware to be rejected by builtin antivirus, got: %v", err)
	}
}

func TestPS2BIOSRequirementZipExtractionAndFailureSummary(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	romsDir := filepath.Join(root, "ROMS")
	emulatorsDir := filepath.Join(root, "emulators")

	catRepo := catalog.NewFileRepository(setupCatalogFixtureDir(t))
	libSvc := application.NewInstalledLibraryService(romsDir, catRepo, nil, nil, nil)
	ps2ZipBytes := buildTestZipBytes(t, map[string][]byte{
		"Downhill Domination (USA).iso": bytes.Repeat([]byte("PS2ISO"), 1024),
	})
	ps2 := registerSampleGame(t, libSvc, "PlayStation 2", "RO1-ps2001", "Downhill Domination", "Downhill Domination (USA).zip")
	if err := os.WriteFile(ps2.PrimaryFile, ps2ZipBytes, 0o644); err != nil {
		t.Fatal(err)
	}
	gc := registerSampleGame(t, libSvc, "Nintendo GameCube", "RO1-gc001", "Mario Kart Double Dash", "DoubleDash.iso")

	fix := newTestLibretroFixture(t)
	mgr, err := NewEmulationManager(emulatorsDir, libSvc, nil, fix.server.Client(), nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	testEnv := EnvironmentFor("linux", "amd64")
	testEnv.RuntimeArtifact = "RetroArch.zip"
	adapter := &fakeAdapter{}
	mgr.WithEnvironment(testEnv).
		WithCatalogURLs(fix.server.URL+"/stable/", fix.server.URL+"/nightly/", fix.server.URL+"/assets/").
		RegisterAdapter(adapter)

	// 1. Launching PS2 with LRPS2 without BIOS must dynamically read `pcsx2/bios` from pcsx2_libretro.info and fail cleanly.
	if _, err := mgr.LaunchGame(ctx, ps2.Code); err != nil {
		t.Fatalf("LaunchGame initial trigger: %v", err)
	}
	if err := mgr.WaitPreparation(ctx, ps2.Code); err != nil {
		t.Fatalf("WaitPreparation missing PS2 BIOS: %v", err)
	}
	stMissing := mgr.GameStatus(ps2.Code)
	if stMissing.State != "failed" || len(stMissing.MissingFirmware) == 0 ||
		stMissing.MissingFirmware[0].Filename != "pcsx2/bios" || !stMissing.MissingFirmware[0].IsDirectory {
		t.Fatalf("expected failed launch with dynamic directory requirement pcsx2/bios, got %+v", stMissing)
	}

	// 2. Targeted import with ANY filename saves directly into pcsx2/bios/ without filename heuristics.
	fwRes, err := mgr.ImportFirmware(ctx, "any_custom_dump.bin", "pcsx2/bios", bytes.NewReader(bytes.Repeat([]byte{0x42}, 32*1024)))
	if err != nil {
		t.Fatalf("ImportFirmware targeted pcsx2/bios: %v", err)
	}
	if !fwRes.Present || !fwRes.IsDirectory || fwRes.Filename != "pcsx2/bios" {
		t.Fatalf("expected imported pcsx2/bios directory present, got: %+v", fwRes)
	}
	if _, err := os.Stat(filepath.Join(emulatorsDir, "retroarch", "firmware", "pcsx2", "bios", "any_custom_dump.bin")); err != nil {
		t.Fatalf("expected BIOS saved under firmware/pcsx2/bios/: %v", err)
	}

	// 3. Re-launching automatically extracts Downhill Domination (USA).iso from .zip and passes .iso path to RetroArch.
	if _, err := mgr.LaunchGame(ctx, ps2.Code); err != nil {
		t.Fatalf("LaunchGame after PS2 BIOS import: %v", err)
	}
	if err := mgr.WaitPreparation(ctx, ps2.Code); err != nil {
		t.Fatalf("WaitPreparation after PS2 BIOS import: %v", err)
	}
	stRunning := mgr.GameStatus(ps2.Code)
	if stRunning.State != "running" || len(adapter.launches) == 0 {
		t.Fatalf("expected PS2 launch to succeed, got st=%+v launches=%d", stRunning, len(adapter.launches))
	}
	launchedContent := adapter.launches[len(adapter.launches)-1].ContentPath
	if !strings.HasSuffix(launchedContent, "Downhill Domination (USA).iso") {
		t.Fatalf("expected extracted .iso launched directly, got %q", launchedContent)
	}
	_, _ = mgr.StopGame(ctx, ps2.Code, false)
	time.Sleep(25 * time.Millisecond)

	// Verify retroarch.json updated to ../Downhill Domination (USA).iso so second run skips extraction.
	profilesResp, err := mgr.GetGameProfiles(ctx, ps2.Code)
	if err != nil || len(profilesResp.Profiles) == 0 {
		t.Fatalf("GetGameProfiles: %v", err)
	}
	if profilesResp.Profiles[0].Manifest.Content.Filename != "Downhill Domination (USA).iso" {
		t.Fatalf("expected retroarch.json content filename updated to .iso, got %q", profilesResp.Profiles[0].Manifest.Content.Filename)
	}
	stSecond, err := mgr.LaunchGame(ctx, ps2.Code)
	if err != nil || stSecond.State != "running" {
		t.Fatalf("expected second PS2 launch to run synchronously without re-extracting, got st=%+v err=%v", stSecond, err)
	}
	_, _ = mgr.StopGame(ctx, ps2.Code, false)
	time.Sleep(25 * time.Millisecond)

	// 4. Dolphin game auto-downloads firmware0_url (Dolphin.zip -> dolphin-emu/Sys/codehandler.bin) non-destructively!
	if _, err := mgr.LaunchGame(ctx, gc.Code); err != nil {
		t.Fatalf("LaunchGame GameCube: %v", err)
	}
	if err := mgr.WaitPreparation(ctx, gc.Code); err != nil {
		t.Fatalf("WaitPreparation GameCube: %v", err)
	}
	if stGC := mgr.GameStatus(gc.Code); stGC.State != "running" {
		t.Fatalf("expected Dolphin launch after auto-downloading Dolphin.zip to succeed, got %+v", stGC)
	}
	_, _ = mgr.StopGame(ctx, gc.Code, false)
	time.Sleep(25 * time.Millisecond)
	if _, err := os.Stat(filepath.Join(emulatorsDir, "retroarch", "firmware", "dolphin-emu", "Sys", "codehandler.bin")); err != nil {
		t.Fatalf("expected auto-downloaded dolphin system asset: %v", err)
	}
	// Verify existing PS2 BIOS was preserved during Dolphin.zip extraction.
	if _, err := os.Stat(filepath.Join(emulatorsDir, "retroarch", "firmware", "pcsx2", "bios", "any_custom_dump.bin")); err != nil {
		t.Fatalf("expected non-destructive extraction preserving existing BIOS: %v", err)
	}

	// 5. Verify summarizeEmulatorFailure highlights root-cause error lines cleanly.
	msg := summarizeEmulatorFailure(1, []string{
		"[INFO] RetroArch starting...",
		"[ERROR] Failed to load content",
	})
	if !strings.Contains(msg, "code 1") || !strings.Contains(msg, "Failed to load content") {
		t.Fatalf("unexpected failure summary: %q", msg)
	}
	fuseMsg := summarizeEmulatorFailure(127, []string{
		"Error: No suitable fusermount binary found on the $PATH",
		"fuse: mount failed: Function not implemented",
	})
	if !strings.Contains(fuseMsg, "FUSE") {
		t.Fatalf("expected FUSE diagnostic message, got %q", fuseMsg)
	}
}

func TestWelcomeOverlayGenerationAndUDPDismiss(t *testing.T) {
	profileDir := t.TempDir()

	// Build a sample 760x132 RGBA image with opaque corner pixels and encode as data URI.
	img := image.NewNRGBA(image.Rect(0, 0, 760, 132))
	for y := 0; y < 132; y++ {
		for x := 0; x < 760; x++ {
			img.SetNRGBA(x, y, color.NRGBA{R: 20, G: 24, B: 32, A: 240})
		}
	}
	var pngBuf bytes.Buffer
	if err := png.Encode(&pngBuf, img); err != nil {
		t.Fatal(err)
	}
	dataURL := "data:image/png;base64," + base64.StdEncoding.EncodeToString(pngBuf.Bytes())

	spec, err := prepareWelcomeOverlay(profileDir, dataURL, 16.0/9.0)
	if err != nil {
		t.Fatalf("prepareWelcomeOverlay: %v", err)
	}
	if spec == nil || spec.ConfigPath == "" || spec.UDPPort <= 0 {
		t.Fatalf("unexpected welcome overlay spec: %+v", spec)
	}

	rawCfg, err := os.ReadFile(spec.ConfigPath)
	if err != nil {
		t.Fatalf("read retrorb-welcome.cfg: %v", err)
	}
	cfgStr := string(rawCfg)
	for _, want := range []string{
		"overlays = 5",
		"overlay0_full_screen = true",
		"overlay0_descs = 0",
		"retrorb-welcome-empty.png",
	} {
		if !strings.Contains(cfgStr, want) {
			t.Fatalf("expected %q in retrorb-welcome.cfg, got:\n%s", want, cfgStr)
		}
	}

	// Verify alpha monotonically decreases across frames 0..3 and empty frame is transparent.
	var prevAlpha uint8 = 255
	for i := 0; i < 4; i++ {
		p := filepath.Join(profileDir, "config", "retrorb-welcome-"+string(rune('0'+i))+".png")
		f, openErr := os.Open(p)
		if openErr != nil {
			t.Fatalf("open frame %d: %v", i, openErr)
		}
		decoded, decErr := png.Decode(f)
		_ = f.Close()
		if decErr != nil {
			t.Fatalf("decode frame %d: %v", i, decErr)
		}
		c := color.NRGBAModel.Convert(decoded.At(10, 10)).(color.NRGBA)
		if i > 0 && c.A >= prevAlpha {
			t.Fatalf("expected monotonically decreasing alpha at frame %d (%d >= %d)", i, c.A, prevAlpha)
		}
		prevAlpha = c.A
	}
	ef, err := os.Open(filepath.Join(profileDir, "config", "retrorb-welcome-empty.png"))
	if err != nil {
		t.Fatal(err)
	}
	emptyDecoded, err := png.Decode(ef)
	_ = ef.Close()
	if err != nil {
		t.Fatal(err)
	}
	if emptyDecoded.Bounds().Dx() != 1 || emptyDecoded.Bounds().Dy() != 1 {
		t.Fatalf("expected 1x1 empty PNG, got %v", emptyDecoded.Bounds())
	}
	if c := color.NRGBAModel.Convert(emptyDecoded.At(0, 0)).(color.NRGBA); c.A != 0 {
		t.Fatalf("expected transparent empty PNG pixel, got alpha=%d", c.A)
	}

	// Verify config directives map includes input_overlay and network_cmd_port.
	dirs := spec.configDirectives()
	if dirs["input_overlay_enable"] != "true" || dirs["network_cmd_enable"] != "true" || dirs["input_overlay"] != spec.ConfigPath {
		t.Fatalf("unexpected welcome config directives: %+v", dirs)
	}

	// Start a mock RetroArch UDP listener verifying GET_STATUS handshake + 4 OVERLAY_NEXT packets.
	pc, err := net.ListenPacket("udp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer pc.Close()
	udpPort := pc.LocalAddr().(*net.UDPAddr).Port

	var nextCount atomic.Int32
	doneSrv := make(chan struct{})
	go func() {
		defer close(doneSrv)
		buf := make([]byte, 512)
		for {
			_ = pc.SetReadDeadline(time.Now().Add(2 * time.Second))
			n, addr, readErr := pc.ReadFrom(buf)
			if readErr != nil {
				return
			}
			cmd := strings.TrimSpace(string(buf[:n]))
			if cmd == "GET_STATUS" {
				_, _ = pc.WriteTo([]byte("GET_STATUS PLAYING nintendo_ds,mario_kart\n"), addr)
			} else if cmd == "OVERLAY_NEXT" {
				if nextCount.Add(1) >= 4 {
					return
				}
			}
		}
	}()

	stopCh := make(chan struct{})
	doneDismiss := make(chan struct{})
	go func() {
		defer close(doneDismiss)
		scheduleWelcomeOverlayDismiss(udpPort, stopCh, 30*time.Millisecond, 10*time.Millisecond)
	}()

	select {
	case <-doneDismiss:
	case <-time.After(3 * time.Second):
		close(stopCh)
		t.Fatal("timed out waiting for scheduleWelcomeOverlayDismiss")
	}
	<-doneSrv
	if got := nextCount.Load(); got != 4 {
		t.Fatalf("expected 4 OVERLAY_NEXT commands, got %d", got)
	}
}

func TestProcessManager_StopWaitsForIdleTransition(t *testing.T) {
	pm := NewProcessManager(NewEventBroker())
	proc := newFakeProcess(9001)
	if err := pm.ReserveSession("RO1-stop01", t.TempDir(), "retroarch"); err != nil {
		t.Fatalf("ReserveSession: %v", err)
	}
	var callbackDone atomic.Bool
	pm.AttachProcess("RO1-stop01", t.TempDir(), proc, func(_ time.Time, _ int, _ []string, _ error) {
		time.Sleep(40 * time.Millisecond)
		callbackDone.Store(true)
	})

	st, err := pm.Stop(context.Background(), "RO1-stop01", false)
	if err != nil {
		t.Fatalf("Stop: %v", err)
	}
	if !callbackDone.Load() {
		t.Fatalf("expected Stop to wait for onExit callback completion")
	}
	if st.State != "idle" || st.PID != 0 {
		t.Fatalf("expected final idle state with PID=0 after Stop, got %+v", st)
	}
}

func atomicWaitTest() {
	var x atomic.Int32
	_ = x.Load()
}

func TestShouldExtractArchiveForCore_ZipAnd7z(t *testing.T) {
	azaharCore := CoreCatalogEntry{
		ID:            "azahar",
		Extensions:    []string{"3ds", "cci", "cxi"},
		NeedsFullPath: true,
	}
	if !shouldExtractArchiveForCore(azaharCore, "/games/RO1-1/Pokemon X.7z") {
		t.Fatal("expected .7z archive to require extraction for NeedsFullPath=true core")
	}
	if !shouldExtractArchiveForCore(azaharCore, "/games/RO1-1/Pokemon X.zip") {
		t.Fatal("expected .zip archive to require extraction for NeedsFullPath=true core")
	}
	if shouldExtractArchiveForCore(azaharCore, "/games/RO1-1/Pokemon X.3ds") {
		t.Fatal("expected raw .3ds not to require extraction")
	}
	if shouldExtractArchiveForCore(azaharCore, "/games/RO1-1/Minish Cap.gba") {
		t.Fatal("expected raw .gba not to require extraction")
	}
}

func TestParse7zSltEntries_ValidAndUnsafe(t *testing.T) {
	validSlt := `
7-Zip 26.00 (x64)

Path = Pokemon X.7z
Type = 7z
Physical Size = 1024

----------
Path = Pokemon X (USA).3ds
Size = 2147483648
Attributes = .....
Folder = -

Path = readme.txt
Size = 27
Attributes = ....A
Folder = -

Path = docs
Size = 0
Attributes = D....
Folder = +
`
	entries, err := parse7zSltEntries(validSlt)
	if err != nil {
		t.Fatalf("parse7zSltEntries(valid) = %v", err)
	}
	if len(entries) != 3 {
		t.Fatalf("expected 3 entries, got %d (%+v)", len(entries), entries)
	}
	if entries[0].Path != "Pokemon X (USA).3ds" || entries[0].Size != 2147483648 || entries[0].IsDir {
		t.Fatalf("unexpected first entry: %+v", entries[0])
	}
	if !entries[2].IsDir {
		t.Fatalf("expected docs entry to be directory: %+v", entries[2])
	}

	traversalSlt := `
----------
Path = ../evil.3ds
Size = 100
`
	if _, err := parse7zSltEntries(traversalSlt); err == nil {
		t.Fatal("expected traversal path ../evil.3ds to be rejected")
	}

	symlinkSlt := `
----------
Path = link.3ds
Size = 10
Mode = lrwxrwxrwx
Attributes = L
`
	if _, err := parse7zSltEntries(symlinkSlt); err == nil {
		t.Fatal("expected symlink entry to be rejected")
	}
}

func TestExtractPlayable7z_Integration(t *testing.T) {
	sevenZipPath, err := exec.LookPath("7z")
	if err != nil {
		t.Skip("7z binary unavailable")
	}

	srcDir := t.TempDir()
	romSrc := filepath.Join(srcDir, "Pokemon X (USA).3ds")
	readmeSrc := filepath.Join(srcDir, "readme.txt")
	wantContent := bytes.Repeat([]byte("NCSD"), 256)
	if err := os.WriteFile(romSrc, wantContent, 0o644); err != nil {
		t.Fatalf("write rom fixture: %v", err)
	}
	if err := os.WriteFile(readmeSrc, []byte("info"), 0o644); err != nil {
		t.Fatalf("write readme fixture: %v", err)
	}

	gameDir := t.TempDir()
	archivePath := filepath.Join(gameDir, "Pokemon X (USA).7z")
	packCmd := exec.Command(sevenZipPath, "a", "-y", archivePath, romSrc, readmeSrc)
	if out, packErr := packCmd.CombinedOutput(); packErr != nil {
		t.Fatalf("7z pack failed: %v (%s)", packErr, strings.TrimSpace(string(out)))
	}

	pm := NewGameProfileManager()
	var progress []int
	extracted, extErr := pm.ExtractPlayableArchive(
		context.Background(),
		archivePath,
		gameDir,
		[]string{"3ds", "cci", "cxi"},
		func(pct int) { progress = append(progress, pct) },
	)
	if extErr != nil {
		t.Fatalf("ExtractPlayableArchive(.7z) failed: %v", extErr)
	}
	if filepath.Base(extracted) != "Pokemon X (USA).3ds" {
		t.Fatalf("unexpected extracted path: %s", extracted)
	}
	gotBytes, readErr := os.ReadFile(extracted)
	if readErr != nil || !bytes.Equal(gotBytes, wantContent) {
		t.Fatalf("extracted .3ds content mismatch: len=%d err=%v", len(gotBytes), readErr)
	}
	if len(progress) < 2 || progress[0] != 0 || progress[len(progress)-1] != 100 {
		t.Fatalf("expected progress starting at 0 and ending at 100, got %v", progress)
	}
	// Subsequent lookup should immediately return the extracted .3ds without re-extracting.
	if found := pm.FindExtractedPlayableContent(gameDir, []string{"3ds", "cci", "cxi"}); found != extracted {
		t.Fatalf("FindExtractedPlayableContent = %q, want %q", found, extracted)
	}
}

func TestProcessManager_LogsTailHelper(t *testing.T) {
	lines := []string{" line1 ", "", "line2", "   ", "line3", "line4", "line5"}
	tail := tailLogLines(lines, 3)
	want := []string{"line3", "line4", "line5"}
	if len(tail) != len(want) {
		t.Fatalf("tail len = %d, want %d (%v)", len(tail), len(want), tail)
	}
	for i := range want {
		if tail[i] != want[i] {
			t.Fatalf("tail[%d] = %q, want %q", i, tail[i], want[i])
		}
	}
	if empty := tailLogLines([]string{"", "  "}, 5); empty != nil {
		t.Fatalf("expected nil for blank log slice, got %v", empty)
	}
}

func TestExtractPlayable7z_ReextractsTruncatedROM(t *testing.T) {
	sevenZipPath, err := exec.LookPath("7z")
	if err != nil {
		t.Skip("7z binary unavailable")
	}

	srcDir := t.TempDir()
	romName := "Pokemon X (USA).3ds"
	romSrc := filepath.Join(srcDir, romName)
	wantContent := bytes.Repeat([]byte("NCSD"), 512)
	if err := os.WriteFile(romSrc, wantContent, 0o644); err != nil {
		t.Fatalf("write rom fixture: %v", err)
	}

	gameDir := t.TempDir()
	archivePath := filepath.Join(gameDir, "Pokemon X (USA).7z")
	packCmd := exec.Command(sevenZipPath, "a", "-y", archivePath, romSrc)
	if out, packErr := packCmd.CombinedOutput(); packErr != nil {
		t.Fatalf("7z pack failed: %v (%s)", packErr, strings.TrimSpace(string(out)))
	}

	// Simulate an interrupted earlier extraction leaving a half-sized truncated .3ds file.
	truncatedPath := filepath.Join(gameDir, romName)
	if err := os.WriteFile(truncatedPath, wantContent[:len(wantContent)/2], 0o644); err != nil {
		t.Fatalf("write truncated rom: %v", err)
	}

	pm := NewGameProfileManager()
	if pm.IsExtractedContentComplete(context.Background(), archivePath, truncatedPath) {
		t.Fatal("expected IsExtractedContentComplete to return false for truncated .3ds file")
	}

	extracted, extErr := pm.ExtractPlayableArchive(
		context.Background(),
		archivePath,
		gameDir,
		[]string{"3ds", "cci", "cxi"},
		nil,
	)
	if extErr != nil {
		t.Fatalf("ExtractPlayableArchive(.7z) failed over truncated target: %v", extErr)
	}
	if extracted != truncatedPath {
		t.Fatalf("extracted path = %q, want %q", extracted, truncatedPath)
	}
	gotBytes, readErr := os.ReadFile(extracted)
	if readErr != nil || !bytes.Equal(gotBytes, wantContent) {
		t.Fatalf("re-extracted .3ds mismatch: len=%d err=%v", len(gotBytes), readErr)
	}
	if !pm.IsExtractedContentComplete(context.Background(), archivePath, extracted) {
		t.Fatal("expected IsExtractedContentComplete to return true after re-extraction")
	}
}

func TestSummarizeEmulatorFailure_IncludesSetMessage(t *testing.T) {
	summary := summarizeEmulatorFailure(1, []string{
		"[INFO] [Environ] SET_MESSAGE: Failed to load ROM metadata.",
		"[ERROR] [Content] Failed to load content.",
	})
	if !strings.Contains(summary, "Failed to load ROM metadata.") {
		t.Fatalf("expected summary to contain SET_MESSAGE details, got: %q", summary)
	}
}
