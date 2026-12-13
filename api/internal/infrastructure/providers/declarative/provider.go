package declarative

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/PuerkitoBio/goquery"

	"retrorb/api/internal/domain"
	"retrorb/api/internal/infrastructure/catalog"
	"retrorb/api/internal/infrastructure/htmlutil"
	"retrorb/api/internal/infrastructure/netsec"
	"retrorb/api/internal/infrastructure/providers"
	"retrorb/api/internal/ports"
)

const reservedUnpaginatedParam = "__page"

var (
	_ ports.Provider                          = (*Provider)(nil)
	_ ports.ProgressiveDetailsProvider        = (*Provider)(nil)
	_ ports.ConsoleSearchRuleProvider         = (*Provider)(nil)
	_ ports.CustomConsoleSearcher             = (*Provider)(nil)
	_ ports.ResultURLValidator                = (*Provider)(nil)
	_ ports.CustomDownloadResolver            = (*Provider)(nil)
	_ ports.DownloadHostPolicyProvider        = (*Provider)(nil)
	_ ports.DownloadChallengePolicyProvider   = (*Provider)(nil)
	_ ports.DownloadChallengeResolverProvider = (*Provider)(nil)
	_ ports.DownloadRetryPolicyProvider       = (*Provider)(nil)
	_ ports.DownloadRetryDetailsProvider      = (*Provider)(nil)
	_ ports.DownloadProbePolicyProvider       = (*Provider)(nil)
)

// ProviderSet holds the compiled runtime providers, public discovery definitions,
// canonical console mappings, and manifest filenames derived from validated YAML manifests.
type ProviderSet struct {
	Providers       []ports.Provider
	Definitions     []domain.ProviderDefinition
	ConsoleMappings map[string][]domain.ConsoleProvider
	SourceFiles     map[string]string
}

// Provider adapts a validated declarative Manifest to ports.Provider and companion contracts.
type Provider struct {
	manifest      Manifest
	domain        string
	headers       map[string]string
	navHosts      map[string]struct{}
	downloadHosts []string
	consoleValues map[string]string
	runner        *RequestRunner
}

// NewProvider validates manifest and constructs a declarative Provider using the safe DNS-pinned RequestRunner.
func NewProvider(manifest Manifest, _ providers.HTTPClientFactory) (*Provider, error) {
	return NewProviderWithRunner(manifest, nil)
}

// NewProviderWithRunner constructs a declarative Provider with an optional injected RequestRunner (for offline TLS tests).
func NewProviderWithRunner(manifest Manifest, runner *RequestRunner) (*Provider, error) {
	if err := Validate(manifest); err != nil {
		return nil, err
	}

	normDomain := normalizeHost(manifest.Provider.Domain)
	headers := make(map[string]string, len(manifest.Provider.Headers))
	maps.Copy(headers, manifest.Provider.Headers)

	dlHosts := manifest.EffectiveDownloadHosts()
	var dlCopy []string
	if dlHosts != nil {
		dlCopy = make([]string, len(dlHosts))
		copy(dlCopy, dlHosts)
	}

	consoleVals := make(map[string]string)
	if manifest.ConsoleSearch != nil {
		for _, c := range manifest.ConsoleSearch.Consoles {
			val := strings.TrimSpace(c.Value)
			consoleVals[strings.ToLower(val)] = val
		}
	}

	if runner == nil {
		sessionEnabled := manifest.Provider.SessionEnabled()
		runner = NewRequestRunner(RequestRunnerOptions{
			AllowedHosts:   []string{normDomain},
			Headers:        headers,
			Timeout:        time.Duration(manifest.Provider.TimeoutSeconds) * time.Second,
			MaxRedirects:   MaxRedirects,
			MaxBodyBytes:   MaxResponseBodyBytes,
			BaseURL:        manifest.Provider.BaseURL,
			Captcha:        manifest.Captcha,
			SessionEnabled: &sessionEnabled,
		})
	}
	runner.configureSession(manifest.Provider.SessionEnabled())
	runner.baseURL = strings.TrimRight(manifest.Provider.BaseURL, "/")
	runner.captcha = manifest.Captcha

	return &Provider{
		manifest:      manifest,
		domain:        normDomain,
		headers:       headers,
		navHosts:      hostSet([]string{normDomain}),
		downloadHosts: dlCopy,
		consoleValues: consoleVals,
		runner:        runner,
	}, nil
}

// BuildSet compiles a slice of validated YAML manifests into pure declarative runtime providers,
// public definitions, and canonical console mappings without any Go adapter hooks.
func BuildSet(manifests []Manifest, factory providers.HTTPClientFactory, runtimeOptions ...RuntimeOptions) (ProviderSet, error) {
	set := ProviderSet{
		Providers:       make([]ports.Provider, 0, len(manifests)),
		Definitions:     make([]domain.ProviderDefinition, 0, len(manifests)),
		ConsoleMappings: make(map[string][]domain.ConsoleProvider),
		SourceFiles:     make(map[string]string, len(manifests)),
	}

	seenIDs := make(map[string]struct{}, len(manifests))
	for _, m := range manifests {
		if err := Validate(m); err != nil {
			return ProviderSet{}, err
		}
		if _, dup := seenIDs[m.Provider.ID]; dup {
			return ProviderSet{}, validationErr(m.SourceFile, "provider.id", fmt.Sprintf("duplicate provider id %q", m.Provider.ID))
		}
		seenIDs[m.Provider.ID] = struct{}{}

		prov, err := NewProvider(m, factory)
		if err != nil {
			return ProviderSet{}, err
		}

		if len(runtimeOptions) > 0 {
			prov.runner.runtime = runtimeOptions[0]
		}
		set.Providers = append(set.Providers, prov)
		definition := domain.ProviderDefinition{
			ID:      prov.ID(),
			Label:   strings.TrimSpace(prov.Label()),
			Domain:  prov.Domain(),
			Palette: m.Provider.Presentation.Palette,
			Texture: m.Provider.Presentation.Texture,
			LogoURL: m.Provider.Presentation.LogoURL,
		}
		if m.Captcha != nil {
			definition.Captcha = &domain.ProviderCaptchaRequirement{
				Required: m.Captcha.Required,
				Solver:   strings.ToLower(strings.TrimSpace(m.Captcha.Solver)),
				Type:     strings.ToLower(strings.TrimSpace(m.Captcha.Type)),
			}
		}
		set.Definitions = append(set.Definitions, definition)
		if m.SourceFile != "" {
			set.SourceFiles[prov.ID()] = m.SourceFile
		}

		if m.ConsoleSearch != nil {
			if err := compileConsoleMappings(m, set.ConsoleMappings); err != nil {
				return ProviderSet{}, err
			}
		}
	}

	return set, nil
}

func compileConsoleMappings(m Manifest, out map[string][]domain.ConsoleProvider) error {
	cs := m.ConsoleSearch
	if cs == nil {
		return nil
	}

	var queryParam, pageParam string
	// Catalog consults describe discovery/filtering URLs; the custom console
	// searcher below executes the manifest's actual GET or POST transport.
	paramsTemplate := maps.Clone(cs.Request.Query)
	if paramsTemplate == nil {
		paramsTemplate = make(map[string]string)
	}
	maps.Copy(paramsTemplate, cs.Request.Form)
	for k, v := range paramsTemplate {
		switch v {
		case "{{query}}":
			queryParam = k
		case "{{page}}":
			pageParam = k
		}
	}

	paginated := pageParam != ""
	paginationCfg := domain.PaginationConfig{
		Mode:      "query",
		PageParam: pageParam,
	}
	if !paginated {
		paginationCfg.PageParam = reservedUnpaginatedParam
	}

	for _, c := range cs.Consoles {
		canon := strings.TrimSpace(c.CanonicalName)
		val := strings.TrimSpace(c.Value)

		consultURL, err := ExpandConsolePath(m.Provider.BaseURL, cs.Request.Path, val)
		if err != nil {
			return err
		}

		params := make(map[string]string)
		for k, v := range paramsTemplate {
			if v == "{{query}}" || v == "{{page}}" {
				continue
			}
			params[k] = strings.ReplaceAll(v, "{{console}}", val)
		}

		paginatedCopy := paginated
		out[canon] = append(out[canon], domain.ConsoleProvider{
			Name:        m.Provider.ID,
			ConsoleName: val,
			Consult: domain.ConsultConfig{
				Method:     "GET",
				URL:        consultURL,
				Params:     params,
				Pagination: paginationCfg,
				Search: &domain.SearchConfig{
					Param:     queryParam,
					Paginated: &paginatedCopy,
				},
			},
		})
	}
	return nil
}

// ID returns the provider identifier.
func (p *Provider) ID() string { return p.manifest.Provider.ID }

// Label returns the human-readable provider label.
func (p *Provider) Label() string { return strings.TrimSpace(p.manifest.Provider.Label) }

// Domain returns the normalized navigation hostname.
func (p *Provider) Domain() string { return p.domain }

// SearchBudgetSeconds returns the search budget in seconds.
func (p *Provider) SearchBudgetSeconds() int { return p.manifest.Provider.SearchBudgetSeconds }

// RequestTimeoutSeconds returns the per-request timeout in seconds.
func (p *Provider) RequestTimeoutSeconds() int { return p.manifest.Provider.TimeoutSeconds }

// RequestHeaders returns a defensive copy of the allowlisted request headers.
func (p *Provider) RequestHeaders() map[string]string {
	out := make(map[string]string, len(p.headers))
	maps.Copy(out, p.headers)
	return out
}

// AllowedDownloadHosts returns a defensive copy of the exact-match download host allowlist,
// or nil when allow_any_public_download_host is enabled.
func (p *Provider) AllowedDownloadHosts() []string {
	if p.downloadHosts == nil {
		return nil
	}
	out := make([]string, len(p.downloadHosts))
	copy(out, p.downloadHosts)
	return out
}

// DownloadChallengeHosts returns exact file hosts declared as conditionally
// protected by Cloudflare. The caller still verifies each URL independently.
func (p *Provider) DownloadChallengeHosts() []string {
	if p.manifest.Network.DownloadChallenge == nil {
		return nil
	}
	return append([]string(nil), p.manifest.Network.DownloadChallenge.Hosts...)
}

func (p *Provider) DownloadChallengeResolver() string {
	if p.manifest.Network.DownloadChallenge == nil {
		return ""
	}
	return p.manifest.Network.DownloadChallenge.Resolver
}

func (p *Provider) DownloadRetryAttempts(host string) int {
	policy := p.manifest.Network.DownloadRetry
	if policy == nil || !retryPolicyHostMatches(policy, host) {
		return 0
	}
	return policy.Attempts
}

func (p *Provider) DownloadRetryPolicy(host string) (domain.DownloadRetryPolicy, bool) {
	policy := p.manifest.Network.DownloadRetry
	if policy == nil || !retryPolicyHostMatches(policy, host) {
		return domain.DownloadRetryPolicy{}, false
	}
	return domain.DownloadRetryPolicy{
		Attempts:                  policy.Attempts,
		BusyStatuses:              append([]int(nil), policy.BusyStatuses...),
		MaxConnections:            policy.MaxConnections,
		FailFastRetryAfterSeconds: policy.FailFastRetryAfterSeconds,
		ErrorJSONPath:             strings.TrimSpace(policy.ErrorJSONPath),
		BusyMessage:               strings.TrimSpace(policy.BusyMessage),
		IgnoreRetryAfter:          policy.IgnoreRetryAfter,
		RetryDelayMs:              policy.RetryDelayMs,
	}, true
}

func (p *Provider) IsDownloadBusyStatus(host string, status int) bool {
	policy := p.manifest.Network.DownloadRetry
	if policy == nil || !retryPolicyHostMatches(policy, host) {
		return false
	}
	for _, allowed := range policy.BusyStatuses {
		if allowed == status {
			return true
		}
	}
	return false
}

// DownloadProbePolicy returns the provider's pre-flight download probe policy,
// automatically inheriting concurrency limits from download_pipeline.max_workers
// or network.download_retry.max_connections when max_concurrency is not explicit.
func (p *Provider) DownloadProbePolicy() domain.DownloadProbePolicy {
	var out domain.DownloadProbePolicy
	if spec := p.manifest.Network.DownloadProbe; spec != nil {
		out.MaxConcurrency = spec.MaxConcurrency
		if spec.DelayMs > 0 {
			out.Delay = time.Duration(spec.DelayMs) * time.Millisecond
		}
		if spec.TimeoutSeconds > 0 {
			out.Timeout = time.Duration(spec.TimeoutSeconds) * time.Second
		}
		out.Skip = spec.Skip
	}
	if out.MaxConcurrency == 0 {
		if p.manifest.Details.DownloadPipeline != nil && p.manifest.Details.DownloadPipeline.MaxWorkers > 0 {
			out.MaxConcurrency = p.manifest.Details.DownloadPipeline.MaxWorkers
		} else if p.manifest.Network.DownloadRetry != nil && p.manifest.Network.DownloadRetry.MaxConnections > 0 {
			out.MaxConcurrency = p.manifest.Network.DownloadRetry.MaxConnections
		}
	}
	return out
}

func retryPolicyHostMatches(policy *DownloadRetrySpec, host string) bool {
	host = netsec.NormalizeHostname(host)
	for _, allowed := range policy.Hosts {
		if netsec.NormalizeHostname(allowed) == host {
			return true
		}
	}
	return false
}

// CatalogHost returns the normalized navigation host for console catalog rules.
func (p *Provider) CatalogHost() string   { return p.domain }
func (p *Provider) CatalogSource() string { return p.manifest.Provider.CatalogSource }

// MatchesConsoleURL checks whether gameURL belongs to this provider's navigation host
// and matches any configured console URL template.
func (p *Provider) MatchesConsoleURL(gameURL string, mapping domain.ConsoleProvider) bool {
	if !p.ValidateResultURL(gameURL) {
		return false
	}
	templates := p.manifest.Search.Results.ConsoleURLTemplates
	if len(templates) == 0 {
		if tmpl := strings.TrimSpace(p.manifest.Search.Results.ConsoleURLTemplate); tmpl != "" {
			templates = []string{tmpl}
		}
	}
	if len(templates) == 0 {
		return true
	}
	slug, gamePath, ok := providers.ExtractConsoleSlugAndGamePath(gameURL, mapping.Consult.URL)
	if !ok {
		return false
	}
	for _, tmpl := range templates {
		expectedPrefix := strings.ToLower(strings.ReplaceAll(strings.TrimSpace(tmpl), "{slug}", slug))
		if expectedPrefix != "" && strings.HasPrefix(gamePath, expectedPrefix) {
			return true
		}
	}
	return false
}

// PreFilterBeforeEnrich reports whether search results should be filtered by URL before per-item enrichment.
func (p *Provider) PreFilterBeforeEnrich() bool {
	return p.manifest.Search.Results.PreFilterBeforeEnrich
}

// ValidateResultURL verifies that rawURL is a safe HTTPS URL on this provider's exact navigation host
// and satisfies the configured single or alternative URL constraints.
func (p *Provider) ValidateResultURL(rawURL string) bool {
	safe, err := ValidateExtractedURL(rawURL, p.navHosts)
	if err != nil {
		return false
	}
	if !collectionURLAllowed(safe, p.manifest.Search.Results, nil) {
		return false
	}
	return true
}

// EnrichConsoleResults enriches search results lacking requested fields using search.enrich within budget.
func (p *Provider) EnrichConsoleResults(ctx context.Context, results []domain.SearchResult, hasMoreTime func() bool) []domain.SearchResult {
	return executeSearchEnrich(ctx, p, results, hasMoreTime)
}

// ParseSearchResults extracts search results from raw HTML without returning an error (legacy contract).
func (p *Provider) ParseSearchResults(htmlBody string) []domain.SearchResult {
	results, err := ExtractSearchResults(p.manifest, htmlBody, p.manifest.Provider.BaseURL)
	if err != nil {
		return []domain.SearchResult{}
	}
	return results
}

// HasNextPage reports whether the search HTML contains a next-page marker.
func (p *Provider) HasNextPage(htmlBody string, _ int) bool {
	return ExtractHasNextPage(p.manifest, htmlBody, p.manifest.Provider.BaseURL)
}

// Search performs a global search request, runs optional enrichment, and returns normalized results and pagination.
func (p *Provider) Search(ctx context.Context, query string, page int) (domain.SearchPage, error) {
	if err := providers.ValidatePage(page); err != nil {
		return domain.SearchPage{}, err
	}
	if p.manifest.Search.Unpaginated && page > 1 {
		return domain.SearchPage{
			Results: []domain.SearchResult{},
			Page:    page,
			HasNext: false,
		}, nil
	}

	reqCtx, cancel := p.withBudgetContext(ctx)
	defer cancel()

	resp, err := p.executeSearchRequest(reqCtx, p.manifest.Search.Request, ScopeSearch, TemplateVars{Query: query, Page: page})
	if err != nil {
		if p.manifest.Search.EmptyOn404 && isNotFoundRequestError(err) {
			return domain.SearchPage{
				Results: []domain.SearchResult{},
				Page:    page,
				HasNext: false,
			}, nil
		}
		return domain.SearchPage{}, err
	}

	body := string(resp.Body)
	results, err := ExtractSearchResults(p.manifest, body, resp.FinalURL)
	if err != nil {
		return domain.SearchPage{}, err
	}
	if p.manifest.Search.Enrich != nil {
		_, hasMoreTime := providers.BudgetDeadline(p.manifest.Provider.SearchBudgetSeconds)
		results = executeSearchEnrich(reqCtx, p, results, hasMoreTime)
	}
	hasNext := ExtractHasNextPage(p.manifest, body, resp.FinalURL)

	return domain.SearchPage{
		Results: results,
		Page:    page,
		HasNext: hasNext,
	}, nil
}

// SearchConsole executes a console-filtered search using manifest.ConsoleSearch when present,
// or falls back to executing the supplied ConsoleProvider catalog blueprint via the pinned RequestRunner.
func (p *Provider) SearchConsole(ctx context.Context, consoleEntry domain.ConsoleEntry, mapping domain.ConsoleProvider, query string, page int) (domain.SearchPage, error) {
	if err := providers.ValidatePage(page); err != nil {
		return domain.SearchPage{}, err
	}

	if p.manifest.ConsoleSearch == nil {
		return p.searchCatalogConsole(ctx, consoleEntry, mapping, query, page)
	}

	consoleVal, ok := p.consoleValues[strings.ToLower(strings.TrimSpace(mapping.ConsoleName))]
	if !ok {
		return domain.SearchPage{}, domain.BadRequest("Console not supported by this provider.")
	}
	if page > 1 && !requestHasPage(p.manifest.ConsoleSearch.Request) {
		return domain.SearchPage{Results: []domain.SearchResult{}, Page: page}, nil
	}

	reqCtx, cancel := p.withBudgetContext(ctx)
	defer cancel()

	resp, err := p.executeSearchRequest(reqCtx, p.manifest.ConsoleSearch.Request, ScopeConsoleSearch, TemplateVars{Query: query, Page: page, Console: consoleVal})
	if err != nil {
		if p.manifest.Search.EmptyOn404 && isNotFoundRequestError(err) {
			return domain.SearchPage{
				Results: []domain.SearchResult{},
				Page:    page,
				HasNext: false,
			}, nil
		}
		return domain.SearchPage{}, err
	}

	body := string(resp.Body)
	results, err := ExtractSearchResults(p.manifest, body, resp.FinalURL)
	if err != nil {
		return domain.SearchPage{}, err
	}
	if p.manifest.Search.Enrich != nil {
		_, hasMoreTime := providers.BudgetDeadline(p.manifest.Provider.SearchBudgetSeconds)
		results = executeSearchEnrich(reqCtx, p, results, hasMoreTime)
	}
	fillMissingConsoleName(results, consoleEntry.Name, mapping, p)
	hasNext := ExtractHasNextPage(p.manifest, body, resp.FinalURL)

	return domain.SearchPage{
		Results: results,
		Page:    page,
		HasNext: hasNext,
	}, nil
}

func requestHasPage(req RequestSpec) bool {
	for _, params := range []map[string]string{req.Query, req.Form} {
		for _, value := range params {
			if value == "{{page}}" {
				return true
			}
		}
	}
	return req.PagePath != ""
}

func (p *Provider) executeSearchRequest(ctx context.Context, req RequestSpec, scope TemplateScope, vars TemplateVars) (Response, error) {
	targetURL, err := ExpandRequestURL(p.manifest.Provider.BaseURL, toRequestTemplate(req), scope, vars)
	if err != nil {
		return Response{}, err
	}
	if req.Method == http.MethodPost {
		form, err := expandQueryTemplate(req.Form, allowedPlaceholdersForScope(scope), vars, p.domain, req.OmitPageOnFirst)
		if err != nil {
			return Response{}, err
		}
		return p.runner.DoPostForm(ctx, targetURL, form, nil)
	}
	return p.runner.DoGet(ctx, targetURL, nil)
}

func fillMissingConsoleName(results []domain.SearchResult, canonicalConsole string, mapping domain.ConsoleProvider, p *Provider) {
	name := strings.TrimSpace(canonicalConsole)
	if name == "" {
		return
	}
	for i := range results {
		if (results[i].Console == nil || strings.TrimSpace(*results[i].Console) == "") &&
			results[i].URL != nil &&
			p.MatchesConsoleURL(*results[i].URL, mapping) {
			cn := name
			results[i].Console = &cn
		}
	}
}

func (p *Provider) searchCatalogConsole(ctx context.Context, consoleEntry domain.ConsoleEntry, mapping domain.ConsoleProvider, query string, page int) (domain.SearchPage, error) {
	browse := p.manifest.Search.CatalogBrowse
	browseActive := browse != nil && strings.TrimSpace(query) == ""
	if browseActive && browse.Request != nil {
		return p.searchConfiguredCatalogBrowse(ctx, consoleEntry, mapping, page, *browse)
	}
	preparePage := page
	prepareQuery := query
	if browseActive {
		if page > len(browse.Values) {
			return domain.SearchPage{
				Results: []domain.SearchResult{},
				Page:    page,
				HasNext: false,
			}, nil
		}
		// The YAML-defined sequence owns pagination for empty-query browsing.
		// Prepare page 1 so the legacy catalog page parameter is not emitted.
		preparePage = 1
		prepareQuery = ""
	}

	prepared, err := catalog.PrepareProviderRequestWithHost(mapping, p.CatalogHost(), preparePage, prepareQuery)
	if err != nil {
		return domain.SearchPage{}, err
	}
	if browseActive {
		prepared.Params[browse.QueryParam] = browse.Values[page-1]
	}
	if prepared.UnpaginatedSearch && page > 1 {
		return domain.SearchPage{
			Results: []domain.SearchResult{},
			Page:    page,
			HasNext: false,
		}, nil
	}

	targetParsed, err := url.Parse(prepared.URL)
	if err != nil {
		return domain.SearchPage{}, err
	}
	if cp := strings.TrimSpace(p.manifest.Search.CatalogPath); cp != "" {
		targetParsed.Path = cp
		targetParsed.RawPath = ""
	}
	if len(prepared.Params) > 0 {
		q := targetParsed.Query()
		for k, v := range prepared.Params {
			q.Set(k, v)
		}
		targetParsed.RawQuery = q.Encode()
	}

	finalURL := targetParsed.String()
	verified, verifyErr := netsec.ValidateHTTPSURL(finalURL)
	if verifyErr != nil || normalizeHost(verified.Hostname()) != p.domain {
		return domain.SearchPage{}, &RequestError{
			Category: ErrCategoryUnsafeURL,
			Host:     p.domain,
			Message:  "catalog search URL failed host or scheme validation",
			Err:      verifyErr,
		}
	}

	reqCtx, cancel := p.withBudgetContext(ctx)
	defer cancel()

	resp, err := p.runner.DoGet(reqCtx, finalURL, nil)
	if err != nil {
		if p.manifest.Search.EmptyOn404 && isNotFoundRequestError(err) {
			return domain.SearchPage{
				Results: []domain.SearchResult{},
				Page:    page,
				HasNext: false,
			}, nil
		}
		return domain.SearchPage{}, err
	}

	body := string(resp.Body)
	results, err := ExtractSearchResults(p.manifest, body, resp.FinalURL)
	if err != nil {
		return domain.SearchPage{}, err
	}

	safe := make([]domain.SearchResult, 0, len(results))
	for _, r := range results {
		if r.URL != nil && p.ValidateResultURL(*r.URL) {
			if p.PreFilterBeforeEnrich() && !p.MatchesConsoleURL(*r.URL, mapping) {
				continue
			}
			safe = append(safe, r)
		}
	}

	if p.manifest.Search.Enrich != nil {
		_, hasMoreTime := providers.BudgetDeadline(p.manifest.Provider.SearchBudgetSeconds)
		safe = executeSearchEnrich(reqCtx, p, safe, hasMoreTime)
	}
	fillMissingConsoleName(safe, consoleEntry.Name, mapping, p)

	var hasNext bool
	if browseActive {
		hasNext = page < len(browse.Values)
	} else if prepared.UnpaginatedSearch {
		hasNext = false
	} else if prepared.PaginationMode == "path" {
		if p.manifest.Search.Pagination != nil && p.manifest.Search.Pagination.Next != nil {
			hasNext = ExtractHasNextPage(p.manifest, body, resp.FinalURL)
		} else {
			hasNext = hasCatalogNextPage(body, resp.FinalURL, prepared.URL, page, prepared.PageParam, prepared.PaginationMode)
		}
	} else {
		hasNext = hasCatalogNextPage(body, resp.FinalURL, prepared.URL, page, prepared.PageParam, prepared.PaginationMode)
	}

	return domain.SearchPage{
		Results: safe,
		Page:    page,
		HasNext: hasNext,
	}, nil
}

func (p *Provider) searchConfiguredCatalogBrowse(
	ctx context.Context,
	consoleEntry domain.ConsoleEntry,
	mapping domain.ConsoleProvider,
	page int,
	browse CatalogBrowseSpec,
) (domain.SearchPage, error) {
	if page > browse.MaxPages {
		return domain.SearchPage{Results: []domain.SearchResult{}, Page: page, HasNext: false}, nil
	}

	targetURL, err := ExpandRequestURL(
		p.manifest.Provider.BaseURL,
		toRequestTemplate(*browse.Request),
		ScopeConsoleSearch,
		TemplateVars{Page: page, Console: mapping.ConsoleName},
	)
	if err != nil {
		return domain.SearchPage{}, err
	}

	reqCtx, cancel := p.withBudgetContext(ctx)
	defer cancel()
	resp, err := p.runner.DoGet(reqCtx, targetURL, nil)
	if err != nil {
		if p.manifest.Search.EmptyOn404 && isNotFoundRequestError(err) {
			return domain.SearchPage{Results: []domain.SearchResult{}, Page: page, HasNext: false}, nil
		}
		return domain.SearchPage{}, err
	}

	browseManifest := p.manifest
	browseManifest.Search.Results = *browse.Results
	body := string(resp.Body)
	if strings.EqualFold(strings.TrimSpace(browse.HTMLFragment), "table_rows") {
		body = "<table><tbody>" + body + "</tbody></table>"
	}
	results, err := ExtractSearchResults(browseManifest, body, resp.FinalURL)
	if err != nil {
		return domain.SearchPage{}, err
	}

	safe := make([]domain.SearchResult, 0, len(results))
	for _, result := range results {
		if result.URL != nil && p.ValidateResultURL(*result.URL) {
			safe = append(safe, result)
		}
	}
	fillMissingConsoleName(safe, consoleEntry.Name, mapping, p)

	return domain.SearchPage{
		Results: safe,
		Page:    page,
		HasNext: len(safe) > 0 && page < browse.MaxPages,
	}, nil
}

// Details fetches and extracts normalized game metadata and downloads for gameURL.
func (p *Provider) Details(ctx context.Context, gameURL string) (domain.GameDetails, error) {
	return p.DetailsStream(ctx, gameURL, nil)
}

// DetailsStream progressively emits game metadata and multi-step downloads when configured.
func (p *Provider) DetailsStream(
	ctx context.Context,
	gameURL string,
	emit func(domain.GameDetails),
) (domain.GameDetails, error) {
	if !p.ValidateResultURL(gameURL) {
		return domain.GameDetails{}, &Error{
			Category: CategoryUnsafeURL,
			Field:    "game_url",
			Message:  "game URL is not allowed for this provider",
		}
	}

	reqCtx, cancel := p.withBudgetContext(ctx)
	defer cancel()

	return executeDetailsWithPipeline(reqCtx, p, gameURL, emit)
}

// ResolveDownload resolves a selected file index using the provider's details/pipeline configuration.
func (p *Provider) ResolveDownload(ctx context.Context, gameURL string, fileIndex int, expectedFilename *string) (domain.ProviderDownload, error) {
	if !p.ValidateResultURL(gameURL) {
		return domain.ProviderDownload{}, &Error{
			Category: CategoryUnsafeURL,
			Field:    "game_url",
			Message:  "game URL is not allowed for this provider",
		}
	}
	reqCtx, cancel := p.withBudgetContext(ctx)
	defer cancel()
	return executeResolveDownload(reqCtx, p, gameURL, fileIndex, expectedFilename)
}

func (p *Provider) withBudgetContext(ctx context.Context) (context.Context, context.CancelFunc) {
	budget := time.Duration(p.manifest.Provider.SearchBudgetSeconds) * time.Second
	if budget <= 0 {
		return ctx, func() {}
	}
	if deadline, ok := ctx.Deadline(); ok && time.Until(deadline) <= budget {
		return ctx, func() {}
	}
	return context.WithTimeout(ctx, budget)
}

func toRequestTemplate(req RequestSpec) RequestTemplate {
	return RequestTemplate{
		Method:          req.Method,
		Path:            req.Path,
		PagePath:        req.PagePath,
		URL:             req.URL,
		Query:           req.Query,
		OmitPageOnFirst: req.OmitPageOnFirst,
	}
}

func isNotFoundRequestError(err error) bool {
	var reqErr *RequestError
	return errors.As(err, &reqErr) && reqErr != nil &&
		reqErr.Category == ErrCategoryUpstreamStatus &&
		reqErr.Status == http.StatusNotFound
}

func hasCatalogNextPage(htmlBody, effectiveURL, baseCatalogURL string, currentPage int, pageParam, mode string) bool {
	base, err := url.Parse(baseCatalogURL)
	if err != nil {
		return false
	}
	doc, err := goquery.NewDocumentFromReader(strings.NewReader(htmlBody))
	if err != nil {
		return false
	}
	nextStr := strconv.Itoa(currentPage + 1)
	wantQuery := ""
	if mode == "query" && pageParam != "" {
		wantQuery = nextStr
	}
	baseHost := netsec.NormalizeHostname(base.Hostname())
	basePath := strings.TrimRight(base.Path, "/")
	found := false
	doc.Find("a[href]").EachWithBreak(func(_ int, sel *goquery.Selection) bool {
		href, ok := sel.Attr("href")
		if !ok || strings.TrimSpace(href) == "" {
			return true
		}
		joined := htmlutil.SafeURLJoin(effectiveURL, href)
		if joined == "" {
			return true
		}
		cand, err := url.Parse(joined)
		if err != nil || cand.Scheme != "https" || netsec.NormalizeHostname(cand.Hostname()) != baseHost {
			return true
		}
		if mode == "query" {
			if strings.TrimRight(cand.Path, "/") == basePath && cand.Query().Get(pageParam) == wantQuery {
				found = true
				return false
			}
			return true
		}
		if strings.Contains(cand.Path, "/page/"+nextStr) || strings.HasSuffix(strings.TrimRight(cand.Path, "/"), "/"+nextStr) {
			found = true
			return false
		}
		return true
	})
	return found
}
