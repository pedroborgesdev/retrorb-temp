package domain

import (
	"io"
	"net/http"
	"time"
)

// ProviderDownload describes a resolved direct download target for a provider file.
type ProviderDownload struct {
	URL       string
	Filename  string
	MediaType *string
	Size      *string
	Method    string
	FormData  map[string]string
	Referer   string
}

// DownloadRetryPolicy describes host-scoped concurrency, cooldown, and error parsing rules.
type DownloadRetryPolicy struct {
	Attempts                  int
	BusyStatuses              []int
	MaxConnections            int
	FailFastRetryAfterSeconds int
	ErrorJSONPath             string
	BusyMessage               string
	IgnoreRetryAfter          bool
	RetryDelayMs              int
}

// DownloadProbePolicy controls pre-flight download availability probing in GameService.
type DownloadProbePolicy struct {
	MaxConcurrency int
	Delay          time.Duration
	Timeout        time.Duration
	Skip           bool
}

// ResolvedDownloadTarget carries all HTTP resolution details needed by download engines.
type ResolvedDownloadTarget struct {
	URL                       string
	Filename                  string
	Referer                   string
	Method                    string
	FormData                  map[string]string
	AllowedHosts              []string
	ChallengeHosts            []string
	ChallengeResolver         string
	RetryAttempts             int
	RetryBusyStatuses         []int
	MaxConnections            int
	FailFastRetryAfterSeconds int
	ErrorJSONPath             string
	BusyMessage               string
	IgnoreRetryAfter          bool
	RetryDelayMs              int
	MediaType                 *string
	Size                      *string
}

// PinnedStream wraps an opened remote response bound to a DNS-validated public IP.
type PinnedStream struct {
	Status  int
	Headers http.Header
	Body    io.ReadCloser
	URL     string
	Cookies []*http.Cookie
}

// DownloadStream combines the resolved metadata with the opened pinned HTTP stream.
type DownloadStream struct {
	Filename string
	Status   int
	Headers  http.Header
	Body     io.ReadCloser
}
