package application

import (
	"bytes"
	"context"
	"image"
	"image/color"
	"image/png"
	"io"
	"net/http"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"retromancy/api/internal/infrastructure/cache"
	"retromancy/api/internal/ports"
)

func encodeTestPNG(t *testing.T, w, h int, alpha uint8) []byte {
	t.Helper()
	img := image.NewNRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			img.SetNRGBA(x, y, color.NRGBA{
				R: uint8((x * 255) / max(1, w)),
				G: uint8((y * 255) / max(1, h)),
				B: 160,
				A: alpha,
			})
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatalf("encode png: %v", err)
	}
	return buf.Bytes()
}

func TestImageService_ResizesCachesAndCoalescesRequests(t *testing.T) {
	rawPNG := encodeTestPNG(t, 1200, 1600, 255)
	var hits atomic.Int32
	opener := fakeDownloadOpener(func(_ context.Context, _ string, _ ports.OpenPinnedOptions) (io.ReadCloser, int, http.Header, error) {
		hits.Add(1)
		return io.NopCloser(bytes.NewReader(rawPNG)), http.StatusOK, http.Header{"Content-Type": []string{"image/png"}}, nil
	})

	localCache, err := cache.Open(t.TempDir(), 10<<20)
	if err != nil {
		t.Fatalf("open cache: %v", err)
	}
	defer localCache.Close()

	svc := NewImageService(opener).WithCache(localCache)

	// 1. Concurrent requests for the same URL & bucket width coalesce into 1 upstream fetch.
	const callers = 6
	var wg sync.WaitGroup
	for i := 0; i < callers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			rc, ct, fetchErr := svc.FetchImageWithOptions(context.Background(), "https://images.launchbox-app.com/cover.png", ports.ImageFetchOptions{
				Width: 360,
			})
			if fetchErr != nil {
				t.Errorf("FetchImageWithOptions failed: %v", fetchErr)
				return
			}
			out, _ := io.ReadAll(rc)
			_ = rc.Close()

			if ct != "image/jpeg" {
				t.Errorf("expected opaque thumbnail encoded as image/jpeg, got %q", ct)
			}
			cfg, _, decErr := image.DecodeConfig(bytes.NewReader(out))
			if decErr != nil {
				t.Errorf("decode resized config: %v", decErr)
				return
			}
			if cfg.Width != 360 || cfg.Height != 480 {
				t.Errorf("expected 360x480 proportional thumbnail, got %dx%d", cfg.Width, cfg.Height)
			}
		}()
	}
	wg.Wait()

	if hits.Load() != 1 {
		t.Fatalf("expected SingleFlight to fetch upstream once, got %d hits", hits.Load())
	}

	// 2. Subsequent call serves straight from disk cache with 0 additional upstream requests.
	rcCached, ctCached, err := svc.FetchImageWithOptions(context.Background(), "https://images.launchbox-app.com/cover.png", ports.ImageFetchOptions{
		Width: 350, // buckets to 360
	})
	if err != nil {
		t.Fatalf("cached fetch failed: %v", err)
	}
	_ = rcCached.Close()
	if ctCached != "image/jpeg" || hits.Load() != 1 {
		t.Fatalf("expected disk cache hit with hits==1, got hits=%d ct=%q", hits.Load(), ctCached)
	}
}

func TestResizeThumbnail_PreservesPNGTransparency(t *testing.T) {
	transparentPNG := encodeTestPNG(t, 600, 600, 128)
	out, ct, resized := ResizeThumbnail(transparentPNG, "image/png", 160, 0)
	if !resized || ct != "image/png" {
		t.Fatalf("expected transparent image resized as image/png, got resized=%v ct=%q", resized, ct)
	}
	cfg, _, err := image.DecodeConfig(bytes.NewReader(out))
	if err != nil || cfg.Width != 160 || cfg.Height != 160 {
		t.Fatalf("expected 160x160 transparent png, got %dx%d err=%v", cfg.Width, cfg.Height, err)
	}
}

func TestImageService_FetchImageBatchParallelAndPartialErrors(t *testing.T) {
	rawPNG := encodeTestPNG(t, 800, 600, 255)
	var hits atomic.Int32
	var inFlight atomic.Int32
	var maxInFlight atomic.Int32

	opener := fakeDownloadOpener(func(_ context.Context, rawURL string, _ ports.OpenPinnedOptions) (io.ReadCloser, int, http.Header, error) {
		if rawURL == "https://images.launchbox-app.com/missing.png" {
			return io.NopCloser(strings.NewReader("nope")), http.StatusNotFound, http.Header{}, nil
		}
		hits.Add(1)
		cur := inFlight.Add(1)
		for {
			prev := maxInFlight.Load()
			if cur <= prev || maxInFlight.CompareAndSwap(prev, cur) {
				break
			}
		}
		time.Sleep(25 * time.Millisecond)
		inFlight.Add(-1)
		return io.NopCloser(bytes.NewReader(rawPNG)), http.StatusOK, http.Header{"Content-Type": []string{"image/png"}}, nil
	})

	localCache, err := cache.Open(t.TempDir(), 10<<20)
	if err != nil {
		t.Fatalf("open cache: %v", err)
	}
	defer localCache.Close()

	svc := NewImageService(opener).WithCache(localCache)
	items := []ports.ImageBatchItem{
		{ID: "a", URL: "https://images.launchbox-app.com/1.png", Width: 360},
		{ID: "b", URL: "https://images.launchbox-app.com/2.png", Width: 360},
		{ID: "c", URL: "https://images.launchbox-app.com/3.png", Width: 360},
		{ID: "err", URL: "https://images.launchbox-app.com/missing.png", Width: 360},
	}

	got := make(map[string]ports.ImageBatchResult)
	if err := svc.FetchImageBatch(context.Background(), items, func(res ports.ImageBatchResult) {
		got[res.ID] = res
	}); err != nil {
		t.Fatalf("FetchImageBatch failed: %v", err)
	}

	if len(got) != 4 {
		t.Fatalf("expected 4 results, got %d", len(got))
	}
	if maxInFlight.Load() < 2 {
		t.Fatalf("expected parallel upstream fetches, got maxInFlight=%d", maxInFlight.Load())
	}
	if got["err"].Error == "" || got["err"].Data != "" {
		t.Fatalf("expected isolated error for missing image, got %+v", got["err"])
	}
	for _, okID := range []string{"a", "b", "c"} {
		if got[okID].Data == "" || got[okID].ContentType != "image/jpeg" || got[okID].Error != "" {
			t.Fatalf("expected valid JPEG data for %s, got %+v", okID, got[okID])
		}
	}

	// Second batch on cached items must serve directly from disk cache with zero new upstream hits.
	hitsBefore := hits.Load()
	cachedOrder := make([]string, 0, 3)
	if err := svc.FetchImageBatch(context.Background(), items[:3], func(res ports.ImageBatchResult) {
		cachedOrder = append(cachedOrder, res.ID)
	}); err != nil {
		t.Fatalf("second FetchImageBatch failed: %v", err)
	}
	if hits.Load() != hitsBefore {
		t.Fatalf("expected disk cache hit on second batch (hits %d -> %d)", hitsBefore, hits.Load())
	}
	if len(cachedOrder) != 3 || cachedOrder[0] != "a" || cachedOrder[1] != "b" || cachedOrder[2] != "c" {
		t.Fatalf("expected cache hits in input order [a b c], got %v", cachedOrder)
	}
}
