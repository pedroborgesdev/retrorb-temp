package ports

import (
	"context"

	"retrorb/api/internal/domain"
)

type GameLookupHint struct {
	Title       string
	Platform    string
	LaunchBoxID int64
}

type MetadataEnricher interface {
	IsReady() bool
	EnrichSearchResults(ctx context.Context, results []domain.SearchResult, ctxConsole string) []domain.SearchResult
	EnrichGroupedGames(ctx context.Context, groups []domain.GroupedGame) []domain.GroupedGame
	EnrichGameDetails(ctx context.Context, details domain.GameDetails, hint GameLookupHint) domain.GameDetails
}
