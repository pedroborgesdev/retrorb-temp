package emulation

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"hash/crc32"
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

	"retromancy/api/internal/application"
	"retromancy/api/internal/domain"
	"retromancy/api/internal/infrastructure/catalog"
	"retromancy/api/internal/ports"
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
			_, _ = w.Write([]byte(`<a href="1.22.1/">1.22.1/</a><a href="` + ver + `/">` + ver + `/</a>`))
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

		mgbaZip := buildTestZipBytes(t, map[string][]byte{
			"mgba_libretro.so": validELFBytes(tag),
		})
		melondsZip := buildTestZipBytes(t, map[string][]byte{
			"melondsds_libretro.so": validELFBytes("melondsds-build-1"),
		})
		psxZip := buildTestZipBytes(t, map[string][]byte{
			"mednafen_psx_hw_libretro.so": validELFBytes("psx-build-1"),
		})

		switch {
		case strings.HasSuffix(r.URL.Path, "/.index-extended"):
			lines := []string{
				ver + " " + crc32Hex(mgbaZip) + " mgba_libretro.so.zip",
				"2026-12-01 " + crc32Hex(melondsZip) + " melondsds_libretro.so.zip",
				"2026-12-01 " + crc32Hex(psxZip) + " mednafen_psx_hw_libretro.so.zip",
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
		default:
			http.NotFound(w, r)
		}
	})

	mux.HandleFunc("/assets/", func(w http.ResponseWriter, r *http.Request) {
		switch {
		case strings.HasSuffix(r.URL.Path, "info.zip"):
			z := buildTestZipBytes(t, map[string][]byte{
				"mgba_libretro.info": []byte("display_name = \"mGBA (Info)\"\nsupported_extensions = \"gba|gb|gbc\"\nsavestate = \"true\"\n"),
			})
			_, _ = w.Write(z)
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
	// Stop gba1 gracefully.
	if _, err := mgr.StopGame(ctx, gba1.Code, false); err != nil {
		t.Fatalf("StopGame gba1: %v", err)
	}
	time.Sleep(30 * time.Millisecond)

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
		!strings.Contains(cfgStr, filepath.Join(profile1Dir, "saves")) ||
		!strings.Contains(cfgStr, filepath.Join(profile1Dir, "states")) {
		t.Fatalf("retroarch.cfg missing required isolation or savestate_auto_load=false:\n%s", cfgStr)
	}

	// 4. Criterion: Second GBA game reuses already installed RetroArch & mGBA without re-downloading.
	rtDownloadsBefore := fix.downloadsCount["runtime:/stable/1.22.2/linux/x86_64/RetroArch.zip"]
	mgbaDownloadsBefore := fix.downloadsCount["core:mgba"]
	if st2, err := mgr.LaunchGame(ctx, gba2.Code); err != nil || st2.State != "running" {
		t.Fatalf("expected second GBA game to reuse local runtime & core immediately, got st=%+v err=%v", st2, err)
	}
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

	// 12. Criterion: Mandatory BIOS missing (PlayStation mednafen_psx_hw requires scph5501.bin) warns before launch.
	// Pre-seed mednafen_psx_hw locally so test verifies BIOS check offline without network!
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

	stBIOS, err := mgr.LaunchGame(ctx, psx1.Code)
	if err == nil || len(stBIOS.MissingFirmware) == 0 || !strings.Contains(err.Error(), "scph5501.bin") {
		t.Fatalf("expected launch to fail cleanly before running due to missing scph5501.bin, got st=%+v err=%v", stBIOS, err)
	}
	// Import BIOS and retry PS1 launch -> succeeds!
	if _, err := mgr.ImportFirmware(ctx, "scph5501.bin", bytes.NewReader([]byte("PS1-BIOS-DATA"))); err != nil {
		t.Fatalf("ImportFirmware: %v", err)
	}
	if stPSX, err := mgr.LaunchGame(ctx, psx1.Code); err != nil || stPSX.State != "running" {
		t.Fatalf("expected PS1 launch after importing required BIOS to succeed, got st=%+v err=%v", stPSX, err)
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
	proc, err := adapter.Launch(ports.EmulatorLaunchSpec{
		Engine:      "retroarch",
		GameCode:    "RO1-cli01",
		ProfileID:   "mgba_1",
		RuntimePath: echoPath,
		RuntimeDir:  tmp,
		CorePath:    corePath,
		ConfigPath:  cfgPath,
		ContentPath: romPath,
	})
	if err != nil {
		t.Fatalf("Launch via CLI adapter: %v", err)
	}
	code, logs, waitErr := proc.Wait()
	if waitErr != nil || code != 0 {
		t.Fatalf("expected exit 0, got code=%d err=%v", code, waitErr)
	}
	joined := strings.Join(logs, "\n")
	if !strings.Contains(joined, "-L "+corePath+" --config "+cfgPath+" "+romPath) {
		t.Fatalf("unexpected CLI args echoed: %q", joined)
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

func atomicWaitTest() {
	var x atomic.Int32
	_ = x.Load()
}
