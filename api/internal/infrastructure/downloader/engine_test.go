package downloader

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"retromancy/api/internal/domain"
	"retromancy/api/internal/infrastructure/netsec"
	"retromancy/api/internal/ports"
)

type httpTestOpener struct {
	client *http.Client
}

func (o *httpTestOpener) OpenPinned(
	ctx context.Context,
	targetURL string,
	opts ports.OpenPinnedOptions,
) (io.ReadCloser, int, http.Header, error) {
	s, err := o.OpenPinnedDetailed(ctx, targetURL, opts)
	if err != nil {
		return nil, 0, nil, err
	}
	return s.Body, s.Status, s.Headers, nil
}

func (o *httpTestOpener) OpenPinnedDetailed(
	ctx context.Context,
	targetURL string,
	opts ports.OpenPinnedOptions,
) (domain.PinnedStream, error) {
	method := opts.Method
	if method == "" {
		method = http.MethodGet
	}
	req, err := http.NewRequestWithContext(ctx, method, targetURL, nil)
	if err != nil {
		return domain.PinnedStream{}, err
	}
	if opts.RangeStart != nil && opts.RangeEnd != nil {
		req.Header.Set("Range", fmt.Sprintf("bytes=%d-%d", *opts.RangeStart, *opts.RangeEnd))
	} else if opts.RangeStart != nil && *opts.RangeStart > 0 {
		req.Header.Set("Range", fmt.Sprintf("bytes=%d-", *opts.RangeStart))
	}
	if opts.IfRange != "" {
		req.Header.Set("If-Range", opts.IfRange)
	}
	for _, c := range opts.Cookies {
		req.AddCookie(c)
	}

	resp, err := o.client.Do(req)
	if err != nil {
		return domain.PinnedStream{}, err
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		_ = resp.Body.Close()
		var ra time.Duration
		if secs, convErr := strconv.Atoi(strings.TrimSpace(resp.Header.Get("Retry-After"))); convErr == nil && secs > 0 {
			ra = time.Duration(secs) * time.Second
		}
		statusErr := &netsec.RemoteHTTPStatusError{
			StatusCode: resp.StatusCode,
			RetryAfter: ra,
		}
		return domain.PinnedStream{}, domain.BadGateway(fmt.Sprintf("HTTP %d", resp.StatusCode), statusErr)
	}
	return domain.PinnedStream{
		Status:  resp.StatusCode,
		Headers: resp.Header.Clone(),
		Body:    resp.Body,
		URL:     targetURL,
		Cookies: resp.Cookies(),
	}, nil
}

func makePayload(size int) ([]byte, string) {
	data := make([]byte, size)
	for i := range data {
		data[i] = byte((i*31 + i/257) % 251)
	}
	sum := sha256.Sum256(data)
	return data, hex.EncodeToString(sum[:])
}

func parseReqRange(h string, total int64) (start, end int64, ok bool) {
	if !strings.HasPrefix(h, "bytes=") {
		return 0, 0, false
	}
	parts := strings.SplitN(strings.TrimPrefix(h, "bytes="), "-", 2)
	if len(parts) != 2 {
		return 0, 0, false
	}
	s, err := strconv.ParseInt(parts[0], 10, 64)
	if err != nil || s < 0 || s >= total {
		return 0, 0, false
	}
	if parts[1] == "" {
		return s, total - 1, true
	}
	e, err := strconv.ParseInt(parts[1], 10, 64)
	if err != nil || e < s {
		return 0, 0, false
	}
	if e >= total {
		e = total - 1
	}
	return s, e, true
}

func TestAdaptiveEngine_ParallelSegmentedAndSHA256(t *testing.T) {
	payload, wantSHA := makePayload(512 * 1024)
	const etag = `"v1-rom-payload"`

	var rangeCalls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("ETag", etag)
		w.Header().Set("Accept-Ranges", "bytes")
		if r.Header.Get("Range") != "" {
			start, end, ok := parseReqRange(r.Header.Get("Range"), int64(len(payload)))
			if !ok {
				w.WriteHeader(http.StatusRequestedRangeNotSatisfiable)
				return
			}
			rangeCalls.Add(1)
			w.Header().Set("Content-Range", fmt.Sprintf("bytes %d-%d/%d", start, end, len(payload)))
			w.Header().Set("Content-Length", strconv.FormatInt(end-start+1, 10))
			w.WriteHeader(http.StatusPartialContent)
			_, _ = w.Write(payload[start : end+1])
			return
		}
		w.Header().Set("Content-Length", strconv.Itoa(len(payload)))
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write(payload)
	}))
	defer srv.Close()

	cfg := DefaultConfig()
	cfg.MinimumChunkSizeBytes = 64 * 1024
	cfg.InitialConnections = 4
	cfg.MaxConnectionsPerHost = 8

	engine := NewAdaptiveEngine(cfg, &httpTestOpener{client: srv.Client()}, nil)
	engine.evalInterval = 30 * time.Millisecond

	dir := t.TempDir()
	dest := filepath.Join(dir, "game.iso")
	part := filepath.Join(dir, ".game.iso.part")
	state := filepath.Join(dir, ".game.iso.retrorb-download.json")

	res, err := engine.Download(context.Background(), ports.DownloadEngineRequest{
		Target: domain.ResolvedDownloadTarget{
			URL:      srv.URL + "/game.iso",
			Filename: "game.iso",
			Method:   http.MethodGet,
		},
		DestinationPath: dest,
		PartialPath:     part,
		StatePath:       state,
		ExpectedSHA256:  wantSHA,
	})
	if err != nil {
		t.Fatalf("Download failed: %v", err)
	}
	if !res.Segmented {
		t.Fatal("expected segmented download")
	}
	if res.SHA256 != wantSHA {
		t.Fatalf("SHA256 = %s, want %s", res.SHA256, wantSHA)
	}
	if rangeCalls.Load() < 3 {
		t.Fatalf("expected >=3 ranged requests (probe + segments), got %d", rangeCalls.Load())
	}

	gotBytes, err := os.ReadFile(dest)
	if err != nil {
		t.Fatalf("read final file: %v", err)
	}
	if !bytes.Equal(gotBytes, payload) {
		t.Fatal("downloaded bytes mismatch payload")
	}
	if _, err := os.Stat(part); !os.IsNotExist(err) {
		t.Fatalf("expected partial file removed, stat err=%v", err)
	}
	if _, err := os.Stat(state); !os.IsNotExist(err) {
		t.Fatalf("expected state file removed, stat err=%v", err)
	}
}

func TestAdaptiveEngine_DynamicChunkSplittingStealsSlowSegment(t *testing.T) {
	payload, wantSHA := makePayload(600 * 1024)
	var requestLogMu sync.Mutex
	var requestedStarts []int64

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("ETag", `"split-test"`)
		w.Header().Set("Accept-Ranges", "bytes")
		start, end, ok := parseReqRange(r.Header.Get("Range"), int64(len(payload)))
		if !ok {
			w.WriteHeader(http.StatusRequestedRangeNotSatisfiable)
			return
		}
		requestLogMu.Lock()
		if end > start {
			requestedStarts = append(requestedStarts, start)
		}
		requestLogMu.Unlock()

		w.Header().Set("Content-Range", fmt.Sprintf("bytes %d-%d/%d", start, end, len(payload)))
		w.Header().Set("Content-Length", strconv.FormatInt(end-start+1, 10))
		w.WriteHeader(http.StatusPartialContent)

		flusher, _ := w.(http.Flusher)
		chunk := payload[start : end+1]
		// Make segment starting near byte 0 intentionally slow so faster workers split its tail.
		if start == 0 && end > 0 {
			pos := 0
			for pos < len(chunk) {
				step := 16 * 1024
				if pos+step > len(chunk) {
					step = len(chunk) - pos
				}
				if _, err := w.Write(chunk[pos : pos+step]); err != nil {
					return
				}
				if flusher != nil {
					flusher.Flush()
				}
				pos += step
				select {
				case <-r.Context().Done():
					return
				case <-time.After(15 * time.Millisecond):
				}
			}
			return
		}
		_, _ = w.Write(chunk)
	}))
	defer srv.Close()

	cfg := DefaultConfig()
	cfg.InitialConnections = 2
	cfg.MaxConnectionsPerHost = 6
	cfg.DynamicChunkSplitting = true
	cfg.MinimumChunkSizeBytes = 32 * 1024

	engine := NewAdaptiveEngine(cfg, &httpTestOpener{client: srv.Client()}, nil)
	engine.evalInterval = 25 * time.Millisecond

	dir := t.TempDir()
	dest := filepath.Join(dir, "split.bin")
	res, err := engine.Download(context.Background(), ports.DownloadEngineRequest{
		Target:          domain.ResolvedDownloadTarget{URL: srv.URL + "/split.bin", Filename: "split.bin", Method: http.MethodGet},
		DestinationPath: dest,
		PartialPath:     filepath.Join(dir, ".split.part"),
		StatePath:       filepath.Join(dir, ".split.json"),
		ExpectedSHA256:  wantSHA,
	})
	if err != nil {
		t.Fatalf("Download failed: %v", err)
	}
	if !res.Segmented {
		t.Fatal("expected segmented download")
	}

	gotBytes, err := os.ReadFile(dest)
	if err != nil {
		t.Fatalf("read final file: %v", err)
	}
	if !bytes.Equal(gotBytes, payload) {
		t.Fatal("byte mismatch after dynamic chunk splitting")
	}
	requestLogMu.Lock()
	numRanges := len(requestedStarts)
	requestLogMu.Unlock()
	if numRanges < 3 {
		t.Fatalf("expected dynamic chunk splitting to issue >2 segment requests, got %d (%v)", numRanges, requestedStarts)
	}
}

func TestAdaptiveController_ScaleUpAndRateLimit429(t *testing.T) {
	payload, wantSHA := makePayload(384 * 1024)
	var active atomic.Int32
	var saw429 atomic.Bool

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		cur := active.Add(1)
		defer active.Add(-1)

		// Throttle with 429 whenever concurrency goes above 2.
		if cur > 2 && r.Header.Get("Range") != "bytes=0-0" {
			saw429.Store(true)
			w.Header().Set("Retry-After", "0")
			w.WriteHeader(http.StatusTooManyRequests)
			return
		}
		time.Sleep(15 * time.Millisecond)

		w.Header().Set("ETag", `"rate-limited"`)
		w.Header().Set("Accept-Ranges", "bytes")
		start, end, ok := parseReqRange(r.Header.Get("Range"), int64(len(payload)))
		if !ok {
			w.WriteHeader(http.StatusRequestedRangeNotSatisfiable)
			return
		}
		w.Header().Set("Content-Range", fmt.Sprintf("bytes %d-%d/%d", start, end, len(payload)))
		w.Header().Set("Content-Length", strconv.FormatInt(end-start+1, 10))
		w.WriteHeader(http.StatusPartialContent)
		_, _ = w.Write(payload[start : end+1])
	}))
	defer srv.Close()

	cfg := DefaultConfig()
	cfg.AdaptiveConcurrency = true
	cfg.InitialConnections = 4
	cfg.MaxConnectionsPerHost = 8
	cfg.MinimumChunkSizeBytes = 32 * 1024

	engine := NewAdaptiveEngine(cfg, &httpTestOpener{client: srv.Client()}, nil)
	engine.evalInterval = 20 * time.Millisecond
	engine.retryBaseDelay = 20 * time.Millisecond

	dir := t.TempDir()
	dest := filepath.Join(dir, "ratelimit.bin")
	res, err := engine.Download(context.Background(), ports.DownloadEngineRequest{
		Target:          domain.ResolvedDownloadTarget{URL: srv.URL + "/ratelimit.bin", Filename: "ratelimit.bin", Method: http.MethodGet},
		DestinationPath: dest,
		PartialPath:     filepath.Join(dir, ".rl.part"),
		StatePath:       filepath.Join(dir, ".rl.json"),
		ExpectedSHA256:  wantSHA,
	})
	if err != nil {
		t.Fatalf("Download failed under 429 throttling: %v", err)
	}
	if !saw429.Load() {
		t.Fatal("expected test server to trigger at least one 429")
	}
	if res.SHA256 != wantSHA {
		t.Fatalf("SHA256 mismatch: got %s want %s", res.SHA256, wantSHA)
	}

	// Also verify adaptiveController step-up and optimal plateau locking deterministically.
	ctrl := newAdaptiveController(true, 2, 16, 100*time.Millisecond)
	now := time.Now()
	t1, _ := ctrl.Evaluate(200_000, now.Add(150*time.Millisecond))
	if t1 != 4 {
		t.Fatalf("expected step up 2 -> 4, got %d", t1)
	}
	t2, _ := ctrl.Evaluate(700_000, now.Add(300*time.Millisecond))
	if t2 != 8 {
		t.Fatalf("expected step up 4 -> 8 on strong speedup, got %d", t2)
	}
	// Slight speed drop on 8 should lock back to 4.
	t3, _ := ctrl.Evaluate(1_000_000, now.Add(450*time.Millisecond))
	if t3 != 4 {
		t.Fatalf("expected rollback to best performer 4 when 8 dropped throughput, got %d", t3)
	}
}

func TestAdaptiveEngine_ResumeWithETagAndInvalidation(t *testing.T) {
	payload, wantSHA := makePayload(256 * 1024)
	curETag := `"etag-v1"`
	var mu sync.Mutex
	var requestedRanges []string

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		etag := curETag
		if r.Header.Get("Range") != "" && r.Header.Get("Range") != "bytes=0-0" {
			requestedRanges = append(requestedRanges, r.Header.Get("Range"))
		}
		mu.Unlock()

		w.Header().Set("ETag", etag)
		w.Header().Set("Accept-Ranges", "bytes")
		if ifRange := r.Header.Get("If-Range"); ifRange != "" && ifRange != etag {
			w.Header().Set("Content-Length", strconv.Itoa(len(payload)))
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write(payload)
			return
		}
		start, end, ok := parseReqRange(r.Header.Get("Range"), int64(len(payload)))
		if !ok {
			w.WriteHeader(http.StatusRequestedRangeNotSatisfiable)
			return
		}
		w.Header().Set("Content-Range", fmt.Sprintf("bytes %d-%d/%d", start, end, len(payload)))
		w.Header().Set("Content-Length", strconv.FormatInt(end-start+1, 10))
		w.WriteHeader(http.StatusPartialContent)
		_, _ = w.Write(payload[start : end+1])
	}))
	defer srv.Close()

	dir := t.TempDir()
	dest := filepath.Join(dir, "resume.bin")
	part := filepath.Join(dir, ".resume.part")
	statePath := filepath.Join(dir, ".resume.json")

	// Pre-populate .part with first half already downloaded and matching ETag.
	half := int64(len(payload) / 2)
	partFile, err := os.OpenFile(part, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o644)
	if err != nil {
		t.Fatal(err)
	}
	if err := partFile.Truncate(int64(len(payload))); err != nil {
		t.Fatal(err)
	}
	if _, err := partFile.WriteAt(payload[:half], 0); err != nil {
		t.Fatal(err)
	}
	_ = partFile.Close()

	if err := SaveState(statePath, DownloadState{
		Filename:  "resume.bin",
		URL:       srv.URL + "/resume.bin",
		TotalSize: int64(len(payload)),
		ETag:      `"etag-v1"`,
		UpdatedAt: time.Now().UTC().Format(time.RFC3339),
		Segments: []SegmentState{
			{Start: 0, End: half - 1, Downloaded: half, Completed: true},
			{Start: half, End: int64(len(payload)) - 1, Downloaded: 0, Completed: false},
		},
	}); err != nil {
		t.Fatal(err)
	}

	cfg := DefaultConfig()
	cfg.MinimumChunkSizeBytes = 32 * 1024
	engine := NewAdaptiveEngine(cfg, &httpTestOpener{client: srv.Client()}, nil)

	res, err := engine.Download(context.Background(), ports.DownloadEngineRequest{
		Target:          domain.ResolvedDownloadTarget{URL: srv.URL + "/resume.bin", Filename: "resume.bin", Method: http.MethodGet},
		DestinationPath: dest,
		PartialPath:     part,
		StatePath:       statePath,
		ExpectedSHA256:  wantSHA,
	})
	if err != nil {
		t.Fatalf("resumed Download failed: %v", err)
	}
	if !res.Resumed {
		t.Fatal("expected Resumed=true")
	}
	for _, rng := range requestedRanges {
		if strings.HasPrefix(rng, "bytes=0-") {
			t.Fatalf("did not expect already-completed segment starting at 0 to be re-fetched: %v", requestedRanges)
		}
	}
	got, _ := os.ReadFile(dest)
	if !bytes.Equal(got, payload) {
		t.Fatal("resumed file mismatch")
	}

	// Case 2: stale state with old ETag must restart cleanly from scratch instead of mixing versions.
	requestedRanges = nil
	mu.Lock()
	curETag = `"etag-v2"`
	mu.Unlock()

	p2 := filepath.Join(dir, ".stale.part")
	s2 := filepath.Join(dir, ".stale.json")
	_ = os.WriteFile(p2, bytes.Repeat([]byte("X"), len(payload)), 0o644)
	_ = SaveState(s2, DownloadState{
		Filename:  "stale.bin",
		URL:       srv.URL + "/stale.bin",
		TotalSize: int64(len(payload)),
		ETag:      `"etag-v1"`,
		UpdatedAt: time.Now().UTC().Format(time.RFC3339),
		Segments:  []SegmentState{{Start: 0, End: int64(len(payload)) - 1, Downloaded: half, Completed: false}},
	})

	dest2 := filepath.Join(dir, "stale.bin")
	res2, err := engine.Download(context.Background(), ports.DownloadEngineRequest{
		Target:          domain.ResolvedDownloadTarget{URL: srv.URL + "/stale.bin", Filename: "stale.bin", Method: http.MethodGet},
		DestinationPath: dest2,
		PartialPath:     p2,
		StatePath:       s2,
		ExpectedSHA256:  wantSHA,
	})
	if err != nil {
		t.Fatalf("download with invalidated ETag failed: %v", err)
	}
	if res2.Resumed {
		t.Fatal("expected Resumed=false when server ETag changed")
	}
	got2, _ := os.ReadFile(dest2)
	if !bytes.Equal(got2, payload) {
		t.Fatal("stale ETag restart produced mismatched file")
	}
}

func TestAdaptiveEngine_SequentialFallbackNoDoubleFetch(t *testing.T) {
	payload, wantSHA := makePayload(128 * 1024)
	var hits atomic.Int32

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		w.Header().Set("Content-Length", strconv.Itoa(len(payload)))
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write(payload)
	}))
	defer srv.Close()

	cfg := DefaultConfig()
	cfg.MinimumChunkSizeBytes = 16 * 1024
	engine := NewAdaptiveEngine(cfg, &httpTestOpener{client: srv.Client()}, nil)

	dir := t.TempDir()
	dest := filepath.Join(dir, "seq.bin")
	res, err := engine.Download(context.Background(), ports.DownloadEngineRequest{
		Target:          domain.ResolvedDownloadTarget{URL: srv.URL + "/seq.bin", Filename: "seq.bin", Method: http.MethodGet},
		DestinationPath: dest,
		PartialPath:     filepath.Join(dir, ".seq.part"),
		StatePath:       filepath.Join(dir, ".seq.json"),
		ExpectedSHA256:  wantSHA,
	})
	if err != nil {
		t.Fatalf("sequential fallback Download failed: %v", err)
	}
	if res.Segmented {
		t.Fatal("expected Segmented=false for 200 OK fallback")
	}
	if hits.Load() != 1 {
		t.Fatalf("expected probe stream reuse (exactly 1 HTTP request), got %d", hits.Load())
	}
	if res.SHA256 != wantSHA {
		t.Fatalf("SHA256 mismatch: got %s want %s", res.SHA256, wantSHA)
	}
}

func TestAdaptiveEngine_CancelPreservesResumeStateAndRateLimiter(t *testing.T) {
	payload, _ := makePayload(256 * 1024)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("ETag", `"cancel-resume"`)
		w.Header().Set("Accept-Ranges", "bytes")
		start, end, ok := parseReqRange(r.Header.Get("Range"), int64(len(payload)))
		if !ok {
			w.WriteHeader(http.StatusRequestedRangeNotSatisfiable)
			return
		}
		w.Header().Set("Content-Range", fmt.Sprintf("bytes %d-%d/%d", start, end, len(payload)))
		w.Header().Set("Content-Length", strconv.FormatInt(end-start+1, 10))
		w.WriteHeader(http.StatusPartialContent)
		if end > start {
			// Slow trickle so cancellation mid-download always catches partial state.
			chunk := payload[start : end+1]
			mid := len(chunk) / 2
			_, _ = w.Write(chunk[:mid])
			if f, ok := w.(http.Flusher); ok {
				f.Flush()
			}
			select {
			case <-r.Context().Done():
				return
			case <-time.After(150 * time.Millisecond):
			}
			_, _ = w.Write(chunk[mid:])
			return
		}
		_, _ = w.Write(payload[start : end+1])
	}))
	defer srv.Close()

	cfg := DefaultConfig()
	cfg.MinimumChunkSizeBytes = 32 * 1024
	cfg.MaxBytesPerSecond = 2 * 1024 * 1024

	engine := NewAdaptiveEngine(cfg, &httpTestOpener{client: srv.Client()}, nil)
	dir := t.TempDir()
	dest := filepath.Join(dir, "cancel.bin")
	part := filepath.Join(dir, ".cancel.part")
	statePath := filepath.Join(dir, ".cancel.json")

	ctx, cancel := context.WithTimeout(context.Background(), 80*time.Millisecond)
	defer cancel()

	_, err := engine.Download(ctx, ports.DownloadEngineRequest{
		Target:          domain.ResolvedDownloadTarget{URL: srv.URL + "/cancel.bin", Filename: "cancel.bin", Method: http.MethodGet},
		DestinationPath: dest,
		PartialPath:     part,
		StatePath:       statePath,
	})
	if !errors.Is(err, context.DeadlineExceeded) && !errors.Is(err, context.Canceled) {
		t.Fatalf("expected cancellation error, got %v", err)
	}
	if _, statErr := os.Stat(statePath); statErr != nil {
		t.Fatalf("expected resume state preserved on cancellation, got err=%v", statErr)
	}
	if _, statErr := os.Stat(part); statErr != nil {
		t.Fatalf("expected partial file preserved on cancellation, got err=%v", statErr)
	}
}

type resettableTestOpener struct {
	httpTestOpener
	resets atomic.Int32
}

func (r *resettableTestOpener) ResetConnections() {
	r.resets.Add(1)
}

func TestAdaptiveEngine_RecoversFromReadStallAndNetworkSwitch(t *testing.T) {
	payload, wantSHA := makePayload(256 * 1024)
	var oldTokenExpired atomic.Bool
	var stalledOnce atomic.Bool
	var refreshCalls atomic.Int32

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		token := r.URL.Query().Get("token")
		if oldTokenExpired.Load() && token == "old" {
			w.WriteHeader(http.StatusForbidden)
			return
		}
		w.Header().Set("ETag", `"net-switch-etag"`)
		w.Header().Set("Accept-Ranges", "bytes")
		start, end, ok := parseReqRange(r.Header.Get("Range"), int64(len(payload)))
		if !ok {
			w.WriteHeader(http.StatusRequestedRangeNotSatisfiable)
			return
		}
		w.Header().Set("Content-Range", fmt.Sprintf("bytes %d-%d/%d", start, end, len(payload)))
		w.Header().Set("Content-Length", strconv.FormatInt(end-start+1, 10))
		w.WriteHeader(http.StatusPartialContent)

		chunk := payload[start : end+1]
		// Simulate blackholed TCP socket after first chunk, then expire the old IP-bound token.
		if end > start && !stalledOnce.Swap(true) {
			half := len(chunk) / 2
			_, _ = w.Write(chunk[:half])
			if f, ok := w.(http.Flusher); ok {
				f.Flush()
			}
			oldTokenExpired.Store(true)
			<-r.Context().Done()
			return
		}
		_, _ = w.Write(chunk)
	}))
	defer srv.Close()

	cfg := DefaultConfig()
	cfg.InitialConnections = 2
	cfg.MaxConnectionsPerHost = 4
	cfg.MinimumChunkSizeBytes = 32 * 1024
	cfg.RetryAttempts = 5

	opener := &resettableTestOpener{httpTestOpener: httpTestOpener{client: srv.Client()}}
	engine := NewAdaptiveEngine(cfg, opener, nil)
	engine.readStallTimeout = 100 * time.Millisecond
	engine.retryBaseDelay = 20 * time.Millisecond
	engine.evalInterval = 30 * time.Millisecond

	dir := t.TempDir()
	dest := filepath.Join(dir, "switch.bin")

	res, err := engine.Download(context.Background(), ports.DownloadEngineRequest{
		Target: domain.ResolvedDownloadTarget{
			URL:      srv.URL + "/rom.zip?token=old",
			Filename: "switch.bin",
			Method:   http.MethodGet,
		},
		ResolveFreshTarget: func(_ context.Context) (domain.ResolvedDownloadTarget, error) {
			refreshCalls.Add(1)
			return domain.ResolvedDownloadTarget{
				URL:      srv.URL + "/rom.zip?token=new",
				Filename: "switch.bin",
				Method:   http.MethodGet,
			}, nil
		},
		DestinationPath: dest,
		PartialPath:     filepath.Join(dir, ".switch.part"),
		StatePath:       filepath.Join(dir, ".switch.json"),
		ExpectedSHA256:  wantSHA,
	})
	if err != nil {
		t.Fatalf("expected seamless recovery from stall + IP-bound 403 refresh, got err=%v", err)
	}
	if res.SHA256 != wantSHA {
		t.Fatalf("SHA256 mismatch: got %s want %s", res.SHA256, wantSHA)
	}
	if opener.resets.Load() < 1 {
		t.Fatal("expected ResetConnections to be triggered after stall/network switch")
	}
	if refreshCalls.Load() < 1 {
		t.Fatal("expected ResolveFreshTarget to refresh URL on IP-bound 403/stall")
	}
}

func TestAdaptiveEngine_ResumeAfterDynamicSplitPause(t *testing.T) {
	payload, wantSHA := makePayload(640 * 1024)
	var phase2 atomic.Bool
	var mu sync.Mutex
	var phase2Ranges []string

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("ETag", `"dynamic-split-resume"`)
		w.Header().Set("Accept-Ranges", "bytes")
		rng := r.Header.Get("Range")
		start, end, ok := parseReqRange(rng, int64(len(payload)))
		if !ok {
			w.WriteHeader(http.StatusRequestedRangeNotSatisfiable)
			return
		}
		if phase2.Load() && rng != "bytes=0-0" {
			mu.Lock()
			phase2Ranges = append(phase2Ranges, rng)
			mu.Unlock()
		}

		w.Header().Set("Content-Range", fmt.Sprintf("bytes %d-%d/%d", start, end, len(payload)))
		w.Header().Set("Content-Length", strconv.FormatInt(end-start+1, 10))
		w.WriteHeader(http.StatusPartialContent)

		chunk := payload[start : end+1]
		if !phase2.Load() && end > start {
			// Deliver the first half cleanly, then pause transmission so dynamic split + pause cancel deterministically.
			mid := len(chunk) / 2
			_, _ = w.Write(chunk[:mid])
			if flusher, ok := w.(http.Flusher); ok {
				flusher.Flush()
			}
			select {
			case <-r.Context().Done():
				return
			case <-time.After(600 * time.Millisecond):
			}
			_, _ = w.Write(chunk[mid:])
			return
		}
		_, _ = w.Write(chunk)
	}))
	defer srv.Close()

	cfg := DefaultConfig()
	cfg.InitialConnections = 2
	cfg.MaxConnectionsPerHost = 6
	cfg.DynamicChunkSplitting = true
	cfg.MinimumChunkSizeBytes = 32 * 1024

	engine := NewAdaptiveEngine(cfg, &httpTestOpener{client: srv.Client()}, nil)
	engine.evalInterval = 20 * time.Millisecond

	dir := t.TempDir()
	dest := filepath.Join(dir, "split-resume.bin")
	part := filepath.Join(dir, ".split-resume.part")
	statePath := filepath.Join(dir, ".split-resume.json")

	pauseCtx, cancelPause := context.WithCancel(context.Background())
	var pausedOnce sync.Once
	_, err := engine.Download(pauseCtx, ports.DownloadEngineRequest{
		Target:          domain.ResolvedDownloadTarget{URL: srv.URL + "/split-resume.bin", Filename: "split-resume.bin", Method: http.MethodGet},
		DestinationPath: dest,
		PartialPath:     part,
		StatePath:       statePath,
		OnProgress: func(p ports.DownloadProgress) {
			if p.ReceivedBytes >= 160*1024 {
				pausedOnce.Do(cancelPause)
			}
		},
	})
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("expected context.Canceled on pause, got %v", err)
	}

	st, err := LoadState(statePath)
	if err != nil {
		t.Fatalf("LoadState after split pause failed: %v", err)
	}
	if !CanResume(st, int64(len(payload)), `"dynamic-split-resume"`, "") {
		t.Fatalf("expected CanResume=true even after dynamic splits, segments=%+v", st.Segments)
	}
	for i := 1; i < len(st.Segments); i++ {
		if st.Segments[i].Start <= st.Segments[i-1].End {
			t.Fatalf("expected sorted non-overlapping segments, got %+v", st.Segments)
		}
	}

	var savedProgress int64
	for _, seg := range st.Segments {
		savedProgress += seg.Downloaded
	}
	if savedProgress <= 0 {
		t.Fatal("expected positive progress saved before pause")
	}

	phase2.Store(true)
	var resumedProgressFirst int64 = -1
	res, err := engine.Download(context.Background(), ports.DownloadEngineRequest{
		Target:          domain.ResolvedDownloadTarget{URL: srv.URL + "/split-resume.bin", Filename: "split-resume.bin", Method: http.MethodGet},
		DestinationPath: dest,
		PartialPath:     part,
		StatePath:       statePath,
		ExpectedSHA256:  wantSHA,
		OnProgress: func(p ports.DownloadProgress) {
			if resumedProgressFirst < 0 {
				resumedProgressFirst = p.ReceivedBytes
			}
		},
	})
	if err != nil {
		t.Fatalf("resumed Download after dynamic split pause failed: %v", err)
	}
	if !res.Resumed {
		t.Fatal("expected Resumed=true on continuation")
	}
	if resumedProgressFirst < savedProgress {
		t.Fatalf("expected initial resumed progress >= %d, got %d", savedProgress, resumedProgressFirst)
	}
	if res.SHA256 != wantSHA {
		t.Fatalf("SHA256 mismatch: got %s want %s", res.SHA256, wantSHA)
	}
	mu.Lock()
	numPhase2 := len(phase2Ranges)
	mu.Unlock()
	if numPhase2 == 0 {
		t.Fatal("expected phase 2 ranged requests for remaining segments")
	}
}

func TestAdaptiveEngine_SequentialPauseAndResume(t *testing.T) {
	payload, wantSHA := makePayload(128 * 1024)
	var phase2 atomic.Bool
	var phase2Start int64 = -1

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("ETag", `"seq-resume"`)
		w.Header().Set("Accept-Ranges", "bytes")
		if r.Header.Get("Range") != "" {
			start, end, ok := parseReqRange(r.Header.Get("Range"), int64(len(payload)))
			if !ok {
				w.WriteHeader(http.StatusRequestedRangeNotSatisfiable)
				return
			}
			if phase2.Load() && r.Header.Get("Range") != "bytes=0-0" && phase2Start < 0 {
				phase2Start = start
			}
			w.Header().Set("Content-Range", fmt.Sprintf("bytes %d-%d/%d", start, end, len(payload)))
			w.Header().Set("Content-Length", strconv.FormatInt(end-start+1, 10))
			w.WriteHeader(http.StatusPartialContent)

			chunk := payload[start : end+1]
			if !phase2.Load() && end > start {
				mid := len(chunk) / 2
				_, _ = w.Write(chunk[:mid])
				if flusher, ok := w.(http.Flusher); ok {
					flusher.Flush()
				}
				select {
				case <-r.Context().Done():
					return
				case <-time.After(600 * time.Millisecond):
				}
				_, _ = w.Write(chunk[mid:])
				return
			}
			_, _ = w.Write(chunk)
			return
		}
		w.Header().Set("Content-Length", strconv.Itoa(len(payload)))
		w.WriteHeader(http.StatusOK)
		if !phase2.Load() {
			mid := len(payload) / 2
			_, _ = w.Write(payload[:16*1024])
			if flusher, ok := w.(http.Flusher); ok {
				flusher.Flush()
			}
			select {
			case <-r.Context().Done():
				return
			case <-time.After(170 * time.Millisecond):
			}
			_, _ = w.Write(payload[16*1024 : mid])
			if flusher, ok := w.(http.Flusher); ok {
				flusher.Flush()
			}
			select {
			case <-r.Context().Done():
				return
			case <-time.After(600 * time.Millisecond):
			}
			_, _ = w.Write(payload[mid:])
			return
		}
		_, _ = w.Write(payload)
	}))
	defer srv.Close()

	// Force sequential mode cleanly using MinimumChunkSizeBytes larger than payload.
	cfg := DefaultConfig()
	cfg.MinimumChunkSizeBytes = 1024 * 1024
	engine := NewAdaptiveEngine(cfg, &httpTestOpener{client: srv.Client()}, nil)

	dir := t.TempDir()
	dest := filepath.Join(dir, "seq-resume.bin")
	part := filepath.Join(dir, ".seq-resume.part")
	statePath := filepath.Join(dir, ".seq-resume.json")

	pauseCtx, cancelPause := context.WithCancel(context.Background())
	var pauseOnce sync.Once
	_, err := engine.Download(pauseCtx, ports.DownloadEngineRequest{
		Target:          domain.ResolvedDownloadTarget{URL: srv.URL + "/seq-resume.bin", Filename: "seq-resume.bin", Method: http.MethodGet},
		DestinationPath: dest,
		PartialPath:     part,
		StatePath:       statePath,
		OnProgress: func(p ports.DownloadProgress) {
			if p.ReceivedBytes >= 48*1024 {
				pauseOnce.Do(cancelPause)
			}
		},
	})
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("expected context.Canceled on sequential pause, got %v", err)
	}
	info, statErr := os.Stat(part)
	if statErr != nil || info.Size() == 0 {
		t.Fatalf("expected non-empty partial file preserved, size=%d err=%v", info.Size(), statErr)
	}
	savedSize := info.Size()

	phase2.Store(true)
	res, err := engine.Download(context.Background(), ports.DownloadEngineRequest{
		Target:          domain.ResolvedDownloadTarget{URL: srv.URL + "/seq-resume.bin", Filename: "seq-resume.bin", Method: http.MethodGet},
		DestinationPath: dest,
		PartialPath:     part,
		StatePath:       statePath,
		ExpectedSHA256:  wantSHA,
	})
	if err != nil {
		t.Fatalf("sequential resume failed: %v", err)
	}
	if !res.Resumed {
		t.Fatal("expected Resumed=true on sequential continuation")
	}
	if phase2Start != savedSize {
		t.Fatalf("expected sequential resume to request Range starting at %d, got %d", savedSize, phase2Start)
	}
	if res.SHA256 != wantSHA {
		t.Fatalf("SHA256 mismatch: got %s want %s", res.SHA256, wantSHA)
	}
}
