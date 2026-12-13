package ports

import (
	"context"

	"retrorb/api/internal/domain"
)

// Provider defines the contract every ROM source scraper must satisfy.
type Provider interface {
	ID() string
	Label() string
	Domain() string
	SearchBudgetSeconds() int
	RequestTimeoutSeconds() int
	RequestHeaders() map[string]string

	Search(ctx context.Context, query string, page int) (domain.SearchPage, error)
	Details(ctx context.Context, gameURL string) (domain.GameDetails, error)
	ParseSearchResults(htmlBody string) []domain.SearchResult
	HasNextPage(htmlBody string, currentPage int) bool
	EnrichConsoleResults(ctx context.Context, results []domain.SearchResult, hasMoreTime func() bool) []domain.SearchResult
}

// ProgressiveDetailsProvider can be implemented by providers that emit incremental
// game metadata and download options/links before all network hops complete.
type ProgressiveDetailsProvider interface {
	DetailsStream(ctx context.Context, gameURL string, emit func(domain.GameDetails)) (domain.GameDetails, error)
}

// ConsoleSearchRuleProvider can be implemented by providers that customize console-filtered
// catalog host validation, URL-to-console matching, or pre-enrichment filtering.
type ConsoleSearchRuleProvider interface {
	CatalogHost() string
	MatchesConsoleURL(gameURL string, mapping domain.ConsoleProvider) bool
	PreFilterBeforeEnrich() bool
}

// ResultURLValidator can be implemented by providers with extra structural checks on search result URLs.
type ResultURLValidator interface {
	ValidateResultURL(rawURL string) bool
}

// CustomConsoleSearcher can be implemented by providers that execute console-filtered searches
// directly instead of using the generic GET + HTML catalog runner.
type CustomConsoleSearcher interface {
	SearchConsole(ctx context.Context, consoleEntry domain.ConsoleEntry, mapping domain.ConsoleProvider, query string, page int) (domain.SearchPage, error)
}

// RomCodeSpecProvider can be implemented by providers to register compact URL prefix/suffix stripping in RO1/RO2 codes.
type RomCodeSpecProvider interface {
	RomCodeSpec() (host, pathPrefix, pathSuffix string)
}

// CustomDownloadResolver can be implemented by providers (e.g. WowRoms) whose download
// resolution requires form submission or multi-step AJAX not represented in Details alone.
type CustomDownloadResolver interface {
	ResolveDownload(ctx context.Context, gameURL string, fileIndex int, expectedFilename *string) (domain.ProviderDownload, error)
}

// DownloadHostPolicyProvider can be implemented by providers that restrict
// download URLs and redirects to an explicit host allowlist.
type DownloadHostPolicyProvider interface {
	AllowedDownloadHosts() []string
}

// DownloadChallengePolicyProvider identifies file hosts where a challenge may
// intermittently block an otherwise resolved download URL.
type DownloadChallengePolicyProvider interface {
	DownloadChallengeHosts() []string
}

// DownloadChallengeResolverProvider opts individual file hosts into an on-demand resolver.
type DownloadChallengeResolverProvider interface {
	DownloadChallengeResolver() string
}

// DownloadRetryPolicyProvider scopes download retries and temporarily busy
// probe responses to exact file hosts declared by a provider.
type DownloadRetryPolicyProvider interface {
	DownloadRetryAttempts(host string) int
	IsDownloadBusyStatus(host string, status int) bool
}

// DownloadRetryDetailsProvider exposes extended host-scoped retry, concurrency,
// cooldown, and JSON error parsing configuration from provider manifests.
type DownloadRetryDetailsProvider interface {
	DownloadRetryPolicy(host string) (domain.DownloadRetryPolicy, bool)
}

// DownloadProbePolicyProvider controls concurrency, spacing, timeout, or bypass
// for pre-flight download availability checks on game details.
type DownloadProbePolicyProvider interface {
	DownloadProbePolicy() domain.DownloadProbePolicy
}

// ProviderRegistry stores registered providers in a deterministic iteration order.
type ProviderRegistry interface {
	Get(id string) (Provider, bool)
	Keys() []string
	All() []Provider
}
