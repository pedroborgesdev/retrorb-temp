package importer

import (
	"archive/zip"
	"context"
	"database/sql"
	"encoding/xml"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"launchbox-metadata/internal/db"
	"launchbox-metadata/internal/model"
	"launchbox-metadata/internal/textnorm"
)

const (
	MetadataURL   = "https://gamesdb.launchbox-app.com/Metadata.zip"
	batchSize     = 10000
	downloadAgent = "LaunchBox-Metadata-Explorer/1.0"
)

// Importer handles downloading, extracting, and streaming LaunchBox XML metadata into SQLite.
type Importer struct {
	mu      sync.Mutex
	dataDir string
	client  *http.Client
}

// New creates an Importer storing Metadata.zip, extracted XMLs, and launchbox.db in dataDir.
func New(dataDir string) *Importer {
	return &Importer{
		dataDir: dataDir,
		client:  &http.Client{Timeout: 10 * time.Minute},
	}
}

func (im *Importer) ZipPath() string       { return filepath.Join(im.dataDir, "Metadata.zip") }
func (im *Importer) ExtractDir() string    { return filepath.Join(im.dataDir, "extracted") }
func (im *Importer) DBPath() string        { return filepath.Join(im.dataDir, "launchbox.db") }
func (im *Importer) TempDBPath() string    { return filepath.Join(im.dataDir, "launchbox.db.tmp") }

// NeedsImport reports whether launchbox.db is absent or contains zero games.
func (im *Importer) NeedsImport(ctx context.Context) bool {
	if _, err := os.Stat(im.DBPath()); err != nil {
		return true
	}
	conn, err := db.Open(im.DBPath())
	if err != nil {
		return true
	}
	defer conn.Close()

	var count int64
	if err := conn.QueryRowContext(ctx, "SELECT COUNT(*) FROM games").Scan(&count); err != nil {
		return true
	}
	return count == 0
}

// EnsureReady imports existing local Metadata.zip (or downloads it if missing) when the DB is empty.
func (im *Importer) EnsureReady(ctx context.Context) (*model.RefreshResponse, error) {
	if !im.NeedsImport(ctx) {
		return nil, nil
	}
	return im.Refresh(ctx, false)
}

// Refresh imports LaunchBox metadata atomically into SQLite.
// If forceDownload is true or Metadata.zip is not present locally, it downloads Metadata.zip first.
func (im *Importer) Refresh(ctx context.Context, forceDownload bool) (*model.RefreshResponse, error) {
	im.mu.Lock()
	defer im.mu.Unlock()

	if err := os.MkdirAll(im.dataDir, 0o755); err != nil {
		return nil, fmt.Errorf("create data dir: %w", err)
	}

	var downloadMs int64
	downloaded := false
	if forceDownload || !fileExists(im.ZipPath()) {
		startDL := time.Now()
		if err := im.downloadMetadata(ctx); err != nil {
			return nil, err
		}
		downloadMs = time.Since(startDL).Milliseconds()
		downloaded = true
	}

	zipInfo, err := os.Stat(im.ZipPath())
	if err != nil {
		return nil, fmt.Errorf("stat Metadata.zip: %w", err)
	}

	startImport := time.Now()
	extractedBytes, err := im.extractZip()
	if err != nil {
		return nil, err
	}

	tmpPath := im.TempDBPath()
	_ = os.Remove(tmpPath)
	_ = os.Remove(tmpPath + "-wal")
	_ = os.Remove(tmpPath + "-shm")

	tmpConn, err := sql.Open("sqlite", tmpPath)
	if err != nil {
		return nil, fmt.Errorf("open temp db: %w", err)
	}
	defer func() {
		if tmpConn != nil {
			_ = tmpConn.Close()
		}
	}()

	for _, pragma := range []string{
		"PRAGMA journal_mode=OFF;",
		"PRAGMA synchronous=OFF;",
		"PRAGMA cache_size=-131072;",
		"PRAGMA temp_store=MEMORY;",
	} {
		if _, err := tmpConn.ExecContext(ctx, pragma); err != nil {
			return nil, fmt.Errorf("import pragma %q: %w", pragma, err)
		}
	}

	if err := db.InitSchema(ctx, tmpConn); err != nil {
		return nil, err
	}

	counts, err := im.streamXMLFiles(ctx, tmpConn)
	if err != nil {
		return nil, err
	}

	if err := db.CreateIndexes(ctx, tmpConn); err != nil {
		return nil, err
	}

	// Build FTS5 index joining games and aggregated alternate names.
	if _, err := tmpConn.ExecContext(ctx, `
		INSERT INTO games_fts(database_id, name_norm, alt_names_norm)
		SELECT
			g.database_id,
			g.name_norm,
			COALESCE((
				SELECT group_concat(a.alternate_name_norm, ' | ')
				FROM game_alternate_names a
				WHERE a.database_id = g.database_id
			), '')
		FROM games g;
	`); err != nil {
		return nil, fmt.Errorf("populate games_fts: %w", err)
	}

	if _, err := tmpConn.ExecContext(ctx, `PRAGMA journal_mode=WAL; PRAGMA synchronous=NORMAL;`); err != nil {
		return nil, fmt.Errorf("switch to WAL: %w", err)
	}

	importMs := time.Since(startImport).Milliseconds()
	lastUpdated := time.Now().UTC().Format(time.RFC3339)

	// Measure DB size after closing temp WAL cleanly.
	if _, err := tmpConn.ExecContext(ctx, `PRAGMA wal_checkpoint(TRUNCATE);`); err != nil {
		return nil, fmt.Errorf("checkpoint temp db: %w", err)
	}
	if err := saveImportMeta(ctx, tmpConn, map[string]string{
		"zip_size_bytes":       strconv.FormatInt(zipInfo.Size(), 10),
		"extracted_size_bytes": strconv.FormatInt(extractedBytes, 10),
		"download_duration_ms": strconv.FormatInt(downloadMs, 10),
		"import_duration_ms":   strconv.FormatInt(importMs, 10),
		"last_updated":         lastUpdated,
		"games_count":          strconv.FormatInt(counts.games, 10),
		"platforms_count":      strconv.FormatInt(counts.platforms, 10),
		"images_count":         strconv.FormatInt(counts.images, 10),
		"alt_names_count":      strconv.FormatInt(counts.altNames, 10),
		"emulators_count":      strconv.FormatInt(counts.emulators, 10),
		"mame_files_count":     strconv.FormatInt(counts.mameFiles, 10),
		"game_files_count":     strconv.FormatInt(counts.gameFiles, 10),
	}); err != nil {
		return nil, err
	}

	if err := tmpConn.Close(); err != nil {
		tmpConn = nil
		return nil, fmt.Errorf("close temp db: %w", err)
	}
	tmpConn = nil

	_ = os.Remove(im.DBPath() + "-wal")
	_ = os.Remove(im.DBPath() + "-shm")
	if err := os.Rename(tmpPath, im.DBPath()); err != nil {
		return nil, fmt.Errorf("activate new database: %w", err)
	}

	dbInfo, err := os.Stat(im.DBPath())
	var dbBytes int64
	if err == nil {
		dbBytes = dbInfo.Size()
	}

	return &model.RefreshResponse{
		Status:             "ok",
		Downloaded:         downloaded,
		ZipSizeBytes:       zipInfo.Size(),
		ExtractedSizeBytes: extractedBytes,
		DatabaseSizeBytes:  dbBytes,
		DownloadDurationMs: downloadMs,
		ImportDurationMs:   importMs,
		GamesCount:         counts.games,
		LastUpdated:        lastUpdated,
	}, nil
}

func (im *Importer) downloadMetadata(ctx context.Context) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, MetadataURL, nil)
	if err != nil {
		return fmt.Errorf("build download request: %w", err)
	}
	req.Header.Set("User-Agent", downloadAgent)

	resp, err := im.client.Do(req)
	if err != nil {
		return fmt.Errorf("download Metadata.zip: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("download Metadata.zip unexpected status: %s", resp.Status)
	}

	tmpZip := im.ZipPath() + ".tmp"
	f, err := os.Create(tmpZip)
	if err != nil {
		return fmt.Errorf("create temp zip: %w", err)
	}
	if _, err := io.Copy(f, resp.Body); err != nil {
		_ = f.Close()
		_ = os.Remove(tmpZip)
		return fmt.Errorf("write temp zip: %w", err)
	}
	if err := f.Close(); err != nil {
		_ = os.Remove(tmpZip)
		return fmt.Errorf("close temp zip: %w", err)
	}
	if err := os.Rename(tmpZip, im.ZipPath()); err != nil {
		return fmt.Errorf("rename Metadata.zip: %w", err)
	}
	return nil
}

func (im *Importer) extractZip() (int64, error) {
	zr, err := zip.OpenReader(im.ZipPath())
	if err != nil {
		return 0, fmt.Errorf("open Metadata.zip: %w", err)
	}
	defer zr.Close()

	extractDir := im.ExtractDir()
	if err := os.MkdirAll(extractDir, 0o755); err != nil {
		return 0, fmt.Errorf("create extract dir: %w", err)
	}

	cleanRoot := filepath.Clean(extractDir) + string(os.PathSeparator)
	var totalBytes int64
	for _, zf := range zr.File {
		target := filepath.Clean(filepath.Join(extractDir, zf.Name))
		if !strings.HasPrefix(target, cleanRoot) {
			return 0, fmt.Errorf("unsafe zip entry path: %s", zf.Name)
		}
		if zf.FileInfo().IsDir() {
			if err := os.MkdirAll(target, 0o755); err != nil {
				return 0, err
			}
			continue
		}
		if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
			return 0, err
		}
		rc, err := zf.Open()
		if err != nil {
			return 0, fmt.Errorf("open zip entry %s: %w", zf.Name, err)
		}
		out, err := os.Create(target)
		if err != nil {
			_ = rc.Close()
			return 0, fmt.Errorf("create extracted file %s: %w", target, err)
		}
		n, copyErr := io.Copy(out, rc)
		closeOutErr := out.Close()
		closeRcErr := rc.Close()
		if copyErr != nil {
			return 0, fmt.Errorf("extract %s: %w", zf.Name, copyErr)
		}
		if closeOutErr != nil {
			return 0, closeOutErr
		}
		if closeRcErr != nil {
			return 0, closeRcErr
		}
		totalBytes += n
	}
	return totalBytes, nil
}

type importCounts struct {
	games     int64
	platforms int64
	images    int64
	altNames  int64
	emulators int64
	mameFiles int64
	gameFiles int64
}

func (im *Importer) streamXMLFiles(ctx context.Context, conn *sql.DB) (importCounts, error) {
	var counts importCounts

	if err := im.importMetadataXML(ctx, conn, filepath.Join(im.ExtractDir(), "Metadata.xml"), &counts); err != nil {
		return counts, err
	}

	mamePath := filepath.Join(im.ExtractDir(), "Mame.xml")
	if fileExists(mamePath) {
		if err := im.importMameXML(ctx, conn, mamePath, &counts); err != nil {
			return counts, err
		}
	}

	filesPath := filepath.Join(im.ExtractDir(), "Files.xml")
	if fileExists(filesPath) {
		if err := im.importFilesXML(ctx, conn, filesPath, &counts); err != nil {
			return counts, err
		}
	}

	return counts, nil
}

func (im *Importer) importMetadataXML(ctx context.Context, conn *sql.DB, path string, counts *importCounts) error {
	f, err := os.Open(path)
	if err != nil {
		return fmt.Errorf("open Metadata.xml: %w", err)
	}
	defer f.Close()

	tx, stmts, err := beginMetadataTx(ctx, conn)
	if err != nil {
		return err
	}
	defer closeStmts(stmts)

	ops := 0
	commitRotate := func() error {
		if ops < batchSize {
			return nil
		}
		closeStmts(stmts)
		if err := tx.Commit(); err != nil {
			return fmt.Errorf("commit metadata batch: %w", err)
		}
		tx, stmts, err = beginMetadataTx(ctx, conn)
		if err != nil {
			return err
		}
		ops = 0
		return nil
	}

	dec := xml.NewDecoder(f)
	for {
		if err := ctx.Err(); err != nil {
			_ = tx.Rollback()
			return err
		}
		tok, err := dec.Token()
		if err == io.EOF {
			break
		}
		if err != nil {
			_ = tx.Rollback()
			return fmt.Errorf("decode Metadata.xml token: %w", err)
		}
		start, ok := tok.(xml.StartElement)
		if !ok {
			continue
		}

		switch start.Name.Local {
		case "Game":
			var g model.XMLGame
			if err := dec.DecodeElement(&g, &start); err != nil {
				_ = tx.Rollback()
				return fmt.Errorf("decode <Game>: %w", err)
			}
			relYear := resolveReleaseYear(g.ReleaseYear, g.ReleaseDate)
			if _, err := stmts.game.ExecContext(ctx,
				g.DatabaseID,
				g.Name,
				textnorm.Normalize(g.Name),
				g.Platform,
				textnorm.Normalize(g.Platform),
				nullStr(g.Overview),
				nullStr(g.ReleaseDate),
				nullIntPtr(relYear),
				nullStr(g.ReleaseType),
				nullStr(g.Developer),
				nullStr(textnorm.Normalize(g.Developer)),
				nullStr(g.Publisher),
				nullStr(textnorm.Normalize(g.Publisher)),
				nullStr(g.Genres),
				nullStr(g.ESRB),
				nullFloatPtr(g.CommunityRating),
				nullIntPtr(g.CommunityRatingCount),
				nullIntPtr(g.MaxPlayers),
				nullBoolPtr(g.Cooperative),
				nullBoolPtr(g.DOS),
				nullStr(g.VideoURL),
				nullStr(g.WikipediaURL),
				nullStr(g.SteamAppID),
				nullStr(g.SetupFile),
				nullStr(g.SetupMD5),
				nullStr(g.StartupFile),
				nullStr(g.StartupMD5),
				nullStr(g.StartupParameters),
			); err != nil {
				_ = tx.Rollback()
				return fmt.Errorf("insert game %d: %w", g.DatabaseID, err)
			}
			counts.games++
			ops++

			for _, genre := range splitGenres(g.Genres) {
				if _, err := stmts.genre.ExecContext(ctx, g.DatabaseID, genre, textnorm.Normalize(genre)); err != nil {
					_ = tx.Rollback()
					return fmt.Errorf("insert game_genre (%d, %s): %w", g.DatabaseID, genre, err)
				}
				ops++
			}
		case "GameAlternateName":
			var a model.XMLGameAlternateName
			if err := dec.DecodeElement(&a, &start); err != nil {
				_ = tx.Rollback()
				return fmt.Errorf("decode <GameAlternateName>: %w", err)
			}
			if strings.TrimSpace(a.AlternateName) == "" {
				continue
			}
			if _, err := stmts.altName.ExecContext(ctx,
				a.DatabaseID,
				a.AlternateName,
				textnorm.Normalize(a.AlternateName),
				nullStr(a.Region),
				nullStr(textnorm.Normalize(a.Region)),
			); err != nil {
				_ = tx.Rollback()
				return fmt.Errorf("insert game_alternate_name: %w", err)
			}
			counts.altNames++
			ops++
		case "GameImage":
			var img model.XMLGameImage
			if err := dec.DecodeElement(&img, &start); err != nil {
				_ = tx.Rollback()
				return fmt.Errorf("decode <GameImage>: %w", err)
			}
			if _, err := stmts.image.ExecContext(ctx,
				img.DatabaseID,
				img.FileName,
				img.Type,
				nullStr(img.Region),
				nullStr(textnorm.Normalize(img.Region)),
				nullStr(img.CRC32),
			); err != nil {
				_ = tx.Rollback()
				return fmt.Errorf("insert game_image: %w", err)
			}
			counts.images++
			ops++
		case "Platform":
			var p model.XMLPlatform
			if err := dec.DecodeElement(&p, &start); err != nil {
				_ = tx.Rollback()
				return fmt.Errorf("decode <Platform>: %w", err)
			}
			if _, err := stmts.platform.ExecContext(ctx,
				p.Name,
				textnorm.Normalize(p.Name),
				nullStr(p.Category),
				nullStr(p.Developer),
				nullStr(p.Manufacturer),
				nullStr(p.ReleaseDate),
				nullBoolPtr(p.Emulated),
				nullBoolPtr(p.UseMameFiles),
				nullStr(p.Cpu),
				nullStr(p.Memory),
				nullStr(p.Graphics),
				nullStr(p.Sound),
				nullStr(p.Display),
				nullStr(p.Media),
				nullStr(p.MaxControllers),
				nullStr(p.Notes),
			); err != nil {
				_ = tx.Rollback()
				return fmt.Errorf("insert platform %q: %w", p.Name, err)
			}
			counts.platforms++
			ops++
		case "PlatformAlternateName":
			var pa model.XMLPlatformAlternateName
			if err := dec.DecodeElement(&pa, &start); err != nil {
				_ = tx.Rollback()
				return fmt.Errorf("decode <PlatformAlternateName>: %w", err)
			}
			if _, err := stmts.platAlt.ExecContext(ctx, pa.Name, pa.Alternate, textnorm.Normalize(pa.Alternate)); err != nil {
				_ = tx.Rollback()
				return fmt.Errorf("insert platform_alternate_name: %w", err)
			}
			ops++
		case "Emulator":
			var e model.XMLEmulator
			if err := dec.DecodeElement(&e, &start); err != nil {
				_ = tx.Rollback()
				return fmt.Errorf("decode <Emulator>: %w", err)
			}
			if _, err := stmts.emulator.ExecContext(ctx,
				e.Name,
				nullStr(e.CommandLine),
				nullStr(e.ApplicableFileExtensions),
				nullStr(e.URL),
				nullStr(e.BinaryFileName),
				nullBoolPtr(e.NoQuotes),
				nullBoolPtr(e.NoSpace),
				nullBoolPtr(e.HideConsole),
				nullBoolPtr(e.FileNameOnly),
				nullBoolPtr(e.AutoExtract),
			); err != nil {
				_ = tx.Rollback()
				return fmt.Errorf("insert emulator: %w", err)
			}
			counts.emulators++
			ops++
		case "EmulatorPlatform":
			var ep model.XMLEmulatorPlatform
			if err := dec.DecodeElement(&ep, &start); err != nil {
				_ = tx.Rollback()
				return fmt.Errorf("decode <EmulatorPlatform>: %w", err)
			}
			if _, err := stmts.emuPlat.ExecContext(ctx,
				ep.Emulator,
				ep.Platform,
				nullStr(ep.CommandLine),
				nullStr(ep.ApplicableFileExtensions),
				nullBoolPtr(ep.Recommended),
				nullStr(ep.RequiredBiosFile),
			); err != nil {
				_ = tx.Rollback()
				return fmt.Errorf("insert emulator_platform: %w", err)
			}
			ops++
		}

		if err := commitRotate(); err != nil {
			return err
		}
	}

	closeStmts(stmts)
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("commit final metadata batch: %w", err)
	}
	return nil
}

func (im *Importer) importMameXML(ctx context.Context, conn *sql.DB, path string, counts *importCounts) error {
	f, err := os.Open(path)
	if err != nil {
		return fmt.Errorf("open Mame.xml: %w", err)
	}
	defer f.Close()

	tx, stmts, err := beginMameTx(ctx, conn)
	if err != nil {
		return err
	}
	defer closeMameStmts(stmts)

	ops := 0
	commitRotate := func() error {
		if ops < batchSize {
			return nil
		}
		closeMameStmts(stmts)
		if err := tx.Commit(); err != nil {
			return fmt.Errorf("commit mame batch: %w", err)
		}
		tx, stmts, err = beginMameTx(ctx, conn)
		if err != nil {
			return err
		}
		ops = 0
		return nil
	}

	dec := xml.NewDecoder(f)
	for {
		if err := ctx.Err(); err != nil {
			_ = tx.Rollback()
			return err
		}
		tok, err := dec.Token()
		if err == io.EOF {
			break
		}
		if err != nil {
			_ = tx.Rollback()
			return fmt.Errorf("decode Mame.xml token: %w", err)
		}
		start, ok := tok.(xml.StartElement)
		if !ok {
			continue
		}

		switch start.Name.Local {
		case "MameFile":
			var mf model.XMLMameFile
			if err := dec.DecodeElement(&mf, &start); err != nil {
				_ = tx.Rollback()
				return fmt.Errorf("decode <MameFile>: %w", err)
			}
			if _, err := stmts.mameFile.ExecContext(ctx,
				mf.FileName,
				mf.Name,
				textnorm.Normalize(mf.Name),
				nullStr(mf.Status),
				nullStr(mf.Developer),
				nullStr(mf.Publisher),
				nullStr(mf.Year),
				nullStr(mf.Genre),
				nullStr(mf.PlayMode),
				nullStr(mf.Language),
				nullStr(mf.Region),
				nullStr(mf.Series),
				nullStr(mf.Source),
				nullStr(mf.Version),
				nullStr(mf.CloneOf),
				nullBoolPtr(mf.IsMechanical),
				nullBoolPtr(mf.IsBootleg),
				nullBoolPtr(mf.IsPrototype),
				nullBoolPtr(mf.IsHack),
				nullBoolPtr(mf.IsMature),
				nullBoolPtr(mf.IsQuiz),
				nullBoolPtr(mf.IsFruit),
				nullBoolPtr(mf.IsCasino),
				nullBoolPtr(mf.IsRhythm),
				nullBoolPtr(mf.IsTableTop),
				nullBoolPtr(mf.IsPlayChoice),
				nullBoolPtr(mf.IsMahjong),
				nullBoolPtr(mf.IsNonArcade),
			); err != nil {
				_ = tx.Rollback()
				return fmt.Errorf("insert mame_file: %w", err)
			}
			counts.mameFiles++
			ops++
		case "ControllerSupport":
			var cs model.XMLControllerSupport
			if err := dec.DecodeElement(&cs, &start); err != nil {
				_ = tx.Rollback()
				return fmt.Errorf("decode <ControllerSupport>: %w", err)
			}
			if _, err := stmts.ctrl.ExecContext(ctx,
				cs.FileName,
				cs.ControllerName,
				nullStr(cs.ControllerCategory),
				nullBoolPtr(cs.Required),
			); err != nil {
				_ = tx.Rollback()
				return fmt.Errorf("insert mame_controller_support: %w", err)
			}
			ops++
		case "MameListItem":
			var li model.XMLMameListItem
			if err := dec.DecodeElement(&li, &start); err != nil {
				_ = tx.Rollback()
				return fmt.Errorf("decode <MameListItem>: %w", err)
			}
			if _, err := stmts.listItem.ExecContext(ctx, li.FileName, li.GameName, li.ListName); err != nil {
				_ = tx.Rollback()
				return fmt.Errorf("insert mame_list_item: %w", err)
			}
			ops++
		}

		if err := commitRotate(); err != nil {
			return err
		}
	}

	closeMameStmts(stmts)
	return tx.Commit()
}

func (im *Importer) importFilesXML(ctx context.Context, conn *sql.DB, path string, counts *importCounts) error {
	f, err := os.Open(path)
	if err != nil {
		return fmt.Errorf("open Files.xml: %w", err)
	}
	defer f.Close()

	tx, err := conn.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	stmt, err := tx.PrepareContext(ctx, `INSERT INTO game_files(platform, file_name, game_name, game_name_norm) VALUES (?, ?, ?, ?)`)
	if err != nil {
		_ = tx.Rollback()
		return err
	}
	defer func() {
		if stmt != nil {
			_ = stmt.Close()
		}
	}()

	ops := 0
	dec := xml.NewDecoder(f)
	for {
		if err := ctx.Err(); err != nil {
			_ = tx.Rollback()
			return err
		}
		tok, err := dec.Token()
		if err == io.EOF {
			break
		}
		if err != nil {
			_ = tx.Rollback()
			return fmt.Errorf("decode Files.xml token: %w", err)
		}
		start, ok := tok.(xml.StartElement)
		if !ok || start.Name.Local != "File" {
			continue
		}
		var gf model.XMLFile
		if err := dec.DecodeElement(&gf, &start); err != nil {
			_ = tx.Rollback()
			return fmt.Errorf("decode <File>: %w", err)
		}
		if _, err := stmt.ExecContext(ctx, gf.Platform, gf.FileName, gf.GameName, textnorm.Normalize(gf.GameName)); err != nil {
			_ = tx.Rollback()
			return fmt.Errorf("insert game_file: %w", err)
		}
		counts.gameFiles++
		ops++

		if ops >= batchSize {
			_ = stmt.Close()
			if err := tx.Commit(); err != nil {
				return err
			}
			tx, err = conn.BeginTx(ctx, nil)
			if err != nil {
				return err
			}
			stmt, err = tx.PrepareContext(ctx, `INSERT INTO game_files(platform, file_name, game_name, game_name_norm) VALUES (?, ?, ?, ?)`)
			if err != nil {
				_ = tx.Rollback()
				return err
			}
			ops = 0
		}
	}

	_ = stmt.Close()
	stmt = nil
	return tx.Commit()
}

type metadataStmts struct {
	game     *sql.Stmt
	genre    *sql.Stmt
	altName  *sql.Stmt
	image    *sql.Stmt
	platform *sql.Stmt
	platAlt  *sql.Stmt
	emulator *sql.Stmt
	emuPlat  *sql.Stmt
}

func beginMetadataTx(ctx context.Context, conn *sql.DB) (*sql.Tx, metadataStmts, error) {
	tx, err := conn.BeginTx(ctx, nil)
	if err != nil {
		return nil, metadataStmts{}, err
	}
	var s metadataStmts
	prepare := func(q string) (*sql.Stmt, error) {
		return tx.PrepareContext(ctx, q)
	}
	if s.game, err = prepare(`INSERT OR REPLACE INTO games(
		database_id, name, name_norm, platform, platform_norm, overview, release_date, release_year, release_type,
		developer, developer_norm, publisher, publisher_norm, genres_raw, esrb,
		community_rating, community_rating_count, max_players, cooperative, dos,
		video_url, wikipedia_url, steam_app_id, setup_file, setup_md5, startup_file, startup_md5, startup_parameters
	) VALUES (?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)`); err != nil {
		_ = tx.Rollback()
		return nil, s, err
	}
	if s.genre, err = prepare(`INSERT OR IGNORE INTO game_genres(database_id, genre, genre_norm) VALUES (?, ?, ?)`); err != nil {
		closeStmts(s)
		_ = tx.Rollback()
		return nil, s, err
	}
	if s.altName, err = prepare(`INSERT INTO game_alternate_names(database_id, alternate_name, alternate_name_norm, region, region_norm) VALUES (?, ?, ?, ?, ?)`); err != nil {
		closeStmts(s)
		_ = tx.Rollback()
		return nil, s, err
	}
	if s.image, err = prepare(`INSERT INTO game_images(database_id, file_name, type, region, region_norm, crc32) VALUES (?, ?, ?, ?, ?, ?)`); err != nil {
		closeStmts(s)
		_ = tx.Rollback()
		return nil, s, err
	}
	if s.platform, err = prepare(`INSERT OR REPLACE INTO platforms(
		name, name_norm, category, developer, manufacturer, release_date, emulated, use_mame_files,
		cpu, memory, graphics, sound, display, media, max_controllers, notes
	) VALUES (?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)`); err != nil {
		closeStmts(s)
		_ = tx.Rollback()
		return nil, s, err
	}
	if s.platAlt, err = prepare(`INSERT OR IGNORE INTO platform_alternate_names(name, alternate, alternate_norm) VALUES (?, ?, ?)`); err != nil {
		closeStmts(s)
		_ = tx.Rollback()
		return nil, s, err
	}
	if s.emulator, err = prepare(`INSERT OR REPLACE INTO emulators(
		name, command_line, applicable_file_extensions, url, binary_file_name,
		no_quotes, no_space, hide_console, file_name_only, auto_extract
	) VALUES (?,?,?,?,?,?,?,?,?,?)`); err != nil {
		closeStmts(s)
		_ = tx.Rollback()
		return nil, s, err
	}
	if s.emuPlat, err = prepare(`INSERT OR REPLACE INTO emulator_platforms(
		emulator, platform, command_line, applicable_file_extensions, recommended, required_bios_file
	) VALUES (?,?,?,?,?,?)`); err != nil {
		closeStmts(s)
		_ = tx.Rollback()
		return nil, s, err
	}
	return tx, s, nil
}

func closeStmts(s metadataStmts) {
	for _, st := range []*sql.Stmt{s.game, s.genre, s.altName, s.image, s.platform, s.platAlt, s.emulator, s.emuPlat} {
		if st != nil {
			_ = st.Close()
		}
	}
}

type mameStmts struct {
	mameFile *sql.Stmt
	ctrl     *sql.Stmt
	listItem *sql.Stmt
}

func beginMameTx(ctx context.Context, conn *sql.DB) (*sql.Tx, mameStmts, error) {
	tx, err := conn.BeginTx(ctx, nil)
	if err != nil {
		return nil, mameStmts{}, err
	}
	var s mameStmts
	if s.mameFile, err = tx.PrepareContext(ctx, `INSERT OR REPLACE INTO mame_files(
		file_name, name, name_norm, status, developer, publisher, year, genre, play_mode, language, region, series, source, version, clone_of,
		is_mechanical, is_bootleg, is_prototype, is_hack, is_mature, is_quiz, is_fruit, is_casino, is_rhythm, is_tabletop, is_playchoice, is_mahjong, is_nonarcade
	) VALUES (?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)`); err != nil {
		_ = tx.Rollback()
		return nil, s, err
	}
	if s.ctrl, err = tx.PrepareContext(ctx, `INSERT INTO mame_controller_support(file_name, controller_name, controller_category, required) VALUES (?, ?, ?, ?)`); err != nil {
		closeMameStmts(s)
		_ = tx.Rollback()
		return nil, s, err
	}
	if s.listItem, err = tx.PrepareContext(ctx, `INSERT INTO mame_list_items(file_name, game_name, list_name) VALUES (?, ?, ?)`); err != nil {
		closeMameStmts(s)
		_ = tx.Rollback()
		return nil, s, err
	}
	return tx, s, nil
}

func closeMameStmts(s mameStmts) {
	for _, st := range []*sql.Stmt{s.mameFile, s.ctrl, s.listItem} {
		if st != nil {
			_ = st.Close()
		}
	}
}

func saveImportMeta(ctx context.Context, conn *sql.DB, kv map[string]string) error {
	tx, err := conn.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	stmt, err := tx.PrepareContext(ctx, `INSERT OR REPLACE INTO import_meta(key, value) VALUES (?, ?)`)
	if err != nil {
		_ = tx.Rollback()
		return err
	}
	defer stmt.Close()
	for k, v := range kv {
		if _, err := stmt.ExecContext(ctx, k, v); err != nil {
			_ = tx.Rollback()
			return err
		}
	}
	return tx.Commit()
}

func resolveReleaseYear(explicit *int, releaseDate string) *int {
	if explicit != nil && *explicit > 0 {
		v := *explicit
		return &v
	}
	trimmed := strings.TrimSpace(releaseDate)
	if len(trimmed) >= 4 {
		if y, err := strconv.Atoi(trimmed[:4]); err == nil && y >= 1950 && y <= 2100 {
			return &y
		}
	}
	return nil
}

func splitGenres(raw string) []string {
	parts := strings.Split(raw, ";")
	seen := make(map[string]struct{}, len(parts))
	out := make([]string, 0, len(parts))
	for _, p := range parts {
		clean := strings.TrimSpace(p)
		if clean == "" {
			continue
		}
		key := strings.ToLower(clean)
		if _, dup := seen[key]; dup {
			continue
		}
		seen[key] = struct{}{}
		out = append(out, clean)
	}
	return out
}

func nullStr(s string) any {
	trimmed := strings.TrimSpace(s)
	if trimmed == "" {
		return nil
	}
	return trimmed
}

func nullIntPtr(v *int) any {
	if v == nil {
		return nil
	}
	return *v
}

func nullFloatPtr(v *float64) any {
	if v == nil {
		return nil
	}
	return *v
}

func nullBoolPtr(v *bool) any {
	if v == nil {
		return nil
	}
	if *v {
		return 1
	}
	return 0
}

func fileExists(path string) bool {
	info, err := os.Stat(path)
	return err == nil && !info.IsDir()
}
