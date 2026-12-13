package applog

import (
	"bytes"
	"context"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestStorePersistenceReloadAndRotation(t *testing.T) {
	logsDir := filepath.Join(t.TempDir(), "logs")
	store, err := Open(logsDir, Options{
		Filename:     "retrorb.log",
		MaxFileBytes: 420,
		RingCapacity: 50,
	})
	if err != nil {
		t.Fatalf("Open store: %v", err)
	}

	for i := 0; i < 12; i++ {
		level := "INFO"
		if i%3 == 0 {
			level = "ERROR"
		}
		store.Record(Entry{
			Level:    level,
			Source:   "api",
			Category: "test",
			Message:  "sample persistent event message payload for rotation check",
			Attrs:    map[string]any{"iteration": i, "token": "hf_supersecrettokenvalue"},
		})
	}
	if err := store.Close(); err != nil {
		t.Fatalf("Close store: %v", err)
	}

	backupPath := filepath.Join(logsDir, "retrorb.log.1")
	if _, err := os.Stat(backupPath); err != nil {
		t.Fatalf("expected rotated backup %s to exist: %v", backupPath, err)
	}

	rawCurrent, err := os.ReadFile(filepath.Join(logsDir, "retrorb.log"))
	if err != nil {
		t.Fatalf("read active log file: %v", err)
	}
	if strings.Contains(string(rawCurrent), "hf_supersecrettokenvalue") {
		t.Fatalf("expected token to be redacted in persisted log file, got %s", string(rawCurrent))
	}

	reopened, err := Open(logsDir, DefaultOptions())
	if err != nil {
		t.Fatalf("reopen store: %v", err)
	}
	defer func() { _ = reopened.Close() }()

	res := reopened.Query(QueryParams{Limit: 100})
	if len(res.Entries) == 0 {
		t.Fatal("expected reopened store to reload existing entries from retrorb.log")
	}
	for _, entry := range res.Entries {
		if got, ok := entry.Attrs["token"].(string); !ok || got != redactedMask {
			t.Fatalf("expected redacted token attr, got %#v", entry.Attrs["token"])
		}
	}

	if err := reopened.Clear(); err != nil {
		t.Fatalf("Clear store: %v", err)
	}
	afterClear := reopened.Query(QueryParams{Limit: 50})
	if len(afterClear.Entries) != 1 || afterClear.Entries[0].Category != "logs" {
		t.Fatalf("expected exactly one clear marker entry after Clear, got %+v", afterClear.Entries)
	}
}

func TestSanitizeQueryAndFilters(t *testing.T) {
	cleaned := SanitizeQuery("source=vimm&api_key=mysecret&token=abc&q=zelda")
	if strings.Contains(cleaned, "mysecret") || strings.Contains(cleaned, "abc") {
		t.Fatalf("expected secrets removed from sanitized query, got %q", cleaned)
	}
	if !strings.Contains(cleaned, "q=zelda") || !strings.Contains(cleaned, "source=vimm") {
		t.Fatalf("expected benign query params preserved, got %q", cleaned)
	}

	store, err := Open(t.TempDir(), DefaultOptions())
	if err != nil {
		t.Fatalf("Open store: %v", err)
	}
	defer func() { _ = store.Close() }()

	store.Record(Entry{Level: "INFO", Source: "http", Category: "http.request", Message: "GET /api/consoles -> 200"})
	store.Record(Entry{Level: "ERROR", Source: "ui", Category: "ui.error", Message: "Unhandled UI crash", Attrs: map[string]any{"route": "/library"}})
	store.Record(Entry{Level: "INFO", Source: "emulation", Category: "emulation.launch", Message: "Launching Zelda"})

	onlyErrors := store.Query(QueryParams{Level: "ERROR"})
	if onlyErrors.Total != 1 || onlyErrors.Entries[0].Source != "ui" {
		t.Fatalf("unexpected ERROR filter result: %+v", onlyErrors)
	}
	if onlyErrors.Counts.Info != 2 || onlyErrors.Counts.Error != 1 {
		t.Fatalf("unexpected overall counts: %+v", onlyErrors.Counts)
	}

	emuSearch := store.Query(QueryParams{Source: "emulation", Query: "zelda"})
	if emuSearch.Total != 1 || emuSearch.Entries[0].Category != "emulation.launch" {
		t.Fatalf("unexpected emulation+query result: %+v", emuSearch)
	}
}

func TestTeeHandlerCapturesInfoWarnErrorAndSkipsDebug(t *testing.T) {
	store, err := Open(t.TempDir(), DefaultOptions())
	if err != nil {
		t.Fatalf("Open store: %v", err)
	}
	defer func() { _ = store.Close() }()

	var consoleBuf bytes.Buffer
	consoleHandler := slog.NewTextHandler(&consoleBuf, &slog.HandlerOptions{Level: slog.LevelInfo})
	logger := slog.New(NewTeeHandler(consoleHandler, store))

	ctx := WithRequestID(context.Background(), "req-42")
	logger.Debug("debug ignored")
	logger.InfoContext(ctx, "catalog synced", "category", "startup", "count", 5)
	logger.Warn("cache directory fallback", "category", "cache")
	emuLogger := logger.With("source", "emulation")
	emuLogger.Error("launch failed", "category", "emulation.launch", "code", "RO1-1")

	res := store.Query(QueryParams{Limit: 20})
	if len(res.Entries) != 3 {
		t.Fatalf("expected 3 entries (Info, Warn->INFO, Error), got %d: %+v", len(res.Entries), res.Entries)
	}
	if res.Entries[0].Level != "ERROR" || res.Entries[0].Source != "emulation" || res.Entries[0].Attrs["code"] != "RO1-1" {
		t.Fatalf("unexpected newest entry: %+v", res.Entries[0])
	}
	if res.Entries[1].Level != "INFO" || res.Entries[1].Attrs["severity"] != "warn" {
		t.Fatalf("expected WARN mapped to INFO with severity=warn, got %+v", res.Entries[1])
	}
	if res.Entries[2].Attrs["req_id"] != "req-42" {
		t.Fatalf("expected req_id propagated from context, got %+v", res.Entries[2].Attrs)
	}
}
