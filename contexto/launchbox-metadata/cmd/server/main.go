package main

import (
	"context"
	"flag"
	"log"
	"os"
	"path/filepath"

	"launchbox-metadata/internal/api"
	"launchbox-metadata/internal/db"
	"launchbox-metadata/internal/importer"
	"launchbox-metadata/internal/search"
)

func main() {
	defaultAddr := os.Getenv("LAUNCHBOX_ADDR")
	if defaultAddr == "" {
		defaultAddr = ":8090"
	}
	defaultDataDir := os.Getenv("LAUNCHBOX_DATA_DIR")
	if defaultDataDir == "" {
		defaultDataDir = filepath.Join(".", "data")
	}

	addr := flag.String("addr", defaultAddr, "HTTP listen address")
	dataDir := flag.String("data-dir", defaultDataDir, "directory to store Metadata.zip, extracted XMLs, and launchbox.db")
	importOnly := flag.Bool("import-only", false, "ensure metadata is imported and exit without starting HTTP server")
	forceRefresh := flag.Bool("refresh", false, "force download and re-import on startup")
	flag.Parse()

	ctx := context.Background()
	imp := importer.New(*dataDir)

	if *forceRefresh {
		log.Printf("refreshing LaunchBox metadata into %s (force download=true)...", *dataDir)
		res, err := imp.Refresh(ctx, true)
		if err != nil {
			log.Fatalf("refresh failed: %v", err)
		}
		log.Printf("import complete: games=%d import_ms=%d db_bytes=%d", res.GamesCount, res.ImportDurationMs, res.DatabaseSizeBytes)
	} else if imp.NeedsImport(ctx) {
		log.Printf("local SQLite database not ready in %s; importing LaunchBox metadata...", *dataDir)
		res, err := imp.EnsureReady(ctx)
		if err != nil {
			log.Fatalf("initial import failed: %v", err)
		}
		if res != nil {
			log.Printf("import complete: games=%d downloaded=%v download_ms=%d import_ms=%d db_bytes=%d",
				res.GamesCount, res.Downloaded, res.DownloadDurationMs, res.ImportDurationMs, res.DatabaseSizeBytes)
		}
	}

	if *importOnly {
		return
	}

	conn, err := db.Open(imp.DBPath())
	if err != nil {
		log.Fatalf("open launchbox db: %v", err)
	}
	defer conn.Close()

	svc := search.NewService(conn, imp.DBPath())
	router := api.NewRouter(svc, imp)

	log.Printf("LaunchBox Metadata Explorer listening on http://127.0.0.1%s", *addr)
	if err := router.Run(*addr); err != nil {
		log.Fatalf("server error: %v", err)
	}
}
