package cache

import (
	"bytes"
	"context"
	"errors"
	"os"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestStore_KVAndExpiryAndNamespaces(t *testing.T) {
	dir := t.TempDir()
	st, err := Open(dir, 10<<20)
	if err != nil {
		t.Fatalf("Open cache: %v", err)
	}
	defer st.Close()

	ctx := context.Background()
	type sample struct {
		Title string `json:"title"`
		Count int    `json:"count"`
	}

	st.SetJSON(ctx, "search", "k1", sample{Title: "Zelda", Count: 2}, time.Hour)
	st.SetJSON(ctx, "ai_desc", "k2", sample{Title: "Mario", Count: 1}, time.Hour)

	var got sample
	if !st.GetJSON(ctx, "search", "k1", &got) || got.Title != "Zelda" || got.Count != 2 {
		t.Fatalf("expected KV hit for search/k1, got ok=false or %+v", got)
	}

	// Expired entry should behave as miss even before explicit prune.
	st.SetJSON(ctx, "search", "expired", sample{Title: "Old"}, time.Nanosecond)
	time.Sleep(1100 * time.Millisecond)
	if st.GetJSON(ctx, "search", "expired", &got) {
		t.Fatalf("expected expired KV entry to miss")
	}

	stats, err := st.Stats(ctx)
	if err != nil {
		t.Fatalf("Stats: %v", err)
	}
	if !stats.Enabled || stats.SearchEntries != 1 || stats.AIEntries != 1 {
		t.Fatalf("unexpected stats: %+v", stats)
	}

	if err := st.DeleteNamespace(ctx, "search"); err != nil {
		t.Fatalf("DeleteNamespace: %v", err)
	}
	if st.GetJSON(ctx, "search", "k1", &got) {
		t.Fatalf("expected search namespace cleared")
	}
	if !st.GetJSON(ctx, "ai_desc", "k2", &got) {
		t.Fatalf("expected ai_desc entry preserved when deleting search namespace")
	}
}

func TestStore_ThumbLRUEvictionAndClear(t *testing.T) {
	dir := t.TempDir()
	// Set small maxThumbBytes (100 bytes) to trigger deterministic LRU eviction.
	st, err := Open(dir, 100)
	if err != nil {
		t.Fatalf("Open cache: %v", err)
	}
	defer st.Close()

	ctx := context.Background()
	b60 := bytes.Repeat([]byte{0xAB}, 60)

	p1, err := st.PutThumb(ctx, "thumb-1", "image/jpeg", b60, time.Hour)
	if err != nil {
		t.Fatalf("PutThumb 1: %v", err)
	}
	if _, _, ok := st.GetThumb(ctx, "thumb-1"); !ok {
		t.Fatalf("expected thumb-1 hit immediately after PutThumb")
	}

	// Put second 60-byte thumb: total 120 > 100, so thumb-1 (oldest) is evicted while thumb-2 stays.
	p2, err := st.PutThumb(ctx, "thumb-2", "image/jpeg", b60, time.Hour)
	if err != nil {
		t.Fatalf("PutThumb 2: %v", err)
	}
	if _, _, ok := st.GetThumb(ctx, "thumb-1"); ok {
		t.Fatalf("expected thumb-1 evicted due to maxThumbBytes=100")
	}
	if _, statErr := os.Stat(p1); !errors.Is(statErr, os.ErrNotExist) {
		t.Fatalf("expected evicted thumb file deleted from disk, err=%v", statErr)
	}
	gotPath2, ct2, ok2 := st.GetThumb(ctx, "thumb-2")
	if !ok2 || gotPath2 != p2 || ct2 != "image/jpeg" {
		t.Fatalf("expected thumb-2 preserved: ok=%v path=%q ct=%q", ok2, gotPath2, ct2)
	}

	if err := st.Clear(ctx, "thumbs"); err != nil {
		t.Fatalf("Clear thumbs: %v", err)
	}
	if _, _, ok := st.GetThumb(ctx, "thumb-2"); ok {
		t.Fatalf("expected thumb-2 cleared")
	}
}

func TestSingleFlight_CoalescesConcurrentCalls(t *testing.T) {
	var sf SingleFlight[int]
	var runs atomic.Int32

	const workers = 16
	var wg sync.WaitGroup
	results := make([]int, workers)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			v, err := sf.Do("same-key", func() (int, error) {
				runs.Add(1)
				time.Sleep(20 * time.Millisecond)
				return 42, nil
			})
			if err != nil {
				t.Errorf("unexpected error: %v", err)
			}
			results[idx] = v
		}(i)
	}
	wg.Wait()

	if runs.Load() != 1 {
		t.Fatalf("expected fn executed exactly once, ran %d times", runs.Load())
	}
	for i, v := range results {
		if v != 42 {
			t.Fatalf("worker %d got %d, want 42", i, v)
		}
	}
}
