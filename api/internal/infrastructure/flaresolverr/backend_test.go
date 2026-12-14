package flaresolverr

import (
	"context"
	"encoding/json"
	"net"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"
	"time"
)

type publicResolver struct{}

func TestRepeatedStopPreservesConfirmedCleanup(t *testing.T) {
	b := newManagedBackend(Options{})
	b.restartReady = true
	if err := b.Close(); err != nil {
		t.Fatal(err)
	}
	if !b.restartReady {
		t.Fatal("repeated stop discarded the confirmed cleanup state")
	}
}

func (publicResolver) LookupIPAddr(context.Context, string) ([]string, error) {
	return []string{"93.184.216.34"}, nil
}

func TestAPISessionLifecycleAndEmbeddedTurnstile(t *testing.T) {
	var commands []string
	attempts := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var in map[string]any
		_ = json.NewDecoder(r.Body).Decode(&in)
		cmd := in["cmd"].(string)
		commands = append(commands, cmd)
		if in["session"] != "retrorb-single-browser" {
			t.Error("unexpected session")
		}
		if cmd == "request.get" {
			attempts++
			body := `<title>Game</title><form id="dl-form"></form>`
			if attempts == 1 {
				body = `<form id="turnstile-form"><div class="cf-turnstile" data-sitekey="key"></div></form>`
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"status": "ok", "solution": map[string]any{"url": "https://example.com/game", "status": 200, "response": body, "userAgent": "Browser/1", "cookies": []map[string]any{{"name": "PHPSESSID", "value": "fresh", "domain": "example.com", "path": "/"}, {"name": "secret", "value": "bad", "domain": "other.com"}}}})
			return
		}
		if cmd == "sessions.create" && in["proxy"] == nil {
			t.Error("browser must use the controlled proxy")
		}
		_, _ = w.Write([]byte(`{"status":"ok"}`))
	}))
	defer srv.Close()
	b := newManagedBackend(Options{Resolver: publicResolver{}})
	b.endpoint = srv.URL
	var err error
	b.proxy, err = newBrowserProxy(publicResolver{})
	if err != nil {
		t.Fatal(err)
	}
	defer b.Close()
	s, err := b.Solve(context.Background(), "https://example.com/game")
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"sessions.create", "request.get", "request.get", "sessions.destroy"}
	if !reflect.DeepEqual(commands, want) {
		t.Fatal(commands)
	}
	if len(s.Cookies) != 1 || s.Cookies[0].Value != "fresh" || s.UserAgent != "Browser/1" {
		t.Fatalf("invalid session %+v", s)
	}
}
func TestUnconfirmedCleanupPoisonsBackend(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { http.Error(w, "timeout", 500) }))
	defer srv.Close()
	b := newManagedBackend(Options{Resolver: publicResolver{}})
	b.endpoint = srv.URL
	b.proxy, _ = newBrowserProxy(publicResolver{})
	if _, err := b.Solve(context.Background(), "https://example.com/game"); err == nil {
		t.Fatal("expected failure")
	}
	if err := b.Start(context.Background()); err == nil || !strings.Contains(err.Error(), "restart") {
		t.Fatal("must not launch a replacement browser while old job may be running", err)
	}
}

func TestCallPreservesBoundedFlareSolverrErrorMessage(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
		_, _ = w.Write([]byte(`{"status":"error","message":"Chrome failed to start\nmissing shared library"}`))
	}))
	defer srv.Close()
	b := newManagedBackend(Options{})
	b.endpoint = srv.URL
	_, err := b.call(context.Background(), map[string]string{"cmd": "request.get"})
	if err == nil || !strings.Contains(err.Error(), "Chrome failed to start missing shared library") {
		t.Fatalf("FlareSolverr diagnostic was lost: %v", err)
	}
}

func TestProcessReadinessFailureDoesNotRestart(t *testing.T) {
	b := newManagedBackend(Options{Binary: "/definitely-missing-flaresolverr", Address: "127.0.0.1:0", StartupTimeout: time.Second})
	if err := b.Start(context.Background()); err == nil {
		t.Fatal("missing binary accepted")
	}
	if b.cmd != nil || b.proxy != nil {
		t.Fatal("failed launch leaked managed resources")
	}
}

func TestReserveLoopbackPort_FallbackWhenDefaultPortBusy(t *testing.T) {
	occupied, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen occupied: %v", err)
	}
	defer occupied.Close()
	occupiedAddr := occupied.Addr().String()

	if _, _, err := reserveLoopbackPort(occupiedAddr, false); err == nil || !strings.Contains(err.Error(), "FlareSolverr port unavailable") {
		t.Fatalf("expected explicit busy port to fail, got %v", err)
	}

	host, freePort, err := reserveLoopbackPort(occupiedAddr, true)
	if err != nil {
		t.Fatalf("expected fallback to succeed, got %v", err)
	}
	if host != "127.0.0.1" || freePort == "" || net.JoinHostPort(host, freePort) == occupiedAddr {
		t.Fatalf("unexpected fallback result: host=%q port=%q (occupied=%q)", host, freePort, occupiedAddr)
	}
}
