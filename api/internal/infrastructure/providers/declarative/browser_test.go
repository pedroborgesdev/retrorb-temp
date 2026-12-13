package declarative

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/url"
	"retrorb/api/internal/ports"
	"strings"
	"sync/atomic"
	"testing"
)

type browserSolverFunc func(context.Context, string) (ports.BrowserSession, error)

func (f browserSolverFunc) Solve(ctx context.Context, u string) (ports.BrowserSession, error) {
	return f(ctx, u)
}
func TestBrowserSolverRetriesOriginalPOSTWithCookiesAndUserAgent(t *testing.T) {
	var requests, solves atomic.Int32
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		if !hasTestCookie(r, "cf_clearance", "solved") {
			w.Header().Set("Cf-Mitigated", "challenge")
			w.WriteHeader(403)
			_, _ = w.Write([]byte(`<title>Just a moment...</title>`))
			return
		}
		_ = r.ParseForm()
		if r.Method != "POST" || r.Form.Get("action") != "app_get_download_link" || r.Header.Get("Origin") != "https://example.com" || r.UserAgent() != "Solved/1" {
			t.Errorf("request lost method, form, headers or user agent: %s %v %v", r.Method, r.Form, r.Header)
		}
		_, _ = w.Write([]byte(`{"success":true}`))
	}))
	defer server.Close()
	r := newLocalTLSRunner(t, server, []string{"example.com"}, nil)
	r.captcha = &CaptchaSpec{Required: true, Solver: "flaresolverr", Type: "cloudflare", ChallengeStatuses: []int{403}}
	r.runtime.FlareSolverr = browserSolverFunc(func(_ context.Context, u string) (ports.BrowserSession, error) {
		solves.Add(1)
		if u != "https://example.com/ajax" {
			t.Error(u)
		}
		return ports.BrowserSession{URL: u, UserAgent: "Solved/1", Cookies: []*http.Cookie{{Name: "cf_clearance", Value: "solved", Path: "/", Secure: true}}}, nil
	})
	for range 2 {
		response, err := r.NewSessionRunner().DoPostForm(context.Background(), "https://example.com/ajax", url.Values{"action": {"app_get_download_link"}}, map[string]string{"Origin": "https://example.com"})
		if err != nil || !strings.Contains(string(response.Body), "success") {
			t.Fatalf("response=%s err=%v", response.Body, err)
		}
	}
	if solves.Load() != 1 || requests.Load() != 3 {
		t.Fatal("cookies did not persist across operations", solves.Load(), requests.Load())
	}
}
func TestBrowserManifestValidationAndRuntimeInjection(t *testing.T) {
	manifest := loadRealManifestByID(t, "vimm_flaresolverr")
	solver := browserSolverFunc(func(context.Context, string) (ports.BrowserSession, error) { return ports.BrowserSession{}, nil })
	set, err := BuildSet([]Manifest{manifest}, nil, RuntimeOptions{FlareSolverr: solver})
	if err != nil {
		t.Fatal(err)
	}
	p := set.Providers[0].(*Provider)
	if p.runner.runtime.FlareSolverr == nil || set.Definitions[0].Captcha.Solver != "flaresolverr" {
		t.Fatal("shared adapter or discovery metadata missing")
	}
	if err = p.runner.requireCaptchaCredential(context.Background()); err != nil {
		t.Fatal("local solver requested paid credential", err)
	}
	manifest.Captcha.Solver = "unrecognized"
	if Validate(manifest) == nil {
		t.Fatal("unknown solver accepted")
	}
	manifest.Captcha.Solver = "flaresolverr"
	manifest.Captcha.Submit.Method = "POST"
	if Validate(manifest) == nil {
		t.Fatal("token fields accepted for browser solver")
	}
	manifest.Captcha.Submit = CaptchaSubmitSpec{}
	off := false
	manifest.Provider.Session = &off
	if Validate(manifest) == nil {
		t.Fatal("stateless browser provider accepted")
	}
}
func TestBrowserSolverDoesNotTreatOrdinary404AsCaptcha(t *testing.T) {
	c := &CaptchaSpec{Solver: "flaresolverr", Type: "turnstile", ChallengeStatuses: []int{404}}
	if browserChallenge(Response{StatusCode: 404, Body: []byte(`<title>Not found</title>`)}, c) {
		t.Fatal("ordinary 404 must not trigger a browser")
	}
	if !browserChallenge(Response{StatusCode: 404, Body: []byte(`<form id="turnstile-form"></form>`)}, c) {
		t.Fatal("Vimm challenge was missed")
	}
}
