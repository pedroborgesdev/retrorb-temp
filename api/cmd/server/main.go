package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"
	"time"

	"retromancy/api/internal/application"
	"retromancy/api/internal/config"
	"retromancy/api/internal/infrastructure/antivirus"
	"retromancy/api/internal/infrastructure/cache"
	"retromancy/api/internal/infrastructure/catalog"
	"retromancy/api/internal/infrastructure/downloader"
	"retromancy/api/internal/infrastructure/emulation"
	"retromancy/api/internal/infrastructure/huggingface"
	"retromancy/api/internal/infrastructure/launchbox"
	"retromancy/api/internal/infrastructure/netsec"
	"retromancy/api/internal/infrastructure/providers"
	"retromancy/api/internal/infrastructure/providers/declarative"
	"retromancy/api/internal/infrastructure/romcode"
	"retromancy/api/internal/ports"
	httptransport "retromancy/api/internal/transport/http"
	"retromancy/api/internal/transport/http/handler"
)

func buildApp(cfg config.Config, logger *slog.Logger) (http.Handler, error) {
	router, _, err := buildAppWithCleanup(cfg, logger)
	return router, err
}

func buildAppWithCleanup(cfg config.Config, logger *slog.Logger) (http.Handler, func() error, error) {
	// 1. Load and validate YAML provider manifests from the import directory (0 manifests allowed).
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
			declSet, err = declarative.BuildSet(manifests, providers.DefaultClientFactory)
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
	gameSvc := application.NewGameService(registry, pinnedClient).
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
	consoleSvc := application.NewConsoleServiceWithRegistry(catalogRepo, registry)
	providerSvc := application.NewProviderService(defRegistry).WithManagement(
		cfg.ProviderManifestDir,
		registry,
		defRegistry,
		catalogRepo,
		declSet.SourceFiles,
		onProviderReload,
	)
	downloadSvc := application.NewDownloadService(registry, pinnedClient)
	dlEngine := downloader.NewAdaptiveEngine(downloader.ConfigFromEnv(), pinnedClient, logger)
	romCodeSvc := application.NewRomCodeService(registry, gameSvc, downloadSvc)
	imageSvc := application.NewImageService(pinnedClient).WithCache(localCache)
	aiSvc := application.NewAIService(hfClient, cfg.HFToken).WithCache(localCache)
	avMgr := antivirus.NewManager(antivirus.NewDefaultEngine(cfg.AntivirusDBDir), cfg.QuarantineDir, localCache, logger)
	installedSvc = application.NewInstalledLibraryService(cfg.ROMSDir, catalogRepo, registry, downloadSvc, localCache).
		WithDownloadEngine(dlEngine).
		WithAntivirus(avMgr).
		WithMetadataEnricher(lbEnricher).
		WithPreservedSavesDir(filepath.Join(cfg.EmulatorsDir, "retroarch", "preserved-saves"))

	emulationMgr, emuErr := emulation.NewEmulationManager(
		cfg.EmulatorsDir,
		installedSvc,
		dlEngine,
		&http.Client{Timeout: 30 * time.Second},
		avMgr,
		logger,
	)
	if emuErr != nil && logger != nil {
		logger.Warn("failed to initialize emulation manager", "dir", cfg.EmulatorsDir, "error", emuErr)
	}
	var emulationHandler *handler.EmulationHandler
	if emulationMgr != nil {
		emulationHandler = handler.NewEmulationHandler(emulationMgr)
	}

	// 4. Transport layer
	router := httptransport.NewRouter(httptransport.RouterDeps{
		Config:    cfg,
		Health:    handler.NewHealthHandler(),
		Consoles:  handler.NewConsoleHandler(consoleSvc, logger),
		Providers: handler.NewProviderHandler(providerSvc),
		Search:    handler.NewSearchHandler(searchSvc, logger),
		Game:      handler.NewGameHandler(gameSvc, logger),
		AI:        handler.NewAIHandler(aiSvc, logger),
		Download:  handler.NewDownloadHandler(downloadSvc, logger),
		Roms:      handler.NewRomHandler(romCodeSvc, logger),
		Image:     handler.NewImageHandler(imageSvc, logger),
		LaunchBox: handler.NewLaunchBoxHandler(lbEnricher, onLaunchBoxRefresh, logger),
		Cache:     handler.NewCacheHandler(localCache, gameSvc.ClearCache, logger),
		Installed: handler.NewInstalledHandler(installedSvc),
		Emulation: emulationHandler,
	})

	cleanup := func() error {
		var firstErr error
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

	return router, cleanup, nil
}

func main() {
	logger := slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: slog.LevelInfo}))
	cfg := config.Load()

	router, cleanup, err := buildAppWithCleanup(cfg, logger)
	if err != nil {
		logger.Error("failed to initialize retromancy API", "error", err)
		os.Exit(1)
	}
	if cleanup != nil {
		defer func() {
			if closeErr := cleanup(); closeErr != nil {
				logger.Warn("failed to close launchbox metadata database cleanly", "error", closeErr)
			}
		}()
	}

	addr := "127.0.0.1:" + cfg.APIPort
	server := &http.Server{
		Addr:              addr,
		Handler:           router,
		ReadHeaderTimeout: 10 * time.Second,
	}

	errCh := make(chan error, 1)
	go func() {
		logger.Info("retromancy Go API listening", "addr", addr)
		if err := server.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			errCh <- err
		}
		close(errCh)
	}()

	quit := make(chan os.Signal, 1)
	signal.Notify(quit, syscall.SIGINT, syscall.SIGTERM)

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
		logger.Error("retromancy API stopped with error", "error", runErr)
		os.Exit(1)
	}
}
