package flaresolverr

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"time"

	"retrorb/api/internal/infrastructure/netsec"
	"retrorb/api/internal/ports"

	"github.com/PuerkitoBio/goquery"
)

type Options struct {
	Binary         string
	Address        string
	SolveTimeout   time.Duration
	StartupTimeout time.Duration
	Resolver       ports.IPResolver
	Logger         *slog.Logger
}

func (o Options) jobTimeout() time.Duration {
	return 2 * (o.solveTimeout() + o.startupTimeout() + 20*time.Second)
}
func (o Options) solveTimeout() time.Duration {
	if o.SolveTimeout > 0 {
		return o.SolveTimeout
	}
	return 60 * time.Second
}
func (o Options) startupTimeout() time.Duration {
	if o.StartupTimeout > 0 {
		return o.StartupTimeout
	}
	return 60 * time.Second
}

type managedBackend struct {
	opts            Options
	explicitAddress bool
	client          *http.Client
	cmd             *exec.Cmd
	exit            chan error
	proxy           *browserProxy
	endpoint        string
	poisoned        error
	restartReady    bool
	tempDir         string
}

func newManagedBackend(o Options) *managedBackend {
	if o.Resolver == nil {
		o.Resolver = netsec.SystemResolver{}
	}
	explicit := strings.TrimSpace(o.Address) != ""
	if !explicit {
		o.Address = "127.0.0.1:8191"
	}
	if o.Binary == "" {
		o.Binary = "flaresolverr"
	}
	return &managedBackend{
		opts:            o,
		explicitAddress: explicit,
		client:          &http.Client{Transport: &http.Transport{Proxy: nil}, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }},
	}
}

func reserveLoopbackPort(address string, allowFallback bool) (string, string, error) {
	host, _, err := net.SplitHostPort(address)
	if err != nil || net.ParseIP(host) == nil || !net.ParseIP(host).IsLoopback() {
		return "", "", errors.New("FlareSolverr address must be a loopback IP and port")
	}
	// Do not silently attach to another process whose requests bypass our queue.
	reservation, err := net.Listen("tcp", address)
	if err != nil {
		if !allowFallback {
			return "", "", fmt.Errorf("FlareSolverr port unavailable: %w", err)
		}
		reservation, err = net.Listen("tcp", net.JoinHostPort(host, "0"))
		if err != nil {
			return "", "", fmt.Errorf("FlareSolverr port unavailable: %w", err)
		}
	}
	defer reservation.Close()
	_, resolvedPort, splitErr := net.SplitHostPort(reservation.Addr().String())
	if splitErr != nil {
		resolvedPort = strconv.Itoa(reservation.Addr().(*net.TCPAddr).Port)
	}
	return host, resolvedPort, nil
}
func (b *managedBackend) Start(ctx context.Context) error {
	if b.poisoned != nil {
		if !b.CanRetry() {
			return b.poisoned
		}
		b.poisoned = nil
		b.restartReady = false
	}
	if b.cmd != nil {
		select {
		case <-b.exit:
			b.poisoned = errors.New("managed process exited")
			if err := b.Close(); err != nil {
				return b.poisoned
			}
			return b.Start(ctx)
		default:
			return nil
		}
	}
	host, port, err := reserveLoopbackPort(b.opts.Address, !b.explicitAddress)
	if err != nil {
		return err
	}
	if !b.explicitAddress && net.JoinHostPort(host, port) != b.opts.Address && b.opts.Logger != nil {
		b.opts.Logger.Warn("default FlareSolverr port unavailable; using free loopback port", "requested", b.opts.Address, "selected", net.JoinHostPort(host, port))
	}
	b.endpoint = "http://" + net.JoinHostPort(host, port)
	proxy, err := newBrowserProxy(b.opts.Resolver)
	if err != nil {
		return err
	}
	b.proxy = proxy
	b.tempDir, err = os.MkdirTemp("", "retrorb-flare-")
	if err != nil {
		proxy.close()
		b.proxy = nil
		return err
	}
	binary := b.opts.Binary
	if _, err := os.Stat(binary); err != nil && filepath.Base(filepath.Dir(binary)) == "flaresolverr" {
		if fallback, lookErr := exec.LookPath(filepath.Base(binary)); lookErr == nil {
			binary = fallback
		}
	}
	cmd := exec.Command(binary)
	// Never log the FlareSolverr request bodies: they can contain signed URLs
	// and cookies. Report only lifecycle and sanitized errors from the adapter.
	cmd.Env = append(os.Environ(), "HOST="+host, "PORT="+port, "LOG_LEVEL=error", "LOG_HTML=false", "HEADLESS=true", "TMPDIR="+b.tempDir, "TMP="+b.tempDir, "TEMP="+b.tempDir, "RETRORB_FLARE_OWNER="+b.tempDir)
	cmd.Stdout = io.Discard
	cmd.Stderr = io.Discard
	configureProcess(cmd)
	if err = cmd.Start(); err != nil {
		proxy.close()
		b.proxy = nil
		os.RemoveAll(b.tempDir)
		b.tempDir = ""
		return fmt.Errorf("start configured FlareSolverr binary: %w", err)
	}
	b.restartReady = false
	b.cmd = cmd
	b.exit = make(chan error, 1)
	go func() { b.exit <- cmd.Wait(); close(b.exit) }()
	deadline, cancel := context.WithTimeout(ctx, b.opts.startupTimeout())
	defer cancel()
	ticker := time.NewTicker(200 * time.Millisecond)
	defer ticker.Stop()
	for {
		select {
		case <-b.exit:
			b.poisoned = errors.New("FlareSolverr exited before becoming ready; check binary and Chromium dependencies")
			b.Close()
			return b.poisoned
		case <-deadline.Done():
			b.poisoned = errors.New("FlareSolverr startup timed out; restart the API")
			b.Close()
			return b.poisoned
		case <-ticker.C:
			healthCtx, done := context.WithTimeout(deadline, time.Second)
			req, _ := http.NewRequestWithContext(healthCtx, http.MethodGet, b.endpoint+"/health", nil)
			res, err := b.client.Do(req)
			ready := false
			if err == nil {
				var health struct {
					Status string `json:"status"`
				}
				ready = res.StatusCode == 200 && json.NewDecoder(io.LimitReader(res.Body, 1024)).Decode(&health) == nil && health.Status == "ok"
				res.Body.Close()
			}
			done()
			if ready {
				if b.opts.Logger != nil {
					b.opts.Logger.Info("managed FlareSolverr ready; CAPTCHA queue concurrency is one")
				}
				return nil
			}
		}
	}
}

type apiCookie struct {
	Name     string  `json:"name"`
	Value    string  `json:"value"`
	Domain   string  `json:"domain"`
	Path     string  `json:"path"`
	Secure   bool    `json:"secure"`
	HTTPOnly bool    `json:"httpOnly"`
	Expires  float64 `json:"expires"`
	Expiry   float64 `json:"expiry"`
}
type apiResponse struct {
	Status   string `json:"status"`
	Solution struct {
		URL       string      `json:"url"`
		Status    int         `json:"status"`
		Response  string      `json:"response"`
		UserAgent string      `json:"userAgent"`
		Cookies   []apiCookie `json:"cookies"`
	} `json:"solution"`
}

func (b *managedBackend) call(ctx context.Context, input any) (apiResponse, error) {
	var out apiResponse
	data, err := json.Marshal(input)
	if err != nil {
		return out, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, b.endpoint+"/v1", bytes.NewReader(data))
	if err != nil {
		return out, err
	}
	req.Header.Set("Content-Type", "application/json")
	res, err := b.client.Do(req)
	if err != nil {
		if ctx.Err() != nil {
			return out, fmt.Errorf("FlareSolverr request: %w", ctx.Err())
		}
		return out, errors.New("FlareSolverr API request failed")
	}
	defer res.Body.Close()
	body, err := io.ReadAll(io.LimitReader(res.Body, 12<<20+1))
	if err != nil || len(body) > 12<<20 {
		return out, errors.New("invalid or oversized FlareSolverr response")
	}
	if json.Unmarshal(body, &out) != nil || res.StatusCode != 200 || out.Status != "ok" {
		return out, errors.New("FlareSolverr could not complete the challenge")
	}
	return out, nil
}

func (b *managedBackend) Solve(parent context.Context, target string) (session ports.BrowserSession, err error) {
	started := time.Now()
	normalized, _, err := netsec.EnsurePublicHTTPSURL(parent, b.opts.Resolver, target)
	if err != nil {
		return session, err
	}
	parsed, _ := url.Parse(normalized)
	b.proxy.setHost(parsed.Hostname())
	defer b.proxy.setHost("")
	ctx, cancel := context.WithTimeout(parent, b.opts.solveTimeout())
	defer cancel()
	id := "retrorb-single-browser"
	if b.opts.Logger != nil {
		b.opts.Logger.Info("CAPTCHA browser job started", "category", "flaresolverr", "host", parsed.Hostname())
	}
	// Each transaction has one browser. Destroy it before returning, including
	// failures and cancellation. Nothing remains resident while the queue is idle.
	defer func() {
		cleanupCtx, done := context.WithTimeout(context.Background(), 15*time.Second)
		defer done()
		_, cleanupErr := b.call(cleanupCtx, map[string]any{"cmd": "sessions.destroy", "session": id})
		if err != nil || cleanupErr != nil {
			// A timed-out thread can still be running. Recovery is permitted only
			// after Close confirms the managed process and detached browsers exited.
			b.poisoned = errors.New("browser job failed or cleanup was not confirmed; restart the API before another solve")
			closeErr := b.Close()
			if b.opts.Logger != nil {
				b.opts.Logger.Warn("CAPTCHA browser job failed", "host", parsed.Hostname(), "error", err, "cleanup_error", cleanupErr, "process_cleanup_error", closeErr, "can_retry", b.CanRetry())
			}
			if err == nil {
				err = b.poisoned
			}
		}
	}()
	_, err = b.call(ctx, map[string]any{"cmd": "sessions.create", "session": id, "proxy": map[string]string{"url": b.proxy.address()}})
	if err != nil {
		return session, err
	}
	for attempt := 0; attempt < 3; attempt++ {
		deadline, _ := ctx.Deadline()
		ms := time.Until(deadline).Milliseconds() - 2000
		if ms < 1000 {
			return session, context.DeadlineExceeded
		}
		var res apiResponse
		res, err = b.call(ctx, map[string]any{"cmd": "request.get", "session": id, "url": normalized, "maxTimeout": ms, "waitInSeconds": 5})
		if err != nil {
			return session, err
		}
		final, parseErr := netsec.ValidateHTTPSURL(res.Solution.URL)
		if parseErr != nil || final.Hostname() != parsed.Hostname() {
			return session, errors.New("browser navigated outside the challenged host")
		}
		// FlareSolverr currently reports status=200 even on a challenge page.
		// Embedded Turnstile can also auto-submit AFTER its initial response.
		if challenged(res.Solution.Response) {
			continue
		}
		if res.Solution.UserAgent == "" || len(res.Solution.UserAgent) > 512 || strings.ContainsAny(res.Solution.UserAgent, "\r\n") {
			return session, errors.New("invalid browser user agent")
		}
		session = ports.BrowserSession{URL: final.String(), UserAgent: res.Solution.UserAgent}
		for _, c := range res.Solution.Cookies {
			domain := strings.TrimPrefix(strings.ToLower(c.Domain), ".")
			if domain != "" && parsed.Hostname() != domain && !strings.HasSuffix(parsed.Hostname(), "."+domain) {
				continue
			}
			cookie := &http.Cookie{Name: c.Name, Value: c.Value, Domain: c.Domain, Path: c.Path, Secure: c.Secure, HttpOnly: c.HTTPOnly}
			expiry := c.Expires
			if expiry == 0 {
				expiry = c.Expiry
			}
			if expiry > 0 {
				cookie.Expires = time.Unix(int64(expiry), 0)
			}
			if cookie.Valid() == nil {
				session.Cookies = append(session.Cookies, cookie)
			}
		}
		if b.opts.Logger != nil {
			b.opts.Logger.Info("CAPTCHA browser job completed", "category", "flaresolverr", "host", parsed.Hostname(), "status", res.Solution.Status, "cookies", len(session.Cookies), "duration_ms", time.Since(started).Milliseconds())
		}
		return session, nil
	}
	return session, errors.New("Turnstile remained on the page after bounded retries")
}
func challenged(body string) bool {
	doc, err := goquery.NewDocumentFromReader(strings.NewReader(body))
	if err != nil {
		return true
	}
	title := strings.ToLower(strings.TrimSpace(doc.Find("title").Text()))
	return title == "just a moment..." || title == "attention required! | cloudflare" || doc.Find("#turnstile-form, .cf-turnstile[data-sitekey], #challenge-form, #challenge-running, #cf-challenge-running").Length() > 0
}

// CanRetry is false unless this backend owned and fully terminated the old process.
// Linux detached Chrome cleanup is verified via the private process marker.
func (b *managedBackend) CanRetry() bool { return b.restartReady && runtime.GOOS == "linux" }
func (b *managedBackend) Close() error {
	if b.proxy != nil {
		b.proxy.close()
		b.proxy = nil
	}
	owned := b.cmd != nil
	previouslyStopped := b.restartReady
	b.restartReady = false
	if b.cmd != nil {
		stopProcess(b.cmd)
		select {
		case <-b.exit:
		case <-time.After(5 * time.Second):
			return errors.New("managed FlareSolverr process did not exit")
		}
	}
	if b.tempDir != "" {
		if err := stopDetachedBrowsers(b.tempDir); err != nil {
			return err
		}
		_ = os.RemoveAll(b.tempDir)
		b.tempDir = ""
	}
	b.cmd = nil
	// A second stop (for example, when installing a replacement) must not
	// forget that the previous owned process was already cleaned up.
	b.restartReady = owned || previouslyStopped
	b.client.CloseIdleConnections()
	return nil
}
