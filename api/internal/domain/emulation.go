package domain

// EmulationEnvironment describes the host OS/architecture and RetroArch support status.
type EmulationEnvironment struct {
	OS              string `json:"os"`
	Arch            string `json:"arch"`
	LibretroOS      string `json:"libretro_os,omitempty"`
	LibretroArch    string `json:"libretro_arch,omitempty"`
	CoreExtension   string `json:"core_extension,omitempty"`
	RuntimeArtifact string `json:"runtime_artifact,omitempty"`
	Supported       bool   `json:"supported"`
	UnsupportedNote string `json:"unsupported_note,omitempty"`
}

// RuntimeVersionInfo summarizes a local or remote RetroArch runtime version.
type RuntimeVersionInfo struct {
	Version        string `json:"version"`
	BuildID        string `json:"build_id"`
	InstallKey     string `json:"install_key"`
	Channel        string `json:"channel"`
	Installed      bool   `json:"installed"`
	Preferred      bool   `json:"preferred"`
	Available      bool   `json:"available"`
	DownloadURL    string `json:"download_url,omitempty"`
	BinaryPath     string `json:"binary_path,omitempty"`
	InstallDir     string `json:"install_dir,omitempty"`
	SHA256         string `json:"sha256,omitempty"`
	SizeBytes      int64  `json:"size_bytes"`
	LinkedGames    int    `json:"linked_games"`
	InstalledAt    string `json:"installed_at,omitempty"`
	ReleaseDate    string `json:"release_date,omitempty"`
	OS             string `json:"os"`
	Arch           string `json:"arch"`
	IsRepairable   bool   `json:"is_repairable"`
	LegacyNote     string `json:"legacy_note,omitempty"`
}

// RuntimeStatusResponse is returned by GET /api/emulation/runtimes.
type RuntimeStatusResponse struct {
	Environment         EmulationEnvironment `json:"environment"`
	CurrentVersion      string               `json:"current_version,omitempty"`
	PreferredVersionKey string               `json:"preferred_version_key,omitempty"`
	LatestAvailable     string               `json:"latest_available,omitempty"`
	DiskUsageBytes      int64                `json:"disk_usage_bytes"`
	LastUpdatedAt       string               `json:"last_updated_at,omitempty"`
	LastCheckedAt       string               `json:"last_checked_at,omitempty"`
	InstalledVersions   []RuntimeVersionInfo `json:"installed_versions"`
	AvailableVersions   []RuntimeVersionInfo `json:"available_versions"`
	AssetsInstalled     bool                 `json:"assets_installed"`
	CoreInfoInstalled   bool                 `json:"core_info_installed"`
	AutoconfigInstalled bool                 `json:"autoconfig_installed"`
}

// CoreVersionInfo describes one installed or remotely discovered build of a Libretro core.
type CoreVersionInfo struct {
	CoreID      string   `json:"core_id"`
	Version     string   `json:"version"`
	BuildID     string   `json:"build_id"`
	InstallKey  string   `json:"install_key"`
	Channel     string   `json:"channel"`
	Installed   bool     `json:"installed"`
	Preferred   bool     `json:"preferred"`
	Available   bool     `json:"available"`
	Manual      bool     `json:"manual,omitempty"`
	DownloadURL string   `json:"download_url,omitempty"`
	CorePath    string   `json:"core_path,omitempty"`
	InstallDir  string   `json:"install_dir,omitempty"`
	SHA256      string   `json:"sha256,omitempty"`
	CRC32       string   `json:"crc32,omitempty"`
	SizeBytes   int64    `json:"size_bytes"`
	LinkedGames int      `json:"linked_games"`
	GameCodes   []string `json:"game_codes,omitempty"`
	InstalledAt string   `json:"installed_at,omitempty"`
	ReleaseDate string   `json:"release_date,omitempty"`
	OS          string   `json:"os"`
	Arch        string   `json:"arch"`
	Unavailable bool     `json:"unavailable,omitempty"`
	Note        string   `json:"note,omitempty"`
}

// FirmwareRequirement describes a BIOS/firmware file or directory needed or optional for a core.
type FirmwareRequirement struct {
	ID               string   `json:"id"`
	Filename         string   `json:"filename"`
	Description      string   `json:"description"`
	Required         bool     `json:"required"`
	IsDirectory      bool     `json:"is_directory,omitempty"`
	DownloadURL      string   `json:"download_url,omitempty"`
	AutoDownloadable bool     `json:"auto_downloadable,omitempty"`
	ExpectedSHA256   string   `json:"expected_sha256,omitempty"`
	ExpectedMD5      string   `json:"expected_md5,omitempty"`
	Present          bool     `json:"present"`
	HashMatch        *bool    `json:"hash_match,omitempty"`
	Path             string   `json:"path,omitempty"`
	ActualSHA256     string   `json:"actual_sha256,omitempty"`
	SizeBytes        int64    `json:"size_bytes,omitempty"`
	ImportedAt       string   `json:"imported_at,omitempty"`
	CustomImported   bool     `json:"custom_imported,omitempty"`
	CoreIDs          []string `json:"core_ids"`
	Platforms        []string `json:"platforms,omitempty"`
	DependentGames   []string `json:"dependent_games,omitempty"`
}

// CoreSummary summarizes one emulator core (installed and/or cataloged) for the RetroArch UI.
type CoreSummary struct {
	ID                  string                `json:"id"`
	DisplayName         string                `json:"display_name"`
	Description         string                `json:"description"`
	Platforms           []string              `json:"platforms"`
	Extensions          []string              `json:"extensions,omitempty"`
	LatestVersion       string                `json:"latest_version,omitempty"`
	LatestBuildID       string                `json:"latest_build_id,omitempty"`
	PreferredInstallKey string                `json:"preferred_install_key,omitempty"`
	Installed           bool                  `json:"installed"`
	UpdateAvailable     bool                  `json:"update_available"`
	InstalledCount      int                   `json:"installed_count"`
	LinkedGames         int                   `json:"linked_games"`
	DiskUsageBytes      int64                 `json:"disk_usage_bytes"`
	SupportsSaves       *bool                 `json:"supports_saves,omitempty"`
	SupportsSavestates  *bool                 `json:"supports_savestates,omitempty"`
	RequiresFirmware    bool                  `json:"requires_firmware"`
	FirmwareMissing     bool                  `json:"firmware_missing"`
	Firmware            []FirmwareRequirement `json:"firmware,omitempty"`
	OSSupported         bool                  `json:"os_supported"`
	OSNote              string                `json:"os_note,omitempty"`
	Versions            []CoreVersionInfo     `json:"versions,omitempty"`
}

// EmulationCoresResponse is returned by GET /api/emulation/cores.
type EmulationCoresResponse struct {
	Environment   EmulationEnvironment `json:"environment"`
	Cores         []CoreSummary        `json:"cores"`
	OfflineNotice string               `json:"offline_notice,omitempty"`
}

// CoreVersionsResponse is returned by GET /api/emulation/cores/:id/versions.
type CoreVersionsResponse struct {
	Core               CoreSummary       `json:"core"`
	InstalledVersions  []CoreVersionInfo `json:"installed_versions"`
	AvailableVersions  []CoreVersionInfo `json:"available_versions"`
	PreferredVersionKey string           `json:"preferred_version_key,omitempty"`
	OfflineNotice      string            `json:"offline_notice,omitempty"`
}

// EmulationStorageResponse summarizes centralized emulator disk usage for GET /api/emulation/storage.
type EmulationStorageResponse struct {
	EmulatorsDir      string `json:"emulators_dir"`
	TotalBytes        int64  `json:"total_bytes"`
	RuntimesBytes     int64  `json:"runtimes_bytes"`
	CoresBytes        int64  `json:"cores_bytes"`
	AssetsConfigBytes int64  `json:"assets_config_bytes"`
	FirmwareBytes     int64  `json:"firmware_bytes"`
	RuntimeCount      int    `json:"runtime_count"`
	CoreVersionCount  int    `json:"core_version_count"`
	FirmwareCount     int    `json:"firmware_count"`
}

// EmulationUpdateItem describes a single available runtime or core update.
type EmulationUpdateItem struct {
	Kind             string `json:"kind"` // "runtime" | "core"
	ID               string `json:"id"`
	Name             string `json:"name"`
	CurrentVersion   string `json:"current_version,omitempty"`
	CurrentBuildID   string `json:"current_build_id,omitempty"`
	AvailableVersion string `json:"available_version"`
	AvailableBuildID string `json:"available_build_id"`
	DownloadURL      string `json:"download_url,omitempty"`
	UpdateAvailable  bool   `json:"update_available"`
}

// EmulationUpdatesResponse is returned by POST /api/emulation/updates/check and /updates/install.
type EmulationUpdatesResponse struct {
	CheckedAt          string                `json:"checked_at"`
	Offline            bool                  `json:"offline"`
	Message            string                `json:"message,omitempty"`
	RuntimeUpdate      *EmulationUpdateItem  `json:"runtime_update,omitempty"`
	CoreUpdates        []EmulationUpdateItem `json:"core_updates"`
	InstalledRuntime   *RuntimeVersionInfo   `json:"installed_runtime,omitempty"`
	InstalledCores     []CoreVersionInfo     `json:"installed_cores,omitempty"`
	PreservedCount     int                   `json:"preserved_count"`
}

// FirmwareCatalogResponse is returned by GET /api/emulation/firmware.
type FirmwareCatalogResponse struct {
	FirmwareDir string                `json:"firmware_dir"`
	Items       []FirmwareRequirement `json:"items"`
	DiskBytes   int64                 `json:"disk_bytes"`
}

// InstallCoreRequest configures POST /api/emulation/cores/:id/install.
type InstallCoreRequest struct {
	Version      string `json:"version,omitempty"`
	BuildID      string `json:"build_id,omitempty"`
	InstallKey   string `json:"install_key,omitempty"`
	SetPreferred *bool  `json:"set_preferred,omitempty"`
}

// InstallRuntimeRequest configures POST /api/emulation/runtime/install.
type InstallRuntimeRequest struct {
	Version      string `json:"version,omitempty"`
	BuildID      string `json:"build_id,omitempty"`
	InstallKey   string `json:"install_key,omitempty"`
	SetPreferred *bool  `json:"set_preferred,omitempty"`
	Repair       bool   `json:"repair,omitempty"`
}

// UpdateInstallRequest configures POST /api/emulation/updates/install.
type UpdateInstallRequest struct {
	IncludeRuntime bool     `json:"include_runtime"`
	CoreIDs        []string `json:"core_ids,omitempty"`
}

// LaunchGameRequest carries optional launch-time UI hints (such as the in-RetroArch welcome banner overlay).
type LaunchGameRequest struct {
	WelcomeBannerPNG string  `json:"welcome_banner_png,omitempty"`
	ViewportAspect   float64 `json:"viewport_aspect,omitempty"`
}

// RetroArchPreferences holds user-tunable global RetroArch settings stored in registry.json.
type RetroArchPreferences struct {
	Fullscreen        bool   `json:"fullscreen"`
	WindowedMode      bool   `json:"windowed_mode,omitempty"`
	VideoDriver       string `json:"video_driver,omitempty"`
	AudioDriver       string `json:"audio_driver,omitempty"`
	Language          string `json:"language,omitempty"`
	SaveStateAutoSave bool   `json:"savestate_auto_save"`
	AutosaveInterval  int    `json:"autosave_interval"`
}

// GameManifestContent describes the ROM file referenced by retroarch.json.
type GameManifestContent struct {
	Filename     string `json:"filename"`
	RelativePath string `json:"relativePath"`
	SHA256       string `json:"sha256,omitempty"`
}

// GameManifestComponent records exact runtime or core version + build hash in retroarch.json.
type GameManifestComponent struct {
	ID      string `json:"id,omitempty"`
	Name    string `json:"name"`
	Version string `json:"version"`
	BuildID string `json:"buildId,omitempty"`
	SHA256  string `json:"sha256,omitempty"`
}

// GameManifestEnvironment records OS/arch in retroarch.json.
type GameManifestEnvironment struct {
	OS           string `json:"os"`
	Architecture string `json:"architecture"`
}

// GameManifestPaths stores relative profile subdirectories inside retroarch.json.
type GameManifestPaths struct {
	Configuration string `json:"configuration"`
	Saves         string `json:"saves"`
	SaveStates    string `json:"saveStates"`
	CoreOptions   string `json:"coreOptions"`
}

// GameManifestMigration records provenance when saves/states were copied from an older profile.
type GameManifestMigration struct {
	SourceProfile          string `json:"sourceProfile"`
	CopiedSaves            bool   `json:"copiedSaves"`
	CopiedSaveStates       bool   `json:"copiedSaveStates"`
	SaveStateCompatibility string `json:"saveStateCompatibility"`
	MigratedAt             string `json:"migratedAt,omitempty"`
}

// GameManifestStats tracks launch counts and total play time in retroarch.json.
type GameManifestStats struct {
	LaunchCount          int   `json:"launchCount"`
	TotalPlayTimeSeconds int64 `json:"totalPlayTimeSeconds"`
}

// GameEmulationManifest mirrors Section 5's per-game-version retroarch.json schema.
type GameEmulationManifest struct {
	SchemaVersion   int                     `json:"schemaVersion"`
	GameID          string                  `json:"gameId"`
	Platform        string                  `json:"platform"`
	EmulationEngine string                  `json:"emulationEngine"`
	Content         GameManifestContent     `json:"content"`
	Runtime         GameManifestComponent   `json:"runtime"`
	Core            GameManifestComponent   `json:"core"`
	Environment     GameManifestEnvironment `json:"environment"`
	Paths           GameManifestPaths       `json:"paths"`
	Firmware        []string                `json:"firmware"`
	Migration       *GameManifestMigration  `json:"migration,omitempty"`
	Statistics      GameManifestStats       `json:"statistics"`
	CreatedAt       string                  `json:"createdAt"`
	LastPlayedAt    string                  `json:"lastPlayedAt,omitempty"`
}

// GameProfileSummary enriches a GameEmulationManifest with save counts and active status for UI selection.
type GameProfileSummary struct {
	ProfileID       string                `json:"profile_id"`
	Active          bool                  `json:"active"`
	Manifest        GameEmulationManifest `json:"manifest"`
	SaveFileCount   int                   `json:"save_file_count"`
	SaveStateCount  int                   `json:"save_state_count"`
	SavesBytes      int64                 `json:"saves_bytes"`
	HasOwnSaves     bool                  `json:"has_own_saves"`
	CoreInstalled   bool                  `json:"core_installed"`
	RuntimeInstalled bool                 `json:"runtime_installed"`
	MissingNote     string                `json:"missing_note,omitempty"`
}

// GameProfilesResponse is returned by GET /api/games/:code/emulation/profiles.
type GameProfilesResponse struct {
	GameCode           string                `json:"game_code"`
	Title              string                `json:"title"`
	Platform           string                `json:"platform"`
	EmulationSupported bool                  `json:"emulation_supported"`
	RecommendedEngine  string                `json:"recommended_engine"`
	EngineNote         string                `json:"engine_note,omitempty"`
	RecommendedCoreID  string                `json:"recommended_core_id,omitempty"`
	ActiveProfileID    string                `json:"active_profile_id,omitempty"`
	Profiles           []GameProfileSummary  `json:"profiles"`
	CompatibleCores    []CoreSummary         `json:"compatible_cores"`
	MissingFirmware    []FirmwareRequirement `json:"missing_firmware,omitempty"`
}

// SwitchGameProfileRequest is the payload for PUT /api/games/:code/emulation/profile.
type SwitchGameProfileRequest struct {
	CoreID           string `json:"core_id"`
	CoreVersion      string `json:"core_version,omitempty"`
	CoreBuildID      string `json:"core_build_id,omitempty"`
	CoreInstallKey   string `json:"core_install_key,omitempty"`
	RuntimeVersion   string `json:"runtime_version,omitempty"`
	RuntimeInstallKey string `json:"runtime_install_key,omitempty"`
	ConflictStrategy string `json:"conflict_strategy,omitempty"` // "" | "restore_existing" | "import_current" | "cancel"
}

// SaveConflictDetails describes an existing destination profile containing saves when returning 409 Conflict.
type SaveConflictDetails struct {
	Conflict          bool               `json:"conflict"`
	TargetProfileID   string             `json:"target_profile_id"`
	ExistingProfile   GameProfileSummary `json:"existing_profile"`
	SourceProfileID   string             `json:"source_profile_id,omitempty"`
	SourceSavesCount  int                `json:"source_saves_count"`
	SourceStatesCount int                `json:"source_states_count"`
	DefaultStrategy   string             `json:"default_strategy"`
	Message           string             `json:"message"`
}

// SwitchGameProfileResponse is returned by PUT /api/games/:code/emulation/profile.
type SwitchGameProfileResponse struct {
	Status          string                `json:"status"` // "switched" | "cancelled" | "conflict"
	ActiveProfileID string                `json:"active_profile_id"`
	Manifest        GameGameSwitchResult  `json:"profile"`
	CopiedSaves     int                   `json:"copied_saves"`
	CopiedStates    int                   `json:"copied_states"`
	BackupDir       string                `json:"backup_dir,omitempty"`
	Conflict        *SaveConflictDetails  `json:"conflict,omitempty"`
}

// GameGameSwitchResult wraps the switched GameEmulationManifest summary.
type GameGameSwitchResult struct {
	ProfileID string                `json:"profile_id"`
	Manifest  GameEmulationManifest `json:"manifest"`
}

// EmulationStepStatus represents one step in first-run preparation / launch progress.
type EmulationStepStatus struct {
	ID              string `json:"id"`
	Label           string `json:"label"`
	Status          string `json:"status"` // "pending" | "active" | "done" | "error"
	Detail          string `json:"detail,omitempty"`
	ProgressPercent int    `json:"progress_percent,omitempty"`
}

// GameEmulationStatus represents the live lifecycle state for a game's emulator session.
type GameEmulationStatus struct {
	GameCode             string                `json:"game_code"`
	State                string                `json:"state"` // idle | preparing | downloading | extracting | validating | launching | running | stopping | failed
	Engine               string                `json:"engine,omitempty"`
	ProfileID            string                `json:"profile_id,omitempty"`
	CoreID               string                `json:"core_id,omitempty"`
	CoreName             string                `json:"core_name,omitempty"`
	CoreVersion          string                `json:"core_version,omitempty"`
	RuntimeVersion       string                `json:"runtime_version,omitempty"`
	PID                  int                   `json:"pid,omitempty"`
	StartedAt            string                `json:"started_at,omitempty"`
	EndedAt              string                `json:"ended_at,omitempty"`
	ExitCode             *int                  `json:"exit_code,omitempty"`
	TotalPlayTimeSeconds int64                 `json:"total_play_time_seconds"`
	ProgressPercent      int                   `json:"progress_percent,omitempty"`
	CurrentStep          string                `json:"current_step,omitempty"`
	Steps                []EmulationStepStatus `json:"steps,omitempty"`
	Logs                 []string              `json:"logs,omitempty"`
	Error                string                `json:"error,omitempty"`
	MissingFirmware      []FirmwareRequirement `json:"missing_firmware,omitempty"`
}

// EmulationEvent is pushed to SSE subscribers on /api/emulation/events.
type EmulationEvent struct {
	Type            string               `json:"type"` // "game_status" | "install_progress" | "update_progress" | "storage_updated"
	Timestamp       string               `json:"timestamp"`
	GameCode        string               `json:"game_code,omitempty"`
	ComponentKind   string               `json:"component_kind,omitempty"` // "runtime" | "core" | "assets" | "firmware"
	ComponentID     string               `json:"component_id,omitempty"`
	InstallKey      string               `json:"install_key,omitempty"`
	State           string               `json:"state,omitempty"`
	Message         string               `json:"message,omitempty"`
	ProgressPercent int                  `json:"progress_percent,omitempty"`
	ReceivedBytes   int64                `json:"received_bytes,omitempty"`
	TotalBytes      int64                `json:"total_bytes,omitempty"`
	GameStatus      *GameEmulationStatus `json:"game_status,omitempty"`
	Error           string               `json:"error,omitempty"`
}

// SupportBundleInfo describes a RetroArch frontend support bundle (assets, autoconfig, core-info, shaders, overlays, database, cheats).
type SupportBundleInfo struct {
	ID           string `json:"id"`
	Name         string `json:"name"`
	Description  string `json:"description"`
	Filename     string `json:"filename"`
	ApproxSizeMB int    `json:"approx_size_mb"`
	Required     bool   `json:"required"`
	Installed    bool   `json:"installed"`
	SizeBytes    int64  `json:"size_bytes,omitempty"`
	UpdatedAt    string `json:"updated_at,omitempty"`
	Path         string `json:"path,omitempty"`
}

// SupportBundlesResponse is returned by GET /api/emulation/bundles.
type SupportBundlesResponse struct {
	Bundles []SupportBundleInfo `json:"bundles"`
}
