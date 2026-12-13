package domain

// DownloadDetails represents a downloadable file entry returned by /api/game.
// Nullable fields omit omitempty so JSON explicitly emits null when absent.
type DownloadDetails struct {
	Filename            *string           `json:"filename"`
	Type                *string           `json:"type"`
	Size                *string           `json:"size"`
	DownloadURL         *string           `json:"download_url"`
	AvailabilityReason  string            `json:"availability_reason,omitempty"`
	CanResolveChallenge bool              `json:"can_resolve_challenge,omitempty"`
	Provider            string            `json:"provider,omitempty"`
	ProviderLabel       string            `json:"provider_label,omitempty"`
	Code                *string           `json:"code,omitempty"`
	ProbeMethod         string            `json:"-"`
	ProbeFormData       map[string]string `json:"-"`
	ProbeReferer        string            `json:"-"`
}

// GameDetails holds normalized metadata and downloads for a game page.
// Nullable fields omit omitempty to match frontend Zod schemas expecting explicit nulls.
type GameDetails struct {
	Name           *string           `json:"name"`
	Console        *string           `json:"console,omitempty"`
	Description    *string           `json:"description"`
	AIDescription  *string           `json:"ai_description,omitempty"`
	AIModel        *string           `json:"ai_model,omitempty"`
	AccentColor    *string           `json:"accent_color,omitempty"`
	ReleaseDate    *string           `json:"release_date"`
	ReviewsCount   *int              `json:"reviews_count"`
	StarsRate      *float64          `json:"stars_rate"`
	Publisher      *string           `json:"publisher"`
	Regions        []string          `json:"regions"`
	Icon           *string           `json:"icon"`
	OriginalIcon   *string           `json:"original_icon,omitempty"`
	Box3D          *string           `json:"box_3d,omitempty"`
	Background     *string           `json:"background,omitempty"`
	ClearLogo      *string           `json:"clear_logo,omitempty"`
	Screenshots    []string          `json:"screenshots"`
	Downloads      []DownloadDetails `json:"downloads"`
	Developer      *string           `json:"developer,omitempty"`
	Genres         []string          `json:"genres,omitempty"`
	ESRB           *string           `json:"esrb,omitempty"`
	MaxPlayers     *int              `json:"max_players,omitempty"`
	Cooperative    *bool             `json:"cooperative,omitempty"`
	LaunchBoxID    *int64            `json:"launchbox_id,omitempty"`
	MetadataSource *string           `json:"metadata_source,omitempty"`
}

// GameResponse is the response envelope for GET /api/game.
type GameResponse struct {
	Source string      `json:"source"`
	Label  string      `json:"label"`
	Game   GameDetails `json:"game"`
}
