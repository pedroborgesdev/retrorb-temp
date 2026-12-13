package ports

import (
	"context"
	"io"

	"retrorb/api/internal/domain"
)

// EmulatorLaunchSpec describes a concrete emulation invocation prepared for a backend adapter
// (desktop RetroArch CLI, future standalone emulator, or future mobile intent).
type EmulatorLaunchSpec struct {
	Engine        string
	GameCode      string
	ProfileID     string
	RuntimePath   string
	RuntimeDir    string
	CorePath      string
	ConfigPath    string
	ContentPath   string
	SavesDir      string
	SaveStatesDir string
	Fullscreen    bool
}

// EmulatorProcess represents a running emulator instance managed asynchronously.
type EmulatorProcess interface {
	PID() int
	Stop(ctx context.Context, force bool) error
	Wait() (exitCode int, logs []string, err error)
}

// EmulatorAdapter abstracts how a given engine executes on the host OS without coupling
// application logic directly to os/exec.
type EmulatorAdapter interface {
	Engine() string
	SupportsEnvironment(env domain.EmulationEnvironment) bool
	Launch(spec EmulatorLaunchSpec) (EmulatorProcess, error)
}

// EmulationService orchestrates RetroArch runtime, cores, profiles, saves migration, firmware, and gameplay sessions.
type EmulationService interface {
	Environment() domain.EmulationEnvironment
	StorageSummary(ctx context.Context) (domain.EmulationStorageResponse, error)
	ListRuntimes(ctx context.Context) (domain.RuntimeStatusResponse, error)
	InstallRuntime(ctx context.Context, req domain.InstallRuntimeRequest) (domain.RuntimeVersionInfo, error)
	SetPreferredRuntime(ctx context.Context, installKey string) (domain.RuntimeStatusResponse, error)
	UninstallRuntime(ctx context.Context, installKey string) error

	ListCores(ctx context.Context, refresh bool) (domain.EmulationCoresResponse, error)
	ListCoreVersions(ctx context.Context, coreID string, refresh bool) (domain.CoreVersionsResponse, error)
	InstallCore(ctx context.Context, coreID string, req domain.InstallCoreRequest) (domain.CoreVersionInfo, error)
	SetPreferredCoreVersion(ctx context.Context, coreID, installKey string) (domain.CoreVersionsResponse, error)
	ImportCoreBinary(ctx context.Context, coreID, filename string, reader io.Reader) (domain.CoreVersionInfo, error)
	UninstallCoreVersion(ctx context.Context, coreID, versionKey string) error

	CheckUpdates(ctx context.Context) (domain.EmulationUpdatesResponse, error)
	InstallUpdates(ctx context.Context, req domain.UpdateInstallRequest) (domain.EmulationUpdatesResponse, error)

	ListFirmware(ctx context.Context) (domain.FirmwareCatalogResponse, error)
	ImportFirmware(ctx context.Context, filename, targetPath string, reader io.Reader) (domain.FirmwareRequirement, error)
	DeleteFirmware(ctx context.Context, filename string) error

	ListSupportBundles(ctx context.Context) (domain.SupportBundlesResponse, error)
	InstallSupportBundle(ctx context.Context, bundleID string) (domain.SupportBundleInfo, error)

	GetGameProfiles(ctx context.Context, code string) (domain.GameProfilesResponse, error)
	SwitchGameProfile(ctx context.Context, code string, req domain.SwitchGameProfileRequest) (domain.SwitchGameProfileResponse, error)
	LaunchGame(ctx context.Context, code string) (domain.GameEmulationStatus, error)
	LaunchGameWithOptions(ctx context.Context, code string, req domain.LaunchGameRequest) (domain.GameEmulationStatus, error)
	StopGame(ctx context.Context, code string, force bool) (domain.GameEmulationStatus, error)
	GameStatus(code string) domain.GameEmulationStatus
	IsAnyGameRunning() bool

	SubscribeEvents(ctx context.Context) (<-chan domain.EmulationEvent, func())
}
