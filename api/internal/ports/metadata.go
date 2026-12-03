package ports

import (
	"context"

	"retromancy/api/internal/domain"
)

// GameLookupHint passes canonical identity context from grouped search or UI links into details enrichment.
type GameLookupHint struct {
	Title       string
	Platform    string
	LaunchBoxID int64
}

// MetadataEnricher overlays canonical metadata (e.g. LaunchBox) onto grouped search items and game details,
// preserving provider-specific download/file data and falling back to provider metadata on missing fields.
type MetadataEnricher interface {
	IsReady() bool
	EnrichGroupedGames(ctx context.Context, groups []domain.GroupedGame) []domain.GroupedGame
	EnrichGameDetails(ctx context.Context, details domain.GameDetails, hint GameLookupHint) domain.GameDetails
}
