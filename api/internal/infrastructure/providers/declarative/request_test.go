package declarative

import (
	"bytes"
	"compress/gzip"
	"context"
	"crypto/tls"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

type testResolver struct {
	fn func(ctx context.Context, host string) ([]string, error)
}

func (r testResolver) LookupIPAddr(ctx context.Context, host string) ([]string, error) {
	return r.fn(ctx, host)
}

func staticResolver(ips map[string][]string) testResolver {
	return testResolver{fn: func(_ context.Context, host string) ([]string, error) {
		if addrs, ok := ips[host]; ok {
			return addrs, nil
		}
		return []string{"93.184.216.34"}, nil
	}}
}

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(req *http.Request) (*http.Response, error) { return f(req) }

func TestRequestRunner_ProviderSessionDefaultsToEnabledAndCanBeDisabled(t *testing.T) {
	stateful := NewRequestRunner(RequestRunnerOptions{})
	if !stateful.sessionEnabled || stateful.jar == nil {
		t.Fatal("default request runner should have a provider cookie session")
	}
	operation := stateful.NewSessionRunner()
	if operation.jar != stateful.jar {
		t.Fatal("stateful operation runner should share the provider cookie session")
	}

	disabled := false
	stateless := NewRequestRunner(RequestRunnerOptions{SessionEnabled: &disabled})
	if stateless.sessionEnabled || stateless.jar != nil || stateless.NewSessionRunner().jar != nil {
		t.Fatal("explicitly stateless request runner should not create a cookie session")
	}
}

func TestRequestRunner_CaptchaSessionWaitHonorsCancellation(t *testing.T) {
	runner := NewRequestRunner(RequestRunnerOptions{Captcha: &CaptchaSpec{}})
	unlock, err := runner.lockCaptchaSession(context.Background())
	if err != nil {
		t.Fatalf("first lockCaptchaSession() error = %v", err)
	}
	defer unlock()

	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := runner.lockCaptchaSession(ctx); err == nil || !errors.Is(err, context.Canceled) {
		t.Fatalf("second lockCaptchaSession() error = %v, want context.Canceled", err)
	}
}

func TestExpandRequestURL_SearchAndConsoleEncoding(t *testing.T) {
	t.Run("encodes query, page, and console without altering host or scheme", func(t *testing.T) {
		got, err := ExpandRequestURL(
			"https://example.com",
			RequestTemplate{
				Method: "GET",
				Path:   "/roms/{{console}}/page/{{page}}",
				Query: map[string]string{
					"q":      "{{query}}",
					"page":   "{{page}}",
					"filter": "all",
				},
			},
			ScopeConsoleSearch,
			TemplateVars{
				Console: "game boy/advance?evil=1#frag",
				Query:   "Chrono Trigger & Friends",
				Page:    2,
			},
		)
		if err != nil {
			t.Fatalf("ExpandRequestURL() error = %v", err)
		}
		parsed, err := url.Parse(got)
		if err != nil {
			t.Fatalf("url.Parse(%q) error = %v", got, err)
		}
		if parsed.Scheme != "https" || parsed.Host != "example.com" || parsed.User != nil || parsed.Fragment != "" {
			t.Fatalf("unexpected URL components: %q", got)
		}
		if !strings.Contains(got, "/roms/game%20boy%2Fadvance%3Fevil=1%23frag/page/2?") {
			t.Fatalf("path segment was not properly escaped: %q", got)
		}
		if parsed.Query().Get("q") != "Chrono Trigger & Friends" || parsed.Query().Get("page") != "2" || parsed.Query().Get("filter") != "all" {
			t.Fatalf("unexpected query params: %v", parsed.Query())
		}
	})

	t.Run("prevents host, scheme, userinfo, and dot-segment injection in path", func(t *testing.T) {
		injections := []string{
			"@evil.com/pwn",
			"//evil.com/pwn",
			"https://evil.com/pwn",
			"..",
			".",
			"../admin?x=1#y",
		}
		for _, payload := range injections {
			got, err := ExpandRequestURL(
				"https://example.com",
				RequestTemplate{Path: "/search/{{query}}"},
				ScopeSearch,
				TemplateVars{Query: payload, Page: 1},
			)
			if err != nil {
				t.Fatalf("payload %q: unexpected error %v", payload, err)
			}
			parsed, err := url.Parse(got)
			if err != nil {
				t.Fatalf("payload %q: parse error %v", payload, err)
			}
			if parsed.Scheme != "https" || parsed.Host != "example.com" || parsed.User != nil || parsed.Fragment != "" || parsed.RawQuery != "" {
				t.Fatalf("payload %q escaped URL boundary: %q", payload, got)
			}
			if strings.HasSuffix(got, "/..") || strings.HasSuffix(got, "/.") {
				t.Fatalf("payload %q produced raw dot segment: %q", payload, got)
			}
		}
	})

	t.Run("rejects unknown placeholders, disallowed scope placeholders, and invalid page", func(t *testing.T) {
		cases := []struct {
			name  string
			tmpl  RequestTemplate
			scope TemplateScope
			vars  TemplateVars
		}{
			{
				name:  "unknown placeholder in path",
				tmpl:  RequestTemplate{Path: "/search/{{secret}}"},
				scope: ScopeSearch,
				vars:  TemplateVars{Query: "zelda", Page: 1},
			},
			{
				name:  "unknown placeholder in query",
				tmpl:  RequestTemplate{Path: "/search", Query: map[string]string{"k": "{{token}}"}},
				scope: ScopeSearch,
				vars:  TemplateVars{Query: "zelda", Page: 1},
			},
			{
				name:  "unclosed delimiter",
				tmpl:  RequestTemplate{Path: "/search/{{query"},
				scope: ScopeSearch,
				vars:  TemplateVars{Query: "zelda", Page: 1},
			},
			{
				name:  "stray closing delimiter",
				tmpl:  RequestTemplate{Path: "/search/query}}"},
				scope: ScopeSearch,
				vars:  TemplateVars{Query: "zelda", Page: 1},
			},
			{
				name:  "console placeholder disallowed in global search",
				tmpl:  RequestTemplate{Path: "/roms/{{console}}"},
				scope: ScopeSearch,
				vars:  TemplateVars{Query: "zelda", Page: 1, Console: "gba"},
			},
			{
				name:  "game_url disallowed in search",
				tmpl:  RequestTemplate{Path: "/search", Query: map[string]string{"u": "{{game_url}}"}},
				scope: ScopeSearch,
				vars:  TemplateVars{GameURL: "https://example.com/g/1"},
			},
			{
				name:  "non-positive page rejected",
				tmpl:  RequestTemplate{Path: "/search", Query: map[string]string{"page": "{{page}}"}},
				scope: ScopeSearch,
				vars:  TemplateVars{Query: "zelda", Page: 0},
			},
			{
				name:  "unsupported method rejected",
				tmpl:  RequestTemplate{Method: "PUT", Path: "/search"},
				scope: ScopeSearch,
				vars:  TemplateVars{Query: "zelda", Page: 1},
			},
		}

		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				_, err := ExpandRequestURL("https://example.com", tc.tmpl, tc.scope, tc.vars)
				var reqErr *RequestError
				if !errors.As(err, &reqErr) || reqErr.Category != ErrCategoryRequestBuild {
					t.Fatalf("expected request_build error, got %v", err)
				}
			})
		}
	})
}

func TestExpandRequestURL_DetailsAndConsolePath(t *testing.T) {
	t.Run("accepts valid game_url matching provider domain", func(t *testing.T) {
		got, err := ExpandRequestURL(
			"https://example.com",
			RequestTemplate{Method: "GET", URL: "{{game_url}}"},
			ScopeDetails,
			TemplateVars{GameURL: "https://example.com/roms/gba/golden-sun"},
		)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if got != "https://example.com/roms/gba/golden-sun" {
			t.Fatalf("got %q", got)
		}
	})

	t.Run("rejects game_url with wrong host, HTTP, userinfo, custom port, or wrong template", func(t *testing.T) {
		badURLs := []string{
			"https://evil.com/roms/gba/golden-sun",
			"https://example.com.evil.com/roms/gba/golden-sun",
			"http://example.com/roms/gba/golden-sun",
			"https://user:pass@example.com/roms/gba/golden-sun",
			"https://example.com:8443/roms/gba/golden-sun",
			"https://example.com/roms/gba/golden-sun#frag",
		}
		for _, u := range badURLs {
			_, err := ExpandRequestURL(
				"https://example.com",
				RequestTemplate{URL: "{{game_url}}"},
				ScopeDetails,
				TemplateVars{GameURL: u},
			)
			var reqErr *RequestError
			if !errors.As(err, &reqErr) || reqErr.Category != ErrCategoryUnsafeURL {
				t.Errorf("game_url %q: expected unsafe_url error, got %v", u, err)
			}
		}

		if _, err := ExpandRequestURL(
			"https://example.com",
			RequestTemplate{URL: "https://example.com/{{game_url}}"},
			ScopeDetails,
			TemplateVars{GameURL: "https://example.com/a"},
		); err == nil {
			t.Fatal("expected non-exact {{game_url}} details template to fail")
		}
	})

	t.Run("ExpandConsolePath expands only console placeholder", func(t *testing.T) {
		got, err := ExpandConsolePath("https://example.com", "/roms/{{console}}", "gba")
		if err != nil {
			t.Fatalf("ExpandConsolePath() error = %v", err)
		}
		if got != "https://example.com/roms/gba" {
			t.Fatalf("got %q, want https://example.com/roms/gba", got)
		}
		if _, err := ExpandConsolePath("https://example.com", "/roms/{{console}}/{{query}}", "gba"); err == nil {
			t.Fatal("expected {{query}} to be rejected in ExpandConsolePath")
		}
	})
}

func TestRequestRunner_SSRFAndHostAllowlist(t *testing.T) {
	t.Run("blocks private, loopback, link-local, metadata, and CGNAT IPs", func(t *testing.T) {
		blockedIPs := []string{
			"127.0.0.1", "10.0.0.1", "172.16.0.1", "192.168.1.1",
			"169.254.169.254", "100.64.0.1", "::1", "fc00::1", "fe80::1",
		}
		for _, ip := range blockedIPs {
			runner := NewRequestRunner(RequestRunnerOptions{
				Resolver:     staticResolver(map[string][]string{"example.com": {ip}}),
				AllowedHosts: []string{"example.com"},
				TransportFactory: func(_, _ string) http.RoundTripper {
					return roundTripFunc(func(_ *http.Request) (*http.Response, error) {
						t.Fatalf("transport must not be invoked for private IP %s", ip)
						return nil, nil
					})
				},
			})
			_, err := runner.DoGet(context.Background(), "https://example.com/search", nil)
			var reqErr *RequestError
			if !errors.As(err, &reqErr) || reqErr.Category != ErrCategoryUnsafeURL {
				t.Errorf("IP %s: expected unsafe_url error, got %v", ip, err)
			}
		}
	})

	t.Run("blocks disallowed host, suffix match, and unlisted subdomain", func(t *testing.T) {
		runner := NewRequestRunner(RequestRunnerOptions{
			Resolver:     staticResolver(nil),
			AllowedHosts: []string{"example.com"},
			TransportFactory: func(_, _ string) http.RoundTripper {
				return roundTripFunc(func(_ *http.Request) (*http.Response, error) {
					t.Fatal("transport should not be called for disallowed host")
					return nil, nil
				})
			},
		})
		for _, target := range []string{
			"https://evil.com/search",
			"https://example.com.evil.com/search",
			"https://sub.example.com/search",
		} {
			_, err := runner.DoGet(context.Background(), target, nil)
			var reqErr *RequestError
			if !errors.As(err, &reqErr) || reqErr.Category != ErrCategoryUnsafeURL {
				t.Errorf("target %q: expected unsafe_url error, got %v", target, err)
			}
		}
	})

	t.Run("blocks DNS rebinding on redirect hop", func(t *testing.T) {
		var lookups atomic.Int32
		runner := NewRequestRunner(RequestRunnerOptions{
			Resolver: testResolver{fn: func(_ context.Context, _ string) ([]string, error) {
				if lookups.Add(1) == 1 {
					return []string{"93.184.216.34"}, nil
				}
				return []string{"127.0.0.1"}, nil
			}},
			AllowedHosts: []string{"example.com"},
			TransportFactory: func(pinnedIP, _ string) http.RoundTripper {
				return roundTripFunc(func(_ *http.Request) (*http.Response, error) {
					if pinnedIP != "93.184.216.34" {
						t.Fatalf("unexpected pinned IP %s", pinnedIP)
					}
					return &http.Response{
						StatusCode: http.StatusFound,
						Header:     http.Header{"Location": []string{"https://example.com/rebound"}},
						Body:       io.NopCloser(strings.NewReader("")),
					}, nil
				})
			},
		})
		_, err := runner.DoGet(context.Background(), "https://example.com/start", nil)
		var reqErr *RequestError
		if !errors.As(err, &reqErr) || reqErr.Category != ErrCategoryUnsafeURL {
			t.Fatalf("expected unsafe_url on DNS rebinding redirect, got %v", err)
		}
	})
}

func TestRequestRunner_RedirectsAndHeaderStripping(t *testing.T) {
	t.Run("strips sensitive headers on cross-host redirect between allowed hosts", func(t *testing.T) {
		var secondReqHeaders http.Header
		runner := NewRequestRunner(RequestRunnerOptions{
			Resolver: staticResolver(map[string][]string{
				"example.com":        {"93.184.216.34"},
				"mirror.example.com": {"93.184.216.35"},
			}),
			AllowedHosts: []string{"example.com", "mirror.example.com"},
			Headers: map[string]string{
				"Accept":        "text/html",
				"Referer":       "https://example.com/home",
				"Authorization": "Bearer should-strip",
				"Cookie":        "session=should-strip",
			},
			TransportFactory: func(_, serverName string) http.RoundTripper {
				return roundTripFunc(func(req *http.Request) (*http.Response, error) {
					if serverName == "example.com" {
						return &http.Response{
							StatusCode: http.StatusFound,
							Header:     http.Header{"Location": []string{"https://mirror.example.com/page"}},
							Body:       io.NopCloser(strings.NewReader("")),
						}, nil
					}
					secondReqHeaders = req.Header.Clone()
					return &http.Response{
						StatusCode: http.StatusOK,
						Header:     http.Header{"Content-Type": []string{"text/html"}},
						Body:       io.NopCloser(strings.NewReader("<html>ok</html>")),
					}, nil
				})
			},
		})

		resp, err := runner.DoGet(context.Background(), "https://example.com/start", nil)
		if err != nil {
			t.Fatalf("DoGet() error = %v", err)
		}
		if resp.FinalURL != "https://mirror.example.com/page" || string(resp.Body) != "<html>ok</html>" {
			t.Fatalf("unexpected response: %+v", resp)
		}
		if secondReqHeaders.Get("Authorization") != "" || secondReqHeaders.Get("Cookie") != "" || secondReqHeaders.Get("Referer") != "" {
			t.Fatalf("sensitive headers leaked across hosts: %v", secondReqHeaders)
		}
		if secondReqHeaders.Get("Accept") != "text/html" {
			t.Fatalf("safe Accept header missing after redirect: %v", secondReqHeaders)
		}
	})

	t.Run("rejects redirect to disallowed host and redirect loops over maxRedirects", func(t *testing.T) {
		runner := NewRequestRunner(RequestRunnerOptions{
			Resolver:     staticResolver(nil),
			AllowedHosts: []string{"example.com"},
			TransportFactory: func(_, _ string) http.RoundTripper {
				return roundTripFunc(func(_ *http.Request) (*http.Response, error) {
					return &http.Response{
						StatusCode: http.StatusFound,
						Header:     http.Header{"Location": []string{"https://evil.com/escape"}},
						Body:       io.NopCloser(strings.NewReader("")),
					}, nil
				})
			},
		})
		_, err := runner.DoGet(context.Background(), "https://example.com/start", nil)
		var reqErr *RequestError
		if !errors.As(err, &reqErr) || reqErr.Category != ErrCategoryUnsafeURL {
			t.Fatalf("expected unsafe_url for disallowed redirect host, got %v", err)
		}

		loopRunner := NewRequestRunner(RequestRunnerOptions{
			Resolver:     staticResolver(nil),
			AllowedHosts: []string{"example.com"},
			MaxRedirects: 2,
			TransportFactory: func(_, _ string) http.RoundTripper {
				return roundTripFunc(func(_ *http.Request) (*http.Response, error) {
					return &http.Response{
						StatusCode: http.StatusFound,
						Header:     http.Header{"Location": []string{"https://example.com/loop"}},
						Body:       io.NopCloser(strings.NewReader("")),
					}, nil
				})
			},
		})
		_, err = loopRunner.DoGet(context.Background(), "https://example.com/loop", nil)
		if !errors.As(err, &reqErr) || reqErr.Category != ErrCategoryUpstreamStatus {
			t.Fatalf("expected upstream_status on redirect limit, got %v", err)
		}
	})
}

func TestRequestRunner_BodyLimitStatusTimeoutAndTLS(t *testing.T) {
	t.Run("enforces decompressed body size limit on plain and gzip responses", func(t *testing.T) {
		var gzBuf bytes.Buffer
		gz := gzip.NewWriter(&gzBuf)
		_, _ = gz.Write(bytes.Repeat([]byte("A"), 2048))
		_ = gz.Close()

		runner := NewRequestRunner(RequestRunnerOptions{
			Resolver:     staticResolver(nil),
			AllowedHosts: []string{"example.com"},
			MaxBodyBytes: 1024,
			TransportFactory: func(_, _ string) http.RoundTripper {
				return roundTripFunc(func(_ *http.Request) (*http.Response, error) {
					return &http.Response{
						StatusCode: http.StatusOK,
						Header:     http.Header{"Content-Encoding": []string{"gzip"}},
						Body:       io.NopCloser(bytes.NewReader(gzBuf.Bytes())),
					}, nil
				})
			},
		})
		_, err := runner.DoGet(context.Background(), "https://example.com/bomb", nil)
		var reqErr *RequestError
		if !errors.As(err, &reqErr) || reqErr.Category != ErrCategoryUpstreamNetwork {
			t.Fatalf("expected upstream_network for oversized decompressed body, got %v", err)
		}
	})

	t.Run("rejects non-2xx status with typed error", func(t *testing.T) {
		runner := NewRequestRunner(RequestRunnerOptions{
			Resolver:     staticResolver(nil),
			AllowedHosts: []string{"example.com"},
			TransportFactory: func(_, _ string) http.RoundTripper {
				return roundTripFunc(func(_ *http.Request) (*http.Response, error) {
					return &http.Response{
						StatusCode: http.StatusServiceUnavailable,
						Header:     http.Header{},
						Body:       io.NopCloser(strings.NewReader("busy")),
					}, nil
				})
			},
		})
		_, err := runner.DoGet(context.Background(), "https://example.com/search", nil)
		var reqErr *RequestError
		if !errors.As(err, &reqErr) || reqErr.Category != ErrCategoryUpstreamStatus || reqErr.Status != http.StatusServiceUnavailable {
			t.Fatalf("expected upstream_status 503, got %v", err)
		}
	})

	t.Run("respects context cancellation and timeout", func(t *testing.T) {
		ctx, cancel := context.WithCancel(context.Background())
		cancel()
		runner := NewRequestRunner(RequestRunnerOptions{
			Resolver:     staticResolver(nil),
			AllowedHosts: []string{"example.com"},
			TransportFactory: func(_, _ string) http.RoundTripper {
				return roundTripFunc(func(_ *http.Request) (*http.Response, error) {
					t.Fatal("should not call transport on canceled context")
					return nil, nil
				})
			},
		})
		_, err := runner.DoGet(ctx, "https://example.com/search", nil)
		var reqErr *RequestError
		if !errors.As(err, &reqErr) || reqErr.Category != ErrCategoryUpstreamNetwork {
			t.Fatalf("expected upstream_network on canceled ctx, got %v", err)
		}
	})

	t.Run("executes against local TLS httptest.Server via injectable pinned transport", func(t *testing.T) {
		srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			_, _ = w.Write([]byte("<h1>" + r.URL.Path + "</h1>"))
		}))
		defer srv.Close()

		baseTransport := srv.Client().Transport.(*http.Transport).Clone()
		baseTransport.TLSClientConfig = &tls.Config{
			RootCAs:            baseTransport.TLSClientConfig.RootCAs,
			InsecureSkipVerify: true, // local test server cert is issued for 127.0.0.1/example.com
		}
		srvAddr := srv.Listener.Addr().String()

		runner := NewRequestRunner(RequestRunnerOptions{
			Resolver:     staticResolver(map[string][]string{"example.com": {"93.184.216.34"}}),
			AllowedHosts: []string{"example.com"},
			Timeout:      5 * time.Second,
			TransportFactory: func(_, _ string) http.RoundTripper {
				tr := baseTransport.Clone()
				tr.DialContext = func(ctx context.Context, network, _ string) (net.Conn, error) {
					var d net.Dialer
					return d.DialContext(ctx, network, srvAddr)
				}
				return tr
			},
		})

		resp, err := runner.DoGet(context.Background(), "https://example.com/roms/gba", nil)
		if err != nil {
			t.Fatalf("TLS DoGet() error = %v", err)
		}
		if resp.StatusCode != http.StatusOK || string(resp.Body) != "<h1>/roms/gba</h1>" {
			t.Fatalf("unexpected TLS response: status=%d body=%q", resp.StatusCode, string(resp.Body))
		}
	})
}
