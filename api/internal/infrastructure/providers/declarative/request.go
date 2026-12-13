package declarative

import (
	"compress/gzip"
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/cookiejar"
	"net/url"
	"strings"
	"time"

	"golang.org/x/net/publicsuffix"

	"retrorb/api/internal/infrastructure/netsec"
	"retrorb/api/internal/ports"
)

const (
	// MaxResponseBodyBytes is the hard ceiling on decompressed HTML response bodies (8 MiB).
	MaxResponseBodyBytes int64 = 8 << 20
	// MaxRedirects is the maximum number of HTTPS redirects followed per declarative request.
	MaxRedirects = 5

	defaultRequestTimeout = 20 * time.Second
	maxRequestTimeout     = 60 * time.Second

	// Error categories per specification Section 11.
	ErrCategoryRequestBuild    = "request_build"
	ErrCategoryUpstreamNetwork = "upstream_network"
	ErrCategoryUpstreamStatus  = "upstream_status"
	ErrCategoryUnsafeURL       = "unsafe_url"
)

// RequestError is a typed error emitted by declarative URL building and HTTP execution.
type RequestError struct {
	Category string
	Status   int
	Host     string
	Message  string
	Err      error
}

func (e *RequestError) Error() string {
	if e.Host != "" && e.Status > 0 {
		return fmt.Sprintf("%s (%s, HTTP %d): %s", e.Category, e.Host, e.Status, e.Message)
	}
	if e.Host != "" {
		return fmt.Sprintf("%s (%s): %s", e.Category, e.Host, e.Message)
	}
	return fmt.Sprintf("%s: %s", e.Category, e.Message)
}

func (e *RequestError) Unwrap() error {
	return e.Err
}

// RequestRunnerOptions configures a declarative SSRF-safe HTTP request runner.
type RequestRunnerOptions struct {
	Resolver         ports.IPResolver
	TransportFactory netsec.TransportFactory
	AllowedHosts     []string
	Headers          map[string]string
	Timeout          time.Duration
	MaxRedirects     int
	MaxBodyBytes     int64
	BaseURL          string
	Captcha          *CaptchaSpec
	CaptchaSolver    CaptchaSolver
	Runtime          RuntimeOptions
	// SessionEnabled defaults to true when omitted. Set a pointer to false for
	// providers whose YAML explicitly disables cookie persistence.
	SessionEnabled *bool
}

// Response holds the normalized result of an executed declarative HTTP GET request.
type Response struct {
	FinalURL   string
	StatusCode int
	Headers    http.Header
	Body       []byte
}

// RequestRunner executes HTTPS-only, DNS-pinned, host-allowlisted GET requests with
// bounded redirects, response size limits, and cross-host sensitive header stripping.
type RequestRunner struct {
	resolver         ports.IPResolver
	transportFactory netsec.TransportFactory
	allowedHosts     map[string]struct{}
	headers          map[string]string
	timeout          time.Duration
	maxRedirects     int
	maxBodyBytes     int64
	jar              http.CookieJar
	sessionEnabled   bool
	captchaGate      chan struct{}
	baseURL          string
	captcha          *CaptchaSpec
	captchaSolver    CaptchaSolver
	runtime          RuntimeOptions
	browserState     *browserState
}

// NewRequestRunner constructs a RequestRunner with safe defaults and hard upper bounds.
func NewRequestRunner(opts RequestRunnerOptions) *RequestRunner {
	timeout := opts.Timeout
	if timeout <= 0 {
		timeout = defaultRequestTimeout
	}
	if timeout > maxRequestTimeout {
		timeout = maxRequestTimeout
	}

	maxRedir := opts.MaxRedirects
	if maxRedir <= 0 || maxRedir > MaxRedirects {
		maxRedir = MaxRedirects
	}

	maxBody := opts.MaxBodyBytes
	if maxBody <= 0 || maxBody > MaxResponseBodyBytes {
		maxBody = MaxResponseBodyBytes
	}

	resolver := opts.Resolver
	if resolver == nil {
		resolver = netsec.SystemResolver{}
	}

	factory := opts.TransportFactory
	if factory == nil {
		factory = func(pinnedIP, serverName string) http.RoundTripper {
			return netsec.NewPinnedTransport(pinnedIP, serverName, timeout, false)
		}
	}

	headers := make(map[string]string, len(opts.Headers))
	for k, v := range opts.Headers {
		headers[k] = v
	}

	sessionEnabled := opts.SessionEnabled == nil || *opts.SessionEnabled
	var jar http.CookieJar
	if sessionEnabled {
		jar, _ = cookiejar.New(&cookiejar.Options{PublicSuffixList: publicsuffix.List})
	}
	return &RequestRunner{
		resolver:         resolver,
		transportFactory: factory,
		allowedHosts:     netsec.BuildAllowedHostSet(opts.AllowedHosts),
		headers:          headers,
		timeout:          timeout,
		maxRedirects:     maxRedir,
		maxBodyBytes:     maxBody,
		jar:              jar,
		sessionEnabled:   sessionEnabled,
		captchaGate:      make(chan struct{}, 1),
		baseURL:          strings.TrimRight(opts.BaseURL, "/"),
		captcha:          opts.Captcha,
		captchaSolver:    opts.CaptchaSolver,
		runtime:          opts.Runtime,
		browserState:     &browserState{},
	}
}

// NewSessionRunner returns a shallow operation runner. Stateful providers share
// their provider CookieJar; stateless providers keep cookies disabled.
func (r *RequestRunner) NewSessionRunner() *RequestRunner {
	if r == nil {
		return nil
	}
	clone := *r
	if !r.sessionEnabled {
		clone.jar = nil
	}
	return &clone
}

func (r *RequestRunner) configureSession(enabled bool) {
	if r == nil || r.sessionEnabled == enabled {
		return
	}
	r.sessionEnabled = enabled
	if !enabled {
		r.jar = nil
		return
	}
	r.jar, _ = cookiejar.New(&cookiejar.Options{PublicSuffixList: publicsuffix.List})
}

// DoGet performs a bounded, DNS-pinned HTTPS GET request to targetURL.
func (r *RequestRunner) DoGet(ctx context.Context, targetURL string, extraHeaders map[string]string) (Response, error) {
	unlock, err := r.lockCaptchaSession(ctx)
	if err != nil {
		return Response{}, err
	}
	defer unlock()
	if err := r.requireCaptchaCredential(ctx); err != nil {
		return Response{}, err
	}
	response, err := r.doRequest(ctx, http.MethodGet, targetURL, nil, extraHeaders)
	if err != nil {
		return Response{}, err
	}
	response, err = r.maybeResolveBrowser(ctx, http.MethodGet, targetURL, nil, extraHeaders, response)
	if err != nil {
		return Response{}, err
	}
	return response, responseStatusError(response)
}

// DoPostForm performs a bounded, DNS-pinned HTTPS POST request with optional form-urlencoded payload.
func (r *RequestRunner) DoPostForm(ctx context.Context, targetURL string, formParams url.Values, extraHeaders map[string]string) (Response, error) {
	unlock, err := r.lockCaptchaSession(ctx)
	if err != nil {
		return Response{}, err
	}
	defer unlock()
	if err := r.requireCaptchaCredential(ctx); err != nil {
		return Response{}, err
	}
	response, err := r.doRequest(ctx, http.MethodPost, targetURL, formParams, extraHeaders)
	if err != nil {
		return Response{}, err
	}
	response, err = r.maybeResolveBrowser(ctx, http.MethodPost, targetURL, formParams, extraHeaders, response)
	if err != nil {
		return Response{}, err
	}
	return response, responseStatusError(response)
}

// A CAPTCHA solve is a transaction over GET challenge -> solve -> POST token ->
// redirects. Stateful providers serialize that transaction so another request
// cannot replace session cookies while a paid solve is in flight.
func (r *RequestRunner) lockCaptchaSession(ctx context.Context) (func(), error) {
	if r == nil || !r.sessionEnabled || r.captcha == nil || r.captchaGate == nil {
		return func() {}, nil
	}
	select {
	case r.captchaGate <- struct{}{}:
		return func() { <-r.captchaGate }, nil
	case <-ctx.Done():
		return nil, &RequestError{
			Category: ErrCategoryUpstreamNetwork,
			Message:  "request canceled while waiting for the provider captcha session",
			Err:      ctx.Err(),
		}
	}
}

func responseStatusError(response Response) error {
	if response.StatusCode >= http.StatusOK && response.StatusCode < http.StatusMultipleChoices {
		return nil
	}
	host := ""
	if parsed, err := url.Parse(response.FinalURL); err == nil {
		host = netsec.NormalizeHostname(parsed.Hostname())
	}
	return &RequestError{
		Category: ErrCategoryUpstreamStatus,
		Status:   response.StatusCode,
		Host:     host,
		Message:  fmt.Sprintf("upstream returned HTTP %d", response.StatusCode),
	}
}

func (r *RequestRunner) doRequest(ctx context.Context, method, targetURL string, formParams url.Values, extraHeaders map[string]string) (Response, error) {
	if len(r.allowedHosts) == 0 {
		return Response{}, &RequestError{
			Category: ErrCategoryUnsafeURL,
			Message:  "no allowed hosts configured",
		}
	}

	reqCtx, cancel := context.WithTimeout(ctx, r.timeout)
	defer cancel()

	currentURL := targetURL
	currentMethod := method
	encodedForm := ""
	if formParams != nil {
		encodedForm = formParams.Encode()
	}
	var prevHost string

	for redirectCount := 0; redirectCount <= r.maxRedirects; redirectCount++ {
		if err := reqCtx.Err(); err != nil {
			return Response{}, &RequestError{
				Category: ErrCategoryUpstreamNetwork,
				Host:     prevHost,
				Message:  "request canceled or deadline exceeded",
				Err:      err,
			}
		}

		parsed, err := netsec.ValidateHTTPSURL(currentURL)
		if err != nil {
			return Response{}, &RequestError{
				Category: ErrCategoryUnsafeURL,
				Message:  "target URL failed HTTPS validation",
				Err:      err,
			}
		}

		hostname := netsec.NormalizeHostname(parsed.Hostname())
		if !netsec.IsAllowedHost(hostname, r.allowedHosts) {
			return Response{}, &RequestError{
				Category: ErrCategoryUnsafeURL,
				Host:     hostname,
				Message:  "target host is not in allowed host list",
			}
		}

		addrs, err := r.resolvePublicIPs(reqCtx, hostname)
		if err != nil {
			return Response{}, err
		}
		pinnedIP := addrs[0]

		var bodyReader io.Reader
		if currentMethod == http.MethodPost {
			bodyReader = strings.NewReader(encodedForm)
		}
		req, err := http.NewRequestWithContext(reqCtx, currentMethod, parsed.String(), bodyReader)
		if err != nil {
			return Response{}, &RequestError{
				Category: ErrCategoryRequestBuild,
				Host:     hostname,
				Message:  "failed to build HTTP request",
				Err:      err,
			}
		}
		req.Host = hostname

		crossHostRedirect := redirectCount > 0 && prevHost != "" && prevHost != hostname
		applyRequestHeaders(req, r.headers, extraHeaders, crossHostRedirect)
		if agent := r.browserState.agent(); agent != "" {
			req.Header.Set("User-Agent", agent)
		}
		if currentMethod == http.MethodPost {
			req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		}

		transport := r.transportFactory(pinnedIP, hostname)
		client := &http.Client{
			Transport: transport,
			CheckRedirect: func(_ *http.Request, _ []*http.Request) error {
				return http.ErrUseLastResponse
			},
		}
		if r.jar != nil && !crossHostRedirect {
			client.Jar = r.jar
		}

		resp, err := client.Do(req)
		if err != nil {
			closeIdleTransport(transport)
			return Response{}, &RequestError{
				Category: ErrCategoryUpstreamNetwork,
				Host:     hostname,
				Message:  "upstream request failed",
				Err:      err,
			}
		}

		if isRedirectStatus(resp.StatusCode) {
			location := strings.TrimSpace(resp.Header.Get("Location"))
			_ = resp.Body.Close()
			closeIdleTransport(transport)

			if location == "" {
				return Response{}, &RequestError{
					Category: ErrCategoryUpstreamStatus,
					Status:   resp.StatusCode,
					Host:     hostname,
					Message:  "redirect response missing Location header",
				}
			}
			if redirectCount >= r.maxRedirects {
				return Response{}, &RequestError{
					Category: ErrCategoryUpstreamStatus,
					Status:   resp.StatusCode,
					Host:     hostname,
					Message:  "redirect limit exceeded",
				}
			}
			nextRef, parseErr := url.Parse(location)
			if parseErr != nil {
				return Response{}, &RequestError{
					Category: ErrCategoryUnsafeURL,
					Host:     hostname,
					Message:  "invalid redirect Location URL",
					Err:      parseErr,
				}
			}
			prevHost = hostname
			currentURL = parsed.ResolveReference(nextRef).String()
			currentMethod = http.MethodGet
			continue
		}

		body, readErr := readLimitedBody(resp, r.maxBodyBytes, hostname)
		_ = resp.Body.Close()
		closeIdleTransport(transport)
		if readErr != nil {
			return Response{}, readErr
		}

		return Response{
			FinalURL:   parsed.String(),
			StatusCode: resp.StatusCode,
			Headers:    resp.Header.Clone(),
			Body:       body,
		}, nil
	}

	return Response{}, &RequestError{
		Category: ErrCategoryUpstreamStatus,
		Host:     prevHost,
		Message:  "redirect limit exceeded",
	}
}

func (r *RequestRunner) resolvePublicIPs(ctx context.Context, hostname string) ([]string, error) {
	addrs, err := r.resolver.LookupIPAddr(ctx, hostname)
	if err != nil || len(addrs) == 0 {
		return nil, &RequestError{
			Category: ErrCategoryUpstreamNetwork,
			Host:     hostname,
			Message:  "failed to resolve upstream host",
			Err:      err,
		}
	}
	for _, addr := range addrs {
		ok, parseErr := netsec.IsPublicIP(addr)
		if parseErr != nil || !ok {
			return nil, &RequestError{
				Category: ErrCategoryUnsafeURL,
				Host:     hostname,
				Message:  "resolved IP address is not publicly routable",
				Err:      parseErr,
			}
		}
	}
	return netsec.PreferIPv4(addrs), nil
}

func applyRequestHeaders(req *http.Request, base, extra map[string]string, crossHostRedirect bool) {
	req.Header.Set("User-Agent", netsec.BrowserUserAgent)
	for k, v := range base {
		if crossHostRedirect && isSensitiveCrossHostHeader(k) {
			continue
		}
		req.Header.Set(k, v)
	}
	for k, v := range extra {
		if crossHostRedirect && isSensitiveCrossHostHeader(k) {
			continue
		}
		req.Header.Set(k, v)
	}
	if crossHostRedirect {
		req.Header.Del("Authorization")
		req.Header.Del("Cookie")
		req.Header.Del("Proxy-Authorization")
		req.Header.Del("Referer")
	}
}

func isSensitiveCrossHostHeader(name string) bool {
	switch strings.ToLower(strings.TrimSpace(name)) {
	case "authorization", "cookie", "proxy-authorization", "referer":
		return true
	default:
		return false
	}
}

func readLimitedBody(resp *http.Response, limit int64, hostname string) ([]byte, error) {
	var reader io.Reader = resp.Body
	if strings.EqualFold(strings.TrimSpace(resp.Header.Get("Content-Encoding")), "gzip") {
		gz, err := gzip.NewReader(resp.Body)
		if err != nil {
			return nil, &RequestError{
				Category: ErrCategoryUpstreamNetwork,
				Host:     hostname,
				Message:  "failed to initialize gzip reader",
				Err:      err,
			}
		}
		defer gz.Close()
		reader = gz
	}

	data, err := io.ReadAll(io.LimitReader(reader, limit+1))
	if err != nil {
		return nil, &RequestError{
			Category: ErrCategoryUpstreamNetwork,
			Host:     hostname,
			Message:  "failed to read response body",
			Err:      err,
		}
	}
	if int64(len(data)) > limit {
		return nil, &RequestError{
			Category: ErrCategoryUpstreamNetwork,
			Host:     hostname,
			Message:  fmt.Sprintf("response body exceeded %d byte limit", limit),
		}
	}
	return data, nil
}

func isRedirectStatus(status int) bool {
	return status == http.StatusMovedPermanently ||
		status == http.StatusFound ||
		status == http.StatusSeeOther ||
		status == http.StatusTemporaryRedirect ||
		status == http.StatusPermanentRedirect
}

func closeIdleTransport(rt http.RoundTripper) {
	if tr, ok := rt.(interface{ CloseIdleConnections() }); ok {
		tr.CloseIdleConnections()
	}
}
