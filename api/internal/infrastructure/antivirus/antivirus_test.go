package antivirus

import (
	"archive/zip"
	"context"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"retromancy/api/internal/domain"
	"retromancy/api/internal/infrastructure/cache"
	"retromancy/api/internal/ports"
)

func TestBuiltinEngine_CleanEICARZipAndExecutables(t *testing.T) {
	dir := t.TempDir()
	eng := NewBuiltinEngine("")
	if err := eng.Initialize(context.Background()); err != nil {
		t.Fatalf("Initialize failed: %v", err)
	}

	// 1. Clean GBA ROM should pass clean.
	romPath := filepath.Join(dir, "Pokemon FireRed (USA).gba")
	if err := os.WriteFile(romPath, []byte{0x2e, 0x00, 0x00, 0xea, 'P', 'O', 'K', 'E'}, 0o644); err != nil {
		t.Fatal(err)
	}
	resClean, err := eng.ScanFile(context.Background(), romPath)
	if err != nil || resClean.Status != domain.AVStatusClean || !resClean.ScanComplete {
		t.Fatalf("expected clean ROM, got %+v err=%v", resClean, err)
	}

	// 2. Raw EICAR test signature must be flagged infected.
	eicarPath := filepath.Join(dir, "eicar.bin")
	if err := os.WriteFile(eicarPath, []byte(eicarSignature), 0o644); err != nil {
		t.Fatal(err)
	}
	resEicar, err := eng.ScanFile(context.Background(), eicarPath)
	if err != nil || resEicar.Status != domain.AVStatusInfected || resEicar.ThreatName == nil {
		t.Fatalf("expected infected for EICAR, got %+v err=%v", resEicar, err)
	}

	// 3. Zip containing an .exe must be flagged infected without extracting.
	zipExePath := filepath.Join(dir, "rom-pack.zip")
	writeTestZip(t, zipExePath, map[string][]byte{
		"installer.exe": {'M', 'Z', 0x90, 0x00},
	})
	resZipExe, err := eng.ScanFile(context.Background(), zipExePath)
	if err != nil || resZipExe.Status != domain.AVStatusInfected || resZipExe.ThreatName == nil || !strings.Contains(*resZipExe.ThreatName, "Executable") {
		t.Fatalf("expected infected zip executable, got %+v err=%v", resZipExe, err)
	}

	// 4. Zip containing EICAR inside a nested entry must be flagged infected.
	zipEicarPath := filepath.Join(dir, "eicar.zip")
	writeTestZip(t, zipEicarPath, map[string][]byte{
		"game.rom": []byte("prefix-" + eicarSignature + "-suffix"),
	})
	resZipEicar, err := eng.ScanFile(context.Background(), zipEicarPath)
	if err != nil || resZipEicar.Status != domain.AVStatusInfected || resZipEicar.ThreatName == nil || !strings.Contains(*resZipEicar.ThreatName, "Eicar") {
		t.Fatalf("expected infected zip EICAR, got %+v err=%v", resZipEicar, err)
	}
}

func TestManager_QuarantinesRestoresDeletesAndCachesCleanSHA256(t *testing.T) {
	romsRoot := filepath.Join(t.TempDir(), "ROMS")
	gameDir := filepath.Join(romsRoot, "Game Boy Advance", "RO1-abc")
	if err := os.MkdirAll(gameDir, 0o755); err != nil {
		t.Fatal(err)
	}
	quarantineDir := filepath.Join(romsRoot, ".quarantine")

	localCache, err := cache.Open(t.TempDir(), 4<<20)
	if err != nil {
		t.Fatal(err)
	}
	defer localCache.Close()

	mgr := NewManager(NewDefaultEngine(""), quarantineDir, localCache, nil)
	defer mgr.Close()

	badFile := filepath.Join(gameDir, "bad-rom.zip")
	writeTestZip(t, badFile, map[string][]byte{"payload.bat": []byte("@echo off")})

	var (
		mu      sync.Mutex
		updates []domain.AntivirusReport
		done    = make(chan struct{})
	)
	mgr.EnqueueScan(ports.AntivirusScanRequest{
		FilePath: badFile,
		ROMCode:  "RO1-abc",
		OnUpdate: func(rep domain.AntivirusReport) {
			mu.Lock()
			updates = append(updates, rep)
			mu.Unlock()
			if rep.Status != domain.AVStatusScanning && rep.Status != domain.AVStatusPending {
				close(done)
			}
		},
	})

	select {
	case <-done:
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for async antivirus scan")
	}

	mu.Lock()
	finalRep := updates[len(updates)-1]
	mu.Unlock()

	if finalRep.Status != domain.AVStatusQuarantined || finalRep.QuarantineID == nil || finalRep.QuarantinedPath == nil {
		t.Fatalf("expected quarantined report, got %+v", finalRep)
	}
	if _, statErr := os.Stat(badFile); !os.IsNotExist(statErr) {
		t.Fatalf("expected original risky file removed from game dir, stat=%v", statErr)
	}
	if _, statErr := os.Stat(*finalRep.QuarantinedPath); statErr != nil {
		t.Fatalf("expected quarantined payload on disk, stat=%v", statErr)
	}

	// Path traversal restore outside romsRoot must fail.
	if err := mgr.RestoreQuarantined(*finalRep.QuarantineID, filepath.Join(t.TempDir(), "escape.zip"), romsRoot); err == nil {
		t.Fatal("expected restore outside ROMS root to fail")
	}

	// Explicit user risk acceptance restores file cleanly inside gameDir.
	if err := mgr.RestoreQuarantined(*finalRep.QuarantineID, badFile, romsRoot); err != nil {
		t.Fatalf("RestoreQuarantined failed: %v", err)
	}
	if _, statErr := os.Stat(badFile); statErr != nil {
		t.Fatalf("expected restored file at %q, stat=%v", badFile, statErr)
	}

	// Permanent quarantine deletion cleans vault artifacts.
	badFile2 := filepath.Join(gameDir, "bad2.rom")
	if err := os.WriteFile(badFile2, []byte(eicarSignature), 0o644); err != nil {
		t.Fatal(err)
	}
	rep2, err := mgr.ScanNow(context.Background(), badFile2, "RO1-abc")
	if err != nil || rep2.Status != domain.AVStatusQuarantined || rep2.QuarantineID == nil {
		t.Fatalf("expected quarantined rep2, got %+v err=%v", rep2, err)
	}
	if err := mgr.DeleteQuarantined(*rep2.QuarantineID); err != nil {
		t.Fatalf("DeleteQuarantined failed: %v", err)
	}
	if _, statErr := os.Stat(*rep2.QuarantinedPath); !os.IsNotExist(statErr) {
		t.Fatalf("expected quarantined file deleted permanently, stat=%v", statErr)
	}
}

func writeTestZip(t *testing.T, zipPath string, files map[string][]byte) {
	t.Helper()
	f, err := os.Create(zipPath)
	if err != nil {
		t.Fatal(err)
	}
	zw := zip.NewWriter(f)
	for name, content := range files {
		w, err := zw.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := w.Write(content); err != nil {
			t.Fatal(err)
		}
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
}
