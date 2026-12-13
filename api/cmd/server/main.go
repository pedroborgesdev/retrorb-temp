package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"runtime/debug"
	"strings"
	"syscall"
	"time"

	"retrorb/api/internal/application"
	"retrorb/api/internal/config"
	"retrorb/api/internal/infrastructure/antivirus"
	"retrorb/api/internal/infrastructure/applog"
	"retrorb/api/internal/infrastructure/cache"
	"retrorb/api/internal/infrastructure/catalog"
	"retrorb/api/internal/infrastructure/challenge"
	"retrorb/api/internal/infrastructure/downloader"
	"retrorb/api/internal/infrastructure/emulation"
	"retrorb/api/internal/infrastructure/flaresolverr"
	"retrorb/api/internal/infrastructure/huggingface"
	"retrorb/api/internal/infrastructure/launchbox"
	"retrorb/api/internal/infrastructure/localai"
	"retrorb/api/internal/infrastructure/netsec"
	"retrorb/api/internal/infrastructure/providers"
	"retrorb/api/internal/infrastructure/providers/declarative"
	"retrorb/api/internal/infrastructure/romcode"
	"retrorb/api/internal/ports"
	httptransport "retrorb/api/internal/transport/http"
	"retrorb/api/internal/transport/http/handler"
)

func buildApp(cfg config.Config, logger *slog.Logger) (http.Handler, error) {
	router, _, err := buildAppWithCleanup(cfg, logger)
	return router, err
}

func buildAppWithCleanup(cfg config.Config, logger *slog.Logger) (http.Handler, func() error, error) {
	return buildAppWithLogStore(cfg, logger, nil)
}

func buildAppWithLogStore(cfg config.Config, logger *slog.Logger, logStore *applog.Store) (http.Handler, func() error, error) {
	flare := flaresolverr.New(flaresolverr.Options{Binary: cfg.FlareSolverrBinary, Address: cfg.FlareSolverrAddress, Logger: logger})
	initialized := false
	defer func() {
		if !initialized {
			_ = flare.Close()
		}
	}()
	paidBrowser := challenge.NodeResolver{Script: filepath.Join("..", "scripts", "cloudflare-challenge.mjs")}
	captchaRuntime := declarative.RuntimeOptions{FlareSolverr: flare, CloudflareTwoCaptcha: paidBrowser}
	needsFlare := false
	// 1. Ensure runtime directories exist and load YAML provider manifests solely
	// from the external ProviderManifestDir (creating it empty if missing; 0 manifests allowed).
	for _, dir := range []string{cfg.DataDir, cfg.ROMSDir, cfg.EmulatorsDir, cfg.LogsDir} {
		if strings.TrimSpace(dir) != "" {
			if mkErr := os.MkdirAll(dir, 0o755); mkErr != nil {
				return nil, nil, fmt.Errorf("create retrorb directory %q: %w", dir, mkErr)
			}
		}
	}

	var declSet declarative.ProviderSet
	if cfg.ProviderManifestDir != "" {
		manifests, err := declarative.LoadDir(cfg.ProviderManifestDir)
		if err != nil {
			if errors.Is(err, os.ErrNotExist) {
				if mkErr := os.MkdirAll(cfg.ProviderManifestDir, 0o755); mkErr != nil {
					return nil, nil, fmt.Errorf("create provider manifest directory %q: %w", cfg.ProviderManifestDir, mkErr)
				}
				if logger != nil {
					logger.Info("created empty provider manifest directory", "dir", cfg.ProviderManifestDir)
				}
			} else {
				return nil, nil, fmt.Errorf("load declarative manifests from %q: %w", cfg.ProviderManifestDir, err)
			}
		} else if len(manifests) > 0 {
			for _, manifest := range manifests {
				if (manifest.Captcha != nil && manifest.Captcha.Solver == "flaresolverr") || (manifest.Network.DownloadChallenge != nil && manifest.Network.DownloadChallenge.Resolver == "flaresolverr") {
					needsFlare = true
				}
			}
			declSet, err = declarative.BuildSet(manifests, providers.DefaultClientFactory, captchaRuntime)
			if err != nil {
				return nil, nil, fmt.Errorf("build declarative provider set: %w", err)
			}
		}
	}

	registry := providers.NewRegistry(declSet.Providers...)
	defRegistry, err := providers.NewDefinitionRegistry(registry, declSet.Definitions...)
	if err != nil {
		return nil, nil, fmt.Errorf("build provider definition registry: %w", err)
	}

	// 2. Overlay declarative console mappings onto canonical catalog and validate before serving.
	catalogRepo := catalog.NewFileRepositoryForRegistry(cfg.ConsoleCatalogPath, registry)
	if len(declSet.ConsoleMappings) > 0 {
		catalogRepo = catalogRepo.WithProviderMappings(declSet.ConsoleMappings)
	}
	if _, err := catalogRepo.Load(); err != nil {
		return nil, nil, fmt.Errorf("validate console catalog overlay: %w", err)
	}

	for _, prov := range registry.All() {
		if specProv, ok := prov.(ports.RomCodeSpecProvider); ok {
			host, pathPrefix, pathSuffix := specProv.RomCodeSpec()
			romcode.RegisterProviderSpec(prov.ID(), host, prov.Domain(), pathPrefix, pathSuffix)
		}
	}
	pinnedClient := netsec.NewPinnedDownloader(netsec.SystemResolver{})
	hfClient := huggingface.NewClient(nil)
	lbEnricher := launchbox.NewEnricher(cfg.LaunchBoxDataDir, catalogRepo, logger)
	localCache, cacheErr := cache.Open(cfg.CacheDir, 0)
	if cacheErr != nil {
		if logger != nil {
			logger.Warn("failed to initialize local cache; continuing without persistent cache", "dir", cfg.CacheDir, "error", cacheErr)
		}
	} else if localCache != nil && logger != nil {
		logger.Info("local disk/SQLite cache enabled", "dir", cfg.CacheDir)
	}

	// 3. Application services layer (no built-in providers; all sources are YAML-driven).
	searchSvc := application.NewSearchService(registry, catalogRepo, providers.DefaultClientFactory).
		WithLogger(logger).
		WithMetadataEnricher(lbEnricher).
		WithCache(localCache)
	challengeOpener := challenge.NewOpener(pinnedClient, paidBrowser).WithFlareSolverr(flare)
	gameSvc := application.NewGameService(registry, challengeOpener).
		WithLogger(logger).
		WithMetadataEnricher(lbEnricher).
		WithCache(localCache)
	onProviderReload := func() {
		gameSvc.ClearCache()
		if localCache != nil {
			_ = localCache.DeleteNamespace(context.Background(), "search", "game_meta")
		}
	}
	var installedSvc *application.InstalledLibraryService
	onLaunchBoxRefresh := func() {
		gameSvc.ClearCache()
		if installedSvc != nil {
			installedSvc.ResetEnrichmentCache()
		}
		if localCache != nil {
			_ = localCache.DeleteNamespace(context.Background(), "game_meta")
		}
	}
	consoleLogoResolver := application.NewConsoleLogoResolver(nil, localCache, cfg.GitHubToken, logger)
	var cancelWarmup context.CancelFunc
	if localCache != nil {
		var warmupCtx context.Context
		warmupCtx, cancelWarmup = context.WithCancel(context.Background())
		go consoleLogoResolver.Warmup(warmupCtx)
	}
	consoleSvc := application.NewConsoleServiceWithRegistry(catalogRepo, registry).
		WithLogoResolver(consoleLogoResolver)
	providerSvc := application.NewProviderService(defRegistry).WithLogger(logger).WithRuntime(captchaRuntime).WithManagement(
		cfg.ProviderManifestDir,
		registry,
		defRegistry,
		catalogRepo,
		declSet.SourceFiles,
		onProviderReload,
	)
	downloadSvc := application.NewDownloadService(registry, challengeOpener)
	dlEngine := downloader.NewAdaptiveEngine(downloader.ConfigFromEnv(), challengeOpener, logger)
	romCodeSvc := application.NewRomCodeService(registry, gameSvc, downloadSvc)
	imageSvc := application.NewImageService(pinnedClient).WithCache(localCache)
	localAI := localai.NewManager(localai.DefaultConfig(cfg.DataDir), logger)
	aiSvc := application.NewAIService(hfClient, cfg.HFToken).WithCache(localCache).WithLocalGenerator(localAI)
	avMgr := antivirus.NewManager(antivirus.NewDefaultEngine(cfg.AntivirusDBDir, filepath.Join(cfg.DataDir, "resources", "clamav")), cfg.QuarantineDir, localCache, logger)
	installedSvc = application.NewInstalledLibraryService(cfg.ROMSDir, catalogRepo, registry, downloadSvc, localCache).
		WithLogger(logger).
		WithDownloadEngine(dlEngine).
		WithAntivirus(avMgr).
		WithMetadataEnricher(lbEnricher).
		WithPreservedSavesDir(filepath.Join(cfg.EmulatorsDir, "retroarch", "preserved-saves"))

	var emuLogger *slog.Logger
	if logger != nil {
		emuLogger = logger.With("source", "emulation")
	}
	emulationMgr, emuErr := emulation.NewEmulationManager(
		cfg.EmulatorsDir,
		installedSvc,
		dlEngine,
		&http.Client{Timeout: 30 * time.Second},
		avMgr,
		emuLogger,
	)
	if emuErr != nil && logger != nil {
		logger.Warn("failed to initialize emulation manager", "dir", cfg.EmulatorsDir, "error", emuErr)
	}
	var emulationHandler *handler.EmulationHandler
	if emulationMgr != nil {
		emulationMgr.WithBeforeLaunch(localAI.BeforeGameLaunch)
		localAI.WithGameRunningChecker(emulationMgr.IsAnyGameRunning)
		emulationHandler = handler.NewEmulationHandler(emulationMgr)
	}

	healthHandler := handler.NewHealthHandler()
	if emulationMgr != nil {
		healthHandler = healthHandler.WithGameRunningChecker(emulationMgr.IsAnyGameRunning)
	}

	var logHandler *handler.LogHandler
	if logStore != nil {
		logHandler = handler.NewLogHandler(logStore)
	}

	if logger != nil {
		providerIDs := make([]string, 0, len(registry.All()))
		for _, prov := range registry.All() {
			providerIDs = append(providerIDs, prov.ID())
		}
		logger.Info(
			"retrorb runtime configured",
			"category", "startup",
			"data_dir", cfg.DataDir,
			"roms_dir", cfg.ROMSDir,
			"emulators_dir", cfg.EmulatorsDir,
			"plugins_dir", cfg.ProviderManifestDir,
			"logs_dir", cfg.LogsDir,
			"providers_count", len(providerIDs),
			"providers", providerIDs,
			"flaresolverr_required", needsFlare && cfg.FlareSolverrAutostart,
		)
	}

	// 4. Transport layer
	router := httptransport.NewRouter(httptransport.RouterDeps{
		Config:    cfg,
		Logger:    logger,
		Logs:      logHandler,
		Health:    healthHandler,
		Consoles:  handler.NewConsoleHandler(consoleSvc, logger),
		Providers: handler.NewProviderHandler(providerSvc),
		Search:    handler.NewSearchHandler(searchSvc, logger),
		Game:      handler.NewGameHandler(gameSvc, logger),
		AI:        handler.NewAIHandler(aiSvc, logger),
		LocalAI:   handler.NewLocalAIHandler(localAI),
		Resources: handler.NewResourceHandler(cfg.DataDir, logger, flare.StopManaged, cfg.AntivirusDBDir, avMgr),
		Download:  handler.NewDownloadHandler(downloadSvc, logger),
		Roms:      handler.NewRomHandler(romCodeSvc, logger),
		Image:     handler.NewImageHandler(imageSvc, logger),
		LaunchBox: handler.NewLaunchBoxHandler(lbEnricher, onLaunchBoxRefresh, logger),
		Cache: handler.NewCacheHandler(localCache, func() {
			gameSvc.ClearCache()
			consoleLogoResolver.ClearCache()
			lbEnricher.ClearCache()
		}, logger),
		Installed: handler.NewInstalledHandler(installedSvc),
		Emulation: emulationHandler,
	})

	cleanup := func() error {
		if cancelWarmup != nil {
			cancelWarmup()
		}
		var firstErr error
		if err := localAI.Close(); err != nil {
			firstErr = err
		}
		if err := flare.Close(); err != nil {
			firstErr = err
		}
		if err := avMgr.Close(); err != nil && firstErr == nil {
			firstErr = err
		}
		if err := lbEnricher.Close(); err != nil && firstErr == nil {
			firstErr = err
		}
		if localCache != nil {
			if err := localCache.Close(); err != nil && firstErr == nil {
				firstErr = err
			}
		}
		return firstErr
	}

	if needsFlare && cfg.FlareSolverrAutostart {
		go func() {
			startCtx, cancel := context.WithTimeout(context.Background(), 75*time.Second)
			defer cancel()
			if err := flare.Start(startCtx); err != nil && logger != nil {
				logger.Warn("FlareSolverr unavailable; dependent providers may fail", "error", err)
			}
		}()
	}
	initialized = true
	return router, cleanup, nil
}

func main() {
	if os.Getenv("GOMEMLIMIT") == "" {
		debug.SetMemoryLimit(256 << 20)
	}
	cfg := config.Load()
	consoleHandler := slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: slog.LevelInfo})
	var logStore *applog.Store
	if cfg.LogsDir != "" {
		openedStore, logErr := applog.Open(cfg.LogsDir, applog.DefaultOptions())
		if logErr != nil {
			slog.New(consoleHandler).Warn("failed to initialize persistent log file; continuing with stderr only", "dir", cfg.LogsDir, "error", logErr)
		} else {
			logStore = openedStore
		}
	}
	logger := slog.New(applog.NewTeeHandler(consoleHandler, logStore))
	defer func() {
		if logStore != nil {
			_ = logStore.Close()
		}
	}()

	quit := make(chan os.Signal, 1)
	signal.Notify(quit, syscall.SIGINT, syscall.SIGTERM)
	defer signal.Stop(quit)

	addr := "127.0.0.1:" + cfg.APIPort
	ln, err := net.Listen("tcp", addr)
	if err != nil {
		logger.Error("failed to bind retrorb API port", "category", "startup", "addr", addr, "error", err)
		os.Exit(1)
	}

	router, cleanup, err := buildAppWithLogStore(cfg, logger, logStore)
	if err != nil {
		_ = ln.Close()
		logger.Error("failed to initialize retrorb API", "error", err)
		os.Exit(1)
	}
	if cleanup != nil {
		defer func() {
			if closeErr := cleanup(); closeErr != nil {
				logger.Warn("failed to close application resources cleanly", "error", closeErr)
			}
		}()
	}

	server := &http.Server{
		Addr:              ln.Addr().String(),
		Handler:           router,
		ReadHeaderTimeout: 10 * time.Second,
	}

	errCh := make(chan error, 1)
	go func() {
		logger.Info("retrorb Go API listening", "addr", ln.Addr().String())
		if err := server.Serve(ln); err != nil && !errors.Is(err, http.ErrServerClosed) {
			errCh <- err
		}
		close(errCh)
	}()

	var runErr error
	select {
	case err := <-errCh:
		if err != nil {
			runErr = fmt.Errorf("server error: %w", err)
		}
	case sig := <-quit:
		logger.Info("shutting down API server", "signal", sig.String())
	}

	shutdownCtx, shutdownCancel := context.WithTimeout(context.Background(), 10*time.Second)
	if err := server.Shutdown(shutdownCtx); err != nil && runErr == nil {
		runErr = fmt.Errorf("graceful shutdown failed: %w", err)
	}
	shutdownCancel()
	if runErr != nil {
		logger.Error("retrorb API stopped with error", "category", "shutdown", "error", runErr)
		// os.Exit skips defers: stop the managed browser even on listener failure.
		if cleanup != nil {
			_ = cleanup()
		}
		if logStore != nil {
			_ = logStore.Close()
		}
		os.Exit(1)
	}
	logger.Info("retrorb API stopped cleanly", "category", "shutdown")
}
