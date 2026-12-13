package antivirus

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"retrorb/api/internal/domain"
)

func TestCommandEngineUsesClamScannerAndMapsInfectedExitCode(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("shell fixture is Linux-specific")
	}
	runtimeDir := t.TempDir()
	dbDir := t.TempDir()
	binDir := filepath.Join(runtimeDir, "usr", "bin")
	if err := os.MkdirAll(binDir, 0o755); err != nil {
		t.Fatal(err)
	}
	scanner := filepath.Join(binDir, "clamscan")
	script := "#!/bin/sh\nif [ \"$1\" = \"--database=" + dbDir + "\" ] && [ \"$2\" = \"--version\" ]; then echo 'ClamAV 1.5.5/123/Today'; exit 0; fi\nfor arg in \"$@\"; do last=\"$arg\"; done\necho \"$last: Test.Signature FOUND\"\nexit 1\n"
	if err := os.WriteFile(scanner, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dbDir, "daily.cvd"), []byte("test database marker"), 0o600); err != nil {
		t.Fatal(err)
	}

	engine := NewCommandEngine(runtimeDir, dbDir)
	if err := engine.Initialize(context.Background()); err != nil {
		t.Fatal(err)
	}
	if !engine.Available() || engine.Name() != "clamav" || engine.Version() != "1.5.5" {
		t.Fatalf("unexpected initialized engine: available=%v name=%s version=%s", engine.Available(), engine.Name(), engine.Version())
	}
	rom := filepath.Join(t.TempDir(), "sample.rom")
	if err := os.WriteFile(rom, []byte("sample"), 0o600); err != nil {
		t.Fatal(err)
	}
	report, err := engine.ScanFile(context.Background(), rom)
	if err != nil {
		t.Fatal(err)
	}
	if report.Status != domain.AVStatusInfected || report.ThreatName == nil || *report.ThreatName != "Test.Signature" || !report.ScanComplete {
		t.Fatalf("unexpected scan report: %+v", report)
	}
}

func TestCommandEngineRequiresSignatureDatabase(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("shell fixture is Linux-specific")
	}
	runtimeDir := t.TempDir()
	binDir := filepath.Join(runtimeDir, "usr", "bin")
	if err := os.MkdirAll(binDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(binDir, "clamscan"), []byte("#!/bin/sh\necho ClamAV 1.5.5\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	engine := NewCommandEngine(runtimeDir, t.TempDir())
	if err := engine.Initialize(context.Background()); err == nil {
		t.Fatal("expected missing-signature error")
	}
	if engine.Available() {
		t.Fatal("engine must not report ready without signatures")
	}
}

func TestNewDefaultEngineSelectsManagedClamAV(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("shell fixture is Linux-specific")
	}
	runtimeDir := t.TempDir()
	binDir := filepath.Join(runtimeDir, "usr", "bin")
	if err := os.MkdirAll(binDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(binDir, "clamscan"), []byte("#!/bin/sh\necho 'ClamAV 1.5.5/123/Today'\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	dbDir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dbDir, "daily.cvd"), []byte("database"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, ok := NewDefaultEngine(dbDir, runtimeDir).(*CommandEngine); !ok {
		t.Fatal("expected managed ClamAV command engine")
	}
}

func TestNewDefaultEngineSelectsNestedManagedClamAV(t *testing.T) {
	runtimeDir := t.TempDir()
	binDir := filepath.Join(runtimeDir, "usr", "local", "bin")
	if err := os.MkdirAll(binDir, 0o755); err != nil {
		t.Fatal(err)
	}
	name := "clamscan"
	if runtime.GOOS == "windows" {
		name += ".exe"
	}
	if err := os.WriteFile(filepath.Join(binDir, name), []byte("binary"), 0o755); err != nil {
		t.Fatal(err)
	}
	dbDir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dbDir, "daily.cvd"), []byte("database"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, ok := NewDefaultEngine(dbDir, runtimeDir).(*CommandEngine); !ok {
		t.Fatal("expected nested managed ClamAV scanner to be selected")
	}
}

func TestCommandEngineFindsNestedFreshclamExecutable(t *testing.T) {
	runtimeDir := t.TempDir()
	binDir := filepath.Join(runtimeDir, "usr", "lib", "clamav")
	if err := os.MkdirAll(binDir, 0o755); err != nil {
		t.Fatal(err)
	}
	freshclam := filepath.Join(binDir, "freshclam")
	if runtime.GOOS == "windows" {
		freshclam += ".exe"
	}
	if err := os.WriteFile(freshclam, []byte("binary"), 0o755); err != nil {
		t.Fatal(err)
	}
	engine := NewCommandEngine(runtimeDir, t.TempDir()).(*CommandEngine)
	if got := engine.FreshclamPath(); got != freshclam {
		t.Fatalf("FreshclamPath() = %q, want %q", got, freshclam)
	}
}

func TestCommandEngineEnvironmentIncludesNestedSharedLibraryDirectories(t *testing.T) {
	runtimeDir := t.TempDir()
	libDir := filepath.Join(runtimeDir, "usr", "local", "lib", "clamav")
	if err := os.MkdirAll(libDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(libDir, "libfreshclam.so.4"), []byte("library"), 0o600); err != nil {
		t.Fatal(err)
	}
	engine := NewCommandEngine(runtimeDir, t.TempDir()).(*CommandEngine)
	for _, entry := range engine.Environment() {
		if strings.HasPrefix(entry, "LD_LIBRARY_PATH=") {
			if !strings.Contains(entry, libDir) {
				t.Fatalf("LD_LIBRARY_PATH %q does not include %q", entry, libDir)
			}
			return
		}
	}
	t.Fatal("LD_LIBRARY_PATH was not set for the managed Linux runtime")
}

func TestCommandEngineUsesPackagedSigningCertificates(t *testing.T) {
	runtimeDir := t.TempDir()
	certDir := filepath.Join(runtimeDir, "usr", "local", "etc", "certs")
	if err := os.MkdirAll(certDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(certDir, "clamav.crt"), []byte("certificate"), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("CVD_CERTS_DIR", "invalid-inherited-path")
	engine := NewCommandEngine(runtimeDir, t.TempDir()).(*CommandEngine)
	want := "CVD_CERTS_DIR=" + certDir
	for _, entry := range engine.Environment() {
		if strings.HasPrefix(entry, "CVD_CERTS_DIR=") {
			if entry != want {
				t.Fatalf("certificate environment = %q, want %q", entry, want)
			}
			return
		}
	}
	t.Fatal("CVD_CERTS_DIR was not set")
}

func TestCommandEnginePreservesCertificateEnvironmentForOlderPackages(t *testing.T) {
	t.Setenv("CVD_CERTS_DIR", "custom-path")
	engine := NewCommandEngine(t.TempDir(), t.TempDir()).(*CommandEngine)
	for _, entry := range engine.Environment() {
		if entry == "CVD_CERTS_DIR=custom-path" {
			return
		}
	}
	t.Fatal("inherited certificate directory was not preserved")
}
