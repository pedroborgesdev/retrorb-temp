package application

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"time"

	"retrorb/api/internal/domain"
	"retrorb/api/internal/infrastructure/htmlutil"
	"retrorb/api/internal/infrastructure/netsec"
	"retrorb/api/internal/ports"
)

// DownloadService resolves file download targets and opens safe pinned streams.
type DownloadService struct {
	registry ports.ProviderRegistry
	opener   ports.DownloadOpener
}

// NewDownloadService constructs a DownloadService with injected registry and downloader.
func NewDownloadService(registry ports.ProviderRegistry, opener ports.DownloadOpener) *DownloadService {
	return &DownloadService{
		registry: registry,
		opener:   opener,
	}
}

// ResolveTarget validates parameters, resolves the provider download URL/method, and returns HTTP metadata for download engines.
func (s *DownloadService) ResolveTarget(
	ctx context.Context,
	source, gameURL string,
	fileIndex int,
	expectedFilename *string,
) (domain.ResolvedDownloadTarget, error) {
	prov, ok := s.registry.Get(source)
	if !ok {
		return domain.ResolvedDownloadTarget{}, domain.BadRequest("Invalid source.")
	}
	if !htmlutil.ValidateGameURL(gameURL, prov.Domain()) {
		return domain.ResolvedDownloadTarget{}, domain.BadRequest("Invalid URL for this source.")
	}
	if fileIndex < 0 {
		return domain.ResolvedDownloadTarget{}, domain.BadRequest("Invalid file.")
	}

	selected, err := s.selectProviderDownload(ctx, prov, gameURL, fileIndex, expectedFilename)
	if err != nil {
		var appErr *domain.AppError
		if errors.As(err, &appErr) {
			return domain.ResolvedDownloadTarget{}, err
		}
		return domain.ResolvedDownloadTarget{}, domain.BadGateway(
			fmt.Sprintf("Could not prepare this download from %s.", prov.Label()),
			err,
		)
	}

	referer := selected.Referer
	if referer == "" {
		referer = gameURL
	}
	var allowedHosts []string
	if policy, ok := prov.(ports.DownloadHostPolicyProvider); ok {
		allowedHosts = policy.AllowedDownloadHosts()
	}
	var challengeHosts []string
	if policy, ok := prov.(ports.DownloadChallengePolicyProvider); ok {
		challengeHosts = policy.DownloadChallengeHosts()
	}
	challengeResolver := ""
	if policy, ok := prov.(ports.DownloadChallengeResolverProvider); ok {
		challengeResolver = policy.DownloadChallengeResolver()
	}
	var retryPolicy domain.DownloadRetryPolicy
	if parsed, parseErr := url.Parse(selected.URL); parseErr == nil {
		if detailsProv, ok := prov.(ports.DownloadRetryDetailsProvider); ok {
			if pol, matched := detailsProv.DownloadRetryPolicy(parsed.Hostname()); matched {
				retryPolicy = pol
			}
		} else if policy, ok := prov.(ports.DownloadRetryPolicyProvider); ok {
			retryPolicy.Attempts = policy.DownloadRetryAttempts(parsed.Hostname())
		}
	}

	return domain.ResolvedDownloadTarget{
		URL:                       selected.URL,
		Filename:                  selected.Filename,
		Referer:                   referer,
		Method:                    selected.Method,
		FormData:                  selected.FormData,
		AllowedHosts:              allowedHosts,
		ChallengeHosts:            challengeHosts,
		ChallengeResolver:         challengeResolver,
		RetryAttempts:             retryPolicy.Attempts,
		RetryBusyStatuses:         append([]int(nil), retryPolicy.BusyStatuses...),
		MaxConnections:            retryPolicy.MaxConnections,
		FailFastRetryAfterSeconds: retryPolicy.FailFastRetryAfterSeconds,
		ErrorJSONPath:             retryPolicy.ErrorJSONPath,
		BusyMessage:               retryPolicy.BusyMessage,
		IgnoreRetryAfter:          retryPolicy.IgnoreRetryAfter,
		RetryDelayMs:              retryPolicy.RetryDelayMs,
		MediaType:                 selected.MediaType,
		Size:                      selected.Size,
	}, nil
}

// OpenDownload validates parameters, resolves the provider file, and opens a DNS-pinned remote stream.
func (s *DownloadService) OpenDownload(
	ctx context.Context,
	source, gameURL string,
	fileIndex int,
	expectedFilename *string,
	rangeHeader string,
) (domain.DownloadStream, error) {
	rangeStart, err := netsec.ParseRangeStart(rangeHeader)
	if err != nil {
		return domain.DownloadStream{}, err
	}

	target, err := s.ResolveTarget(ctx, source, gameURL, fileIndex, expectedFilename)
	if err != nil {
		return domain.DownloadStream{}, err
	}

	body, status, headers, err := openPinnedWithBusyRetry(ctx, s.opener, target, ports.OpenPinnedOptions{
		Referer:                   target.Referer,
		Method:                    target.Method,
		FormData:                  target.FormData,
		RangeStart:                rangeStart,
		UserAgent:                 netsec.BrowserUserAgent,
		AllowedHosts:              target.AllowedHosts,
		ChallengeHosts:            target.ChallengeHosts,
		ChallengeResolver:         target.ChallengeResolver,
		FailFastRetryAfterSeconds: target.FailFastRetryAfterSeconds,
		ErrorJSONPath:             target.ErrorJSONPath,
		BusyMessage:               target.BusyMessage,
	})
	if err != nil {
		prov, _ := s.registry.Get(source)
		label := source
		if prov != nil {
			label = prov.Label()
		}
		var appErr *domain.AppError
		if errors.As(err, &appErr) {
			return domain.DownloadStream{}, err
		}
		return domain.DownloadStream{}, domain.BadGateway(
			fmt.Sprintf("Could not prepare this download from %s.", label),
			err,
		)
	}

	return domain.DownloadStream{
		Filename: target.Filename,
		Status:   status,
		Headers:  headers,
		Body:     body,
	}, nil
}

func (s *DownloadService) selectProviderDownload(
	ctx context.Context,
	prov ports.Provider,
	gameURL string,
	fileIndex int,
	expectedFilename *string,
) (domain.ProviderDownload, error) {
	if custom, ok := prov.(ports.CustomDownloadResolver); ok {
		return custom.ResolveDownload(ctx, gameURL, fileIndex, expectedFilename)
	}

	details, err := prov.Details(ctx, gameURL)
	if err != nil {
		return domain.ProviderDownload{}, err
	}
	if fileIndex < 0 || fileIndex >= len(details.Downloads) {
		return domain.ProviderDownload{}, domain.NotFound("File unavailable.")
	}
	raw := details.Downloads[fileIndex]
	if raw.DownloadURL == nil {
		return domain.ProviderDownload{}, domain.NotFound("File unavailable.")
	}
	normalizedURL, err := netsec.NormalizeDownloadURL(*raw.DownloadURL)
	if err != nil {
		return domain.ProviderDownload{}, err
	}
	rawFilename := netsec.SanitizeFilename(raw.Filename, "download.zip")
	filename := netsec.ResolveDownloadFilename(raw.Filename, &normalizedURL)
	if expectedFilename != nil {
		expectedClean := netsec.SanitizeFilename(expectedFilename, "download.zip")
		if expectedClean != filename && expectedClean != rawFilename {
			return domain.ProviderDownload{}, domain.Conflict("The file list has changed. Reload the game page.")
		}
	}

	return domain.ProviderDownload{
		URL:       normalizedURL,
		Filename:  filename,
		MediaType: raw.Type,
		Size:      raw.Size,
		Method:    "GET",
	}, nil
}

func openPinnedWithBusyRetry(
	ctx context.Context,
	opener ports.DownloadOpener,
	target domain.ResolvedDownloadTarget,
	opts ports.OpenPinnedOptions,
) (io.ReadCloser, int, http.Header, error) {
	maxRetries := target.RetryAttempts
	for attempt := 0; ; attempt++ {
		body, status, headers, err := opener.OpenPinned(ctx, target.URL, opts)
		if err == nil || maxRetries <= 0 || attempt >= maxRetries || ctx.Err() != nil {
			return body, status, headers, err
		}
		var statusErr *netsec.RemoteHTTPStatusError
		if !errors.As(err, &statusErr) || !matchesTargetBusyStatus(statusErr.StatusCode, target.RetryBusyStatuses) {
			return nil, 0, nil, err
		}
		if !target.IgnoreRetryAfter {
			failFastThreshold := time.Duration(target.FailFastRetryAfterSeconds) * time.Second
			if failFastThreshold <= 0 {
				failFastThreshold = 60 * time.Second
			}
			if statusErr.RetryAfter >= failFastThreshold {
				return nil, 0, nil, err
			}
		}

		if resetter, ok := opener.(ports.ConnectionResetter); ok {
			resetter.ResetConnections()
		}
		waitDuration := computeOpenRetryDelay(target, statusErr.RetryAfter)
		if !sleepRetryContext(ctx, waitDuration) {
			return nil, 0, nil, ctx.Err()
		}
	}
}

func matchesTargetBusyStatus(status int, configured []int) bool {
	if len(configured) == 0 {
		return status == http.StatusServiceUnavailable || status == http.StatusTooManyRequests
	}
	for _, s := range configured {
		if s == status {
			return true
		}
	}
	return false
}

func computeOpenRetryDelay(target domain.ResolvedDownloadTarget, retryAfter time.Duration) time.Duration {
	if target.RetryDelayMs > 0 && target.IgnoreRetryAfter {
		return time.Duration(target.RetryDelayMs) * time.Millisecond
	}
	if !target.IgnoreRetryAfter && retryAfter > 0 {
		if retryAfter > 30*time.Second {
			return 30 * time.Second
		}
		return retryAfter
	}
	if target.RetryDelayMs > 0 {
		return time.Duration(target.RetryDelayMs) * time.Millisecond
	}
	return time.Second
}

func sleepRetryContext(ctx context.Context, d time.Duration) bool {
	if d <= 0 {
		return true
	}
	timer := time.NewTimer(d)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return false
	case <-timer.C:
		return true
	}
}
