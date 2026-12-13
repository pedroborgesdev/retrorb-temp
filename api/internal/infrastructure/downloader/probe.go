package downloader

import (
	"context"
	"errors"
	"mime"
	"net/http"
	"regexp"
	"strconv"
	"strings"

	"retrorb/api/internal/domain"
	"retrorb/api/internal/infrastructure/netsec"
	"retrorb/api/internal/ports"
)

var contentRangeRe = regexp.MustCompile(`(?i)^bytes\s+(\d+)-(\d+)/(\d+)$`)

type probeResult struct {
	AcceptsRanges bool
	TotalBytes    int64
	ETag          string
	LastModified  string
	FinalURL      string
	Cookies       []*http.Cookie
	Filename      string
	OpenStream    *domain.PinnedStream
}

// parseContentRange parses a finite `bytes <start>-<end>/<total>` HTTP Content-Range header.
func parseContentRange(header string) (start, end, total int64, ok bool) {
	matches := contentRangeRe.FindStringSubmatch(strings.TrimSpace(header))
	if len(matches) != 4 {
		return 0, 0, 0, false
	}
	var err error
	if start, err = strconv.ParseInt(matches[1], 10, 64); err != nil {
		return 0, 0, 0, false
	}
	if end, err = strconv.ParseInt(matches[2], 10, 64); err != nil {
		return 0, 0, 0, false
	}
	if total, err = strconv.ParseInt(matches[3], 10, 64); err != nil {
		return 0, 0, 0, false
	}
	if start < 0 || end < start || total <= end {
		return 0, 0, 0, false
	}
	return start, end, total, true
}

func extractHeaderFilename(headers http.Header, fallback string) string {
	cd := strings.TrimSpace(headers.Get("Content-Disposition"))
	if cd == "" {
		return fallback
	}
	if _, params, err := mime.ParseMediaType(cd); err == nil {
		if raw := strings.TrimSpace(params["filename"]); raw != "" {
			return netsec.SanitizeFilename(&raw, fallback)
		}
	}
	return fallback
}

func parsePositiveContentLength(headers http.Header) int64 {
	raw := strings.TrimSpace(headers.Get("Content-Length"))
	if raw == "" {
		return 0
	}
	n, err := strconv.ParseInt(raw, 10, 64)
	if err != nil || n <= 0 {
		return 0
	}
	return n
}

func probeTarget(
	ctx context.Context,
	opener ports.DetailedDownloadOpener,
	target domain.ResolvedDownloadTarget,
) (probeResult, error) {
	method := strings.ToUpper(strings.TrimSpace(target.Method))
	if method == "" {
		method = http.MethodGet
	}
	baseFilename := netsec.SanitizeFilename(&target.Filename, "download.zip")

	// Non-GET targets (e.g. POST form submissions) cannot be safely double-invoked for probing,
	// so open them once and hand the active stream straight to the sequential writer.
	if method != http.MethodGet {
		stream, err := opener.OpenPinnedDetailed(ctx, target.URL, ports.OpenPinnedOptions{
			Referer:                   target.Referer,
			Method:                    method,
			FormData:                  target.FormData,
			UserAgent:                 netsec.BrowserUserAgent,
			AllowedHosts:              target.AllowedHosts,
			ChallengeHosts:            target.ChallengeHosts,
			ChallengeResolver:         target.ChallengeResolver,
			FailFastRetryAfterSeconds: target.FailFastRetryAfterSeconds,
			ErrorJSONPath:             target.ErrorJSONPath,
			BusyMessage:               target.BusyMessage,
		})
		if err != nil {
			return probeResult{}, err
		}
		return probeResult{
			AcceptsRanges: false,
			TotalBytes:    parsePositiveContentLength(stream.Headers),
			ETag:          strings.TrimSpace(stream.Headers.Get("ETag")),
			LastModified:  strings.TrimSpace(stream.Headers.Get("Last-Modified")),
			FinalURL:      stream.URL,
			Cookies:       stream.Cookies,
			Filename:      extractHeaderFilename(stream.Headers, baseFilename),
			OpenStream:    &stream,
		}, nil
	}

	var zero int64
	stream, err := opener.OpenPinnedDetailed(ctx, target.URL, ports.OpenPinnedOptions{
		Referer:                   target.Referer,
		Method:                    http.MethodGet,
		RangeStart:                &zero,
		RangeEnd:                  &zero,
		UserAgent:                 netsec.BrowserUserAgent,
		AllowedHosts:              target.AllowedHosts,
		ChallengeHosts:            target.ChallengeHosts,
		ChallengeResolver:         target.ChallengeResolver,
		FailFastRetryAfterSeconds: target.FailFastRetryAfterSeconds,
		ErrorJSONPath:             target.ErrorJSONPath,
		BusyMessage:               target.BusyMessage,
	})
	if err == nil {
		finalURL := stream.URL
		if finalURL == "" {
			finalURL = target.URL
		}
		filename := extractHeaderFilename(stream.Headers, baseFilename)
		etag := strings.TrimSpace(stream.Headers.Get("ETag"))
		lastMod := strings.TrimSpace(stream.Headers.Get("Last-Modified"))

		if stream.Status == http.StatusPartialContent {
			if start, end, total, ok := parseContentRange(stream.Headers.Get("Content-Range")); ok && start == 0 && end >= 0 && total > 0 {
				_ = stream.Body.Close()
				return probeResult{
					AcceptsRanges: true,
					TotalBytes:    total,
					ETag:          etag,
					LastModified:  lastMod,
					FinalURL:      finalURL,
					Cookies:       stream.Cookies,
					Filename:      filename,
				}, nil
			}
		}

		// Server ignored Range and replied 200 OK with the full body — keep the stream open so we avoid refetching.
		if stream.Status == http.StatusOK {
			return probeResult{
				AcceptsRanges: false,
				TotalBytes:    parsePositiveContentLength(stream.Headers),
				ETag:          etag,
				LastModified:  lastMod,
				FinalURL:      finalURL,
				Cookies:       stream.Cookies,
				Filename:      filename,
				OpenStream:    &stream,
			}, nil
		}

		_ = stream.Body.Close()
	}
	var statusErr *netsec.RemoteHTTPStatusError
	if errors.As(err, &statusErr) && (statusErr.StatusCode == http.StatusTooManyRequests || statusErr.StatusCode == http.StatusServiceUnavailable) {
		return probeResult{}, err
	}

	// Range probe was rejected (e.g. 416 on an empty/quirky host); retry with a plain GET stream.
	plainStream, plainErr := opener.OpenPinnedDetailed(ctx, target.URL, ports.OpenPinnedOptions{
		Referer:                   target.Referer,
		Method:                    http.MethodGet,
		UserAgent:                 netsec.BrowserUserAgent,
		AllowedHosts:              target.AllowedHosts,
		ChallengeHosts:            target.ChallengeHosts,
		ChallengeResolver:         target.ChallengeResolver,
		FailFastRetryAfterSeconds: target.FailFastRetryAfterSeconds,
		ErrorJSONPath:             target.ErrorJSONPath,
		BusyMessage:               target.BusyMessage,
	})
	if plainErr != nil {
		if err != nil {
			return probeResult{}, err
		}
		return probeResult{}, plainErr
	}
	finalURL := plainStream.URL
	if finalURL == "" {
		finalURL = target.URL
	}
	return probeResult{
		AcceptsRanges: false,
		TotalBytes:    parsePositiveContentLength(plainStream.Headers),
		ETag:          strings.TrimSpace(plainStream.Headers.Get("ETag")),
		LastModified:  strings.TrimSpace(plainStream.Headers.Get("Last-Modified")),
		FinalURL:      finalURL,
		Cookies:       plainStream.Cookies,
		Filename:      extractHeaderFilename(plainStream.Headers, baseFilename),
		OpenStream:    &plainStream,
	}, nil
}
