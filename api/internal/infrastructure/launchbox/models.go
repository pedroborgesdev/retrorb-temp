package launchbox

import (
	"net/url"
	"strings"
)

// ImageBaseURL is the validated LaunchBox Games Database CDN origin for GameImage filenames.
const ImageBaseURL = "https://images.launchbox-app.com/"

// BuildImageURL constructs a public LaunchBox image URL preserving folder slashes if present.
func BuildImageURL(fileName string) string {
	trimmed := strings.TrimSpace(strings.TrimLeft(fileName, "/"))
	if trimmed == "" {
		return ""
	}
	parts := strings.Split(trimmed, "/")
	for i, part := range parts {
		parts[i] = url.PathEscape(part)
	}
	return ImageBaseURL + strings.Join(parts, "/")
}

// --- Raw LaunchBox XML entities (verified against Metadata.xml, Mame.xml, Files.xml) ---

type XMLGame struct {
	DatabaseID           int64    `xml:"DatabaseID"`
	Name                 string   `xml:"Name"`
	Platform             string   `xml:"Platform"`
	Overview             string   `xml:"Overview"`
	ReleaseDate          string   `xml:"ReleaseDate"`
	ReleaseYear          *int     `xml:"ReleaseYear"`
	ReleaseType          string   `xml:"ReleaseType"`
	Developer            string   `xml:"Developer"`
	Publisher            string   `xml:"Publisher"`
	Genres               string   `xml:"Genres"`
	ESRB                 string   `xml:"ESRB"`
	CommunityRating      *float64 `xml:"CommunityRating"`
	CommunityRatingCount *int     `xml:"CommunityRatingCount"`
	MaxPlayers           *int     `xml:"MaxPlayers"`
	Cooperative          *bool    `xml:"Cooperative"`
	DOS                  *bool    `xml:"DOS"`
	VideoURL             string   `xml:"VideoURL"`
	WikipediaURL         string   `xml:"WikipediaURL"`
	SteamAppID           string   `xml:"SteamAppId"`
	SetupFile            string   `xml:"SetupFile"`
	SetupMD5             string   `xml:"SetupMD5"`
	StartupFile          string   `xml:"StartupFile"`
	StartupMD5           string   `xml:"StartupMD5"`
	StartupParameters    string   `xml:"StartupParameters"`
}

type XMLGameAlternateName struct {
	DatabaseID    int64  `xml:"DatabaseID"`
	AlternateName string `xml:"AlternateName"`
	Region        string `xml:"Region"`
}

type XMLGameImage struct {
	DatabaseID int64  `xml:"DatabaseID"`
	FileName   string `xml:"FileName"`
	Type       string `xml:"Type"`
	Region     string `xml:"Region"`
	CRC32      string `xml:"CRC32"`
}

type XMLPlatform struct {
	Name           string `xml:"Name"`
	Emulated       *bool  `xml:"Emulated"`
	ReleaseDate    string `xml:"ReleaseDate"`
	Developer      string `xml:"Developer"`
	Manufacturer   string `xml:"Manufacturer"`
	Cpu            string `xml:"Cpu"`
	Memory         string `xml:"Memory"`
	Graphics       string `xml:"Graphics"`
	Sound          string `xml:"Sound"`
	Display        string `xml:"Display"`
	Media          string `xml:"Media"`
	MaxControllers string `xml:"MaxControllers"`
	Notes          string `xml:"Notes"`
	Category       string `xml:"Category"`
	UseMameFiles   *bool  `xml:"UseMameFiles"`
}

type XMLPlatformAlternateName struct {
	Name      string `xml:"Name"`
	Alternate string `xml:"Alternate"`
}

type XMLEmulator struct {
	Name                     string `xml:"Name"`
	CommandLine              string `xml:"CommandLine"`
	ApplicableFileExtensions string `xml:"ApplicableFileExtensions"`
	URL                      string `xml:"URL"`
	BinaryFileName           string `xml:"BinaryFileName"`
	NoQuotes                 *bool  `xml:"NoQuotes"`
	NoSpace                  *bool  `xml:"NoSpace"`
	HideConsole              *bool  `xml:"HideConsole"`
	FileNameOnly             *bool  `xml:"FileNameOnly"`
	AutoExtract              *bool  `xml:"AutoExtract"`
}

type XMLEmulatorPlatform struct {
	Emulator                 string `xml:"Emulator"`
	Platform                 string `xml:"Platform"`
	CommandLine              string `xml:"CommandLine"`
	ApplicableFileExtensions string `xml:"ApplicableFileExtensions"`
	Recommended              *bool  `xml:"Recommended"`
	RequiredBiosFile         string `xml:"RequiredBiosFile"`
}

type XMLMameFile struct {
	FileName     string `xml:"FileName"`
	Name         string `xml:"Name"`
	Status       string `xml:"Status"`
	Developer    string `xml:"Developer"`
	Publisher    string `xml:"Publisher"`
	Year         string `xml:"Year"`
	Genre        string `xml:"Genre"`
	PlayMode     string `xml:"PlayMode"`
	Language     string `xml:"Language"`
	Region       string `xml:"Region"`
	Series       string `xml:"Series"`
	Source       string `xml:"Source"`
	Version      string `xml:"Version"`
	CloneOf      string `xml:"CloneOf"`
	IsMechanical *bool  `xml:"IsMechanical"`
	IsBootleg    *bool  `xml:"IsBootleg"`
	IsPrototype  *bool  `xml:"IsPrototype"`
	IsHack       *bool  `xml:"IsHack"`
	IsMature     *bool  `xml:"IsMature"`
	IsQuiz       *bool  `xml:"IsQuiz"`
	IsFruit      *bool  `xml:"IsFruit"`
	IsCasino     *bool  `xml:"IsCasino"`
	IsRhythm     *bool  `xml:"IsRhythm"`
	IsTableTop   *bool  `xml:"IsTableTop"`
	IsPlayChoice *bool  `xml:"IsPlayChoice"`
	IsMahjong    *bool  `xml:"IsMahjong"`
	IsNonArcade  *bool  `xml:"IsNonArcade"`
}

type XMLControllerSupport struct {
	FileName           string `xml:"FileName"`
	ControllerName     string `xml:"ControllerName"`
	ControllerCategory string `xml:"ControllerCategory"`
	Required           *bool  `xml:"Required"`
}

type XMLMameListItem struct {
	FileName string `xml:"FileName"`
	GameName string `xml:"GameName"`
	ListName string `xml:"ListName"`
}

type XMLFile struct {
	Platform string `xml:"Platform"`
	FileName string `xml:"FileName"`
	GameName string `xml:"GameName"`
}

// --- API JSON Response DTOs ---

type AlternateNameDTO struct {
	Name   string  `json:"name"`
	Region *string `json:"region,omitempty"`
}

type ImageDTO struct {
	Type     string  `json:"type"`
	Region   *string `json:"region,omitempty"`
	FileName string  `json:"file_name"`
	CRC32    *string `json:"crc32,omitempty"`
	URL      string  `json:"url"`
}

type ExternalLinksDTO struct {
	WikipediaURL *string `json:"wikipedia_url,omitempty"`
	VideoURL     *string `json:"video_url,omitempty"`
	SteamURL     *string `json:"steam_url,omitempty"`
}

type GameSummary struct {
	DatabaseID           int64    `json:"database_id"`
	Name                 string   `json:"name"`
	Platform             string   `json:"platform"`
	AlternateNames       []string `json:"alternate_names,omitempty"`
	ReleaseDate          *string  `json:"release_date,omitempty"`
	ReleaseYear          *int     `json:"release_year,omitempty"`
	ReleaseType          *string  `json:"release_type,omitempty"`
	Developer            *string  `json:"developer,omitempty"`
	Publisher            *string  `json:"publisher,omitempty"`
	Genres               []string `json:"genres,omitempty"`
	ESRB                 *string  `json:"esrb,omitempty"`
	CommunityRating      *float64 `json:"community_rating,omitempty"`
	CommunityRatingCount *int     `json:"community_rating_count,omitempty"`
	MaxPlayers           *int     `json:"max_players,omitempty"`
	Cooperative          *bool    `json:"cooperative,omitempty"`
	Overview             *string  `json:"overview,omitempty"`
	PrimaryImageURL      *string  `json:"primary_image_url,omitempty"`
	ImageCount           int      `json:"image_count"`
	MatchType            string   `json:"match_type,omitempty"`
	RelevanceScore       float64  `json:"relevance_score,omitempty"`
}

type SearchParams struct {
	Query       string
	Platform    string
	Region      string
	Year        *int
	Developer   string
	Publisher   string
	Genre       string
	ESRB        string
	MinRating   *float64
	MaxPlayers  *int
	MinPlayers  *int
	Cooperative *bool
	ReleaseType string
	DatabaseID  *int64
	Limit       int
	Page        int
}

type SearchResponse struct {
	Query          string         `json:"query,omitempty"`
	Page           int            `json:"page"`
	Limit          int            `json:"limit"`
	Total          int            `json:"total"`
	UsedFuzzy      bool           `json:"used_fuzzy"`
	LatencyMs      float64        `json:"latency_ms"`
	AppliedFilters map[string]any `json:"applied_filters,omitempty"`
	Results        []GameSummary  `json:"results"`
}

type GameDetail struct {
	DatabaseID           int64                 `json:"database_id"`
	Name                 string                `json:"name"`
	Platform             string                `json:"platform"`
	PlatformDetails      *PlatformDTO          `json:"platform_details,omitempty"`
	AlternateNames       []AlternateNameDTO    `json:"alternate_names,omitempty"`
	Overview             *string               `json:"overview,omitempty"`
	ReleaseDate          *string               `json:"release_date,omitempty"`
	ReleaseYear          *int                  `json:"release_year,omitempty"`
	ReleaseType          *string               `json:"release_type,omitempty"`
	Developer            *string               `json:"developer,omitempty"`
	Publisher            *string               `json:"publisher,omitempty"`
	Genres               []string              `json:"genres,omitempty"`
	GameModes            []string              `json:"game_modes,omitempty"`
	MaxPlayers           *int                  `json:"max_players,omitempty"`
	Cooperative          *bool                 `json:"cooperative,omitempty"`
	DOS                  *bool                 `json:"dos,omitempty"`
	ESRB                 *string               `json:"esrb,omitempty"`
	CommunityRating      *float64              `json:"community_rating,omitempty"`
	CommunityRatingCount *int                  `json:"community_rating_count,omitempty"`
	SteamAppID           *string               `json:"steam_app_id,omitempty"`
	ExternalLinks        *ExternalLinksDTO     `json:"external_links,omitempty"`
	ImageCount           int                   `json:"image_count"`
	ImagesByType         map[string][]ImageDTO `json:"images_by_type,omitempty"`
	KnownFiles           []string              `json:"known_files,omitempty"`
}

type GameImagesResponse struct {
	DatabaseID   int64                 `json:"database_id"`
	GameName     string                `json:"game_name"`
	Platform     string                `json:"platform"`
	Total        int                   `json:"total"`
	ImagesByType map[string][]ImageDTO `json:"images_by_type"`
	Images       []ImageDTO            `json:"images"`
}

type PlatformDTO struct {
	Name           string   `json:"name"`
	Category       *string  `json:"category,omitempty"`
	Developer      *string  `json:"developer,omitempty"`
	Manufacturer   *string  `json:"manufacturer,omitempty"`
	ReleaseDate    *string  `json:"release_date,omitempty"`
	Emulated       *bool    `json:"emulated,omitempty"`
	UseMameFiles   *bool    `json:"use_mame_files,omitempty"`
	Cpu            *string  `json:"cpu,omitempty"`
	Memory         *string  `json:"memory,omitempty"`
	Graphics       *string  `json:"graphics,omitempty"`
	Sound          *string  `json:"sound,omitempty"`
	Display        *string  `json:"display,omitempty"`
	Media          *string  `json:"media,omitempty"`
	MaxControllers *string  `json:"max_controllers,omitempty"`
	Notes          *string  `json:"notes,omitempty"`
	AlternateNames []string `json:"alternate_names,omitempty"`
	GameCount      int      `json:"game_count"`
}

type GenreDTO struct {
	Name      string `json:"name"`
	GameCount int    `json:"game_count"`
}

type FiltersResponse struct {
	Platforms    []string `json:"platforms"`
	Genres       []string `json:"genres"`
	ESRB         []string `json:"esrb_ratings"`
	ReleaseTypes []string `json:"release_types"`
	Regions      []string `json:"regions"`
	ImageTypes   []string `json:"image_types"`
	MinYear      *int     `json:"min_year,omitempty"`
	MaxYear      *int     `json:"max_year,omitempty"`
	MaxPlayers   []int    `json:"max_players"`
}

type LatencyStats struct {
	QueryCount int64   `json:"query_count"`
	AvgMs      float64 `json:"avg_ms"`
	MinMs      float64 `json:"min_ms"`
	MaxMs      float64 `json:"max_ms"`
	LastMs     float64 `json:"last_ms"`
}

type MemoryStats struct {
	AllocBytes      uint64  `json:"alloc_bytes"`
	AllocMB         float64 `json:"alloc_mb"`
	TotalAllocBytes uint64  `json:"total_alloc_bytes"`
	SysBytes        uint64  `json:"sys_bytes"`
	SysMB           float64 `json:"sys_mb"`
	HeapObjects     uint64  `json:"heap_objects"`
	NumGC           uint32  `json:"num_gc"`
}

type StatsResponse struct {
	GamesCount          int64        `json:"games_count"`
	PlatformsCount      int64        `json:"platforms_count"`
	ImagesCount         int64        `json:"images_count"`
	AlternateNamesCount int64        `json:"alternate_names_count"`
	EmulatorsCount      int64        `json:"emulators_count"`
	MameFilesCount      int64        `json:"mame_files_count"`
	GameFilesCount      int64        `json:"game_files_count"`
	ZipSizeBytes        int64        `json:"zip_size_bytes"`
	ExtractedSizeBytes  int64        `json:"extracted_size_bytes"`
	DatabaseSizeBytes   int64        `json:"database_size_bytes"`
	DownloadDurationMs  int64        `json:"download_duration_ms"`
	ImportDurationMs    int64        `json:"import_duration_ms"`
	LastUpdated         string       `json:"last_updated"`
	ImageCDNBaseURL     string       `json:"image_cdn_base_url"`
	SearchLatency       LatencyStats `json:"search_latency"`
	Memory              MemoryStats  `json:"memory"`
}

type ImportResult struct {
	Status             string `json:"status"`
	Downloaded         bool   `json:"downloaded"`
	ZipSizeBytes       int64  `json:"zip_size_bytes"`
	ExtractedSizeBytes int64  `json:"extracted_size_bytes"`
	DatabaseSizeBytes  int64  `json:"database_size_bytes"`
	DownloadDurationMs int64  `json:"download_duration_ms"`
	ImportDurationMs   int64  `json:"import_duration_ms"`
	GamesCount         int64  `json:"games_count"`
	LastUpdated        string `json:"last_updated"`
}
