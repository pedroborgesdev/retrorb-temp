package session

import (
	"context"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"
)

func TestSessionCache_ReusesCookiesAcrossRequests(t *testing.T) {
	var seenCookies []string
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if c, err := r.Cookie("PHPSESSID"); err == nil {
			seenCookies = append(seenCookies, c.Value)
		} else {
			seenCookies = append(seenCookies, "")
			http.SetCookie(w, &http.Cookie{
				Name:  "PHPSESSID",
				Value: "cached-sess-123",
				Path:  "/",
			})
		}
		_, _ = w.Write([]byte("ok"))
	}))
	defer srv.Close()

	cache := NewSessionCache(10 * time.Minute)
	c1, err := cache.GetOrCreate("vimm", Config{})
	if err != nil {
		t.Fatalf("first GetOrCreate failed: %v", err)
	}
	c1.client.Transport = srv.Client().Transport

	if _, err := c1.Get(context.Background(), srv.URL+"/step1"); err != nil {
		t.Fatalf("first GET failed: %v", err)
	}

	c2, err := cache.GetOrCreate("vimm", Config{})
	if err != nil {
		t.Fatalf("second GetOrCreate failed: %v", err)
	}
	if c2 != c1 {
		t.Fatal("expected GetOrCreate to return the same cached SessionClient instance")
	}

	if _, err := c2.Get(context.Background(), srv.URL+"/step2"); err != nil {
		t.Fatalf("second GET failed: %v", err)
	}

	if len(seenCookies) != 2 || seenCookies[0] != "" || seenCookies[1] != "cached-sess-123" {
		t.Fatalf("expected second request to reuse cookie from first request, got %v", seenCookies)
	}
}

func TestSessionCache_ExpirationAndInvalidate(t *testing.T) {
	now := time.Unix(1_700_000_000, 0)
	cache := NewSessionCache(5 * time.Minute)
	cache.now = func() time.Time { return now }

	first, err := cache.GetOrCreate("vimm", Config{})
	if err != nil {
		t.Fatalf("initial GetOrCreate failed: %v", err)
	}

	now = now.Add(4 * time.Minute)
	stillValid, err := cache.GetOrCreate("vimm", Config{})
	if err != nil || stillValid != first {
		t.Fatalf("expected session to still be cached before TTL, err=%v", err)
	}

	now = now.Add(2 * time.Minute)
	afterExpiry, err := cache.GetOrCreate("vimm", Config{})
	if err != nil || afterExpiry == first {
		t.Fatalf("expected fresh SessionClient after TTL expiry, err=%v", err)
	}

	cache.Invalidate("vimm")
	afterInvalidate, err := cache.GetOrCreate("vimm", Config{})
	if err != nil || afterInvalidate == afterExpiry {
		t.Fatalf("expected fresh SessionClient after Invalidate, err=%v", err)
	}
}

func TestSessionCache_ConcurrentGetOrCreateReturnsSingleInstance(t *testing.T) {
	cache := NewSessionCache(5 * time.Minute)
	const workers = 12
	results := make([]*SessionClient, workers)
	var wg sync.WaitGroup
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			c, err := cache.GetOrCreate("vimm", Config{})
			if err != nil {
				t.Errorf("worker %d GetOrCreate failed: %v", idx, err)
				return
			}
			results[idx] = c
		}(i)
	}
	wg.Wait()

	for i := 1; i < workers; i++ {
		if results[i] != results[0] {
			t.Fatalf("expected worker %d to receive identical cached SessionClient", i)
		}
	}
}
