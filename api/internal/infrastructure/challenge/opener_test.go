package challenge

import (
	"context"
	"io"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"

	"retrorb/api/internal/domain"
	"retrorb/api/internal/infrastructure/netsec"
	"retrorb/api/internal/infrastructure/session"
	"retrorb/api/internal/ports"
)

type fakeBase struct {
	called atomic.Int32
}

func (f *fakeBase) OpenPinnedDetailed(_ context.Context, _ string, opts ports.OpenPinnedOptions) (domain.PinnedStream, error) {
	f.called.Add(1)
	for _, cookie := range opts.Cookies {
		if cookie.Name == "cf_clearance" && cookie.Value == "clearance-value" && opts.UserAgent == "Browser/1.0" {
			return domain.PinnedStream{Status: http.StatusPartialContent, Body: io.NopCloser(strings.NewReader("ok"))}, nil
		}
	}
	return domain.PinnedStream{}, domain.BadGateway("challenge", &netsec.RemoteHTTPStatusError{StatusCode: 403, CloudflareChallenge: true})
}

func (f *fakeBase) OpenPinned(ctx context.Context, target string, opts ports.OpenPinnedOptions) (io.ReadCloser, int, http.Header, error) {
	stream, err := f.OpenPinnedDetailed(ctx, target, opts)
	return stream.Body, stream.Status, stream.Headers, err
}

type resolverFunc func(context.Context, string, string) (Clearance, error)

func (f resolverFunc) Resolve(ctx context.Context, target, key string) (Clearance, error) {
	return f(ctx, target, key)
}

func TestOpenerResolvesDeclaredChallengeOnceAndReusesClearance(t *testing.T) {
	base := &fakeBase{}
	var solves atomic.Int32
	resolver := resolverFunc(func(_ context.Context, target, key string) (Clearance, error) {
		if target != "https://sto2.romsforever.co/file.zip" || key != "test-key" {
			t.Fatalf("unexpected solve target or credential")
		}
		solves.Add(1)
		return Clearance{Cookie: "clearance-value", UserAgent: "Browser/1.0"}, nil
	})
	opener := NewOpener(base, resolver)
	ctx := session.WithCaptchaAPIKey(context.Background(), "test-key")
	opts := ports.OpenPinnedOptions{ChallengeResolver: "browser_2captcha", ChallengeHosts: []string{"sto2.romsforever.co"}}
	for range 2 {
		stream, err := opener.OpenPinnedDetailed(ctx, "https://sto2.romsforever.co/file.zip", opts)
		if err != nil || stream.Status != http.StatusPartialContent {
			t.Fatalf("resolved stream = %+v, %v", stream, err)
		}
		if !containsClearance(stream.Cookies) {
			t.Fatal("resolved stream did not retain the clearance cookie")
		}
		_ = stream.Body.Close()
	}
	if solves.Load() != 1 {
		t.Fatalf("expected one paid solve, got %d", solves.Load())
	}
}

func TestOpenerDoesNotSolveWithoutKeyOrDeclaredHost(t *testing.T) {
	base := &fakeBase{}
	var solves atomic.Int32
	opener := NewOpener(base, resolverFunc(func(context.Context, string, string) (Clearance, error) {
		solves.Add(1)
		return Clearance{Cookie: "clearance-value", UserAgent: "Browser/1.0"}, nil
	}))
	url := "https://sto2.romsforever.co/file.zip"
	for _, opts := range []ports.OpenPinnedOptions{
		{ChallengeResolver: "browser_2captcha", ChallengeHosts: []string{"sto2.romsforever.co"}},
		{ChallengeResolver: "browser_2captcha", ChallengeHosts: []string{"other.example.com"}},
		{ChallengeHosts: []string{"sto2.romsforever.co"}},
	} {
		if _, err := opener.OpenPinnedDetailed(context.Background(), url, opts); err == nil {
			t.Fatal("expected unhandled challenge")
		}
	}
	if solves.Load() != 0 {
		t.Fatal("unexpected paid solve")
	}
}

type rejectingBase struct{ fakeBase }

func (f *rejectingBase) OpenPinnedDetailed(_ context.Context, _ string, _ ports.OpenPinnedOptions) (domain.PinnedStream, error) {
	f.called.Add(1)
	return domain.PinnedStream{}, &netsec.RemoteHTTPStatusError{StatusCode: 403, CloudflareChallenge: true}
}

func TestOpenerDoesNotPayAgainImmediatelyAfterRejectedClearance(t *testing.T) {
	base := &rejectingBase{}
	var solves atomic.Int32
	opener := NewOpener(base, resolverFunc(func(context.Context, string, string) (Clearance, error) {
		solves.Add(1)
		return Clearance{Cookie: "clearance-value", UserAgent: "Browser/1.0"}, nil
	}))
	ctx := session.WithCaptchaAPIKey(context.Background(), "test-key")
	opts := ports.OpenPinnedOptions{ChallengeResolver: "browser_2captcha", ChallengeHosts: []string{"sto2.romsforever.co"}}
	for range 2 {
		if _, err := opener.OpenPinnedDetailed(ctx, "https://sto2.romsforever.co/file.zip", opts); err == nil {
			t.Fatal("expected rejected challenge")
		}
	}
	if got := solves.Load(); got != 1 {
		t.Fatalf("expected one paid solve during cooldown, got %d", got)
	}
}

type browserSolverFunc func(context.Context, string) (ports.BrowserSession, error)

func (f browserSolverFunc) Solve(ctx context.Context, u string) (ports.BrowserSession, error) {
	return f(ctx, u)
}
func TestFlareFileChallengeDoesNotRequireKeyOrNavigateToAttachment(t *testing.T) {
	base := &fakeBase{}
	var calls atomic.Int32
	opener := NewOpener(base, nil).WithFlareSolverr(browserSolverFunc(func(_ context.Context, u string) (ports.BrowserSession, error) {
		calls.Add(1)
		if u != "https://sto2.romsforever.co/" {
			t.Fatal("browser should not download signed attachment", u)
		}
		return ports.BrowserSession{URL: u, UserAgent: "Browser/1.0", Cookies: []*http.Cookie{{Name: "cf_clearance", Value: "clearance-value"}}}, nil
	}))
	for range 2 {
		stream, err := opener.OpenPinnedDetailed(context.Background(), "https://sto2.romsforever.co/file.zip?token=secret", ports.OpenPinnedOptions{ChallengeResolver: "flaresolverr", ChallengeHosts: []string{"sto2.romsforever.co"}})
		if err != nil {
			t.Fatal(err)
		}
		stream.Body.Close()
	}
	if calls.Load() != 1 {
		t.Fatal("clearance not cached")
	}
	// The paid provider must not borrow a local solver's cache and avoid its key requirement.
	if _, err := opener.OpenPinnedDetailed(context.Background(), "https://sto2.romsforever.co/file.zip", ports.OpenPinnedOptions{ChallengeResolver: "2captcha", ChallengeHosts: []string{"sto2.romsforever.co"}}); err == nil {
		t.Fatal("solver caches mixed")
	}
}
