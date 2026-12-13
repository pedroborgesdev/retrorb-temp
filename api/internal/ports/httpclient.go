package ports

import (
	"context"
	"io"
	"net/http"

	"retrorb/api/internal/domain"
)

// HTTPDoer abstracts *http.Client for testability and dependency injection.
type HTTPDoer interface {
	Do(req *http.Request) (*http.Response, error)
}

// IPResolver resolves hostnames to IP addresses, enabling deterministic SSRF tests.
type IPResolver interface {
	LookupIPAddr(ctx context.Context, host string) ([]string, error)
}

// DownloadOpener opens a DNS-pinned remote stream for a resolved download target.
type DownloadOpener interface {
	OpenPinned(ctx context.Context, targetURL string, opts OpenPinnedOptions) (io.ReadCloser, int, http.Header, error)
}

// DetailedDownloadOpener opens a DNS-pinned remote stream and returns redirect URL and session cookies.
type DetailedDownloadOpener interface {
	OpenPinnedDetailed(ctx context.Context, targetURL string, opts OpenPinnedOptions) (domain.PinnedStream, error)
}

// ConnectionResetter flushes pooled HTTP transports and cached DNS entries (e.g. after network switch/stall).
type ConnectionResetter interface {
	ResetConnections()
}

// OpenPinnedOptions configures a pinned HTTPS download request.
type OpenPinnedOptions struct {
	Referer                   string
	Method                    string
	FormData                  map[string]string
	RangeStart                *int64
	RangeEnd                  *int64
	IfRange                   string
	Cookies                   []*http.Cookie
	UserAgent                 string
	AllowedHosts              []string
	ChallengeHosts            []string
	ChallengeResolver         string
	FailFastRetryAfterSeconds int
	ErrorJSONPath             string
	BusyMessage               string
}
