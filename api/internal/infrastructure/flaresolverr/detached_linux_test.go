package flaresolverr

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"
)

func TestRecoveryRequiresConfirmedOwnedProcessCleanup(t *testing.T) {
	if _, err := exec.LookPath("setsid"); err != nil {
		t.Skip("setsid unavailable")
	}
	owner := t.TempDir()
	cmd := exec.Command("sh", "-c", `setsid sh -c 'echo ready > "$RETRORB_FLARE_OWNER/ready"; sleep 60' & wait`)
	cmd.Env = append(os.Environ(), "RETRORB_FLARE_OWNER="+owner)
	configureProcess(cmd)
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	b := newManagedBackend(Options{})
	b.cmd = cmd
	b.tempDir = owner
	b.exit = make(chan error, 1)
	go func() { b.exit <- cmd.Wait(); close(b.exit) }()
	defer b.Close()
	deadline := time.Now().Add(time.Second)
	for {
		if _, err := os.Stat(filepath.Join(owner, "ready")); err == nil {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("child did not start")
		}
		time.Sleep(time.Millisecond)
	}
	if b.CanRetry() {
		t.Fatal("recovery allowed with live process")
	}
	if err := b.Close(); err != nil {
		t.Fatal(err)
	}
	if !b.CanRetry() {
		t.Fatal("confirmed cleanup should permit recovery")
	}
	if _, err := os.Stat(owner); !os.IsNotExist(err) {
		t.Fatal("private profile not removed")
	}
}
