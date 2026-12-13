package netsec

import (
	"context"
	"io"
	"net/http"
	"slices"
	"strings"
	"testing"

	"retrorb/api/internal/ports"
)

func TestPublicAddressesPrefersIPv4WithoutWeakeningValidation(t *testing.T) {
	for _, tc := range []struct {
		name    string
		input   []string
		want    []string
		wantErr bool
	}{
		{"dual stack", []string{"2606:4700:4700::1111", "93.184.216.34", "2606:4700:4700::1001", "93.184.216.35"}, []string{"93.184.216.34", "93.184.216.35", "2606:4700:4700::1111", "2606:4700:4700::1001"}, false},
		{"IPv6 only", []string{"2606:4700:4700::1111"}, []string{"2606:4700:4700::1111"}, false},
		{"private IPv6 alongside public IPv4", []string{"fc00::1", "93.184.216.34"}, nil, true},
		{"private IPv4 alongside public IPv6", []string{"2606:4700:4700::1111", "127.0.0.1"}, nil, true},
		{"invalid address alongside public IPv4", []string{"invalid", "93.184.216.34"}, nil, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			before := slices.Clone(tc.input)
			got, err := PublicAddresses(context.Background(), stubResolver{ips: map[string][]string{"cdn.example": tc.input}}, "cdn.example")
			if (err != nil) != tc.wantErr || !slices.Equal(got, tc.want) {
				t.Fatalf("PublicAddresses() = %v, %v; want %v, error=%v", got, err, tc.want, tc.wantErr)
			}
			if !slices.Equal(tc.input, before) {
				t.Fatal("resolver's address slice was mutated")
			}
		})
	}
}

func TestPinnedDownloaderUsesIPv4ForDualStackHost(t *testing.T) {
	resolver := stubResolver{ips: map[string][]string{"cdn.example": {"2606:4700:4700::1111", "93.184.216.34"}}}
	d := NewPinnedDownloaderWithTransport(resolver, func(ip, hostname string) http.RoundTripper {
		if ip != "93.184.216.34" || hostname != "cdn.example" {
			t.Fatalf("unexpected pinned destination: %s %s", ip, hostname)
		}
		return rtFunc(func(req *http.Request) (*http.Response, error) {
			return &http.Response{StatusCode: 200, Header: http.Header{"Content-Type": {"application/zip"}}, Body: io.NopCloser(strings.NewReader("PK"))}, nil
		})
	})
	body, status, _, err := d.OpenPinned(context.Background(), "https://cdn.example/file.zip", ports.OpenPinnedOptions{AllowedHosts: []string{"cdn.example"}})
	if err != nil {
		t.Fatal(err)
	}
	defer body.Close()
	if status != 200 {
		t.Fatalf("unexpected download status: %d", status)
	}
}
