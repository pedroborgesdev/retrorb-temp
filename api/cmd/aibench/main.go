// aibench explicitly installs and evaluates the optional engine outside the UI.
// It never runs in normal tests or at application startup.
package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"log/slog"
	"os"
	"time"

	"retrorb/api/internal/domain"
	"retrorb/api/internal/infrastructure/localai"
)

func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func run() error {
	dir := flag.String("dir", "", "Isolated AI data directory (required)")
	inputs := flag.String("inputs", "", "JSON array of source-backed DescriptionInput records (required)")
	out := flag.String("out", "ai-benchmark.json", "Results file")
	limit := flag.Int("limit", 100, "Maximum descriptions to evaluate")
	install := flag.Bool("install", false, "Download pinned runtime/model if needed")
	flag.Parse()
	if *dir == "" || *inputs == "" {
		flag.Usage()
		os.Exit(2)
	}
	raw, err := os.ReadFile(*inputs)
	if err != nil {
		return err
	}
	var records []domain.DescriptionInput
	if err = json.Unmarshal(raw, &records); err != nil {
		return err
	}
	m := localai.NewManager(localai.Config{Dir: *dir}, slog.Default())
	defer m.Close()
	if !m.Status().Installed {
		if !*install {
			return fmt.Errorf("engine not installed; pass -install for the explicit download")
		}
		if err = m.Install(); err != nil {
			return err
		}
		deadline := time.Now().Add(15 * time.Minute)
		for m.Status().Installing {
			if time.Now().After(deadline) {
				return fmt.Errorf("installation timeout")
			}
			time.Sleep(500 * time.Millisecond)
		}
		if st := m.Status(); !st.Installed {
			return fmt.Errorf("installation failed: %s", st.Error)
		}
	}
	type result struct {
		Input        domain.DescriptionInput `json:"input"`
		Response     domain.DescribeResponse `json:"response"`
		Milliseconds int64                   `json:"milliseconds"`
		Error        string                  `json:"error,omitempty"`
	}
	results := []result{}
	accepted := 0
	for n, input := range records {
		if n >= *limit {
			break
		}
		start := time.Now()
		resp, err := m.Generate(context.Background(), input, domain.LocalAIOptions{Threads: 2, IdleSeconds: 15})
		r := result{Input: input, Response: resp, Milliseconds: time.Since(start).Milliseconds()}
		if err != nil {
			r.Error = err.Error()
		}
		if resp.Available {
			accepted++
		}
		results = append(results, r)
		encoded, _ := json.MarshalIndent(results, "", "  ")
		if err = os.WriteFile(*out, encoded, 0o600); err != nil {
			return err
		}
		fmt.Printf("%d/%d %s: available=%v reason=%s elapsed=%dms\n", n+1, min(*limit, len(records)), input.Name, resp.Available, resp.Reason, r.Milliseconds)
	}
	if err = m.Stop(); err != nil {
		return err
	}
	fmt.Printf("Validated outputs: %d/%d. Review factual quality manually; structural acceptance is not a factual accuracy score.\n", accepted, len(results))
	return nil
}
