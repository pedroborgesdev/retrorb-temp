package application

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"retrorb/api/internal/domain"
	"retrorb/api/internal/infrastructure/htmlutil"
	"retrorb/api/internal/infrastructure/netsec"
	"retrorb/api/internal/infrastructure/providers"
	"retrorb/api/internal/infrastructure/romcode"
	"retrorb/api/internal/infrastructure/session"
	"retrorb/api/internal/ports"
)

const (
	gameCacheTTL            = 5 * time.Minute
	gameMetaCacheTTL        = 14 * 24 * time.Hour
	gameCacheMaxEntries     = 128
	downloadProbeTimeout    = 8 * time.Second
	defaultProbeConcurrency = 4
)

var singleSlotProbeRetryDelay = 350 * time.Millisecond

type cachedGameEntry struct {
	response  domain.GameResponse
	expiresAt time.Time
}

// GameService fetches and normalizes individual game details with short-lived caching,
// fast download availability verification, and progressive streaming.
type GameService struct {
	registry   ports.ProviderRegistry
	opener     ports.DownloadOpener
	enricher   ports.MetadataEnricher
	localCache ports.LocalCache
	logger     *slog.Logger
	cacheMu    sync.RWMutex
	cache      map[string]cachedGameEntry
}

// NewGameService creates a GameService backed by the provider registry and optional download opener for probing.
func NewGameService(registry ports.ProviderRegistry, opener ports.DownloadOpener) *GameService {
	return &GameService{
		registry: registry,
		opener:   opener,
		cache:    make(map[string]cachedGameEntry),
	}
}

// WithLogger attaches a structured logger to record game detail lookups and failures.
func (s *GameService) WithLogger(logger *slog.Logger) *GameService {
	s.logger = logger
	return s
}

// WithMetadataEnricher attaches a canonical metadata enricher (e.g. LaunchBox) to overlay game details.
func (s *GameService) WithMetadataEnricher(enricher ports.MetadataEnricher) *GameService {
	s.enricher = enricher
	return s
}

// WithCache attaches a persistent LocalCache for storing game metadata (strictly excluding download links).
func (s *GameService) WithCache(localCache ports.LocalCache) *GameService {
	s.localCache = localCache
	return s
}

// GetDetails validates source and URL, retrieves details from the provider, and normalizes download entries.
func (s *GameService) GetDetails(ctx context.Context, source, gameURL string) (domain.GameResponse, error) {
	return s.StreamDetailsWithHint(ctx, source, gameURL, ports.GameLookupHint{}, nil)
}

// GetDetailsWithHint retrieves game details enriched with LaunchBox metadata matching hint when available.
func (s *GameService) GetDetailsWithHint(ctx context.Context, source, gameURL string, hint ports.GameLookupHint) (domain.GameResponse, error) {
	return s.StreamDetailsWithHint(ctx, source, gameURL, hint, nil)
}

// StreamDetails validates source and URL and emits progressive game details stages ("details", "downloads", "done").
func (s *GameService) StreamDetails(
	ctx context.Context,
	source, gameURL string,
	emit func(stage string, resp domain.GameResponse),
) (domain.GameResponse, error) {
	return s.StreamDetailsWithHint(ctx, source, gameURL, ports.GameLookupHint{}, emit)
}

// StreamDetailsWithHint validates source and URL, enriches metadata via LaunchBox using hint when ready,
// and emits progressive game details stages ("details", "downloads", "done").
func (s *GameService) StreamDetailsWithHint(
	ctx context.Context,
	source, gameURL string,
	hint ports.GameLookupHint,
	emit func(stage string, resp domain.GameResponse),
) (domain.GameResponse, error) {
	prov, ok := s.registry.Get(source)
	if !ok {
		return domain.GameResponse{}, domain.BadRequest("Invalid source.")
	}
	if !htmlutil.ValidateGameURL(gameURL, prov.Domain()) {
		return domain.GameResponse{}, domain.BadRequest("Invalid URL for this source.")
	}

	started := time.Now()
	credentialHash := sha256.Sum256([]byte(session.CaptchaAPIKeyFromContext(ctx)))
	cacheKey := fmt.Sprintf("%s\x00%s\x00%d\x00%s\x00%s\x00%x", source, gameURL, hint.LaunchBoxID, strings.TrimSpace(hint.Platform), strings.TrimSpace(hint.Title), credentialHash)
	if cached, hit := s.cacheGet(cacheKey); hit {
		if s.logger != nil {
			title := ""
			if cached.Game.Name != nil {
				title = *cached.Game.Name
			}
			s.logger.InfoContext(ctx, "game details served from memory cache", "category", "game", "provider", source, "title", title, "downloads", len(cached.Game.Downloads), "cache_hit", true, "duration_ms", time.Since(started).Milliseconds())
		}
		if emit != nil {
			emit("done", cached)
		}
		return cached, nil
	}

	var (
		details       domain.GameDetails
		err           error
		emitMu        sync.Mutex
		latestPartial domain.GameDetails
		hasLatest     bool
	)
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
	var retryPolicy ports.DownloadRetryPolicyProvider
	if policy, ok := prov.(ports.DownloadRetryPolicyProvider); ok {
		retryPolicy = policy
	}
	var probePolicy domain.DownloadProbePolicy
	if policy, ok := prov.(ports.DownloadProbePolicyProvider); ok {
		probePolicy = policy.DownloadProbePolicy()
	}
	probeSession := newDownloadProbeSession(s.opener, allowedHosts, challengeHosts, challengeResolver, retryPolicy).
		withProbePolicy(probePolicy).
		withLogger(s.logger, source)
	enrichDetails := s.newPerRequestEnricher(hint)
	preEmittedDetails := false

	// Emit cached metadata immediately while downloads are always fetched live from the provider.
	if s.localCache != nil && emit != nil {
		var cachedMeta domain.GameDetails
		if s.localCache.GetJSON(ctx, "game_meta", gameMetaCacheKey(source, gameURL), &cachedMeta) {
			cachedMeta.Downloads = nil
			cachedMeta = enrichDetails(ctx, cachedMeta)
			cachedMeta.Downloads = nil
			latestPartial = stripDownloadsForCache(cachedMeta)
			hasLatest = true
			preEmittedDetails = true
			emitMu.Lock()
			emit("details", s.buildResponse(source, prov.Label(), gameURL, cachedMeta))
			emitMu.Unlock()
		}
	}

	if progressive, ok := prov.(ports.ProgressiveDetailsProvider); ok {
		emittedDetails := preEmittedDetails
		details, err = progressive.DetailsStream(ctx, gameURL, func(partial domain.GameDetails) {
			if emit == nil {
				return
			}
			// Keep file probes outside the provider's extraction budget. Cloudflare
			// resolution can take longer than the manifest's request budget.
			if emittedDetails && s.opener != nil && len(partial.Downloads) > 0 {
				snapshot := providers.CloneGameDetails(partial)
				go probeSession.probeNew(ctx, gameURL, snapshot.Downloads)
			}

			emitMu.Lock()
			defer emitMu.Unlock()
			stage := "downloads"
			if !emittedDetails {
				stage = "details"
				emittedDetails = true
			}
			merged := mergePartialDetails(&latestPartial, &hasLatest, partial)
			if s.opener != nil {
				merged = probeSession.filterVerified(merged)
			}
			merged = enrichDetails(ctx, merged)
			emit(stage, s.buildResponse(source, prov.Label(), gameURL, merged))
		})
	} else {
		details, err = prov.Details(ctx, gameURL)
	}
	if err != nil {
		if s.logger != nil && !errors.Is(err, context.Canceled) {
			s.logger.ErrorContext(ctx, "game details lookup failed", "category", "game", "provider", source, "game_url", gameURL, "duration_ms", time.Since(started).Milliseconds(), "error", err)
		}
		return domain.GameResponse{}, domain.BadGateway(
			fmt.Sprintf("Could not load this game from %s. Please try again.", prov.Label()),
			err,
		)
	}

	if s.opener != nil && len(details.Downloads) > 0 {
		probeSession.waitAll(ctx, gameURL, details.Downloads)
		details = probeSession.filterVerified(details)
	}
	details = enrichDetails(ctx, details)

	if s.localCache != nil {
		s.localCache.SetJSON(ctx, "game_meta", gameMetaCacheKey(source, gameURL), stripDownloadsForCache(details), gameMetaCacheTTL)
	}

	finalResp := s.buildResponse(source, prov.Label(), gameURL, details)
	cacheable := !probeSession.hasFailures()
	for _, download := range finalResp.Game.Downloads {
		if download.AvailabilityReason == "cloudflare_challenge" {
			cacheable = false
			break
		}
	}
	if cacheable {
		s.cacheSet(cacheKey, finalResp)
	}
	if s.logger != nil {
		title := ""
		if finalResp.Game.Name != nil {
			title = *finalResp.Game.Name
		}
		s.logger.InfoContext(ctx, "game details loaded", "category", "game", "provider", source, "title", title, "downloads", len(finalResp.Game.Downloads), "launchbox_enriched", finalResp.Game.LaunchBoxID != nil, "cache_hit", false, "duration_ms", time.Since(started).Milliseconds())
	}
	if emit != nil {
		emitMu.Lock()
		emit("done", finalResp)
		emitMu.Unlock()
	}
	return finalResp, nil
}

// newPerRequestEnricher memoizes LaunchBox enrichment across progressive stream stages while re-applying
// field overlays onto the latest provider details without discarding newly arrived download entries.
func (s *GameService) newPerRequestEnricher(hint ports.GameLookupHint) func(context.Context, domain.GameDetails) domain.GameDetails {
	if s.enricher == nil || !s.enricher.IsReady() {
		return func(_ context.Context, d domain.GameDetails) domain.GameDetails { return d }
	}
	var (
		mu           sync.Mutex
		resolvedID   int64 = hint.LaunchBoxID
		attempted    bool
		lastName     string
		lastPlatform string
		enrichedTpl  domain.GameDetails
		hasTemplate  bool
	)
	return func(ctx context.Context, d domain.GameDetails) domain.GameDetails {
		mu.Lock()
		defer mu.Unlock()

		curName := strings.TrimSpace(hint.Title)
		if curName == "" && d.Name != nil {
			curName = strings.TrimSpace(*d.Name)
		}
		curPlatform := strings.TrimSpace(hint.Platform)
		if curPlatform == "" && d.Console != nil {
			curPlatform = strings.TrimSpace(*d.Console)
		}

		// Query LaunchBox once we have a LaunchBoxID or title; re-attempt only if first call lacked title or platform.
		if !hasTemplate && (!attempted || (lastName == "" && curName != "") || (lastPlatform == "" && curPlatform != "")) {
			attempted = true
			lastName = curName
			lastPlatform = curPlatform
			activeHint := hint
			if activeHint.Platform == "" && curPlatform != "" {
				activeHint.Platform = curPlatform
			}
			if resolvedID > 0 {
				activeHint.LaunchBoxID = resolvedID
			}
			enriched := s.enricher.EnrichGameDetails(ctx, d, activeHint)
			if enriched.LaunchBoxID != nil && *enriched.LaunchBoxID > 0 {
				resolvedID = *enriched.LaunchBoxID
				enrichedTpl = providers.CloneGameDetails(enriched)
				hasTemplate = true
				return applyCachedEnrichment(d, enrichedTpl)
			}
			return enriched
		}
		if hasTemplate {
			return applyCachedEnrichment(d, enrichedTpl)
		}
		return d
	}
}

func applyCachedEnrichment(provider domain.GameDetails, tpl domain.GameDetails) domain.GameDetails {
	out := providers.CloneGameDetails(provider)
	if tpl.Name != nil && strings.TrimSpace(*tpl.Name) != "" {
		out.Name = tpl.Name
	}
	if (out.Console == nil || strings.TrimSpace(*out.Console) == "") && tpl.Console != nil && strings.TrimSpace(*tpl.Console) != "" {
		out.Console = tpl.Console
	}
	if tpl.Description != nil && strings.TrimSpace(*tpl.Description) != "" {
		out.Description = tpl.Description
	}
	if tpl.ReleaseDate != nil && strings.TrimSpace(*tpl.ReleaseDate) != "" {
		out.ReleaseDate = tpl.ReleaseDate
	}
	if tpl.ReviewsCount != nil && *tpl.ReviewsCount > 0 {
		out.ReviewsCount = tpl.ReviewsCount
	}
	if tpl.StarsRate != nil && *tpl.StarsRate > 0 {
		out.StarsRate = tpl.StarsRate
	}
	if tpl.Publisher != nil && strings.TrimSpace(*tpl.Publisher) != "" {
		out.Publisher = tpl.Publisher
	}
	if provider.Icon != nil {
		orig := strings.TrimSpace(*provider.Icon)
		if orig != "" && !strings.HasPrefix(strings.ToLower(orig), "https://images.launchbox-app.com/") {
			out.OriginalIcon = &orig
		}
	}
	if out.OriginalIcon == nil && tpl.OriginalIcon != nil && strings.TrimSpace(*tpl.OriginalIcon) != "" {
		out.OriginalIcon = tpl.OriginalIcon
	}
	if tpl.Icon != nil && strings.TrimSpace(*tpl.Icon) != "" {
		out.Icon = tpl.Icon
	}
	if tpl.Box3D != nil && strings.TrimSpace(*tpl.Box3D) != "" {
		out.Box3D = tpl.Box3D
	}
	if tpl.Background != nil && strings.TrimSpace(*tpl.Background) != "" {
		out.Background = tpl.Background
	}
	if tpl.ClearLogo != nil && strings.TrimSpace(*tpl.ClearLogo) != "" {
		out.ClearLogo = tpl.ClearLogo
	}
	if len(tpl.Screenshots) > 0 {
		out.Screenshots = append([]string(nil), tpl.Screenshots...)
	}
	if len(out.Regions) == 0 && len(tpl.Regions) > 0 {
		out.Regions = append([]string(nil), tpl.Regions...)
	}
	if tpl.Developer != nil && strings.TrimSpace(*tpl.Developer) != "" {
		out.Developer = tpl.Developer
	}
	if len(tpl.Genres) > 0 {
		out.Genres = append([]string(nil), tpl.Genres...)
	}
	if tpl.ESRB != nil && strings.TrimSpace(*tpl.ESRB) != "" {
		out.ESRB = tpl.ESRB
	}
	if tpl.MaxPlayers != nil && *tpl.MaxPlayers > 0 {
		out.MaxPlayers = tpl.MaxPlayers
	}
	if tpl.Cooperative != nil {
		out.Cooperative = tpl.Cooperative
	}
	out.LaunchBoxID = tpl.LaunchBoxID
	out.MetadataSource = tpl.MetadataSource
	return out
}

func mergePartialDetails(latest *domain.GameDetails, hasLatest *bool, incoming domain.GameDetails) domain.GameDetails {
	snap := providers.CloneGameDetails(incoming)
	if !*hasLatest {
		*latest = providers.CloneGameDetails(snap)
		*hasLatest = true
		return snap
	}
	if (snap.Console == nil || strings.TrimSpace(*snap.Console) == "") && latest.Console != nil && strings.TrimSpace(*latest.Console) != "" {
		snap.Console = latest.Console
	}
	if len(latest.Downloads) == len(snap.Downloads) {
		for i := range snap.Downloads {
			if snap.Downloads[i].DownloadURL == nil && latest.Downloads[i].DownloadURL != nil {
				snap.Downloads[i] = latest.Downloads[i]
			}
		}
	}
	*latest = providers.CloneGameDetails(snap)
	return snap
}

type probeSlot struct {
	done   chan struct{}
	ok     bool
	reason string
}

type probeTask struct {
	key   string
	entry domain.DownloadDetails
	slot  *probeSlot
}

type downloadProbeSession struct {
	opener            ports.DownloadOpener
	allowedHosts      []string
	challengeHosts    map[string]struct{}
	challengeResolver string
	retryPolicy       ports.DownloadRetryPolicyProvider
	maxConcurrency    int
	delay             time.Duration
	timeout           time.Duration
	skip              bool
	sem               chan struct{}
	logger            *slog.Logger
	provider          string
	hadFailure        atomic.Bool
	mu                sync.Mutex
	slots             map[string]*probeSlot
}

func newDownloadProbeSession(opener ports.DownloadOpener, allowedHosts, challengeHosts []string, challengeResolver string, retryPolicy ports.DownloadRetryPolicyProvider) *downloadProbeSession {
	challengeSet := make(map[string]struct{}, len(challengeHosts))
	for _, host := range challengeHosts {
		challengeSet[strings.ToLower(host)] = struct{}{}
	}
	return &downloadProbeSession{
		opener:            opener,
		allowedHosts:      allowedHosts,
		challengeHosts:    challengeSet,
		challengeResolver: challengeResolver,
		retryPolicy:       retryPolicy,
		maxConcurrency:    defaultProbeConcurrency,
		timeout:           downloadProbeTimeout,
		sem:               make(chan struct{}, defaultProbeConcurrency),
		slots:             make(map[string]*probeSlot),
	}
}

func (p *downloadProbeSession) withProbePolicy(policy domain.DownloadProbePolicy) *downloadProbeSession {
	if policy.MaxConcurrency > 0 {
		p.maxConcurrency = policy.MaxConcurrency
		p.sem = make(chan struct{}, p.maxConcurrency)
	}
	if policy.Delay > 0 {
		p.delay = policy.Delay
	}
	if policy.Timeout > 0 {
		p.timeout = policy.Timeout
	}
	p.skip = policy.Skip
	return p
}

func (p *downloadProbeSession) withLogger(logger *slog.Logger, provider string) *downloadProbeSession {
	p.logger = logger
	p.provider = provider
	return p
}

func (p *downloadProbeSession) hasFailures() bool {
	return p.hadFailure.Load()
}

func probeSlotKey(entry domain.DownloadDetails) (string, bool) {
	if entry.DownloadURL == nil {
		return "", false
	}
	trimmed := strings.TrimSpace(*entry.DownloadURL)
	if trimmed == "" {
		return "", false
	}
	normalized, err := netsec.NormalizeDownloadURL(trimmed)
	if err != nil {
		return "", false
	}
	return normalized, true
}

func (p *downloadProbeSession) probeNew(ctx context.Context, gameURL string, entries []domain.DownloadDetails) {
	if p.opener == nil || len(entries) == 0 {
		return
	}

	var tasks []probeTask
	p.mu.Lock()
	for _, entry := range entries {
		key, valid := probeSlotKey(entry)
		if !valid {
			continue
		}
		if _, exists := p.slots[key]; exists {
			continue
		}
		slot := &probeSlot{done: make(chan struct{})}
		p.slots[key] = slot
		tasks = append(tasks, probeTask{key: key, entry: entry, slot: slot})
	}
	p.mu.Unlock()

	if len(tasks) == 0 {
		return
	}
	if p.skip {
		for _, task := range tasks {
			task.slot.ok = true
			close(task.slot.done)
		}
		return
	}

	providers.ResolveConcurrently(ctx, len(tasks), p.maxConcurrency, func(i int) {
		task := tasks[i]
		defer close(task.slot.done)

		if p.sem != nil {
			select {
			case p.sem <- struct{}{}:
			case <-ctx.Done():
				p.hadFailure.Store(true)
				return
			}
			defer func() {
				if p.delay > 0 && ctx.Err() == nil {
					sleepWithContext(ctx, p.delay)
				}
				<-p.sem
			}()
		}

		ok, reason := p.probeEntry(ctx, gameURL, task.key, task.entry)
		if !ok {
			p.hadFailure.Store(true)
		}
		task.slot.ok, task.slot.reason = ok, reason
	})
}

func (p *downloadProbeSession) waitAll(ctx context.Context, gameURL string, entries []domain.DownloadDetails) {
	if p.opener == nil || len(entries) == 0 {
		return
	}
	p.probeNew(ctx, gameURL, entries)

	p.mu.Lock()
	slots := make([]*probeSlot, 0, len(entries))
	for _, entry := range entries {
		key, valid := probeSlotKey(entry)
		if !valid {
			continue
		}
		if slot, exists := p.slots[key]; exists {
			slots = append(slots, slot)
		}
	}
	p.mu.Unlock()

	for _, slot := range slots {
		select {
		case <-slot.done:
		case <-ctx.Done():
			return
		}
	}
}

func (p *downloadProbeSession) probeEntry(
	ctx context.Context,
	gameURL, normalizedURL string,
	entry domain.DownloadDetails,
) (bool, string) {
	started := time.Now()
	referer := entry.ProbeReferer
	if referer == "" {
		referer = gameURL
	}
	method := entry.ProbeMethod
	if method == "" {
		method = "GET"
	}

	// Availability probes need only one byte; avoid opening every full ROM at once.
	var rangeStart, rangeEnd *int64
	if strings.EqualFold(method, "GET") {
		start, end := int64(0), int64(0)
		rangeStart, rangeEnd = &start, &end
	}

	probeTimeout := p.timeout
	if probeTimeout <= 0 {
		probeTimeout = downloadProbeTimeout
	}

	runAttempt := func(opts ports.OpenPinnedOptions, timeout time.Duration) (int, error, bool) {
		attemptCtx, cancel := context.WithTimeout(ctx, timeout)
		defer cancel()
		body, status, _, err := p.opener.OpenPinned(attemptCtx, normalizedURL, opts)
		if body != nil {
			_ = body.Close()
		}
		timedOut := ctx.Err() == nil && errors.Is(attemptCtx.Err(), context.DeadlineExceeded)
		return status, err, timedOut
	}

	baseOpts := ports.OpenPinnedOptions{
		RangeStart:   rangeStart,
		RangeEnd:     rangeEnd,
		Referer:      referer,
		Method:       method,
		FormData:     entry.ProbeFormData,
		UserAgent:    netsec.BrowserUserAgent,
		AllowedHosts: p.allowedHosts,
	}

	status, err, timedOut := runAttempt(baseOpts, probeTimeout)
	if err == nil && status >= 200 && status < 300 {
		return true, ""
	}
	if p.isBusyStatus(normalizedURL, err) {
		return true, ""
	}

	if p.maxConcurrency == 1 && isSingleSlotTransientError(ctx, err, timedOut) {
		retryWait := singleSlotProbeRetryDelay
		if p.delay > retryWait {
			retryWait = p.delay
		}
		if sleepWithContext(ctx, retryWait) {
			status, err, _ = runAttempt(baseOpts, probeTimeout)
			if err == nil && status >= 200 && status < 300 {
				return true, ""
			}
			if p.isBusyStatus(normalizedURL, err) {
				return true, ""
			}
		}
	}

	var remote *netsec.RemoteHTTPStatusError
	if errors.As(err, &remote) && remote.StatusCode == 403 && remote.CloudflareChallenge {
		if target, parseErr := url.Parse(normalizedURL); parseErr == nil {
			if _, known := p.challengeHosts[strings.ToLower(target.Hostname())]; known {
				if p.challengeResolver == "flaresolverr" || ((p.challengeResolver == "browser_2captcha" || p.challengeResolver == "2captcha") && session.CaptchaAPIKeyFromContext(ctx) != "") {
					challengeOpts := baseOpts
					challengeOpts.ChallengeHosts = []string{target.Hostname()}
					challengeOpts.ChallengeResolver = p.challengeResolver
					resolvedStatus, resolveErr, _ := runAttempt(challengeOpts, 170*time.Second)
					if resolveErr == nil && resolvedStatus >= 200 && resolvedStatus < 300 {
						return true, ""
					}
					if p.isBusyStatus(normalizedURL, resolveErr) {
						return true, ""
					}
					status = resolvedStatus
					err = resolveErr
				}
				p.logProbeFailure(ctx, normalizedURL, status, true, "cloudflare_challenge", started, err)
				return false, "cloudflare_challenge"
			}
		}
	}

	cfChallenge := errors.As(err, &remote) && remote.CloudflareChallenge
	if status == 0 && remote != nil {
		status = remote.StatusCode
	}
	p.logProbeFailure(ctx, normalizedURL, status, cfChallenge, "", started, err)
	return false, ""
}

func (p *downloadProbeSession) logProbeFailure(
	ctx context.Context,
	normalizedURL string,
	status int,
	cfChallenge bool,
	reason string,
	started time.Time,
	err error,
) {
	if p.logger == nil {
		return
	}
	host := ""
	if parsed, parseErr := url.Parse(normalizedURL); parseErr == nil {
		host = parsed.Hostname()
	}
	if status == 0 {
		var remote *netsec.RemoteHTTPStatusError
		if errors.As(err, &remote) {
			status = remote.StatusCode
		}
	}
	p.logger.WarnContext(
		ctx,
		"download availability probe failed",
		"category", "game.probe",
		"provider", p.provider,
		"host", host,
		"status", status,
		"cloudflare_challenge", cfChallenge,
		"reason", reason,
		"duration_ms", time.Since(started).Milliseconds(),
		"error", err,
	)
}

func isSingleSlotTransientError(parentCtx context.Context, err error, timedOut bool) bool {
	if parentCtx != nil && parentCtx.Err() != nil {
		return false
	}
	if timedOut {
		return true
	}
	if err == nil {
		return false
	}
	var remote *netsec.RemoteHTTPStatusError
	if errors.As(err, &remote) {
		if !remote.CloudflareChallenge && (remote.StatusCode == http.StatusTooManyRequests || remote.StatusCode == http.StatusServiceUnavailable) {
			return true
		}
	}
	return strings.Contains(err.Error(), "HTML page")
}

func sleepWithContext(ctx context.Context, d time.Duration) bool {
	if d <= 0 {
		return ctx == nil || ctx.Err() == nil
	}
	timer := time.NewTimer(d)
	defer timer.Stop()
	select {
	case <-timer.C:
		return true
	case <-ctx.Done():
		return false
	}
}

func (p *downloadProbeSession) isBusyStatus(targetURL string, err error) bool {
	if p.retryPolicy == nil || err == nil {
		return false
	}
	var remote *netsec.RemoteHTTPStatusError
	if !errors.As(err, &remote) || remote.CloudflareChallenge {
		return false
	}
	target, parseErr := url.Parse(targetURL)
	return parseErr == nil && p.retryPolicy.IsDownloadBusyStatus(target.Hostname(), remote.StatusCode)
}

func (p *downloadProbeSession) filterVerified(details domain.GameDetails) domain.GameDetails {
	normalized := netsec.NormalizeGameDownloads(details)
	if len(normalized.Downloads) == 0 {
		return normalized
	}

	p.mu.Lock()
	defer p.mu.Unlock()
	for i := range normalized.Downloads {
		if normalized.Downloads[i].DownloadURL == nil {
			continue
		}
		key, valid := probeSlotKey(normalized.Downloads[i])
		verified := false
		if valid {
			if slot, exists := p.slots[key]; exists {
				select {
				case <-slot.done:
					verified = slot.ok
					normalized.Downloads[i].AvailabilityReason = slot.reason
					normalized.Downloads[i].CanResolveChallenge = slot.reason == "cloudflare_challenge" && (p.challengeResolver == "browser_2captcha" || p.challengeResolver == "2captcha" || p.challengeResolver == "flaresolverr")
				default:
					verified = false
				}
			}
		}
		if !verified {
			normalized.Downloads[i].DownloadURL = nil
			normalized.Downloads[i].Code = nil
		}
	}
	return normalized
}

func (s *GameService) buildResponse(source, label, gameURL string, details domain.GameDetails) domain.GameResponse {
	normalized := netsec.NormalizeGameDownloads(details)
	for i := range normalized.Downloads {
		normalized.Downloads[i].Provider = source
		normalized.Downloads[i].ProviderLabel = label
		if normalized.Downloads[i].DownloadURL == nil {
			continue
		}
		filename := ""
		if normalized.Downloads[i].Filename != nil {
			filename = *normalized.Downloads[i].Filename
		}
		if code, err := romcode.Encode(source, gameURL, i, filename); err == nil {
			normalized.Downloads[i].Code = &code
		}
	}
	return domain.GameResponse{
		Source: source,
		Label:  label,
		Game:   normalized,
	}
}

func (s *GameService) cacheGet(key string) (domain.GameResponse, bool) {
	now := time.Now()
	s.cacheMu.RLock()
	entry, ok := s.cache[key]
	s.cacheMu.RUnlock()
	if !ok {
		return domain.GameResponse{}, false
	}
	if now.After(entry.expiresAt) {
		s.cacheMu.Lock()
		if cur, exists := s.cache[key]; exists && now.After(cur.expiresAt) {
			delete(s.cache, key)
		}
		s.cacheMu.Unlock()
		return domain.GameResponse{}, false
	}
	return cloneGameResponse(entry.response), true
}

// ClearCache evicts all cached game details responses (used after live provider YAML reloads).
func (s *GameService) ClearCache() {
	if s == nil {
		return
	}
	s.cacheMu.Lock()
	clear(s.cache)
	s.cacheMu.Unlock()
}

func (s *GameService) cacheSet(key string, resp domain.GameResponse) {
	now := time.Now()
	s.cacheMu.Lock()
	defer s.cacheMu.Unlock()
	if s.cache == nil {
		s.cache = make(map[string]cachedGameEntry)
	}
	if len(s.cache) >= gameCacheMaxEntries {
		var oldestKey string
		var oldestExp time.Time
		for k, v := range s.cache {
			if now.After(v.expiresAt) {
				delete(s.cache, k)
				continue
			}
			if oldestKey == "" || v.expiresAt.Before(oldestExp) {
				oldestKey = k
				oldestExp = v.expiresAt
			}
		}
		if len(s.cache) >= gameCacheMaxEntries && oldestKey != "" {
			delete(s.cache, oldestKey)
		}
	}
	s.cache[key] = cachedGameEntry{
		response:  cloneGameResponse(resp),
		expiresAt: now.Add(gameCacheTTL),
	}
}

func cloneGameResponse(resp domain.GameResponse) domain.GameResponse {
	resp.Game = providers.CloneGameDetails(resp.Game)
	return resp
}

func gameMetaCacheKey(source, gameURL string) string {
	return source + "\x00" + gameURL
}

func stripDownloadsForCache(d domain.GameDetails) domain.GameDetails {
	clean := providers.CloneGameDetails(d)
	clean.Downloads = nil
	return clean
}
