package domain

// SearchResult is the normalized game search item shared by all providers and endpoints.
// Nullable fields omit omitempty so JSON explicitly emits null.
type SearchResult struct {
	Title          *string  `json:"title"`
	OriginalTitle  *string  `json:"original_title,omitempty"`
	URL            *string  `json:"url"`
	Icon           *string  `json:"icon"`
	OriginalIcon   *string  `json:"original_icon,omitempty"`
	Console        *string  `json:"console"`
	Size           *string  `json:"size"`
	Downloads      *int     `json:"downloads"`
	LaunchBoxID    *int64   `json:"launchbox_id,omitempty"`
	StarsRate      *float64 `json:"stars_rate,omitempty"`
	ReviewsCount   *int     `json:"reviews_count,omitempty"`
	ReleaseDate    *string  `json:"release_date,omitempty"`
	Developer      *string  `json:"developer,omitempty"`
	Publisher      *string  `json:"publisher,omitempty"`
	Genres         []string `json:"genres,omitempty"`
	MetadataSource *string  `json:"metadata_source,omitempty"`
}

// SearchPage is a single paginated search result returned by a provider.
type SearchPage struct {
	Results []SearchResult
	Page    int
	HasNext bool
}

// Pagination holds pagination metadata in a source search payload.
type Pagination struct {
	Page    int  `json:"page"`
	HasNext bool `json:"has_next"`
}

// SourceSearchResult represents one provider's slice inside GET /api/search.
type SourceSearchResult struct {
	Label      string         `json:"label"`
	Results    []SearchResult `json:"results"`
	Error      *string        `json:"error"`
	Pagination Pagination     `json:"pagination"`
}

// SearchResponse is the top-level JSON response of GET /api/search.
type SearchResponse struct {
	Query   string                        `json:"query"`
	Console *string                       `json:"console,omitempty"`
	Sources map[string]SourceSearchResult `json:"sources"`
	Groups  []GroupedGame                 `json:"groups,omitempty"`
}

// GroupedVariant preserves a single provider's search entry inside a GroupedGame cluster.
type GroupedVariant struct {
	OriginalTitle string   `json:"original_title"`
	Provider      string   `json:"provider"`
	ProviderLabel string   `json:"provider_label"`
	URL           *string  `json:"url"`
	Icon          *string  `json:"icon"`
	Console       *string  `json:"console"`
	Size          *string  `json:"size"`
	Downloads     *int     `json:"downloads"`
	Region        *string  `json:"region,omitempty"`
	Tags          []string `json:"tags,omitempty"`
}

// GroupMetadataSource records which provider temporarily supplies complementary metadata.
type GroupMetadataSource struct {
	Provider string `json:"provider"`
	Label    string `json:"label"`
	Policy   string `json:"policy"`
	Note     string `json:"note"`
}

// AlgorithmMetrics holds inspectable similarity scores produced for a candidate pair.
type AlgorithmMetrics struct {
	DamerauLevenshtein float64 `json:"damerau_levenshtein"`
	TFIDFCosine        float64 `json:"tfidf_cosine"`
	NgramJaccard       float64 `json:"ngram_jaccard"`
	TokenSort          float64 `json:"token_sort"`
	TokenSet           float64 `json:"token_set"`
	JaroWinkler        float64 `json:"jaro_winkler"`
	Combined           float64 `json:"combined"`
}

// PairEvidence explains why two variants in a group were merged.
type PairEvidence struct {
	LeftTitle  string           `json:"left_title"`
	RightTitle string           `json:"right_title"`
	Reason     string           `json:"reason"`
	Metrics    AlgorithmMetrics `json:"metrics"`
}

// SimilarityEvidence exposes inspectable evidence and adaptive decision metadata for a group.
type SimilarityEvidence struct {
	BlockingKey       string         `json:"blocking_key"`
	DecisionMethod    string         `json:"decision_method"`
	AdaptiveThreshold *float64       `json:"adaptive_threshold,omitempty"`
	Pairs             []PairEvidence `json:"pairs,omitempty"`
}

// GroupedGame represents a unified game identity produced by similarity clustering.
type GroupedGame struct {
	ID             string              `json:"id"`
	Title          string              `json:"title"`
	CanonicalQuery string              `json:"canonical_query"`
	Platform       *string             `json:"platform"`
	Icon           *string             `json:"icon"`
	Size           *string             `json:"size"`
	Downloads      *int                `json:"downloads"`
	LaunchBoxID    *int64              `json:"launchbox_id,omitempty"`
	StarsRate      *float64            `json:"stars_rate,omitempty"`
	ReviewsCount   *int                `json:"reviews_count,omitempty"`
	ReleaseDate    *string             `json:"release_date,omitempty"`
	Developer      *string             `json:"developer,omitempty"`
	Publisher      *string             `json:"publisher,omitempty"`
	Genres         []string            `json:"genres,omitempty"`
	MetadataSource GroupMetadataSource `json:"metadata_source"`
	Variants       []GroupedVariant    `json:"variants"`
	Evidence       SimilarityEvidence  `json:"evidence"`
}

// GroupInputItem represents a provider result submitted to POST /api/search/group.
type GroupInputItem struct {
	Provider      string       `json:"provider"`
	ProviderLabel string       `json:"provider_label,omitempty"`
	Result        SearchResult `json:"result"`
}

// GroupRequest is the payload accepted by POST /api/search/group.
type GroupRequest struct {
	Console *string          `json:"console,omitempty"`
	Items   []GroupInputItem `json:"items"`
}

// GroupResponse is the JSON response returned by POST /api/search/group.
type GroupResponse struct {
	MetadataPolicy string        `json:"metadata_policy"`
	MetadataNote   string        `json:"metadata_note"`
	Groups         []GroupedGame `json:"groups"`
}

// PaginationConfig defines how a catalog provider paginates console listings.
type PaginationConfig struct {
	Mode        string `json:"mode"`
	URLTemplate string `json:"url_template,omitempty"`
	PageParam   string `json:"page_param,omitempty"`
}

// SearchConfig defines optional title filtering parameters for a catalog provider.
type SearchConfig struct {
	Param     string `json:"param"`
	URL       string `json:"url,omitempty"`
	Paginated *bool  `json:"paginated,omitempty"`
}

// ConsultConfig describes the HTTP GET blueprint for querying a provider console page.
type ConsultConfig struct {
	Method     string            `json:"method"`
	URL        string            `json:"url"`
	Params     map[string]string `json:"params"`
	Pagination PaginationConfig  `json:"pagination"`
	Search     *SearchConfig     `json:"search,omitempty"`
}

// ConsoleProvider maps one provider to a canonical console in the definitive catalog.
type ConsoleProvider struct {
	Name        string        `json:"name"`
	ConsoleName string        `json:"console_name"`
	Consult     ConsultConfig `json:"consult"`
}

// ConsoleEntry describes one platform in data/consoles-definitive.json.
type ConsoleEntry struct {
	Name             string            `json:"name"`
	Image            *string           `json:"image"`
	CorrelativeNames []string          `json:"correlative_names"`
	Providers        []ConsoleProvider `json:"providers"`
}

// ConsoleCatalog is the top-level payload returned by GET /api/consoles.
type ConsoleCatalog struct {
	Consoles []ConsoleEntry `json:"consoles"`
}

// ConsoleQuery is the domain request for searching games by query and/or console.
type ConsoleQuery struct {
	Query       string
	ConsoleName string
	Source      *string
	Page        int
	Refresh     bool
}
