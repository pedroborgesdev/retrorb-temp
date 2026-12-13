package ports

import (
	"context"
	"io"

	"retrorb/api/internal/domain"
)

// SearchService handles global and console-filtered catalog search and in-memory similarity grouping.
type SearchService interface {
	Search(ctx context.Context, req domain.ConsoleQuery) (domain.SearchResponse, error)
	GroupResults(ctx context.Context, req domain.GroupRequest) domain.GroupResponse
}

// GameService retrieves and normalizes game metadata and download entries.
type GameService interface {
	GetDetails(ctx context.Context, source, gameURL string) (domain.GameResponse, error)
	StreamDetails(ctx context.Context, source, gameURL string, emit func(stage string, resp domain.GameResponse)) (domain.GameResponse, error)
	GetDetailsWithHint(ctx context.Context, source, gameURL string, hint GameLookupHint) (domain.GameResponse, error)
	StreamDetailsWithHint(ctx context.Context, source, gameURL string, hint GameLookupHint, emit func(stage string, resp domain.GameResponse)) (domain.GameResponse, error)
}

// ConsoleService serves the validated definitive console catalog.
type ConsoleService interface {
	ListConsoles(ctx context.Context) (domain.ConsoleCatalog, error)
}

// ProviderDefinitionRegistry stores public provider definitions in registration order.
type ProviderDefinitionRegistry interface {
	Get(id string) (domain.ProviderDefinition, bool)
	All() []domain.ProviderDefinition
}

// ProviderService exposes public discovery metadata and optional live YAML provider management.
type ProviderService interface {
	ListProviders(ctx context.Context) domain.ProvidersResponse
}

// ProviderManager extends ProviderService with runtime YAML import, removal, and directory reload.
type ProviderManager interface {
	ProviderService
	ImportProvider(ctx context.Context, filename string, rawYAML []byte) (domain.ProviderImportResponse, error)
	DeleteProvider(ctx context.Context, id string) (domain.ProvidersResponse, error)
	ReloadProviders(ctx context.Context) (domain.ProvidersResponse, error)
}

// DownloadService resolves a game's file index and opens a safe byte stream.
type DownloadService interface {
	OpenDownload(ctx context.Context, source, gameURL string, fileIndex int, expectedFilename *string, rangeHeader string) (domain.DownloadStream, error)
}

// AIService generates structured Markdown descriptions using the selected adapter.
type AIService interface {
	DescribeGame(ctx context.Context, req domain.DescribeRequest) (domain.DescribeResponse, error)
}

// RomCodeService decodes, resolves, and downloads ROMs referenced by compact RO1 codes.
type RomCodeService interface {
	Decode(code string) (domain.RomRef, error)
	Resolve(ctx context.Context, code string) (domain.ResolvedRomResponse, error)
	OpenDownload(ctx context.Context, code, rangeHeader string) (domain.DownloadStream, error)
}

// ImageFetchOptions configures optional server-side thumbnail resizing for GET /api/image.
type ImageFetchOptions struct {
	Width   int
	Quality int
}

// ImageBatchItem describes one image inside a POST /api/images/batch request.
type ImageBatchItem struct {
	ID      string `json:"id"`
	URL     string `json:"url"`
	Width   int    `json:"w,omitempty"`
	Quality int    `json:"q,omitempty"`
}

// ImageBatchResult represents one streamed NDJSON response entry from POST /api/images/batch.
type ImageBatchResult struct {
	ID          string `json:"id"`
	ContentType string `json:"content_type,omitempty"`
	Data        string `json:"data,omitempty"`
	Error       string `json:"error,omitempty"`
}

// ImageProxyService validates, resizes/caches thumbnails, and safely proxies cover artwork bytes.
type ImageProxyService interface {
	FetchImage(ctx context.Context, rawURL string) (io.ReadCloser, string, error)
	FetchImageWithOptions(ctx context.Context, rawURL string, opts ImageFetchOptions) (io.ReadCloser, string, error)
	FetchImageBatch(ctx context.Context, items []ImageBatchItem, emit func(ImageBatchResult)) error
}

// InstalledLibraryService manages ROMS/<Console>/<RO1>/ installation folders, retrorb.json manifests, and server-side downloads.
type InstalledLibraryService interface {
	ROMSDir() string
	PrepareInstall(ctx context.Context, req domain.InstallPrepareRequest) (domain.InstallPrepareResponse, error)
	RegisterInstalled(ctx context.Context, req domain.RegisterInstalledRequest) (domain.InstalledGameManifest, error)
	ListInstalled(ctx context.Context) (domain.InstalledGamesResponse, error)
	GetInstalled(ctx context.Context, code string) (domain.InstalledGameManifest, error)
	FindInstalledGame(code string) (gameDir string, manifest domain.InstalledGameManifest, err error)
	SaveInstalledAccent(ctx context.Context, code, accentColor string) (domain.InstalledGameManifest, error)
	SetActiveEmulationProfile(ctx context.Context, code, engine, profileID string) (domain.InstalledGameManifest, error)
	RescanInstalled(ctx context.Context, code string) (domain.InstalledGameManifest, error)
	KeepRiskyInstalled(ctx context.Context, code string, acceptRisk bool) (domain.InstalledGameManifest, error)
	DiscardQuarantinedInstalled(ctx context.Context, code string) error
	UninstallInstalled(ctx context.Context, code string) error
	UninstallInstalledWithOptions(ctx context.Context, code string, preserveSaves bool) error
	OpenInstalledFolder(ctx context.Context, code string) (string, error)
	AntivirusStatus() domain.AntivirusEngineStatus
	StartDownload(ctx context.Context, req domain.RegisterInstalledRequest) (domain.ServerDownloadTask, error)
	ListDownloads() []domain.ServerDownloadTask
	PauseDownload(id string) (domain.ServerDownloadTask, error)
	ResumeDownload(ctx context.Context, id string) (domain.ServerDownloadTask, error)
	CancelDownload(id string) (domain.ServerDownloadTask, error)
	RetryDownload(ctx context.Context, id string) (domain.ServerDownloadTask, error)
}

// AIClient abstracts the upstream Hugging Face inference adapter.
type AIClient interface {
	GenerateDescription(ctx context.Context, apiKey string, model *string, title string, console *string, sourceDescription *string) (domain.DescribeResponse, error)
}

// LocalizedAIClient optionally extends AIClient with target-language description generation.
type LocalizedAIClient interface {
	GenerateDescriptionInLanguage(ctx context.Context, apiKey string, model *string, title string, console *string, sourceDescription *string, language string) (domain.DescribeResponse, error)
}
