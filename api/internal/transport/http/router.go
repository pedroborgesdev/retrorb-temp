package http

import (
	"github.com/gin-gonic/gin"

	"retromancy/api/internal/config"
	"retromancy/api/internal/transport/http/handler"
	"retromancy/api/internal/transport/http/middleware"
)

// RouterDeps bundles all HTTP handlers injected into the Gin router.
type RouterDeps struct {
	Config    config.Config
	Health    *handler.HealthHandler
	Consoles  *handler.ConsoleHandler
	Providers *handler.ProviderHandler
	Search    *handler.SearchHandler
	Game      *handler.GameHandler
	AI        *handler.AIHandler
	Download  *handler.DownloadHandler
	Roms      *handler.RomHandler
	Image     *handler.ImageHandler
	LaunchBox *handler.LaunchBoxHandler
	Cache     *handler.CacheHandler
	Installed *handler.InstalledHandler
	Emulation *handler.EmulationHandler
}

// NewRouter builds and configures the Gin engine with security middleware and REST routes.
func NewRouter(deps RouterDeps) *gin.Engine {
	gin.SetMode(gin.ReleaseMode)
	engine := gin.New()
	engine.Use(gin.Recovery())
	_ = engine.SetTrustedProxies(nil)
	engine.Use(middleware.Security(deps.Config.TrustedHosts, deps.Config.CORSOrigins))
	engine.Use(middleware.CaptchaCredential())

	api := engine.Group("/api")
	{
		api.GET("/health", deps.Health.Get)
		api.GET("/consoles", deps.Consoles.List)
		if deps.Providers != nil {
			api.GET("/providers", deps.Providers.List)
			api.POST("/providers/import", deps.Providers.Import)
			api.POST("/providers/reload", deps.Providers.Reload)
			api.DELETE("/providers/:id", deps.Providers.Delete)
		}
		api.GET("/search", deps.Search.Search)
		api.POST("/search/group", deps.Search.Group)
		api.GET("/game", deps.Game.Get)
		api.POST("/ai/describe", deps.AI.Describe)
		api.GET("/download", deps.Download.Stream)
		if deps.Roms != nil {
			api.GET("/roms/:code", deps.Roms.Get)
			api.GET("/roms/:code/download", deps.Roms.Download)
		}
		if deps.Image != nil {
			api.GET("/image", deps.Image.Get)
			api.POST("/images/batch", deps.Image.Batch)
		}
		if deps.LaunchBox != nil {
			api.GET("/metadata/launchbox/stats", deps.LaunchBox.Stats)
			api.POST("/metadata/launchbox/refresh", deps.LaunchBox.Refresh)
			api.GET("/metadata/launchbox/media", deps.LaunchBox.Media)
		}
		if deps.Cache != nil {
			api.GET("/cache/stats", deps.Cache.Stats)
			api.POST("/cache/clear", deps.Cache.Clear)
		}
		if deps.Installed != nil {
			api.POST("/library/prepare", deps.Installed.Prepare)
			api.POST("/library/register", deps.Installed.Register)
			api.GET("/library/installed", deps.Installed.ListInstalled)
			api.GET("/library/installed/:code", deps.Installed.GetInstalled)
			api.DELETE("/library/installed/:code", deps.Installed.Uninstall)
			api.POST("/library/installed/:code/open-folder", deps.Installed.OpenFolder)
			api.POST("/library/installed/:code/accent", deps.Installed.SaveAccent)
			api.POST("/library/installed/:code/antivirus/rescan", deps.Installed.Rescan)
			api.POST("/library/installed/:code/antivirus/keep", deps.Installed.KeepRisky)
			api.DELETE("/library/installed/:code/antivirus/discard", deps.Installed.Discard)
			api.POST("/library/downloads", deps.Installed.StartDownload)
			api.GET("/library/downloads", deps.Installed.ListDownloads)
			api.POST("/library/downloads/:id/pause", deps.Installed.PauseDownload)
			api.POST("/library/downloads/:id/resume", deps.Installed.ResumeDownload)
			api.POST("/library/downloads/:id/cancel", deps.Installed.CancelDownload)
			api.POST("/library/downloads/:id/retry", deps.Installed.RetryDownload)
			api.GET("/antivirus/status", deps.Installed.AntivirusStatus)
		}
		if deps.Emulation != nil {
			api.GET("/emulation/storage", deps.Emulation.Storage)
			api.GET("/emulation/runtimes", deps.Emulation.ListRuntimes)
			api.POST("/emulation/runtime/install", deps.Emulation.InstallRuntime)
			api.PUT("/emulation/runtime/preferred", deps.Emulation.SetPreferredRuntime)
			api.DELETE("/emulation/runtimes/:version", deps.Emulation.UninstallRuntime)
			api.GET("/emulation/cores", deps.Emulation.ListCores)
			api.GET("/emulation/cores/:id/versions", deps.Emulation.ListCoreVersions)
			api.POST("/emulation/cores/:id/install", deps.Emulation.InstallCore)
			api.PUT("/emulation/cores/:id/preferred", deps.Emulation.SetPreferredCore)
			api.POST("/emulation/cores/:id/import", deps.Emulation.ImportCore)
			api.DELETE("/emulation/cores/:id/versions/:version", deps.Emulation.UninstallCoreVersion)
			api.POST("/emulation/updates/check", deps.Emulation.CheckUpdates)
			api.POST("/emulation/updates/install", deps.Emulation.InstallUpdates)
			api.GET("/emulation/firmware", deps.Emulation.ListFirmware)
			api.POST("/emulation/firmware/import", deps.Emulation.ImportFirmware)
			api.DELETE("/emulation/firmware/:filename", deps.Emulation.DeleteFirmware)
			api.GET("/emulation/events", deps.Emulation.Events)
			api.GET("/games/:id/emulation/profiles", deps.Emulation.GetGameProfiles)
			api.PUT("/games/:id/emulation/profile", deps.Emulation.SwitchGameProfile)
			api.POST("/games/:id/emulation/launch", deps.Emulation.LaunchGame)
			api.POST("/games/:id/emulation/stop", deps.Emulation.StopGame)
			api.GET("/games/:id/emulation/status", deps.Emulation.GameStatus)
		}
	}

	return engine
}
