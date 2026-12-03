package declarative

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"retromancy/api/internal/infrastructure/session"
)

type captchaSolverFunc func(context.Context, string, session.TurnstileRequest) (*session.TurnstileResult, error)

func (f captchaSolverFunc) SolveTurnstile(ctx context.Context, key string, request session.TurnstileRequest) (*session.TurnstileResult, error) {
	return f(ctx, key, request)
}

func testCaptchaSpec() *CaptchaSpec {
	return &CaptchaSpec{
		Required:          true,
		Solver:            "2captcha",
		Type:              "turnstile",
		ChallengeStatuses: []int{http.StatusNotFound},
		PageURL:           "{{response_url}}",
		SiteKey: FieldSpec{
			Selector:  ".cf-turnstile[data-sitekey]",
			From:      "attribute",
			Attribute: "data-sitekey",
			Required:  true,
		},
		Action: "challenge",
		Submit: CaptchaSubmitSpec{
			Method: "POST",
			URL:    "{{request_url}}",
			Form: map[string]string{
				"cf-turnstile-response": "{{captcha_token}}",
			},
			Headers: map[string]string{"Referer": "{{response_url}}"},
		},
	}
}

func TestRequestRunner_ExecutesDeclarativeCaptchaFlow(t *testing.T) {
	var requests atomic.Int32
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, request *http.Request) {
		requests.Add(1)
		switch {
		case request.Method == http.MethodGet && request.URL.Path == "/game":
			if requests.Load() == 1 {
				http.SetCookie(w, &http.Cookie{Name: "counted", Value: "1", Path: "/", Secure: true})
				http.SetCookie(w, &http.Cookie{Name: "PHPSESSID", Value: "session", Path: "/", Secure: true})
				w.WriteHeader(http.StatusNotFound)
				_, _ = w.Write([]byte(`<form><div class="cf-turnstile" data-sitekey="site-key"></div></form>`))
				return
			}
			if !hasTestCookie(request, "counted", "1") || !hasTestCookie(request, "PHPSESSID", "session") {
				http.Error(w, "challenge cookies were lost on redirect", http.StatusBadRequest)
				return
			}
			_, _ = w.Write([]byte(`<html><h1>Game unlocked</h1></html>`))
		case request.Method == http.MethodPost && request.URL.Path == "/game":
			_ = request.ParseForm()
			if !hasTestCookie(request, "counted", "1") ||
				!hasTestCookie(request, "PHPSESSID", "session") ||
				request.Form.Get("cf-turnstile-response") != "solved-token" {
				http.Error(w, "bad challenge submission", http.StatusBadRequest)
				return
			}
			if request.Header.Get("Origin") != "https://example.com" {
				http.Error(w, "bad origin", http.StatusBadRequest)
				return
			}
			if request.Referer() != "https://example.com/game" {
				http.Error(w, "bad referer", http.StatusBadRequest)
				return
			}
			http.Redirect(w, request, "/game", http.StatusSeeOther)
		default:
			http.NotFound(w, request)
		}
	}))
	defer server.Close()

	runner := newLocalTLSRunner(t, server, []string{"example.com"}, nil)
	runner.baseURL = "https://example.com"
	runner.headers["User-Agent"] = "Provider-Browser/1.0"
	runner.captcha = testCaptchaSpec()
	runner.captcha.Action = ""
	runner.captcha.Submit.Headers["Origin"] = "{{base_url}}"
	runner.captchaSolver = captchaSolverFunc(func(_ context.Context, key string, request session.TurnstileRequest) (*session.TurnstileResult, error) {
		if key != "local-secret" || request.SiteKey != "site-key" || request.URL != "https://example.com/game" || request.Action != "" || request.UserAgent != "" {
			t.Fatalf("unexpected solver request: key=%q request=%+v", key, request)
		}
		return &session.TurnstileResult{Token: "  solved-token\r\n", CaptchaID: "task-1"}, nil
	})

	ctx := session.WithCaptchaAPIKey(context.Background(), "local-secret")
	response, err := runner.DoGet(ctx, "https://example.com/game", nil)
	if err != nil {
		t.Fatalf("DoGet() error = %v", err)
	}
	if requests.Load() != 3 || !strings.Contains(string(response.Body), "Game unlocked") {
		t.Fatalf("captcha flow did not return unlocked page: requests=%d body=%q", requests.Load(), response.Body)
	}
}

func TestRequestRunner_MapsOnlyExplicitCaptchaUserAgent(t *testing.T) {
	var solverCalls atomic.Int32
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusNotFound)
		_, _ = w.Write([]byte(`<div class="cf-turnstile" data-sitekey="site-key"></div>`))
	}))
	defer server.Close()

	runner := newLocalTLSRunner(t, server, []string{"example.com"}, nil)
	runner.captcha = testCaptchaSpec()
	runner.captcha.UserAgent = "Captcha-Browser/1.0 ({{response_url}})"
	runner.captchaSolver = captchaSolverFunc(func(_ context.Context, _ string, request session.TurnstileRequest) (*session.TurnstileResult, error) {
		solverCalls.Add(1)
		if request.UserAgent != "Captcha-Browser/1.0 (https://example.com/game)" {
			t.Fatalf("solver User-Agent = %q", request.UserAgent)
		}
		return &session.TurnstileResult{Token: "token"}, nil
	})

	ctx := session.WithCaptchaAPIKey(context.Background(), "local-secret")
	_, _ = runner.DoGet(ctx, "https://example.com/game", nil)
	if solverCalls.Load() != 1 {
		t.Fatalf("solver called %d time(s), want 1", solverCalls.Load())
	}
}

func hasTestCookie(request *http.Request, name, value string) bool {
	cookie, err := request.Cookie(name)
	return err == nil && cookie.Value == value
}

func TestRequestRunner_RejectsCaptchaProviderWithoutConfiguredKey(t *testing.T) {
	var requests atomic.Int32
	server := httptest.NewTLSServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { requests.Add(1) }))
	defer server.Close()

	runner := newLocalTLSRunner(t, server, []string{"example.com"}, nil)
	runner.captcha = testCaptchaSpec()
	_, err := runner.DoGet(context.Background(), "https://example.com/game", nil)
	if err == nil || !strings.Contains(err.Error(), ErrCategoryCaptchaConfiguration) {
		t.Fatalf("DoGet() error = %v, want captcha configuration error", err)
	}
	if requests.Load() != 0 {
		t.Fatalf("provider was contacted without a configured key: %d request(s)", requests.Load())
	}
}

func TestRequestRunner_DoesNotSolveUndeclaredCaptchaStatus(t *testing.T) {
	var solverCalls atomic.Int32
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusForbidden)
		_, _ = w.Write([]byte(`<div class="cf-turnstile" data-sitekey="site-key"></div>`))
	}))
	defer server.Close()

	runner := newLocalTLSRunner(t, server, []string{"example.com"}, nil)
	runner.captcha = testCaptchaSpec()
	runner.captchaSolver = captchaSolverFunc(func(context.Context, string, session.TurnstileRequest) (*session.TurnstileResult, error) {
		solverCalls.Add(1)
		return &session.TurnstileResult{Token: "unexpected"}, nil
	})

	ctx := session.WithCaptchaAPIKey(context.Background(), "local-secret")
	_, err := runner.DoGet(ctx, "https://example.com/game", nil)
	if err == nil || !strings.Contains(err.Error(), "upstream_status") || !strings.Contains(err.Error(), "HTTP 403") {
		t.Fatalf("DoGet() error = %v, want ordinary HTTP 403 upstream error", err)
	}
	if solverCalls.Load() != 0 {
		t.Fatalf("solver called %d time(s) for undeclared challenge status", solverCalls.Load())
	}
}

func TestValidateCaptchaChallengeStatuses(t *testing.T) {
	tests := []struct {
		name     string
		statuses []int
		wantErr  bool
	}{
		{name: "declared 404", statuses: []int{http.StatusNotFound}},
		{name: "multiple statuses", statuses: []int{http.StatusOK, http.StatusNotFound}},
		{name: "below HTTP range", statuses: []int{99}, wantErr: true},
		{name: "above HTTP range", statuses: []int{600}, wantErr: true},
		{name: "duplicate", statuses: []int{http.StatusNotFound, http.StatusNotFound}, wantErr: true},
		{name: "too many", statuses: []int{400, 401, 402, 403, 404, 405, 406, 407, 408}, wantErr: true},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			manifest := mustDecodeNormative(t)
			captcha := testCaptchaSpec()
			captcha.ChallengeStatuses = tc.statuses
			manifest.Captcha = captcha
			err := Validate(manifest)
			if tc.wantErr && (err == nil || !strings.Contains(err.Error(), "captcha.challenge_statuses")) {
				t.Fatalf("Validate() error = %v, want captcha.challenge_statuses error", err)
			}
			if !tc.wantErr && err != nil {
				t.Fatalf("Validate() error = %v", err)
			}
		})
	}
}
