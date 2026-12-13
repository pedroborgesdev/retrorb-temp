package launchbox

import (
	"context"
	"database/sql"
	"fmt"
	"os"
	"path/filepath"

	_ "modernc.org/sqlite"
)

// OpenDB opens (or creates) a SQLite database at path with WAL and performance pragmas.
func OpenDB(path string) (*sql.DB, error) {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return nil, fmt.Errorf("create db dir: %w", err)
	}
	conn, err := sql.Open("sqlite", path)
	if err != nil {
		return nil, fmt.Errorf("open sqlite: %w", err)
	}
	conn.SetMaxOpenConns(2)
	conn.SetMaxIdleConns(1)

	pragmas := []string{
		"PRAGMA journal_mode=WAL;",
		"PRAGMA synchronous=NORMAL;",
		"PRAGMA busy_timeout=5000;",
		"PRAGMA cache_size=-16384;",
		"PRAGMA temp_store=FILE;",
	}
	for _, p := range pragmas {
		if _, err := conn.Exec(p); err != nil {
			_ = conn.Close()
			return nil, fmt.Errorf("apply %q: %w", p, err)
		}
	}
	return conn, nil
}

// ApplySchema creates all LaunchBox metadata tables and the FTS5 virtual table.
func ApplySchema(ctx context.Context, conn *sql.DB) error {
	stmts := []string{
		`CREATE TABLE IF NOT EXISTS games (
			database_id INTEGER PRIMARY KEY,
			name TEXT NOT NULL,
			name_norm TEXT NOT NULL,
			platform TEXT NOT NULL,
			platform_norm TEXT NOT NULL,
			overview TEXT,
			release_date TEXT,
			release_year INTEGER,
			release_type TEXT,
			developer TEXT,
			developer_norm TEXT,
			publisher TEXT,
			publisher_norm TEXT,
			genres_raw TEXT,
			esrb TEXT,
			community_rating REAL,
			community_rating_count INTEGER,
			max_players INTEGER,
			cooperative INTEGER,
			dos INTEGER,
			video_url TEXT,
			wikipedia_url TEXT,
			steam_app_id TEXT,
			setup_file TEXT,
			setup_md5 TEXT,
			startup_file TEXT,
			startup_md5 TEXT,
			startup_parameters TEXT
		);`,
		`CREATE TABLE IF NOT EXISTS game_genres (
			database_id INTEGER NOT NULL,
			genre TEXT NOT NULL,
			genre_norm TEXT NOT NULL,
			PRIMARY KEY (database_id, genre)
		);`,
		`CREATE TABLE IF NOT EXISTS game_alternate_names (
			id INTEGER PRIMARY KEY AUTOINCREMENT,
			database_id INTEGER NOT NULL,
			alternate_name TEXT NOT NULL,
			alternate_name_norm TEXT NOT NULL,
			region TEXT,
			region_norm TEXT
		);`,
		`CREATE TABLE IF NOT EXISTS game_images (
			id INTEGER PRIMARY KEY AUTOINCREMENT,
			database_id INTEGER NOT NULL,
			file_name TEXT NOT NULL,
			type TEXT NOT NULL,
			region TEXT,
			region_norm TEXT,
			crc32 TEXT
		);`,
		`CREATE TABLE IF NOT EXISTS platforms (
			name TEXT PRIMARY KEY,
			name_norm TEXT NOT NULL,
			category TEXT,
			developer TEXT,
			manufacturer TEXT,
			release_date TEXT,
			emulated INTEGER,
			use_mame_files INTEGER,
			cpu TEXT,
			memory TEXT,
			graphics TEXT,
			sound TEXT,
			display TEXT,
			media TEXT,
			max_controllers TEXT,
			notes TEXT
		);`,
		`CREATE TABLE IF NOT EXISTS platform_alternate_names (
			name TEXT NOT NULL,
			alternate TEXT NOT NULL,
			alternate_norm TEXT NOT NULL,
			PRIMARY KEY (name, alternate)
		);`,
		`CREATE TABLE IF NOT EXISTS emulators (
			name TEXT PRIMARY KEY,
			command_line TEXT,
			applicable_file_extensions TEXT,
			url TEXT,
			binary_file_name TEXT,
			no_quotes INTEGER,
			no_space INTEGER,
			hide_console INTEGER,
			file_name_only INTEGER,
			auto_extract INTEGER
		);`,
		`CREATE TABLE IF NOT EXISTS emulator_platforms (
			emulator TEXT NOT NULL,
			platform TEXT NOT NULL,
			command_line TEXT,
			applicable_file_extensions TEXT,
			recommended INTEGER,
			required_bios_file TEXT,
			PRIMARY KEY (emulator, platform)
		);`,
		`CREATE TABLE IF NOT EXISTS mame_files (
			file_name TEXT PRIMARY KEY,
			name TEXT NOT NULL,
			name_norm TEXT NOT NULL,
			status TEXT,
			developer TEXT,
			publisher TEXT,
			year TEXT,
			genre TEXT,
			play_mode TEXT,
			language TEXT,
			region TEXT,
			series TEXT,
			source TEXT,
			version TEXT,
			clone_of TEXT,
			is_mechanical INTEGER,
			is_bootleg INTEGER,
			is_prototype INTEGER,
			is_hack INTEGER,
			is_mature INTEGER,
			is_quiz INTEGER,
			is_fruit INTEGER,
			is_casino INTEGER,
			is_rhythm INTEGER,
			is_tabletop INTEGER,
			is_playchoice INTEGER,
			is_mahjong INTEGER,
			is_nonarcade INTEGER
		);`,
		`CREATE TABLE IF NOT EXISTS mame_controller_support (
			file_name TEXT NOT NULL,
			controller_name TEXT NOT NULL,
			controller_category TEXT,
			required INTEGER
		);`,
		`CREATE TABLE IF NOT EXISTS mame_list_items (
			file_name TEXT NOT NULL,
			game_name TEXT NOT NULL,
			list_name TEXT NOT NULL
		);`,
		`CREATE TABLE IF NOT EXISTS game_files (
			platform TEXT NOT NULL,
			file_name TEXT NOT NULL,
			game_name TEXT NOT NULL,
			game_name_norm TEXT NOT NULL
		);`,
		`CREATE TABLE IF NOT EXISTS import_meta (
			key TEXT PRIMARY KEY,
			value TEXT NOT NULL
		);`,
		`CREATE VIRTUAL TABLE IF NOT EXISTS games_fts USING fts5(
			database_id UNINDEXED,
			name_norm,
			alt_names_norm,
			tokenize='unicode61'
		);`,
	}

	for _, stmt := range stmts {
		if _, err := conn.ExecContext(ctx, stmt); err != nil {
			return fmt.Errorf("init schema: %w", err)
		}
	}
	return nil
}

// CreateIndexes builds secondary indexes (designed to run after bulk XML import).
func CreateIndexes(ctx context.Context, conn *sql.DB) error {
	indexes := []string{
		`CREATE INDEX IF NOT EXISTS idx_games_name_norm ON games(name_norm);`,
		`CREATE INDEX IF NOT EXISTS idx_games_platform_norm ON games(platform_norm);`,
		`CREATE INDEX IF NOT EXISTS idx_games_release_year ON games(release_year);`,
		`CREATE INDEX IF NOT EXISTS idx_games_dev_norm ON games(developer_norm);`,
		`CREATE INDEX IF NOT EXISTS idx_games_pub_norm ON games(publisher_norm);`,
		`CREATE INDEX IF NOT EXISTS idx_games_esrb ON games(esrb);`,
		`CREATE INDEX IF NOT EXISTS idx_games_rating ON games(community_rating);`,
		`CREATE INDEX IF NOT EXISTS idx_games_players ON games(max_players);`,
		`CREATE INDEX IF NOT EXISTS idx_genres_norm ON game_genres(genre_norm, database_id);`,
		`CREATE INDEX IF NOT EXISTS idx_alt_dbid ON game_alternate_names(database_id);`,
		`CREATE INDEX IF NOT EXISTS idx_alt_norm ON game_alternate_names(alternate_name_norm);`,
		`CREATE INDEX IF NOT EXISTS idx_alt_region ON game_alternate_names(region_norm, database_id);`,
		`CREATE INDEX IF NOT EXISTS idx_img_dbid_type ON game_images(database_id, type);`,
		`CREATE INDEX IF NOT EXISTS idx_img_region ON game_images(region_norm, database_id);`,
		`CREATE INDEX IF NOT EXISTS idx_plat_norm ON platforms(name_norm);`,
		`CREATE INDEX IF NOT EXISTS idx_plat_alt_norm ON platform_alternate_names(alternate_norm);`,
		`CREATE INDEX IF NOT EXISTS idx_mame_name_norm ON mame_files(name_norm);`,
		`CREATE INDEX IF NOT EXISTS idx_ctrl_file ON mame_controller_support(file_name);`,
		`CREATE INDEX IF NOT EXISTS idx_mame_list_file ON mame_list_items(file_name);`,
		`CREATE INDEX IF NOT EXISTS idx_game_files_lookup ON game_files(platform, game_name_norm);`,
	}

	for _, idx := range indexes {
		if _, err := conn.ExecContext(ctx, idx); err != nil {
			return fmt.Errorf("create index: %w", err)
		}
	}
	return nil
}

// RebuildFTS repopulates the FTS5 table from games and game_alternate_names.
func RebuildFTS(ctx context.Context, conn *sql.DB) error {
	if _, err := conn.ExecContext(ctx, `DELETE FROM games_fts;`); err != nil {
		return fmt.Errorf("clear games_fts: %w", err)
	}
	if _, err := conn.ExecContext(ctx, `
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
		return fmt.Errorf("populate games_fts: %w", err)
	}
	return nil
}
