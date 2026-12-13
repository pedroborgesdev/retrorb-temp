package application

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/url"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"golang.org/x/net/html"

	"retrorb/api/internal/domain"
	"retrorb/api/internal/infrastructure/cache"
	"retrorb/api/internal/infrastructure/catalog"
	"retrorb/api/internal/infrastructure/htmlutil"
	"retrorb/api/internal/infrastructure/providers"
	"retrorb/api/internal/infrastructure/similarity"
	"retrorb/api/internal/ports"
)

const searchCacheTTL = 6 * time.Hour

type consoleSearchCacheEntry struct {
	Results []domain.SearchResult `json:"results"`
	HasNext bool                  `json:"has_next"`
}

// SearchService coordinates parallel global and console-filtered game searches.
type SearchService struct {
	registry      ports.ProviderRegistry
	catalogRepo   ports.ConsoleCatalogRepository
	clientFactory providers.HTTPClientFactory
	enricher      ports.MetadataEnricher
	cache         ports.LocalCache
	globalSF      cache.SingleFlight[domain.SourceSearchResult]
	consoleSF     cache.SingleFlight[consoleSearchCacheEntry]
	logger        *slog.Logger
}

// NewSearchService constructs a SearchService with injected providers, catalog, and HTTP factory.
func NewSearchService(
	registry ports.ProviderRegistry,
	catalogRepo ports.ConsoleCatalogRepository,
	clientFactory providers.HTTPClientFactory,
) *SearchService {
	if clientFactory == nil {
		clientFactory = providers.DefaultClientFactory
	}
	return &SearchService{
		registry:      registry,
		catalogRepo:   catalogRepo,
		clientFactory: clientFactory,
	}
}

// WithLogger attaches a structured logger to record upstream provider search failures.
func (s *SearchService) WithLogger(logger *slog.Logger) *SearchService {
	s.logger = logger
	return s
}

// WithMetadataEnricher attaches a canonical metadata enricher (e.g. LaunchBox) to grouped results.
func (s *SearchService) WithMetadataEnricher(enricher ports.MetadataEnricher) *SearchService {
	s.enricher = enricher
	return s
}

// WithCache attaches a persistent LocalCache for caching successful provider search pages.
func (s *SearchService) WithCache(localCache ports.LocalCache) *SearchService {
	s.cache = localCache
	return s
}

func (s *SearchService) logError(msg string, args ...any) {
	if s.logger != nil {
		s.logger.Error(msg, args...)
	}
}

func (s *SearchService) logUpstreamError(ctx context.Context, err error, msg string, args ...any) {
	if s.logger == nil || errors.Is(err, context.Canceled) || errors.Is(ctx.Err(), context.Canceled) {
		return
	}
	s.logger.Error(msg, args...)
}

// Search executes either a console-filtered catalog search or an aggregate query search.
func (s *SearchService) Search(ctx context.Context, req domain.ConsoleQuery) (domain.SearchResponse, error) {
	started := time.Now()
	query := strings.TrimSpace(req.Query)
	consoleName := strings.TrimSpace(req.ConsoleName)

	if (query == "" && consoleName == "") || utf8.RuneCountInString(query) > 200 {
		return domain.SearchResponse{}, domain.BadRequest("Enter a search query between 1 and 200 characters.")
	}
	if req.Page < 1 || req.Page > 500 {
		return domain.SearchResponse{}, domain.BadRequest("Page must be between 1 and 500.")
	}
	if req.Source != nil {
		if _, ok := s.registry.Get(*req.Source); !ok {
			return domain.SearchResponse{}, domain.BadRequest("Invalid source.")
		}
	}

	if consoleName != "" {
		resp, err := s.searchByConsole(ctx, query, consoleName, req.Source, req.Page, req.Refresh)
		if err != nil {
			s.logUpstreamError(ctx, err, "console catalog search failed", "category", "search", "console", consoleName, "query", query, "page", req.Page, "duration_ms", time.Since(started).Milliseconds(), "error", err)
			return resp, err
		}
		if s.logger != nil {
			s.logger.InfoContext(ctx, "console search completed", "category", "search", "console", consoleName, "query", query, "page", req.Page, "sources", len(resp.Sources), "groups", len(resp.Groups), "duration_ms", time.Since(started).Milliseconds())
		}
		return resp, nil
	}

	var selected []ports.Provider
	if req.Source != nil {
		prov, _ := s.registry.Get(*req.Source)
		selected = []ports.Provider{prov}
	} else {
		selected = s.registry.All()
	}

	type providerOutcome struct {
		key    string
		result domain.SourceSearchResult
	}
	outcomes := make([]providerOutcome, len(selected))
	var wg sync.WaitGroup
	for i, prov := range selected {
		wg.Add(1)
		go func(idx int, provider ports.Provider) {
			defer wg.Done()
			outcomes[idx] = providerOutcome{
				key:    provider.ID(),
				result: s.searchSingleProvider(ctx, provider, query, req.Page, req.Refresh),
			}
		}(i, prov)
	}
	wg.Wait()

	canon := s.loadCanonicalizer()
	sources := make(map[string]domain.SourceSearchResult, len(outcomes))
	totalResults := 0
	for _, out := range outcomes {
		for i := range out.result.Results {
			out.result.Results[i].Console = canon.CanonicalizePtr(out.result.Results[i].Console)
		}
		totalResults += len(out.result.Results)
		sources[out.key] = out.result
	}

	groups := s.buildGroups(ctx, sources, "")
	s.enrichSourceResults(ctx, sources, "")
	if s.logger != nil {
		s.logger.InfoContext(ctx, "global search completed", "category", "search", "query", query, "page", req.Page, "sources", len(sources), "results", totalResults, "groups", len(groups), "duration_ms", time.Since(started).Milliseconds())
	}
	return domain.SearchResponse{
		Query:   query,
		Sources: sources,
		Groups:  groups,
	}, nil
}

func (s *SearchService) searchSingleProvider(ctx context.Context, provider ports.Provider, query string, page int, refresh bool) domain.SourceSearchResult {
	cacheKey := fmt.Sprintf("global:%s:%s:%d", provider.ID(), strings.ToLower(strings.TrimSpace(query)), page)
	if s.cache != nil && !refresh {
		var cached domain.SourceSearchResult
		if s.cache.GetJSON(ctx, "search", cacheKey, &cached) && cached.Error == nil {
			return cached
		}
	}

	outcome, _ := s.globalSF.Do(cacheKey, func() (domain.SourceSearchResult, error) {
		res, err := provider.Search(ctx, query, page)
		if err != nil {
			s.logUpstreamError(ctx, err, "provider search failed", "category", "search", "provider", provider.ID(), "query", query, "page", page, "error", err)
			errMsg := fmt.Sprintf("Could not query %s. Please try again.", provider.Label())
			return domain.SourceSearchResult{
				Label:      provider.Label(),
				Results:    []domain.SearchResult{},
				Error:      &errMsg,
				Pagination: domain.Pagination{Page: page, HasNext: false},
			}, nil
		}
		results := res.Results
		if results == nil {
			results = []domain.SearchResult{}
		}
		out := domain.SourceSearchResult{
			Label:      provider.Label(),
			Results:    results,
			Error:      nil,
			Pagination: domain.Pagination{Page: res.Page, HasNext: res.HasNext},
		}
		if s.cache != nil {
			s.cache.SetJSON(ctx, "search", cacheKey, out, searchCacheTTL)
		}
		return out, nil
	})
	return outcome
}

func (s *SearchService) searchByConsole(
	ctx context.Context,
	query, consoleName string,
	sourceFilter *string,
	page int,
	refresh bool,
) (domain.SearchResponse, error) {
	consoleEntry, err := s.catalogRepo.ResolveConsole(consoleName)
	if err != nil {
		return domain.SearchResponse{}, err
	}

	mappings := make([]domain.ConsoleProvider, 0, len(consoleEntry.Providers))
	for _, m := range consoleEntry.Providers {
		if sourceFilter != nil && m.Name != *sourceFilter {
			continue
		}
		if s.registry != nil {
			if _, registered := s.registry.Get(m.Name); !registered {
				continue
			}
		}
		mappings = append(mappings, m)
	}

	type consoleOutcome struct {
		mapping domain.ConsoleProvider
		results []domain.SearchResult
		hasNext bool
		errMsg  *string
	}

	outcomes := make([]consoleOutcome, len(mappings))
	var wg sync.WaitGroup
	for i, mapping := range mappings {
		wg.Add(1)
		go func(idx int, m domain.ConsoleProvider) {
			defer wg.Done()
			results, hasNext, errMsg := s.fetchConsoleProviderCached(ctx, consoleEntry, m, page, query, refresh)
			outcomes[idx] = consoleOutcome{
				mapping: m,
				results: results,
				hasNext: hasNext,
				errMsg:  errMsg,
			}
		}(i, mapping)
	}
	wg.Wait()

	acceptedAliases := make(map[string]struct{}, len(consoleEntry.CorrelativeNames)+1)
	acceptedAliases[catalog.NormalizeName(consoleEntry.Name)] = struct{}{}
	for _, alias := range consoleEntry.CorrelativeNames {
		acceptedAliases[catalog.NormalizeName(alias)] = struct{}{}
	}

	sources := make(map[string]domain.SourceSearchResult, len(outcomes))
	for _, out := range outcomes {
		prov, ok := s.registry.Get(out.mapping.Name)
		label := out.mapping.Name
		if ok {
			label = prov.Label()
		}

		existing, seen := sources[out.mapping.Name]
		if !seen {
			existing = domain.SourceSearchResult{
				Label:      label,
				Results:    []domain.SearchResult{},
				Error:      nil,
				Pagination: domain.Pagination{Page: page, HasNext: false},
			}
		}

		filteredResults := filterResultsByConsole(out.results, acceptedAliases)
		for i := range filteredResults {
			canonical := consoleEntry.Name
			filteredResults[i].Console = &canonical
		}
		existing.Results = append(existing.Results, filteredResults...)
		if existing.Error == nil && out.errMsg != nil {
			existing.Error = out.errMsg
		}
		existing.Pagination.HasNext = existing.Pagination.HasNext || out.hasNext
		sources[out.mapping.Name] = existing
	}

	groups := s.buildGroups(ctx, sources, consoleEntry.Name)
	s.enrichSourceResults(ctx, sources, consoleEntry.Name)
	return domain.SearchResponse{
		Query:   query,
		Console: &consoleEntry.Name,
		Sources: sources,
		Groups:  groups,
	}, nil
}

func (s *SearchService) enrichSourceResults(ctx context.Context, sources map[string]domain.SourceSearchResult, ctxConsole string) {
	if s.enricher == nil || !s.enricher.IsReady() || len(sources) == 0 {
		return
	}
	for id, sr := range sources {
		if len(sr.Results) == 0 {
			continue
		}
		sr.Results = s.enricher.EnrichSearchResults(ctx, sr.Results, ctxConsole)
		sources[id] = sr
	}
}

// GroupResults runs the in-memory similarity grouping pipeline over an explicit batch of provider results,
// then enriches grouped canonical identities with LaunchBox metadata when ready.
func (s *SearchService) GroupResults(ctx context.Context, req domain.GroupRequest) domain.GroupResponse {
	canon := s.loadCanonicalizer()
	inputs := make([]similarity.InputItem, 0, len(req.Items))
	for _, it := range req.Items {
		provID := strings.TrimSpace(it.Provider)
		if provID == "" {
			continue
		}
		label := strings.TrimSpace(it.ProviderLabel)
		if label == "" && s.registry != nil {
			if prov, ok := s.registry.Get(provID); ok {
				label = prov.Label()
			}
		}
		if label == "" {
			label = provID
		}
		res := it.Result
		res.Console = canon.CanonicalizePtr(res.Console)
		inputs = append(inputs, similarity.InputItem{
			Provider:      provID,
			ProviderLabel: label,
			Result:        res,
		})
	}

	ctxConsole := ""
	if req.Console != nil {
		ctxConsole = canon.Canonicalize(*req.Console)
	}
	groups := similarity.Group(inputs, ctxConsole)
	policy := similarity.MetadataPolicyNone
	note := ""
	if s.enricher != nil && s.enricher.IsReady() {
		groups = s.enricher.EnrichGroupedGames(ctx, groups)
		policy = similarity.MetadataPolicyLaunchBox
		note = similarity.MetadataPolicyLaunchBoxNote
	}
	return domain.GroupResponse{
		MetadataPolicy: policy,
		MetadataNote:   note,
		Groups:         groups,
	}
}

func (s *SearchService) buildGroups(ctx context.Context, sources map[string]domain.SourceSearchResult, ctxConsole string) []domain.GroupedGame {
	if len(sources) == 0 {
		return nil
	}
	var inputs []similarity.InputItem
	seenProviders := make(map[string]struct{}, len(sources))
	if s.registry != nil {
		for _, prov := range s.registry.All() {
			sr, ok := sources[prov.ID()]
			if !ok {
				continue
			}
			seenProviders[prov.ID()] = struct{}{}
			label := sr.Label
			if label == "" {
				label = prov.Label()
			}
			for _, res := range sr.Results {
				inputs = append(inputs, similarity.InputItem{
					Provider:      prov.ID(),
					ProviderLabel: label,
					Result:        res,
				})
			}
		}
	}
	for id, sr := range sources {
		if _, ok := seenProviders[id]; ok {
			continue
		}
		label := sr.Label
		if label == "" {
			label = id
		}
		for _, res := range sr.Results {
			inputs = append(inputs, similarity.InputItem{
				Provider:      id,
				ProviderLabel: label,
				Result:        res,
			})
		}
	}
	groups := similarity.Group(inputs, ctxConsole)
	if s.enricher != nil && s.enricher.IsReady() {
		groups = s.enricher.EnrichGroupedGames(ctx, groups)
	}
	return groups
}

func (s *SearchService) fetchConsoleProviderCached(
	ctx context.Context,
	consoleEntry domain.ConsoleEntry,
	mapping domain.ConsoleProvider,
	page int,
	query string,
	refresh bool,
) ([]domain.SearchResult, bool, *string) {
	cacheKey := fmt.Sprintf(
		"console:%s:%s:%s:%s:%d",
		mapping.Name,
		strings.ToLower(strings.TrimSpace(consoleEntry.Name)),
		strings.ToLower(strings.TrimSpace(mapping.ConsoleName)),
		strings.ToLower(strings.TrimSpace(query)),
		page,
	)
	if s.cache != nil && !refresh {
		var cached consoleSearchCacheEntry
		if s.cache.GetJSON(ctx, "search", cacheKey, &cached) {
			return cached.Results, cached.HasNext, nil
		}
	}

	var errMsgOut *string
	entry, _ := s.consoleSF.Do(cacheKey, func() (consoleSearchCacheEntry, error) {
		results, hasNext, errMsg := s.fetchConsoleProvider(ctx, consoleEntry, mapping, page, query)
		if errMsg != nil {
			errMsgOut = errMsg
			return consoleSearchCacheEntry{}, errors.New(*errMsg)
		}
		out := consoleSearchCacheEntry{Results: results, HasNext: hasNext}
		if s.cache != nil {
			s.cache.SetJSON(ctx, "search", cacheKey, out, searchCacheTTL)
		}
		return out, nil
	})
	if errMsgOut != nil {
		return nil, false, errMsgOut
	}
	return entry.Results, entry.HasNext, nil
}

func (s *SearchService) fetchConsoleProvider(
	ctx context.Context,
	consoleEntry domain.ConsoleEntry,
	mapping domain.ConsoleProvider,
	page int,
	query string,
) ([]domain.SearchResult, bool, *string) {
	prov, ok := s.registry.Get(mapping.Name)
	if !ok {
		s.logError("console search provider not registered", "source", mapping.Name, "console", consoleEntry.Name)
		msg := fmt.Sprintf("Could not query %s.", mapping.Name)
		return nil, false, &msg
	}

	if custom, ok := prov.(ports.CustomConsoleSearcher); ok {
		searchPage, err := custom.SearchConsole(ctx, consoleEntry, mapping, query, page)
		if err != nil {
			s.logUpstreamError(ctx, err, "console custom search failed", "source", prov.ID(), "console", consoleEntry.Name, "query", query, "page", page, "error", err)
			msg := fmt.Sprintf("Could not query %s.", prov.Label())
			return nil, false, &msg
		}
		expectedHost := catalog.ProviderCatalogHost(prov)
		safe := sanitizeConsoleResultURLs(searchPage.Results, expectedHost, prov)
		restoreConsoleFromURLs(safe, consoleEntry.Name, mapping, prov)
		return safe, searchPage.HasNext, nil
	}

	expectedHost := catalog.ProviderCatalogHost(prov)
	prepared, err := catalog.PrepareProviderRequestWithHost(mapping, expectedHost, page, query)
	if err != nil {
		s.logError("console search request prepare failed", "source", mapping.Name, "console", consoleEntry.Name, "page", page, "error", err)
		msg := fmt.Sprintf("Could not query %s.", mapping.Name)
		return nil, false, &msg
	}
	if prepared.UnpaginatedSearch && page > 1 {
		return []domain.SearchResult{}, false, nil
	}

	_, hasMoreTime := providers.BudgetDeadline(prov.SearchBudgetSeconds())
	client := s.clientFactory(time.Duration(prov.RequestTimeoutSeconds()) * time.Second)
	body, err := providers.DoGet(ctx, client, prepared.URL, prepared.Params, prov.RequestHeaders(), prov.Label())
	if err != nil {
		s.logUpstreamError(ctx, err, "console provider fetch failed", "source", prov.ID(), "console", consoleEntry.Name, "url", prepared.URL, "page", page, "error", err)
		msg := fmt.Sprintf("Could not query %s.", mapping.Name)
		return nil, false, &msg
	}

	ruled, hasRules := prov.(ports.ConsoleSearchRuleProvider)
	results := prov.ParseSearchResults(body)
	results = sanitizeConsoleResultURLs(results, expectedHost, prov)
	restoreConsoleFromURLs(results, consoleEntry.Name, mapping, prov)
	if hasRules && ruled.PreFilterBeforeEnrich() {
		preFiltered := make([]domain.SearchResult, 0, len(results))
		for _, r := range results {
			if r.URL != nil && ruled.MatchesConsoleURL(*r.URL, mapping) {
				preFiltered = append(preFiltered, r)
			}
		}
		results = preFiltered
	}

	results = prov.EnrichConsoleResults(ctx, results, hasMoreTime)
	if hasRules && ruled.PreFilterBeforeEnrich() {
		restoreConsoleFromURLs(results, consoleEntry.Name, mapping, prov)
	}

	var hasNext bool
	if prepared.UnpaginatedSearch {
		hasNext = false
	} else if prepared.PaginationMode == "path" {
		hasNext = prov.HasNextPage(body, page)
	} else {
		hasNext = hasNextQueryPage(body, prepared.URL, page, prepared.PageParam)
	}

	return results, hasNext, nil
}

func sanitizeConsoleResultURLs(results []domain.SearchResult, expectedHost string, prov ports.Provider) []domain.SearchResult {
	safe := make([]domain.SearchResult, 0, len(results))
	for _, r := range results {
		if r.URL == nil {
			continue
		}
		if providers.SanitizeProviderResultURL(*r.URL, expectedHost, prov) {
			safe = append(safe, r)
		}
	}
	return safe
}

func restoreConsoleFromURLs(results []domain.SearchResult, canonicalConsole string, mapping domain.ConsoleProvider, prov ports.Provider) {
	ruled, hasRules := prov.(ports.ConsoleSearchRuleProvider)
	if !hasRules {
		return
	}
	fallbackConsole := strings.TrimSpace(canonicalConsole)
	if fallbackConsole == "" {
		fallbackConsole = mapping.ConsoleName
	}
	for i := range results {
		if (results[i].Console == nil || strings.TrimSpace(*results[i].Console) == "") &&
			results[i].URL != nil &&
			ruled.MatchesConsoleURL(*results[i].URL, mapping) {
			cn := fallbackConsole
			results[i].Console = &cn
		}
	}
}

func filterResultsByConsole(results []domain.SearchResult, accepted map[string]struct{}) []domain.SearchResult {
	filtered := make([]domain.SearchResult, 0, len(results))
	for _, r := range results {
		if r.Console == nil {
			continue
		}
		if _, ok := accepted[catalog.NormalizeName(*r.Console)]; ok {
			filtered = append(filtered, r)
		}
	}
	return filtered
}

func hasNextQueryPage(pageHTML, currentURL string, currentPage int, pageParam string) bool {
	base, err := url.Parse(currentURL)
	if err != nil {
		return false
	}
	doc, err := htmlutil.ParseHTML(pageHTML)
	if err != nil {
		return false
	}
	expectedPage := fmt.Sprintf("%d", currentPage+1)
	basePath := strings.TrimRight(base.Path, "/")
	for _, a := range htmlutil.FindAll(doc, func(n *html.Node) bool { return n.Data == "a" }) {
		href, ok := htmlutil.Attr(a, "href")
		if !ok || href == "" {
			continue
		}
		joined := htmlutil.SafeURLJoin(currentURL, href)
		if joined == "" {
			continue
		}
		cand, err := url.Parse(joined)
		if err != nil {
			continue
		}
		if cand.Scheme == "https" &&
			cand.Hostname() == base.Hostname() &&
			strings.TrimRight(cand.Path, "/") == basePath &&
			cand.Query().Get(pageParam) == expectedPage {
			return true
		}
	}
	return false
}

type consoleCanonicalizer struct {
	exact     map[string]string
	aliases   map[string]string
	ambiguous map[string]struct{}
}

func (s *SearchService) loadCanonicalizer() consoleCanonicalizer {
	if s.catalogRepo == nil {
		return consoleCanonicalizer{}
	}
	cat, err := s.catalogRepo.Load()
	if err != nil {
		return consoleCanonicalizer{}
	}

	canon := consoleCanonicalizer{
		exact:     make(map[string]string, len(cat.Consoles)),
		aliases:   make(map[string]string, len(cat.Consoles)*4),
		ambiguous: make(map[string]struct{}),
	}
	addAlias := func(alias, canonical string) {
		key := catalog.NormalizeName(alias)
		if key == "" {
			return
		}
		if _, isAmbig := canon.ambiguous[key]; isAmbig {
			return
		}
		if prev, exists := canon.aliases[key]; exists && prev != canonical {
			delete(canon.aliases, key)
			canon.ambiguous[key] = struct{}{}
			return
		}
		canon.aliases[key] = canonical
	}

	for _, entry := range cat.Consoles {
		name := strings.TrimSpace(entry.Name)
		if name == "" {
			continue
		}
		canon.exact[catalog.NormalizeName(name)] = name
		for _, alias := range entry.CorrelativeNames {
			addAlias(alias, name)
		}
		for _, prov := range entry.Providers {
			addAlias(prov.ConsoleName, name)
		}
	}
	return canon
}

func (c consoleCanonicalizer) Canonicalize(raw string) string {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" || (len(c.exact) == 0 && len(c.aliases) == 0) {
		return trimmed
	}
	key := catalog.NormalizeName(trimmed)
	if canonical, ok := c.exact[key]; ok {
		return canonical
	}
	if _, isAmbig := c.ambiguous[key]; !isAmbig {
		if canonical, ok := c.aliases[key]; ok {
			return canonical
		}
	}
	return trimmed
}

func (c consoleCanonicalizer) CanonicalizePtr(raw *string) *string {
	if raw == nil {
		return nil
	}
	canonical := c.Canonicalize(*raw)
	if canonical == "" {
		return nil
	}
	return &canonical
}
