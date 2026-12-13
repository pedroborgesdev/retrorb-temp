package challenge

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"os/exec"
	"sync"
	"time"

	"retrorb/api/internal/domain"
	"retrorb/api/internal/infrastructure/netsec"
	"retrorb/api/internal/infrastructure/session"
	"retrorb/api/internal/ports"
)

// Clearance is scoped to one challenged file host and kept only in memory.
type Clearance struct {
	Cookie    string `json:"cookie"`
	UserAgent string `json:"userAgent"`
}

type Resolver interface {
	Resolve(context.Context, string, string) (Clearance, error)
}

// NodeResolver runs the browser challenge transaction in a hidden Chromium process.
// The API key is sent on stdin, never in process arguments or logs.
type NodeResolver struct{ Script string }

func (r NodeResolver) Resolve(ctx context.Context, targetURL, apiKey string) (Clearance, error) {
	normalizedURL, addresses, err := netsec.EnsurePublicHTTPSURL(ctx, netsec.SystemResolver{}, targetURL)
	if err != nil {
		return Clearance{}, err
	}
	pinnedIP := addresses[0]
	for _, address := range addresses {
		if net.ParseIP(address).To4() != nil {
			pinnedIP = address
			break
		}
	}
	input, err := json.Marshal(map[string]string{"url": normalizedURL, "apiKey": apiKey, "userAgent": netsec.BrowserUserAgent, "pinnedIP": pinnedIP})
	if err != nil {
		return Clearance{}, err
	}
	deadline, cancel := context.WithTimeout(ctx, 160*time.Second)
	defer cancel()
	cmd := exec.CommandContext(deadline, "node", r.Script)
	cmd.Stdin = bytes.NewReader(input)
	output, err := cmd.Output()
	if err != nil {
		return Clearance{}, errors.New("the Cloudflare challenge could not be completed")
	}
	var result Clearance
	if err := json.Unmarshal(output, &result); err != nil || !validClearance(result) {
		return Clearance{}, errors.New("the Cloudflare challenge did not return a valid session")
	}
	return result, nil
}

func validClearance(c Clearance) bool {
	if c.Cookie == "" || len(c.Cookie) > 4096 || c.UserAgent == "" || len(c.UserAgent) > 512 {
		return false
	}
	for _, value := range []string{c.Cookie, c.UserAgent} {
		for _, char := range value {
			if char < 32 || char == 127 {
				return false
			}
		}
	}
	return true
}

type cachedClearance struct {
	value       Clearance
	expires     time.Time
	failedUntil time.Time
	inFlight    chan struct{}
}

// Opener retries only explicitly declared challenged hosts. The game-details
// probe opts in only after confirming a Cloudflare challenge and a configured key.
type Opener struct {
	base interface {
		ports.DownloadOpener
		ports.DetailedDownloadOpener
	}
	resolver Resolver
	flare    Resolver
	mu       sync.Mutex
	cache    map[string]*cachedClearance
}

func NewOpener(base interface {
	ports.DownloadOpener
	ports.DetailedDownloadOpener
}, resolver Resolver) *Opener {
	return &Opener{base: base, resolver: resolver, cache: make(map[string]*cachedClearance)}
}

func (o *Opener) ResetConnections() {
	if resetter, ok := o.base.(ports.ConnectionResetter); ok {
		resetter.ResetConnections()
	}
}

func (o *Opener) OpenPinned(ctx context.Context, targetURL string, opts ports.OpenPinnedOptions) (io.ReadCloser, int, http.Header, error) {
	stream, err := o.OpenPinnedDetailed(ctx, targetURL, opts)
	if err != nil {
		return nil, 0, nil, err
	}
	return stream.Body, stream.Status, stream.Headers, nil
}

func (o *Opener) OpenPinnedDetailed(ctx context.Context, targetURL string, opts ports.OpenPinnedOptions) (domain.PinnedStream, error) {
	parsed, parseErr := netsec.ValidateHTTPSURL(targetURL)
	if parseErr != nil {
		return domain.PinnedStream{}, parseErr
	}
	host := netsec.NormalizeHostname(parsed.Hostname())
	paid := opts.ChallengeResolver == "browser_2captcha" || opts.ChallengeResolver == "2captcha"
	enabled := (paid || opts.ChallengeResolver == "flaresolverr") && containsHost(opts.ChallengeHosts, host)
	resolver := o.resolver
	if opts.ChallengeResolver == "flaresolverr" {
		resolver = o.flare
	}
	cacheKey := opts.ChallengeResolver + ":" + host
	if !enabled {
		return o.base.OpenPinnedDetailed(ctx, targetURL, opts)
	}
	usedClearance := Clearance{}
	if cached, ok := o.cached(cacheKey); ok {
		opts = withClearance(opts, cached)
		usedClearance = cached
	}
	stream, err := o.base.OpenPinnedDetailed(ctx, targetURL, opts)
	if err == nil {
		if usedClearance.Cookie != "" {
			stream.Cookies = appendClearance(stream.Cookies, usedClearance.Cookie)
		}
		return stream, nil
	}
	if !isCloudflareChallenge(err) {
		return stream, err
	}
	if (paid && session.CaptchaAPIKeyFromContext(ctx) == "") || resolver == nil {
		return domain.PinnedStream{}, err
	}
	if containsClearance(opts.Cookies) {
		o.invalidate(cacheKey)
	}
	clearance, solveErr := o.resolve(ctx, cacheKey, targetURL, session.CaptchaAPIKeyFromContext(ctx), resolver)
	if solveErr != nil {
		return domain.PinnedStream{}, domain.BadGateway("Could not solve the Cloudflare challenge for this file.", solveErr)
	}
	opts = withClearance(opts, clearance)
	stream, err = o.base.OpenPinnedDetailed(ctx, targetURL, opts)
	if err != nil && isCloudflareChallenge(err) {
		o.reject(cacheKey)
		return domain.PinnedStream{}, domain.BadGateway("The server did not accept the session cleared by Cloudflare.", err)
	}
	if err == nil {
		stream.Cookies = appendClearance(stream.Cookies, clearance.Cookie)
	}
	return stream, err
}

func appendClearance(cookies []*http.Cookie, value string) []*http.Cookie {
	for _, cookie := range cookies {
		if cookie != nil && cookie.Name == "cf_clearance" && cookie.Value == value {
			return cookies
		}
	}
	return append(cookies, &http.Cookie{Name: "cf_clearance", Value: value, Path: "/", Secure: true})
}

func withClearance(opts ports.OpenPinnedOptions, c Clearance) ports.OpenPinnedOptions {
	opts.UserAgent = c.UserAgent
	cookies := make([]*http.Cookie, 0, len(opts.Cookies)+1)
	for _, cookie := range opts.Cookies {
		if cookie != nil && cookie.Name != "cf_clearance" {
			cookies = append(cookies, cookie)
		}
	}
	opts.Cookies = append(cookies, &http.Cookie{Name: "cf_clearance", Value: c.Cookie, Path: "/", Secure: true})
	return opts
}

func containsClearance(cookies []*http.Cookie) bool {
	for _, cookie := range cookies {
		if cookie != nil && cookie.Name == "cf_clearance" {
			return true
		}
	}
	return false
}

func containsHost(hosts []string, target string) bool {
	for _, host := range hosts {
		if netsec.NormalizeHostname(host) == target {
			return true
		}
	}
	return false
}

func isCloudflareChallenge(err error) bool {
	var remote *netsec.RemoteHTTPStatusError
	return errors.As(err, &remote) && remote.StatusCode == http.StatusForbidden && remote.CloudflareChallenge
}

func (o *Opener) cached(host string) (Clearance, bool) {
	o.mu.Lock()
	defer o.mu.Unlock()
	entry := o.cache[host]
	if entry == nil || !time.Now().Before(entry.expires) {
		return Clearance{}, false
	}
	return entry.value, true
}

func (o *Opener) invalidate(host string) {
	o.mu.Lock()
	defer o.mu.Unlock()
	if entry := o.cache[host]; entry != nil && entry.inFlight == nil {
		entry.expires = time.Time{}
	}
}

func (o *Opener) reject(host string) {
	o.mu.Lock()
	defer o.mu.Unlock()
	if entry := o.cache[host]; entry != nil {
		entry.expires = time.Time{}
		entry.failedUntil = time.Now().Add(30 * time.Second)
	}
}

func (o *Opener) resolve(ctx context.Context, host, targetURL, apiKey string, resolver Resolver) (Clearance, error) {
	for {
		o.mu.Lock()
		entry := o.cache[host]
		if entry == nil {
			entry = &cachedClearance{}
			o.cache[host] = entry
		}
		if entry.inFlight != nil {
			wait := entry.inFlight
			o.mu.Unlock()
			select {
			case <-wait:
				continue
			case <-ctx.Done():
				return Clearance{}, ctx.Err()
			}
		}
		if time.Now().Before(entry.expires) {
			value := entry.value
			o.mu.Unlock()
			return value, nil
		}
		if time.Now().Before(entry.failedUntil) {
			o.mu.Unlock()
			return Clearance{}, errors.New("please wait before trying to solve the challenge again")
		}
		entry.inFlight = make(chan struct{})
		o.mu.Unlock()

		value, err := resolver.Resolve(ctx, targetURL, apiKey)
		if err == nil && !validClearance(value) {
			err = errors.New("invalid Cloudflare session")
		}
		o.mu.Lock()
		if err == nil {
			entry.value = value
			entry.expires = time.Now().Add(15 * time.Minute)
			entry.failedUntil = time.Time{}
		} else {
			entry.failedUntil = time.Now().Add(30 * time.Second)
		}
		close(entry.inFlight)
		entry.inFlight = nil
		o.mu.Unlock()
		return value, err
	}
}
