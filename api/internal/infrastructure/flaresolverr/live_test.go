package flaresolverr

import (
	"context"
	"io"
	"net/http"
	"net/http/cookiejar"
	"net/url"
	"os"
	"strings"
	"testing"
	"time"
)

// Explicit opt-in: ordinary tests never launch Chromium or contact ROM sites.
func TestLiveFork(t *testing.T) {
	binary := os.Getenv("RETRORB_LIVE_FLARESOLVERR")
	if binary == "" {
		t.Skip("set RETRORB_LIVE_FLARESOLVERR to the fork binary for live verification")
	}
	s := New(Options{Binary: binary, Address: "127.0.0.1:0"})
	defer s.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 6*time.Minute)
	defer cancel()
	for _, target := range []string{"https://vimm.net/vault/97893", "https://romspure.cc/download/pokemon-x-142162-34450/1", "https://sto2.romsforever.co/"} {
		solved, err := s.Solve(ctx, target)
		if err != nil {
			t.Fatal(target, err)
		}
		if len(solved.Cookies) == 0 {
			t.Fatal("no browser session cookies", target)
		}
		jar, _ := cookiejar.New(nil)
		u, _ := url.Parse(target)
		jar.SetCookies(u, solved.Cookies)
		req, _ := http.NewRequestWithContext(ctx, "GET", target, nil)
		req.Header.Set("User-Agent", solved.UserAgent)
		c := &http.Client{Jar: jar, Timeout: 45 * time.Second}
		res, err := c.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		body, _ := io.ReadAll(io.LimitReader(res.Body, 8<<20))
		res.Body.Close()
		if res.Header.Get("Cf-Mitigated") == "challenge" || challenged(string(body)) {
			t.Fatal("session was rejected", target, res.StatusCode)
		}
		if strings.Contains(target, "vimm.net") && !strings.Contains(string(body), `id="dl-form"`) {
			t.Fatal("Vimm did not return the game form", res.StatusCode)
		}
		t.Logf("%s: native HTTP %d, browser cookies accepted", u.Host, res.StatusCode)
	}
}
