package downloader

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"retrorb/api/internal/domain"
	"retrorb/api/internal/infrastructure/netsec"
	"retrorb/api/internal/ports"
)

const (
	defaultReadBufferSize   = 64 * 1024
	defaultEvalInterval     = 1200 * time.Millisecond
	defaultProgressInterval = 150 * time.Millisecond
	defaultStateSaveEvery   = 1 * time.Second
	defaultRetryBaseDelay   = 1 * time.Second
	defaultReadStallTimeout = 12 * time.Second
)

var (
	errFallbackSequential = errors.New("fallback to sequential download")
	errReadStalled        = errors.New("download stream stalled")
)

// stallGuard monitors stream reads and closes the underlying body if no bytes arrive within timeout,
// preventing hung TCP sockets during Wi-Fi/Ethernet switches from blocking workers indefinitely.
type stallGuard struct {
	body       io.ReadCloser
	lastActive atomic.Int64
	stalled    atomic.Bool
	stopCh     chan struct{}
	doneCh     chan struct{}
	closeOnce  sync.Once
}

func newStallGuard(ctx context.Context, body io.ReadCloser, timeout time.Duration) *stallGuard {
	if timeout <= 0 {
		timeout = defaultReadStallTimeout
	}
	g := &stallGuard{
		body:   body,
		stopCh: make(chan struct{}),
		doneCh: make(chan struct{}),
	}
	g.lastActive.Store(time.Now().UnixNano())

	checkInterval := timeout / 4
	if checkInterval < 15*time.Millisecond {
		checkInterval = 15 * time.Millisecond
	}
	if checkInterval > 500*time.Millisecond {
		checkInterval = 500 * time.Millisecond
	}

	go func() {
		defer close(g.doneCh)
		ticker := time.NewTicker(checkInterval)
		defer ticker.Stop()
		for {
			select {
			case <-g.stopCh:
				return
			case <-ctx.Done():
				_ = g.body.Close()
				return
			case now := <-ticker.C:
				last := time.Unix(0, g.lastActive.Load())
				if now.Sub(last) >= timeout {
					g.stalled.Store(true)
					_ = g.body.Close()
					return
				}
			}
		}
	}()
	return g
}

func (g *stallGuard) Read(p []byte) (int, error) {
	n, err := g.body.Read(p)
	if n > 0 {
		g.lastActive.Store(time.Now().UnixNano())
	}
	if err != nil && g.stalled.Load() {
		return n, errReadStalled
	}
	return n, err
}

func (g *stallGuard) Close() error {
	var err error
	g.closeOnce.Do(func() {
		close(g.stopCh)
		err = g.body.Close()
		<-g.doneCh
	})
	return err
}

// AdaptiveEngine implements ports.DownloadEngine with parallel HTTP Range segmentation,
// adaptive concurrency control, dynamic chunk splitting, direct WriteAt disk I/O, and JSON resume.
type AdaptiveEngine struct {
	cfg              ports.DownloadEngineConfig
	opener           ports.DetailedDownloadOpener
	logger           *slog.Logger
	evalInterval     time.Duration
	retryBaseDelay   time.Duration
	readStallTimeout time.Duration
}

// NewAdaptiveEngine constructs an AdaptiveEngine with normalized config and DNS-pinned stream opener.
func NewAdaptiveEngine(
	cfg ports.DownloadEngineConfig,
	opener ports.DetailedDownloadOpener,
	logger *slog.Logger,
) *AdaptiveEngine {
	return &AdaptiveEngine{
		cfg:              NormalizeConfig(cfg),
		opener:           opener,
		logger:           logger,
		evalInterval:     defaultEvalInterval,
		retryBaseDelay:   defaultRetryBaseDelay,
		readStallTimeout: defaultReadStallTimeout,
	}
}

// Config returns a copy of the normalized engine configuration.
func (e *AdaptiveEngine) Config() ports.DownloadEngineConfig {
	return e.cfg
}

func (e *AdaptiveEngine) resetOpenerPool() {
	if resetter, ok := e.opener.(ports.ConnectionResetter); ok && resetter != nil {
		resetter.ResetConnections()
	}
}

// Download executes an HTTP download using adaptive parallel segments when supported,
// or falls back seamlessly to sequential streaming.
func (e *AdaptiveEngine) Download(
	ctx context.Context,
	req ports.DownloadEngineRequest,
) (ports.DownloadEngineResult, error) {
	if e.opener == nil {
		return ports.DownloadEngineResult{}, domain.ServiceUnavailable("Download engine unavailable.", nil)
	}
	if strings.TrimSpace(req.DestinationPath) == "" || strings.TrimSpace(req.PartialPath) == "" {
		return ports.DownloadEngineResult{}, domain.BadRequest("Invalid destination path.")
	}
	if err := os.MkdirAll(filepath.Dir(req.DestinationPath), 0o755); err != nil {
		return ports.DownloadEngineResult{}, fmt.Errorf("create destination dir: %w", err)
	}

	probe, err := e.probeWithRetry(ctx, &req)
	if err != nil {
		if e.logger != nil && ctx.Err() == nil {
			e.logger.ErrorContext(ctx, "download probe failed", "category", "download.engine", "filename", req.Target.Filename, "host", hostFromURL(req.Target.URL), "error", err)
		}
		return ports.DownloadEngineResult{}, err
	}

	limiter := newByteRateLimiter(e.cfg.MaxBytesPerSecond)

	strictHost := isStrictConcurrencyHost(probe.FinalURL, req.Target)
	effectiveMaxConns := e.effectiveMaxConnections(probe.FinalURL, req.Target, strictHost)
	canSegment := probe.AcceptsRanges &&
		probe.TotalBytes >= 2*e.cfg.MinimumChunkSizeBytes &&
		effectiveMaxConns > 1

	if e.logger != nil {
		e.logger.InfoContext(ctx, "download probe completed", "category", "download.engine", "filename", probe.Filename, "host", hostFromURL(probe.FinalURL, req.Target.URL), "total_bytes", probe.TotalBytes, "accepts_ranges", probe.AcceptsRanges, "segmented", canSegment, "max_connections", effectiveMaxConns, "strict_host", strictHost)
	}

	if canSegment {
		res, segErr := e.downloadSegmented(ctx, req, probe, limiter, effectiveMaxConns)
		if segErr == nil {
			return res, nil
		}
		if !errors.Is(segErr, errFallbackSequential) || !e.cfg.FallbackSequential {
			return ports.DownloadEngineResult{}, segErr
		}
		if e.logger != nil {
			e.logger.InfoContext(ctx, "falling back to sequential download", "category", "download.engine", "filename", probe.Filename, "host", hostFromURL(probe.FinalURL, req.Target.URL))
		}
	}

	return e.downloadSequential(ctx, req, probe, limiter)
}

func hostFromURL(candidates ...string) string {
	for _, raw := range candidates {
		trimmed := strings.TrimSpace(raw)
		if trimmed == "" {
			continue
		}
		if parsed, err := url.Parse(trimmed); err == nil && parsed.Hostname() != "" {
			return strings.ToLower(parsed.Hostname())
		}
	}
	return ""
}

func isStrictConcurrencyHost(finalURL string, target domain.ResolvedDownloadTarget) bool {
	if target.MaxConnections > 0 {
		return target.MaxConnections == 1
	}
	if target.RetryAttempts > 0 {
		return true
	}
	if len(target.ChallengeHosts) == 0 {
		return false
	}
	for _, candidate := range []string{finalURL, target.URL} {
		host := netsec.NormalizeHostname(hostFromURL(candidate))
		if host == "" {
			continue
		}
		for _, ch := range target.ChallengeHosts {
			if netsec.NormalizeHostname(ch) == host {
				return true
			}
		}
	}
	return false
}

func (e *AdaptiveEngine) effectiveMaxConnections(finalURL string, target domain.ResolvedDownloadTarget, strictHost bool) int {
	maxConns := e.cfg.MaxConnectionsPerHost
	if target.MaxConnections > 0 {
		if target.MaxConnections < maxConns {
			maxConns = target.MaxConnections
		}
		return maxConns
	}
	if strictHost {
		return 1
	}
	return maxConns
}

func (e *AdaptiveEngine) retryLimit(target domain.ResolvedDownloadTarget) int {
	if target.RetryAttempts > 0 {
		return target.RetryAttempts
	}
	return e.cfg.RetryAttempts
}

func (e *AdaptiveEngine) probeWithRetry(ctx context.Context, req *ports.DownloadEngineRequest) (probeResult, error) {
	limit := req.Target.RetryAttempts
	for attempt := 0; ; attempt++ {
		probe, err := probeTarget(ctx, e.opener, req.Target)
		if ctx.Err() != nil {
			return probeResult{}, ctx.Err()
		}
		if err == nil {
			return probe, nil
		}
		if attempt >= limit || shouldFailFastCooldown(err, req.Target) || !isRetryableSegmentErrorForTarget(err, req.Target) {
			return probeResult{}, err
		}
		delay := computeRetryDelay(e.retryBaseDelay, attempt+1, e.cfg.RetryBackoff, err, req.Target)
		statusCode, isRateOrBusy := httpStatusAndRateFlag(err)
		if e.logger != nil {
			attrs := []any{"category", "download.engine", "filename", req.Target.Filename, "host", hostFromURL(req.Target.URL), "attempt", attempt + 1, "max_attempts", limit, "status", statusCode, "delay_ms", delay.Milliseconds(), "error", err}
			attrs = appendUpstreamErrorAttrs(attrs, err)
			e.logger.WarnContext(ctx, "download probe retrying", attrs...)
		}
		e.resetOpenerPool()
		if !sleepContext(ctx, delay) {
			return probeResult{}, ctx.Err()
		}
		if req.ResolveFreshTarget != nil && shouldRefreshTarget(statusCode, isRateOrBusy, attempt+1) {
			if fresh, resolveErr := req.ResolveFreshTarget(ctx); resolveErr == nil {
				req.Target = fresh
			}
		}
	}
}

func httpStatusAndRateFlag(err error) (status int, rateOrBusy bool) {
	var statusErr *netsec.RemoteHTTPStatusError
	if errors.As(err, &statusErr) {
		return statusErr.StatusCode, statusErr.StatusCode == http.StatusTooManyRequests || statusErr.StatusCode == http.StatusServiceUnavailable
	}
	return 0, false
}

func shouldRefreshTarget(status int, rateOrBusy bool, attempt int) bool {
	if isRefreshableAuthStatus(status) {
		return true
	}
	if rateOrBusy {
		return false
	}
	return attempt >= 2
}

func capRetryDelay(d time.Duration) time.Duration {
	if d > 30*time.Second {
		return 30 * time.Second
	}
	return d
}

func (e *AdaptiveEngine) downloadSequential(
	ctx context.Context,
	req ports.DownloadEngineRequest,
	probe probeResult,
	limiter *byteRateLimiter,
) (ports.DownloadEngineResult, error) {
	expectedTotal := probe.TotalBytes
	filename := probe.Filename
	if filename == "" {
		filename = filepath.Base(req.DestinationPath)
	}

	method := strings.ToUpper(strings.TrimSpace(req.Target.Method))
	supportsSeqResume := e.cfg.ResumeEnabled &&
		(method == "" || method == http.MethodGet) &&
		(probe.AcceptsRanges || (probe.OpenStream != nil && strings.EqualFold(strings.TrimSpace(probe.OpenStream.Headers.Get("Accept-Ranges")), "bytes")))

	var existingSize int64
	var resumed bool
	if supportsSeqResume {
		if info, statErr := os.Stat(req.PartialPath); statErr == nil && info.Size() > 0 && (expectedTotal <= 0 || info.Size() < expectedTotal) {
			existingSize = info.Size()
			resumed = true
			if probe.OpenStream != nil && probe.OpenStream.Body != nil {
				_ = probe.OpenStream.Body.Close()
				probe.OpenStream = nil
			}
		}
	}

	openFlags := os.O_CREATE | os.O_RDWR
	if !resumed {
		openFlags |= os.O_TRUNC
	}
	outFile, err := os.OpenFile(req.PartialPath, openFlags, 0o644)
	if err != nil {
		return ports.DownloadEngineResult{}, fmt.Errorf("open partial file: %w", err)
	}
	if resumed {
		if _, seekErr := outFile.Seek(existingSize, io.SeekStart); seekErr != nil {
			_ = outFile.Close()
			return ports.DownloadEngineResult{}, fmt.Errorf("seek resumed partial file: %w", seekErr)
		}
	}
	closed := false
	closePreserve := func() {
		if !closed {
			_ = outFile.Sync()
			_ = outFile.Close()
			closed = true
		}
	}
	cleanupOnError := func() {
		if !closed {
			_ = outFile.Close()
			closed = true
		}
		_ = os.Remove(req.PartialPath)
		if req.StatePath != "" {
			_ = os.Remove(req.StatePath)
		}
	}

	hasher := sha256.New()
	buf := make([]byte, defaultReadBufferSize)
	startedAt := time.Now()
	lastSampleAt := startedAt
	lastSampleBytes := existingSize
	var lastSpeed float64
	received := existingSize
	activeTarget := req.Target
	retryLimit := e.retryLimit(req.Target)
	cookies := probe.Cookies
	ifRangeVal := strongIfRangeValidator(probe.ETag, probe.LastModified)

	emit := func(force bool) {
		if req.OnProgress == nil {
			return
		}
		now := time.Now()
		if !force && now.Sub(lastSampleAt) < defaultProgressInterval {
			return
		}
		elapsed := now.Sub(lastSampleAt).Seconds()
		if elapsed > 0 {
			lastSpeed = float64(received-lastSampleBytes) / elapsed
			if lastSpeed < 0 {
				lastSpeed = 0
			}
			lastSampleAt = now
			lastSampleBytes = received
		}
		var totalPtr *int64
		if expectedTotal > 0 {
			t := expectedTotal
			totalPtr = &t
		}
		req.OnProgress(ports.DownloadProgress{
			Filename:          filename,
			ReceivedBytes:     received,
			TotalBytes:        totalPtr,
			SpeedBytesPerSec:  lastSpeed,
			ActiveConnections: 1,
			Segmented:         false,
			Resumed:           resumed,
		})
	}

	emit(true)
	pendingStream := probe.OpenStream
	attempts := 0

	for {
		var stream domain.PinnedStream
		var openErr error
		if pendingStream != nil && pendingStream.Body != nil {
			stream = *pendingStream
			pendingStream = nil
		} else {
			opts := ports.OpenPinnedOptions{
				Referer:                   activeTarget.Referer,
				Method:                    activeTarget.Method,
				FormData:                  activeTarget.FormData,
				Cookies:                   cookies,
				UserAgent:                 netsec.BrowserUserAgent,
				AllowedHosts:              activeTarget.AllowedHosts,
				ChallengeHosts:            activeTarget.ChallengeHosts,
				ChallengeResolver:         activeTarget.ChallengeResolver,
				FailFastRetryAfterSeconds: activeTarget.FailFastRetryAfterSeconds,
				ErrorJSONPath:             activeTarget.ErrorJSONPath,
				BusyMessage:               activeTarget.BusyMessage,
			}
			if received > 0 && (opts.Method == "" || strings.EqualFold(opts.Method, http.MethodGet)) {
				rStart := received
				opts.RangeStart = &rStart
				if ifRangeVal != "" {
					opts.IfRange = ifRangeVal
				}
			}
			stream, openErr = e.opener.OpenPinnedDetailed(ctx, activeTarget.URL, opts)
			if openErr != nil {
				if ctx.Err() != nil {
					if e.cfg.ResumeEnabled {
						closePreserve()
					} else {
						cleanupOnError()
					}
					return ports.DownloadEngineResult{}, ctx.Err()
				}
				if shouldFailFastCooldown(openErr, activeTarget) || (req.Target.RetryAttempts > 0 && !isRetryableSegmentErrorForTarget(openErr, activeTarget)) {
					if e.logger != nil {
						attrs := []any{"category", "download.engine", "filename", filename, "host", hostFromURL(activeTarget.URL), "error", openErr}
						attrs = appendUpstreamErrorAttrs(attrs, openErr)
						e.logger.ErrorContext(ctx, "sequential download failed (non-retryable)", attrs...)
					}
					cleanupOnError()
					return ports.DownloadEngineResult{}, openErr
				}
				attempts++
				if attempts > retryLimit {
					if e.logger != nil {
						attrs := []any{"category", "download.engine", "filename", filename, "host", hostFromURL(activeTarget.URL), "attempts", attempts, "error", openErr}
						attrs = appendUpstreamErrorAttrs(attrs, openErr)
						e.logger.ErrorContext(ctx, "sequential download retries exhausted", attrs...)
					}
					cleanupOnError()
					return ports.DownloadEngineResult{}, openErr
				}
				delay := computeRetryDelay(e.retryBaseDelay, attempts, e.cfg.RetryBackoff, openErr, activeTarget)
				statusCode, isRateOrBusy := httpStatusAndRateFlag(openErr)
				if e.logger != nil {
					attrs := []any{"category", "download.engine", "filename", filename, "host", hostFromURL(activeTarget.URL), "attempt", attempts, "max_attempts", retryLimit, "status", statusCode, "delay_ms", delay.Milliseconds(), "received", received, "error", openErr}
					attrs = appendUpstreamErrorAttrs(attrs, openErr)
					e.logger.WarnContext(ctx, "sequential download open error, retrying", attrs...)
				}
				e.resetOpenerPool()
				if req.ResolveFreshTarget != nil && shouldRefreshTarget(statusCode, isRateOrBusy, attempts) {
					if fresh, rErr := req.ResolveFreshTarget(ctx); rErr == nil {
						activeTarget = fresh
					}
				}
				if !sleepContext(ctx, delay) {
					if e.cfg.ResumeEnabled {
						closePreserve()
					} else {
						cleanupOnError()
					}
					return ports.DownloadEngineResult{}, ctx.Err()
				}
				continue
			}

			// If server replied 200 OK instead of 206 Partial Content on a retry/resume, reset file to byte 0 cleanly.
			if received > 0 && stream.Status != http.StatusPartialContent {
				if _, seekErr := outFile.Seek(0, io.SeekStart); seekErr != nil {
					_ = stream.Body.Close()
					cleanupOnError()
					return ports.DownloadEngineResult{}, fmt.Errorf("reset partial file: %w", seekErr)
				}
				if truncErr := outFile.Truncate(0); truncErr != nil {
					_ = stream.Body.Close()
					cleanupOnError()
					return ports.DownloadEngineResult{}, fmt.Errorf("truncate partial file: %w", truncErr)
				}
				received = 0
				lastSampleBytes = 0
				resumed = false
				hasher.Reset()
			}
		}

		if expectedTotal <= 0 {
			if cl := parsePositiveContentLength(stream.Headers); cl > 0 {
				if stream.Status == http.StatusPartialContent {
					expectedTotal = received + cl
				} else {
					expectedTotal = cl
				}
			}
		}
		if headerName := extractHeaderFilename(stream.Headers, ""); headerName != "" {
			filename = headerName
		}

		guarded := newStallGuard(ctx, stream.Body, e.readStallTimeout)
		var streamErr error
		madeProgress := false
		for {
			n, readErr := guarded.Read(buf)
			if n > 0 {
				madeProgress = true
				if limiter != nil {
					if waitErr := limiter.WaitN(ctx, n); waitErr != nil {
						streamErr = waitErr
						break
					}
				}
				chunk := buf[:n]
				if _, wErr := outFile.Write(chunk); wErr != nil {
					_ = guarded.Close()
					cleanupOnError()
					return ports.DownloadEngineResult{}, fmt.Errorf("write partial file: %w", wErr)
				}
				if !resumed && (e.cfg.IntegrityCheck || req.ExpectedSHA256 != "") {
					_, _ = hasher.Write(chunk)
				}
				received += int64(n)
				emit(false)
			}
			if errors.Is(readErr, io.EOF) {
				break
			}
			if readErr != nil {
				streamErr = readErr
				break
			}
		}
		_ = guarded.Close()

		if streamErr == nil {
			break
		}
		if ctx.Err() != nil {
			if e.cfg.ResumeEnabled {
				closePreserve()
			} else {
				cleanupOnError()
			}
			return ports.DownloadEngineResult{}, ctx.Err()
		}
		if madeProgress {
			attempts = 0
		}
		attempts++
		if attempts > retryLimit {
			if e.logger != nil {
				e.logger.ErrorContext(ctx, "sequential stream read retries exhausted", "category", "download.engine", "filename", filename, "host", hostFromURL(activeTarget.URL), "attempts", attempts, "received", received, "error", streamErr)
			}
			cleanupOnError()
			return ports.DownloadEngineResult{}, fmt.Errorf("read stream: %w", streamErr)
		}
		if e.logger != nil {
			e.logger.WarnContext(ctx, "sequential stream interrupted, retrying", "category", "download.engine", "filename", filename, "host", hostFromURL(activeTarget.URL), "attempt", attempts, "received", received, "error", streamErr)
		}
		e.resetOpenerPool()
		if req.ResolveFreshTarget != nil {
			if fresh, rErr := req.ResolveFreshTarget(ctx); rErr == nil {
				activeTarget = fresh
			}
		}
		if !sleepContext(ctx, backoffDelay(e.retryBaseDelay, attempts, e.cfg.RetryBackoff)) {
			if e.cfg.ResumeEnabled {
				closePreserve()
			} else {
				cleanupOnError()
			}
			return ports.DownloadEngineResult{}, ctx.Err()
		}
	}

	if expectedTotal > 0 && received < expectedTotal {
		cleanupOnError()
		return ports.DownloadEngineResult{}, domain.BadGateway("O download terminou incompleto.", nil)
	}
	if err := outFile.Sync(); err != nil {
		cleanupOnError()
		return ports.DownloadEngineResult{}, fmt.Errorf("sync file: %w", err)
	}
	if err := outFile.Close(); err != nil {
		closed = true
		cleanupOnError()
		return ports.DownloadEngineResult{}, fmt.Errorf("close file: %w", err)
	}
	closed = true

	var sumHex string
	if e.cfg.IntegrityCheck || req.ExpectedSHA256 != "" {
		if resumed {
			var hashErr error
			sumHex, hashErr = computeFileSHA256(req.PartialPath)
			if hashErr != nil {
				cleanupOnError()
				return ports.DownloadEngineResult{}, fmt.Errorf("hash resumed sequential file: %w", hashErr)
			}
		} else {
			sumHex = hex.EncodeToString(hasher.Sum(nil))
		}
		if expected := strings.ToLower(strings.TrimSpace(req.ExpectedSHA256)); expected != "" && sumHex != expected {
			cleanupOnError()
			return ports.DownloadEngineResult{}, domain.BadGateway("Integrity check failed (SHA-256 mismatch).", nil)
		}
	}

	emit(true)
	if err := os.Rename(req.PartialPath, req.DestinationPath); err != nil {
		cleanupOnError()
		return ports.DownloadEngineResult{}, fmt.Errorf("finalize file: %w", err)
	}
	if req.StatePath != "" {
		_ = os.Remove(req.StatePath)
	}

	totalSecs := time.Since(startedAt).Seconds()
	var avgSpeed float64
	if totalSecs > 0 {
		avgSpeed = float64(received-existingSize) / totalSecs
	}
	return ports.DownloadEngineResult{
		Filename:         filename,
		FinalPath:        req.DestinationPath,
		TotalBytes:       received,
		SHA256:           sumHex,
		Segmented:        false,
		Resumed:          resumed,
		PeakConnections:  1,
		AvgSpeedBytesSec: avgSpeed,
	}, nil
}

func (e *AdaptiveEngine) downloadSegmented(
	ctx context.Context,
	req ports.DownloadEngineRequest,
	probe probeResult,
	limiter *byteRateLimiter,
	effectiveMaxConns int,
) (ports.DownloadEngineResult, error) {
	if effectiveMaxConns <= 0 {
		effectiveMaxConns = e.cfg.MaxConnectionsPerHost
	}
	initialConns := e.cfg.InitialConnections
	if initialConns > effectiveMaxConns {
		initialConns = effectiveMaxConns
	}
	if probe.OpenStream != nil && probe.OpenStream.Body != nil {
		_ = probe.OpenStream.Body.Close()
		probe.OpenStream = nil
	}

	totalBytes := probe.TotalBytes
	resumed := false
	var scheduler *segmentScheduler

	if e.cfg.ResumeEnabled && req.StatePath != "" {
		if savedState, err := LoadState(req.StatePath); err == nil {
			if info, statErr := os.Stat(req.PartialPath); statErr == nil && info.Size() == totalBytes &&
				CanResume(savedState, totalBytes, probe.ETag, probe.LastModified) {
				scheduler = newSegmentSchedulerFromState(savedState, e.cfg.MinimumChunkSizeBytes)
				resumed = scheduler.TotalDownloaded() > 0
			}
		}
	}

	openFlags := os.O_CREATE | os.O_RDWR
	if scheduler == nil {
		openFlags |= os.O_TRUNC
		scheduler = newSegmentScheduler(totalBytes, initialConns, e.cfg.MinimumChunkSizeBytes)
	}

	outFile, err := os.OpenFile(req.PartialPath, openFlags, 0o644)
	if err != nil {
		return ports.DownloadEngineResult{}, fmt.Errorf("open segmented partial file: %w", err)
	}
	fileClosed := false
	closePartial := func() {
		if !fileClosed {
			_ = outFile.Close()
			fileClosed = true
		}
	}
	if !resumed {
		if err := outFile.Truncate(totalBytes); err != nil {
			closePartial()
			return ports.DownloadEngineResult{}, fmt.Errorf("preallocate partial file: %w", err)
		}
	}

	initialURL := probe.FinalURL
	if initialURL == "" {
		initialURL = req.Target.URL
	}
	var (
		targetMu      sync.RWMutex
		curURL        = initialURL
		curReferer    = req.Target.Referer
		curHosts      = append([]string(nil), req.Target.AllowedHosts...)
		curCookies    = append([]*http.Cookie(nil), probe.Cookies...)
		curETag       = probe.ETag
		curLastMod    = probe.LastModified
		curIfRange    = strongIfRangeValidator(probe.ETag, probe.LastModified)
		netRecoveryMu sync.Mutex
		lastResetAt   time.Time
		lastRefreshAt time.Time
	)

	getTargetSnapshot := func() (urlStr, referer string, hosts []string, cookies []*http.Cookie, ifRange string) {
		targetMu.RLock()
		defer targetMu.RUnlock()
		return curURL, curReferer, curHosts, curCookies, curIfRange
	}

	debounceResetPool := func(force bool) {
		netRecoveryMu.Lock()
		now := time.Now()
		if !force && now.Sub(lastResetAt) < 1500*time.Millisecond {
			netRecoveryMu.Unlock()
			return
		}
		lastResetAt = now
		netRecoveryMu.Unlock()
		e.resetOpenerPool()
	}

	refreshTargetURL := func(refreshCtx context.Context) bool {
		if req.ResolveFreshTarget == nil {
			debounceResetPool(true)
			return false
		}
		netRecoveryMu.Lock()
		defer netRecoveryMu.Unlock()

		if time.Since(lastRefreshAt) < 3*time.Second {
			return true
		}
		e.resetOpenerPool()
		lastResetAt = time.Now()

		freshTarget, err := req.ResolveFreshTarget(refreshCtx)
		if err != nil {
			return false
		}
		freshProbe, pErr := probeTarget(refreshCtx, e.opener, freshTarget)
		if pErr != nil {
			return false
		}
		if freshProbe.OpenStream != nil && freshProbe.OpenStream.Body != nil {
			_ = freshProbe.OpenStream.Body.Close()
		}
		if !freshProbe.AcceptsRanges || freshProbe.TotalBytes != totalBytes {
			return false
		}

		nextURL := freshProbe.FinalURL
		if nextURL == "" {
			nextURL = freshTarget.URL
		}

		targetMu.Lock()
		curURL = nextURL
		curReferer = freshTarget.Referer
		curHosts = append([]string(nil), freshTarget.AllowedHosts...)
		curCookies = append([]*http.Cookie(nil), freshProbe.Cookies...)
		curETag = freshProbe.ETag
		curLastMod = freshProbe.LastModified
		curIfRange = strongIfRangeValidator(freshProbe.ETag, freshProbe.LastModified)
		targetMu.Unlock()

		lastRefreshAt = time.Now()
		return true
	}

	controller := newAdaptiveController(
		e.cfg.AdaptiveConcurrency,
		initialConns,
		effectiveMaxConns,
		e.evalInterval,
	)

	startedAt := time.Now()
	startDownloaded := scheduler.TotalDownloaded()

	runCtx, cancelRun := context.WithCancel(ctx)
	defer cancelRun()

	var (
		errMu            sync.Mutex
		fatalErr         error
		activeWorkers    atomic.Int32
		zeroProgressErrs atomic.Int32
		workerWG         sync.WaitGroup
		wakeCh           = make(chan struct{}, 1)
		attemptsMu       sync.Mutex
		segmentRetries   = make(map[int]int)
		rateRetries      = make(map[int]int)
	)
	noteZeroProgressFailure := func(reason string, status int, err error) bool {
		if scheduler.TotalDownloaded() > 0 {
			return false
		}
		errCount := zeroProgressErrs.Add(1)
		if e.cfg.FallbackSequential && (errCount >= 4 || (time.Since(startedAt) >= 2*time.Second && errCount >= 2)) {
			if e.logger != nil {
				e.logger.Warn("segmented download stalled with zero bytes downloaded; triggering sequential fallback", "category", "download.engine", "filename", probe.Filename, "host", hostFromURL(probe.FinalURL, req.Target.URL), "reason", reason, "status", status, "errors", errCount, "error", err)
			}
			return true
		}
		return false
	}
	signalWake := func() {
		select {
		case wakeCh <- struct{}{}:
		default:
		}
	}
	setFatal := func(candidate error) {
		if candidate == nil {
			return
		}
		errMu.Lock()
		if fatalErr == nil {
			fatalErr = candidate
		}
		errMu.Unlock()
		cancelRun()
		signalWake()
	}

	resetSegmentRetries := func(segID int) {
		attemptsMu.Lock()
		segmentRetries[segID] = 0
		rateRetries[segID] = 0
		attemptsMu.Unlock()
	}

	recordRetry := func(segID int, isRateLimit bool) (attempt int, allowed bool) {
		attemptsMu.Lock()
		defer attemptsMu.Unlock()
		if isRateLimit {
			rateRetries[segID]++
			limit := e.retryLimit(req.Target)
			if req.Target.RetryAttempts == 0 && limit < 5 {
				limit = 5
			}
			return rateRetries[segID], rateRetries[segID] <= limit
		}
		segmentRetries[segID]++
		return segmentRetries[segID], segmentRetries[segID] <= e.retryLimit(req.Target)
	}

	saveProgressState := func() {
		if e.cfg.ResumeEnabled && req.StatePath != "" {
			targetMu.RLock()
			u, etag, lm := curURL, curETag, curLastMod
			targetMu.RUnlock()
			_ = SaveState(req.StatePath, scheduler.SnapshotState(probe.Filename, u, etag, lm))
		}
	}
	saveProgressState()

	emitProgress := func(speed float64) {
		if req.OnProgress == nil {
			return
		}
		t := totalBytes
		req.OnProgress(ports.DownloadProgress{
			Filename:          probe.Filename,
			ReceivedBytes:     scheduler.TotalDownloaded(),
			TotalBytes:        &t,
			SpeedBytesPerSec:  speed,
			ActiveConnections: int(activeWorkers.Load()),
			Segmented:         true,
			Resumed:           resumed,
		})
	}
	emitProgress(0)

	runWorker := func(initial segmentAssignment) {
		defer func() {
			activeWorkers.Add(-1)
			workerWG.Done()
			signalWake()
		}()

		buf := make([]byte, defaultReadBufferSize)
		work := initial

		for {
			curStart := work.Start + work.Downloaded
			curEnd := work.End
			if curStart > curEnd {
				scheduler.ReleaseSegment(work.ID)
			} else {
				reqStart := curStart
				reqEnd := curEnd
				targetURL, referer, allowedHosts, cookies, ifRangeVal := getTargetSnapshot()

				stream, openErr := e.opener.OpenPinnedDetailed(runCtx, targetURL, ports.OpenPinnedOptions{
					Referer:                   referer,
					Method:                    http.MethodGet,
					RangeStart:                &reqStart,
					RangeEnd:                  &reqEnd,
					IfRange:                   ifRangeVal,
					Cookies:                   cookies,
					UserAgent:                 netsec.BrowserUserAgent,
					AllowedHosts:              allowedHosts,
					ChallengeHosts:            req.Target.ChallengeHosts,
					ChallengeResolver:         req.Target.ChallengeResolver,
					FailFastRetryAfterSeconds: req.Target.FailFastRetryAfterSeconds,
					ErrorJSONPath:             req.Target.ErrorJSONPath,
					BusyMessage:               req.Target.BusyMessage,
				})
				if openErr != nil {
					scheduler.ReleaseSegment(work.ID)
					if runCtx.Err() != nil {
						return
					}
					var statusErr *netsec.RemoteHTTPStatusError
					hasStatus := errors.As(openErr, &statusErr)
					statusCode := 0
					if hasStatus {
						statusCode = statusErr.StatusCode
					}
					if e.logger != nil {
						attrs := []any{"category", "download.engine", "filename", probe.Filename, "host", hostFromURL(targetURL), "seg_id", work.ID, "range", fmt.Sprintf("%d-%d", reqStart, reqEnd), "status", statusCode, "error", openErr}
						attrs = appendUpstreamErrorAttrs(attrs, openErr)
						e.logger.Warn("segment open failed", attrs...)
					}
					if hasStatus && (statusErr.StatusCode == http.StatusTooManyRequests || statusErr.StatusCode == http.StatusServiceUnavailable) {
						if shouldFailFastCooldown(openErr, req.Target) {
							setFatal(openErr)
							return
						}
						if noteZeroProgressFailure("rate_limit_or_busy", statusCode, openErr) {
							setFatal(errFallbackSequential)
							return
						}
						attempt, ok := recordRetry(work.ID, true)
						if !ok {
							setFatal(openErr)
							return
						}
						var delay time.Duration
						if req.Target.IgnoreRetryAfter && matchesBusyRetryPolicy(openErr, req.Target) {
							delay = computeRetryDelay(e.retryBaseDelay, attempt, e.cfg.RetryBackoff, openErr, req.Target)
						} else {
							delay = controller.RecordRateLimit(statusErr.RetryAfter, time.Now())
							if req.Target.RetryAttempts > 0 && statusErr.RetryAfter > delay {
								delay = statusErr.RetryAfter
							}
						}
						if !sleepContext(runCtx, delay) {
							return
						}
					} else if hasStatus && isRefreshableAuthStatus(statusErr.StatusCode) && req.ResolveFreshTarget != nil {
						attempt, ok := recordRetry(work.ID, false)
						if !ok {
							if noteZeroProgressFailure("refreshable_auth_exhausted", statusCode, openErr) {
								setFatal(errFallbackSequential)
								return
							}
							setFatal(openErr)
							return
						}
						refreshTargetURL(runCtx)
						if !sleepContext(runCtx, backoffDelay(e.retryBaseDelay, attempt, e.cfg.RetryBackoff)) {
							return
						}
					} else if !isRetryableSegmentErrorForTarget(openErr, req.Target) {
						setFatal(openErr)
						return
					} else {
						if noteZeroProgressFailure("retryable_open_error", statusCode, openErr) {
							setFatal(errFallbackSequential)
							return
						}
						controller.RecordTransientError()
						debounceResetPool(false)
						attempt, ok := recordRetry(work.ID, false)
						if !ok {
							setFatal(openErr)
							return
						}
						if attempt >= 2 && req.ResolveFreshTarget != nil {
							refreshTargetURL(runCtx)
						}
						if !sleepContext(runCtx, backoffDelay(e.retryBaseDelay, attempt, e.cfg.RetryBackoff)) {
							return
						}
					}
				} else if stream.Status != http.StatusPartialContent {
					_ = stream.Body.Close()
					scheduler.ReleaseSegment(work.ID)
					if stream.Status == http.StatusOK {
						// Server ignored Range or If-Range failed; fall back cleanly to sequential.
						setFatal(errFallbackSequential)
						return
					}
					setFatal(domain.BadGateway("The server did not return partial content (HTTP 206).", nil))
					return
				} else {
					crStart, _, crTotal, crOK := parseContentRange(stream.Headers.Get("Content-Range"))
					if !crOK || crStart != curStart || crTotal != totalBytes {
						_ = stream.Body.Close()
						scheduler.ReleaseSegment(work.ID)
						setFatal(errFallbackSequential)
						return
					}

					guarded := newStallGuard(runCtx, stream.Body, e.readStallTimeout)
					streamDone := false
					madeProgress := false
					var streamErr error
					for {
						n, rErr := guarded.Read(buf)
						if n > 0 {
							if limiter != nil {
								if waitErr := limiter.WaitN(runCtx, n); waitErr != nil {
									streamErr = waitErr
									break
								}
							}
							offset, allowed, canWrite := scheduler.BeginWrite(work.ID, int64(n))
							if !canWrite {
								streamDone = true
								break
							}
							if _, wErr := outFile.WriteAt(buf[:allowed], offset); wErr != nil {
								streamErr = fmt.Errorf("write segment offset %d: %w", offset, wErr)
								break
							}
							madeProgress = true
							if scheduler.CommitWrite(work.ID, allowed) {
								streamDone = true
								break
							}
						}
						if errors.Is(rErr, io.EOF) {
							break
						}
						if rErr != nil {
							streamErr = rErr
							break
						}
					}
					_ = guarded.Close()
					if madeProgress {
						resetSegmentRetries(work.ID)
					}

					if streamErr != nil {
						scheduler.ReleaseSegment(work.ID)
						if runCtx.Err() != nil {
							return
						}
						if errors.Is(streamErr, context.Canceled) {
							return
						}
						var pathErr *os.PathError
						if errors.As(streamErr, &pathErr) {
							setFatal(streamErr)
							return
						}
						if e.logger != nil {
							e.logger.Warn("segment stream interrupted", "category", "download.engine", "filename", probe.Filename, "host", hostFromURL(targetURL), "seg_id", work.ID, "downloaded", scheduler.TotalDownloaded(), "error", streamErr)
						}
						if noteZeroProgressFailure("stream_error", 0, streamErr) {
							setFatal(errFallbackSequential)
							return
						}
						controller.RecordTransientError()
						debounceResetPool(true)
						attempt, ok := recordRetry(work.ID, false)
						if !ok {
							setFatal(streamErr)
							return
						}
						if (errors.Is(streamErr, errReadStalled) || attempt >= 2) && req.ResolveFreshTarget != nil {
							refreshTargetURL(runCtx)
						}
						if !sleepContext(runCtx, backoffDelay(e.retryBaseDelay, attempt, e.cfg.RetryBackoff)) {
							return
						}
					} else if !streamDone {
						// Server closed the range response before finishing all bytes of this segment.
						scheduler.ReleaseSegment(work.ID)
						attempt, ok := recordRetry(work.ID, false)
						if !ok {
							setFatal(domain.BadGateway("Segment closed prematurely by the server.", nil))
							return
						}
						if !sleepContext(runCtx, backoffDelay(e.retryBaseDelay, attempt, e.cfg.RetryBackoff)) {
							return
						}
					}
				}
			}

			// Claim next pending or dynamically split segment if concurrency budget still allows this worker.
			if runCtx.Err() != nil || scheduler.AllCompleted() {
				return
			}
			if int(activeWorkers.Load()) > controller.DesiredWorkers(time.Now()) {
				return
			}
			nextWork, ok := scheduler.ClaimWork(e.cfg.DynamicChunkSplitting)
			if !ok {
				return
			}
			work = nextWork
		}
	}

	spawnWorkers := func() {
		if runCtx.Err() != nil {
			return
		}
		desired := controller.DesiredWorkers(time.Now())
		for int(activeWorkers.Load()) < desired {
			work, ok := scheduler.ClaimWork(e.cfg.DynamicChunkSplitting)
			if !ok {
				return
			}
			activeWorkers.Add(1)
			workerWG.Add(1)
			go runWorker(work)
		}
	}

	monitorInterval := 50 * time.Millisecond
	ticker := time.NewTicker(monitorInterval)
	defer ticker.Stop()

	lastProgressEmit := time.Now()
	lastStateSave := time.Now()
	lastSpeedAt := time.Now()
	lastSpeedBytes := startDownloaded
	var latestSpeed float64

	spawnWorkers()

	for !scheduler.AllCompleted() {
		select {
		case <-runCtx.Done():
			goto WaitWorkers
		case <-wakeCh:
		case <-ticker.C:
		}

		if scheduler.AllCompleted() {
			break
		}

		now := time.Now()
		downloaded := scheduler.TotalDownloaded()
		controller.Evaluate(downloaded, now)

		if now.Sub(lastSpeedAt) >= defaultProgressInterval {
			elapsed := now.Sub(lastSpeedAt).Seconds()
			if elapsed > 0 {
				latestSpeed = float64(downloaded-lastSpeedBytes) / elapsed
				if latestSpeed < 0 {
					latestSpeed = 0
				}
			}
			lastSpeedAt = now
			lastSpeedBytes = downloaded
		}
		if now.Sub(lastProgressEmit) >= defaultProgressInterval {
			emitProgress(latestSpeed)
			lastProgressEmit = now
		}
		if now.Sub(lastStateSave) >= defaultStateSaveEvery {
			saveProgressState()
			lastStateSave = now
		}

		spawnWorkers()
	}

WaitWorkers:
	workerWG.Wait()

	errMu.Lock()
	runErr := fatalErr
	errMu.Unlock()

	if runErr != nil {
		closePartial()
		if errors.Is(runErr, errFallbackSequential) {
			_ = os.Remove(req.PartialPath)
			if req.StatePath != "" {
				_ = os.Remove(req.StatePath)
			}
		} else {
			saveProgressState()
		}
		return ports.DownloadEngineResult{}, runErr
	}
	if ctx.Err() != nil {
		closePartial()
		saveProgressState()
		return ports.DownloadEngineResult{}, ctx.Err()
	}
	if !scheduler.AllCompleted() {
		closePartial()
		saveProgressState()
		return ports.DownloadEngineResult{}, domain.BadGateway("Segmented download finished incomplete.", nil)
	}

	if err := outFile.Sync(); err != nil {
		closePartial()
		saveProgressState()
		return ports.DownloadEngineResult{}, fmt.Errorf("sync segmented file: %w", err)
	}
	if err := outFile.Close(); err != nil {
		fileClosed = true
		saveProgressState()
		return ports.DownloadEngineResult{}, fmt.Errorf("close segmented file: %w", err)
	}
	fileClosed = true

	info, err := os.Stat(req.PartialPath)
	if err != nil {
		return ports.DownloadEngineResult{}, fmt.Errorf("stat partial file: %w", err)
	}
	if info.Size() != totalBytes {
		_ = os.Remove(req.PartialPath)
		if req.StatePath != "" {
			_ = os.Remove(req.StatePath)
		}
		return ports.DownloadEngineResult{}, domain.BadGateway("Final file size does not match expected size.", nil)
	}

	var sumHex string
	if e.cfg.IntegrityCheck || req.ExpectedSHA256 != "" {
		sumHex, err = computeFileSHA256(req.PartialPath)
		if err != nil {
			return ports.DownloadEngineResult{}, fmt.Errorf("hash downloaded file: %w", err)
		}
		if expected := strings.ToLower(strings.TrimSpace(req.ExpectedSHA256)); expected != "" && sumHex != expected {
			_ = os.Remove(req.PartialPath)
			if req.StatePath != "" {
				_ = os.Remove(req.StatePath)
			}
			return ports.DownloadEngineResult{}, domain.BadGateway("Integrity check failed (SHA-256 mismatch).", nil)
		}
	}

	emitProgress(latestSpeed)
	if err := os.Rename(req.PartialPath, req.DestinationPath); err != nil {
		return ports.DownloadEngineResult{}, fmt.Errorf("finalize segmented file: %w", err)
	}
	if req.StatePath != "" {
		_ = os.Remove(req.StatePath)
	}

	elapsedSecs := time.Since(startedAt).Seconds()
	var avgSpeed float64
	if elapsedSecs > 0 {
		avgSpeed = float64(totalBytes-startDownloaded) / elapsedSecs
	}
	return ports.DownloadEngineResult{
		Filename:         probe.Filename,
		FinalPath:        req.DestinationPath,
		TotalBytes:       totalBytes,
		SHA256:           sumHex,
		Segmented:        true,
		Resumed:          resumed,
		PeakConnections:  controller.PeakConnections(),
		AvgSpeedBytesSec: avgSpeed,
	}, nil
}

func strongIfRangeValidator(etag, lastModified string) string {
	trimmedETag := strings.TrimSpace(etag)
	if trimmedETag != "" && !strings.HasPrefix(trimmedETag, "W/") && !strings.HasPrefix(trimmedETag, "w/") {
		return trimmedETag
	}
	return strings.TrimSpace(lastModified)
}

func isRefreshableAuthStatus(status int) bool {
	return status == http.StatusUnauthorized ||
		status == http.StatusForbidden ||
		status == http.StatusGone
}

func isLongServerCooldown(err error, thresholdSeconds int) bool {
	if thresholdSeconds <= 0 {
		thresholdSeconds = 60
	}
	threshold := time.Duration(thresholdSeconds) * time.Second
	var statusErr *netsec.RemoteHTTPStatusError
	if errors.As(err, &statusErr) {
		return (statusErr.StatusCode == http.StatusServiceUnavailable || statusErr.StatusCode == http.StatusTooManyRequests) &&
			statusErr.RetryAfter >= threshold
	}
	return false
}

func matchesBusyRetryPolicy(err error, target domain.ResolvedDownloadTarget) bool {
	var statusErr *netsec.RemoteHTTPStatusError
	if !errors.As(err, &statusErr) {
		return false
	}
	if len(target.RetryBusyStatuses) == 0 {
		return statusErr.StatusCode == http.StatusServiceUnavailable || statusErr.StatusCode == http.StatusTooManyRequests
	}
	for _, s := range target.RetryBusyStatuses {
		if s == statusErr.StatusCode {
			return true
		}
	}
	return false
}

func shouldFailFastCooldown(err error, target domain.ResolvedDownloadTarget) bool {
	if target.IgnoreRetryAfter && target.RetryAttempts > 0 && matchesBusyRetryPolicy(err, target) {
		return false
	}
	return isLongServerCooldown(err, target.FailFastRetryAfterSeconds)
}

func appendUpstreamErrorAttrs(attrs []any, err error) []any {
	var statusErr *netsec.RemoteHTTPStatusError
	if errors.As(err, &statusErr) {
		if statusErr.UpstreamMessage != "" {
			attrs = append(attrs, "upstream_error", statusErr.UpstreamMessage)
		}
		if statusErr.RetryAfter > 0 {
			attrs = append(attrs, "retry_after_s", int(statusErr.RetryAfter.Seconds()))
		}
	}
	return attrs
}

func isRetryableSegmentError(err error) bool {
	return isRetryableSegmentErrorWithCooldown(err, 60)
}

func isRetryableSegmentErrorWithCooldown(err error, thresholdSeconds int) bool {
	return isRetryableSegmentErrorWithFailFast(err, isLongServerCooldown(err, thresholdSeconds))
}

func isRetryableSegmentErrorForTarget(err error, target domain.ResolvedDownloadTarget) bool {
	return isRetryableSegmentErrorWithFailFast(err, shouldFailFastCooldown(err, target))
}

func isRetryableSegmentErrorWithFailFast(err error, failFast bool) bool {
	if errors.Is(err, context.Canceled) {
		return false
	}
	if failFast {
		return false
	}
	var statusErr *netsec.RemoteHTTPStatusError
	if errors.As(err, &statusErr) {
		if statusErr.StatusCode == http.StatusTooManyRequests ||
			statusErr.StatusCode == http.StatusRequestTimeout ||
			statusErr.StatusCode >= 500 {
			return true
		}
		return false
	}
	var appErr *domain.AppError
	if errors.As(err, &appErr) {
		return appErr.Status >= 500 || appErr.Status == http.StatusTooManyRequests
	}
	return true
}

func backoffDelay(base time.Duration, attempt int, exponential bool) time.Duration {
	if base <= 0 {
		base = defaultRetryBaseDelay
	}
	if !exponential || attempt <= 1 {
		return base
	}
	shift := attempt - 1
	if shift > 4 {
		shift = 4
	}
	delay := base << shift
	if delay > 10*time.Second {
		return 10 * time.Second
	}
	return delay
}

func retryDelay(base time.Duration, attempt int, exponential bool, err error) time.Duration {
	delay := backoffDelay(base, attempt, exponential)
	var statusErr *netsec.RemoteHTTPStatusError
	if errors.As(err, &statusErr) && statusErr.RetryAfter > delay {
		return statusErr.RetryAfter
	}
	return delay
}

func computeRetryDelay(base time.Duration, attempt int, exponential bool, err error, target domain.ResolvedDownloadTarget) time.Duration {
	if target.IgnoreRetryAfter && matchesBusyRetryPolicy(err, target) {
		if target.RetryDelayMs > 0 {
			return time.Duration(target.RetryDelayMs) * time.Millisecond
		}
		return backoffDelay(base, attempt, exponential)
	}
	return capRetryDelay(retryDelay(base, attempt, exponential, err))
}

func sleepContext(ctx context.Context, d time.Duration) bool {
	if d <= 0 {
		return true
	}
	timer := time.NewTimer(d)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return false
	case <-timer.C:
		return true
	}
}

func computeFileSHA256(path string) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.CopyBuffer(h, f, make([]byte, defaultReadBufferSize)); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}
