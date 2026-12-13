package ports

import (
	"context"
	"io"
	"net/http"

	"retrorb/api/internal/domain"
)

type HTTPDoer interface {
	Do(req *http.Request) (*http.Response, error)
}

type IPResolver interface {
	LookupIPAddr(ctx context.Context, host string) ([]string, error)
}

type DownloadOpener interface {
	OpenPinned(ctx context.Context, targetURL string, opts OpenPinnedOptions) (io.ReadCloser, int, http.Header, error)
}

type DetailedDownloadOpener interface {
	OpenPinnedDetailed(ctx context.Context, targetURL string, opts OpenPinnedOptions) (domain.PinnedStream, error)
}

type ConnectionResetter interface {
	ResetConnections()
}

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
