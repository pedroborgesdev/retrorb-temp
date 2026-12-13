package ports

import (
	"context"
	"io"

	"retrorb/api/internal/domain"
)

type SearchService interface {
	Search(ctx context.Context, req domain.ConsoleQuery) (domain.SearchResponse, error)
	GroupResults(ctx context.Context, req domain.GroupRequest) domain.GroupResponse
}

type GameService interface {
	GetDetails(ctx context.Context, source, gameURL string) (domain.GameResponse, error)
	StreamDetails(ctx context.Context, source, gameURL string, emit func(stage string, resp domain.GameResponse)) (domain.GameResponse, error)
	GetDetailsWithHint(ctx context.Context, source, gameURL string, hint GameLookupHint) (domain.GameResponse, error)
	StreamDetailsWithHint(ctx context.Context, source, gameURL string, hint GameLookupHint, emit func(stage string, resp domain.GameResponse)) (domain.GameResponse, error)
}

type ConsoleService interface {
	ListConsoles(ctx context.Context) (domain.ConsoleCatalog, error)
}

type ProviderDefinitionRegistry interface {
	Get(id string) (domain.ProviderDefinition, bool)
	All() []domain.ProviderDefinition
}

type ProviderService interface {
	ListProviders(ctx context.Context) domain.ProvidersResponse
}

type ProviderManager interface {
	ProviderService
	ImportProvider(ctx context.Context, filename string, rawYAML []byte) (domain.ProviderImportResponse, error)
	DeleteProvider(ctx context.Context, id string) (domain.ProvidersResponse, error)
	ReloadProviders(ctx context.Context) (domain.ProvidersResponse, error)
}

type DownloadService interface {
	OpenDownload(ctx context.Context, source, gameURL string, fileIndex int, expectedFilename *string, rangeHeader string) (domain.DownloadStream, error)
}

type AIService interface {
	DescribeGame(ctx context.Context, req domain.DescribeRequest) (domain.DescribeResponse, error)
}

type RomCodeService interface {
	Decode(code string) (domain.RomRef, error)
	Resolve(ctx context.Context, code string) (domain.ResolvedRomResponse, error)
	OpenDownload(ctx context.Context, code, rangeHeader string) (domain.DownloadStream, error)
}

type ImageFetchOptions struct {
	Width   int
	Quality int
}

type ImageBatchItem struct {
	ID      string `json:"id"`
	URL     string `json:"url"`
	Width   int    `json:"w,omitempty"`
	Quality int    `json:"q,omitempty"`
}

type ImageBatchResult struct {
	ID          string `json:"id"`
	ContentType string `json:"content_type,omitempty"`
	Data        string `json:"data,omitempty"`
	Error       string `json:"error,omitempty"`
}

type ImageProxyService interface {
	FetchImage(ctx context.Context, rawURL string) (io.ReadCloser, string, error)
	FetchImageWithOptions(ctx context.Context, rawURL string, opts ImageFetchOptions) (io.ReadCloser, string, error)
	FetchImageBatch(ctx context.Context, items []ImageBatchItem, emit func(ImageBatchResult)) error
}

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

type AIClient interface {
	GenerateDescription(ctx context.Context, apiKey string, model *string, title string, console *string, sourceDescription *string) (domain.DescribeResponse, error)
}

type LocalizedAIClient interface {
	GenerateDescriptionInLanguage(ctx context.Context, apiKey string, model *string, title string, console *string, sourceDescription *string, language string) (domain.DescribeResponse, error)
}
