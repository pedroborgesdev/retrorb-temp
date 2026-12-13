package domain

import (
	"io"
	"net/http"
	"time"
)

type ProviderDownload struct {
	URL       string
	Filename  string
	MediaType *string
	Size      *string
	Method    string
	FormData  map[string]string
	Referer   string
}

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

type DownloadProbePolicy struct {
	MaxConcurrency int
	Delay          time.Duration
	Timeout        time.Duration
	Skip           bool
}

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

type PinnedStream struct {
	Status  int
	Headers http.Header
	Body    io.ReadCloser
	URL     string
	Cookies []*http.Cookie
}

type DownloadStream struct {
	Filename string
	Status   int
	Headers  http.Header
	Body     io.ReadCloser
}
