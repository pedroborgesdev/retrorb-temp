package flaresolverr

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
)

type privateResolver struct{}

func (privateResolver) LookupIPAddr(context.Context, string) ([]string, error) {
	return []string{"127.0.0.1"}, nil
}
func TestProxyRejectsOtherHostsAndPrivateDNS(t *testing.T) {
	p, err := newBrowserProxy(privateResolver{})
	if err != nil {
		t.Fatal(err)
	}
	defer p.close()
	p.setHost("example.com")
	for _, tc := range []struct {
		method, host string
		status       int
	}{
		{"CONNECT", "example.com:443", 502}, {"CONNECT", "127.0.0.1:443", 403}, {"CONNECT", "ads.example.org:443", 403}, {"CONNECT", "example.com:80", 403}, {"GET", "example.com:443", 403},
	} {
		req := httptest.NewRequest(tc.method, "http://"+tc.host, nil)
		req.Host = tc.host
		rec := httptest.NewRecorder()
		p.ServeHTTP(rec, req)
		if rec.Code != tc.status {
			t.Errorf("%s %s: %d", tc.method, tc.host, rec.Code)
		}
	}
	p.setHost("")
	req := httptest.NewRequest(http.MethodConnect, "http://challenges.cloudflare.com:443", nil)
	req.Host = "challenges.cloudflare.com:443"
	rec := httptest.NewRecorder()
	p.ServeHTTP(rec, req)
	if rec.Code != 403 {
		t.Fatal("idle proxy must deny all browser traffic")
	}
}
