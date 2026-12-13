package ports

import (
	"context"

	"retrorb/api/internal/domain"
)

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

type ProgressiveDetailsProvider interface {
	DetailsStream(ctx context.Context, gameURL string, emit func(domain.GameDetails)) (domain.GameDetails, error)
}

type ConsoleSearchRuleProvider interface {
	CatalogHost() string
	MatchesConsoleURL(gameURL string, mapping domain.ConsoleProvider) bool
	PreFilterBeforeEnrich() bool
}

type ResultURLValidator interface {
	ValidateResultURL(rawURL string) bool
}

type CustomConsoleSearcher interface {
	SearchConsole(ctx context.Context, consoleEntry domain.ConsoleEntry, mapping domain.ConsoleProvider, query string, page int) (domain.SearchPage, error)
}

type RomCodeSpecProvider interface {
	RomCodeSpec() (host, pathPrefix, pathSuffix string)
}

type CustomDownloadResolver interface {
	ResolveDownload(ctx context.Context, gameURL string, fileIndex int, expectedFilename *string) (domain.ProviderDownload, error)
}

type DownloadHostPolicyProvider interface {
	AllowedDownloadHosts() []string
}

type DownloadChallengePolicyProvider interface {
	DownloadChallengeHosts() []string
}

type DownloadChallengeResolverProvider interface {
	DownloadChallengeResolver() string
}

type DownloadRetryPolicyProvider interface {
	DownloadRetryAttempts(host string) int
	IsDownloadBusyStatus(host string, status int) bool
}

type DownloadRetryDetailsProvider interface {
	DownloadRetryPolicy(host string) (domain.DownloadRetryPolicy, bool)
}

type DownloadProbePolicyProvider interface {
	DownloadProbePolicy() domain.DownloadProbePolicy
}

type ProviderRegistry interface {
	Get(id string) (Provider, bool)
	Keys() []string
	All() []Provider
}
