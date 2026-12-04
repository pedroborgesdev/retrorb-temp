package domain

// InstalledFile describes a locally downloaded ROM file inside ROMS/<Console>/<Code>/.
type InstalledFile struct {
	Filename     string  `json:"filename"`
	Path         string  `json:"path"`
	SizeBytes    int64   `json:"size_bytes"`
	SizeLabel    *string `json:"size_label,omitempty"`
	DownloadedAt string  `json:"downloaded_at"`
}

// InstalledImageRef links a remote artwork URL to its local resized disk-cache artifact.
type InstalledImageRef struct {
	URL         string  `json:"url"`
	CacheKey    string  `json:"cache_key"`
	CachePath   *string `json:"cache_path,omitempty"`
	ContentType *string `json:"content_type,omitempty"`
}

// InstalledImages groups all artwork assets and their local cache references saved in retrorb.json.
type InstalledImages struct {
	Icon         *InstalledImageRef  `json:"icon,omitempty"`
	OriginalIcon *InstalledImageRef  `json:"original_icon,omitempty"`
	Box3D        *InstalledImageRef  `json:"box_3d,omitempty"`
	Banner      *InstalledImageRef  `json:"banner,omitempty"`
	Background  *InstalledImageRef  `json:"background,omitempty"`
	ClearLogo   *InstalledImageRef  `json:"clear_logo,omitempty"`
	Screenshots []InstalledImageRef `json:"screenshots,omitempty"`
}

// InstalledMetadata preserves all collectible metadata about the installed game in retrorb.json.
type InstalledMetadata struct {
	Name           *string  `json:"name,omitempty"`
	Description    *string  `json:"description,omitempty"`
	AIDescription  *string  `json:"ai_description,omitempty"`
	AIModel        *string  `json:"ai_model,omitempty"`
	AccentColor    *string  `json:"accent_color,omitempty"`
	ReleaseDate    *string  `json:"release_date,omitempty"`
	ReviewsCount   *int     `json:"reviews_count,omitempty"`
	StarsRate      *float64 `json:"stars_rate,omitempty"`
	Publisher      *string  `json:"publisher,omitempty"`
	Developer      *string  `json:"developer,omitempty"`
	Genres         []string `json:"genres,omitempty"`
	ESRB           *string  `json:"esrb,omitempty"`
	MaxPlayers     *int     `json:"max_players,omitempty"`
	Cooperative    *bool    `json:"cooperative,omitempty"`
	Regions        []string `json:"regions,omitempty"`
	LaunchBoxID    *int64   `json:"launchbox_id,omitempty"`
	MetadataSource *string  `json:"metadata_source,omitempty"`
	Size           *string  `json:"size,omitempty"`
	Downloads      *int     `json:"downloads,omitempty"`
}

// InstalledGameManifest is the schema persisted as retrorb.json inside ROMS/<Console>/<Code>/.
type InstalledGameManifest struct {
	SchemaVersion int               `json:"schema_version"`
	Code          string            `json:"code"`
	Console       string            `json:"console"`
	Source        string            `json:"source"`
	SourceLabel   string            `json:"source_label,omitempty"`
	GameURL       *string           `json:"game_url,omitempty"`
	FileIndex     int               `json:"file_index"`
	Title         string            `json:"title"`
	InstalledAt   string            `json:"installed_at"`
	UpdatedAt     string            `json:"updated_at"`
	InstallDir    string            `json:"install_dir"`
	PrimaryFile   string            `json:"primary_file"`
	Files         []InstalledFile   `json:"files"`
	Metadata               InstalledMetadata `json:"metadata"`
	Images                 InstalledImages   `json:"images"`
	Antivirus              *AntivirusReport  `json:"antivirus,omitempty"`
	ActiveEmulationProfile string            `json:"active_emulation_profile,omitempty"`
	EmulationEngine        string            `json:"emulation_engine,omitempty"`
}

// InstallPrepareRequest resolves canonical console name and unique RO1- code prior to downloading.
type InstallPrepareRequest struct {
	Source    string  `json:"source"`
	GameURL   string  `json:"game_url"`
	FileIndex int     `json:"file_index"`
	Filename  string  `json:"filename"`
	Console   *string `json:"console,omitempty"`
	Code      *string `json:"code,omitempty"`
}

// InstallPrepareResponse returns the target folder structure ROMS/<Console>/<Code>/.
type InstallPrepareResponse struct {
	Code        string `json:"code"`
	Console     string `json:"console"`
	RelativeDir string `json:"relative_dir"`
	InstallDir  string `json:"install_dir"`
	Filename    string `json:"filename"`
}

// RegisterInstalledRequest persists retrorb.json for a completed ROM download.
type RegisterInstalledRequest struct {
	Code        string       `json:"code,omitempty"`
	Console     *string      `json:"console,omitempty"`
	Source      string       `json:"source"`
	SourceLabel string       `json:"source_label,omitempty"`
	GameURL     string       `json:"game_url"`
	FileIndex   int          `json:"file_index"`
	Title       string       `json:"title"`
	Icon        *string      `json:"icon,omitempty"`
	Filename    string       `json:"filename"`
	FilePath    string       `json:"file_path,omitempty"`
	SizeBytes   int64        `json:"size_bytes,omitempty"`
	SizeLabel   *string      `json:"size_label,omitempty"`
	Downloads   *int         `json:"downloads,omitempty"`
	Game        *GameDetails `json:"game,omitempty"`
}

// InstalledGamesResponse lists all installed games discovered under ROMSDir.
type InstalledGamesResponse struct {
	ROMSDir string                  `json:"roms_dir"`
	Games   []InstalledGameManifest `json:"games"`
}

// ServerDownloadTask mirrors the frontend DownloadTask contract for backend-managed ROM downloads.
type ServerDownloadTask struct {
	ID            string  `json:"id"`
	Source        string  `json:"source"`
	GameURL       string  `json:"gameUrl"`
	FileIndex     int     `json:"fileIndex"`
	Title         string  `json:"title"`
	Icon          *string `json:"icon"`
	Filename      string  `json:"filename"`
	Size          *string `json:"size"`
	Status        string  `json:"status"`
	ReceivedBytes int64   `json:"receivedBytes"`
	TotalBytes    *int64  `json:"totalBytes"`
	StartedAt     string  `json:"startedAt"`
	CompletedAt   *string `json:"completedAt"`
	Destination   *string `json:"destination"`
	Error         *string `json:"error"`
	Platform          string           `json:"platform"`
	RomCode           *string          `json:"romCode,omitempty"`
	ConsoleName       *string          `json:"consoleName,omitempty"`
	InstallDir        *string          `json:"installDir,omitempty"`
	SpeedBytesPerSec  *float64         `json:"speedBytesPerSec,omitempty"`
	ActiveConnections *int             `json:"activeConnections,omitempty"`
	Segmented         *bool            `json:"segmented,omitempty"`
	Resumed           *bool            `json:"resumed,omitempty"`
	SHA256            *string          `json:"sha256,omitempty"`
	Antivirus         *AntivirusReport `json:"antivirus,omitempty"`
}
