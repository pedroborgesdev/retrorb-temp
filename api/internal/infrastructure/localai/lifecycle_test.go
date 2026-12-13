package localai

import (
	"context"
	"encoding/json"
	"os"
	"testing"
	"time"

	"retrorb/api/internal/domain"
)

// Opt-in integration check. Uses a previously verified isolated installation;
// normal tests never download models or spawn a real inference server.
func TestRealRuntimeLifecycle(t *testing.T) {
	dir := os.Getenv("RETRORB_TEST_LOCAL_AI_DIR")
	if dir == "" {
		t.Skip("set RETRORB_TEST_LOCAL_AI_DIR to an installed isolated engine")
	}
	m := NewManager(Config{Dir: dir}, nil)
	defer m.Close()
	if !m.Status().Installed {
		t.Fatal("isolated engine not installed")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	_, err := m.Generate(ctx, inputForTest(), domain.LocalAIOptions{Threads: 2, IdleSeconds: 5})
	if err != nil {
		t.Fatal(err)
	}
	if !m.Status().Running {
		t.Fatal("engine did not start")
	}
	deadline := time.Now().Add(10 * time.Second)
	for m.Status().Running {
		if time.Now().After(deadline) {
			t.Fatal("idle process was not unloaded")
		}
		time.Sleep(100 * time.Millisecond)
	}
	_, err = m.Generate(ctx, inputForTest(), domain.LocalAIOptions{Threads: 2, IdleSeconds: 15})
	if err != nil {
		t.Fatal(err)
	}
	if !m.Status().Running {
		t.Fatal("engine did not restart after idle")
	}
	m.BeforeGameLaunch()
	if m.Status().Running {
		t.Fatal("engine kept running on game launch")
	}
	resp, err := m.Generate(ctx, inputForTest(), domain.LocalAIOptions{})
	if err != nil || resp.Reason != "paused" {
		t.Fatalf("inference not paused: %+v %v", resp, err)
	}
	if err = m.Close(); err != nil {
		t.Fatal(err)
	}
	if m.Status().Running {
		t.Fatal("engine alive after Close")
	}
}

// Re-evaluate saved benchmark outputs after tightening the structural guards.
func TestReviewRecordedBenchmark(t *testing.T) {
	path := os.Getenv("RETRORB_TEST_AI_BENCHMARK")
	if path == "" {
		t.Skip("set RETRORB_TEST_AI_BENCHMARK to saved evaluation results")
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var records []struct {
		Input    domain.DescriptionInput `json:"input"`
		Response domain.DescribeResponse `json:"response"`
	}
	if err = json.Unmarshal(raw, &records); err != nil {
		t.Fatal(err)
	}
	accepted := 0
	for _, r := range records {
		if r.Response.Available && r.Response.Description != nil {
			if err = validateDescription(*r.Response.Description, r.Input); err == nil {
				accepted++
			} else {
				t.Logf("Rejected %s: %v", r.Input.Name, err)
			}
		}
	}
	t.Logf("Current validator accepted %d/%d recorded outputs; this is not a factual-accuracy score.", accepted, len(records))
}
