package cache

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	_ "modernc.org/sqlite"

	"retrorb/api/internal/ports"
)

const (
	defaultMaxThumbBytes int64 = 512 << 20 // 512 MiB
	lastAccessTouchGap   int64 = 3600      // 1 hour
)

var _ ports.LocalCache = (*Store)(nil)

// Store implements ports.LocalCache using a dedicated WAL SQLite index (cache.db)
// for structured JSON entries and shard-hashed thumbnail files under thumbs/.
type Store struct {
	dir           string
	thumbsDir     string
	dbPath        string
	maxThumbBytes int64

	mu      sync.RWMutex
	db      *sql.DB
	evictMu sync.Mutex
}

// Open initializes a local hybrid cache rooted at dir. When dir is empty, Open returns (nil, nil).
func Open(dir string, maxThumbBytes int64) (*Store, error) {
	trimmed := strings.TrimSpace(dir)
	if trimmed == "" {
		return nil, nil
	}
	if maxThumbBytes <= 0 {
		maxThumbBytes = defaultMaxThumbBytes
	}

	thumbsDir := filepath.Join(trimmed, "thumbs")
	if err := os.MkdirAll(thumbsDir, 0o755); err != nil {
		return nil, fmt.Errorf("create cache dirs: %w", err)
	}

	dbPath := filepath.Join(trimmed, "cache.db")
	conn, err := sql.Open("sqlite", dbPath)
	if err != nil {
		return nil, fmt.Errorf("open cache sqlite: %w", err)
	}
	conn.SetMaxOpenConns(2)
	conn.SetMaxIdleConns(1)

	for _, p := range []string{
		"PRAGMA journal_mode=WAL;",
		"PRAGMA synchronous=NORMAL;",
		"PRAGMA busy_timeout=5000;",
		"PRAGMA cache_size=-4096;",
		"PRAGMA temp_store=FILE;",
	} {
		if _, err := conn.Exec(p); err != nil {
			_ = conn.Close()
			return nil, fmt.Errorf("apply cache pragma %q: %w", p, err)
		}
	}

	for _, stmt := range []string{
		`CREATE TABLE IF NOT EXISTS kv_cache (
			namespace TEXT NOT NULL,
			cache_key TEXT NOT NULL,
			value_json BLOB NOT NULL,
			created_at INTEGER NOT NULL,
			expires_at INTEGER NOT NULL,
			PRIMARY KEY (namespace, cache_key)
		);`,
		`CREATE INDEX IF NOT EXISTS idx_kv_cache_expires ON kv_cache(expires_at);`,
		`CREATE TABLE IF NOT EXISTS thumb_cache (
			cache_key TEXT PRIMARY KEY,
			rel_path TEXT NOT NULL,
			content_type TEXT NOT NULL,
			size_bytes INTEGER NOT NULL,
			last_access INTEGER NOT NULL,
			expires_at INTEGER NOT NULL
		);`,
		`CREATE INDEX IF NOT EXISTS idx_thumb_cache_lru ON thumb_cache(last_access);`,
		`CREATE INDEX IF NOT EXISTS idx_thumb_cache_expires ON thumb_cache(expires_at);`,
	} {
		if _, err := conn.Exec(stmt); err != nil {
			_ = conn.Close()
			return nil, fmt.Errorf("init cache schema: %w", err)
		}
	}

	st := &Store{
		dir:           trimmed,
		thumbsDir:     thumbsDir,
		dbPath:        dbPath,
		maxThumbBytes: maxThumbBytes,
		db:            conn,
	}
	// Best-effort startup expiry prune without failing Open if locked.
	_ = st.pruneExpired(context.Background())
	return st, nil
}

// Close closes the underlying cache SQLite connection.
func (s *Store) Close() error {
	if s == nil {
		return nil
	}
	s.mu.Lock()
	conn := s.db
	s.db = nil
	s.mu.Unlock()
	if conn != nil {
		return conn.Close()
	}
	return nil
}

func (s *Store) conn() *sql.DB {
	if s == nil {
		return nil
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.db
}

// GetJSON retrieves and unmarshals a non-expired JSON entry into dst.
func (s *Store) GetJSON(ctx context.Context, namespace, key string, dst any) bool {
	conn := s.conn()
	if conn == nil || namespace == "" || key == "" {
		return false
	}
	now := time.Now().Unix()
	var raw []byte
	var exp int64
	err := conn.QueryRowContext(
		ctx,
		`SELECT value_json, expires_at FROM kv_cache WHERE namespace = ? AND cache_key = ?`,
		namespace, key,
	).Scan(&raw, &exp)
	if err != nil {
		return false
	}
	if exp <= now {
		_, _ = conn.ExecContext(context.Background(), `DELETE FROM kv_cache WHERE namespace = ? AND cache_key = ? AND expires_at <= ?`, namespace, key, now)
		return false
	}
	return json.Unmarshal(raw, dst) == nil
}

// SetJSON marshals val and stores it under namespace/key until ttl elapses.
func (s *Store) SetJSON(ctx context.Context, namespace, key string, val any, ttl time.Duration) {
	conn := s.conn()
	if conn == nil || namespace == "" || key == "" || ttl <= 0 {
		return
	}
	encoded, err := json.Marshal(val)
	if err != nil {
		return
	}
	now := time.Now().Unix()
	exp := time.Now().Add(ttl).Unix()
	if exp <= now {
		exp = now + 1
	}
	_, _ = conn.ExecContext(ctx, `
		INSERT OR REPLACE INTO kv_cache(namespace, cache_key, value_json, created_at, expires_at)
		VALUES (?, ?, ?, ?, ?)
	`, namespace, key, encoded, now, exp)
}

// DeleteNamespace removes all cached KV entries belonging to the listed namespaces.
func (s *Store) DeleteNamespace(ctx context.Context, namespaces ...string) error {
	conn := s.conn()
	if conn == nil || len(namespaces) == 0 {
		return nil
	}
	placeholders := make([]string, len(namespaces))
	args := make([]any, len(namespaces))
	for i, ns := range namespaces {
		placeholders[i] = "?"
		args[i] = ns
	}
	_, err := conn.ExecContext(ctx, fmt.Sprintf(`DELETE FROM kv_cache WHERE namespace IN (%s)`, strings.Join(placeholders, ",")), args...)
	return err
}

// GetThumb looks up a valid disk thumbnail path and content type by cache key.
func (s *Store) GetThumb(ctx context.Context, key string) (string, string, bool) {
	conn := s.conn()
	if conn == nil || key == "" {
		return "", "", false
	}
	now := time.Now().Unix()
	var relPath, contentType string
	var lastAccess, exp int64
	err := conn.QueryRowContext(
		ctx,
		`SELECT rel_path, content_type, last_access, expires_at FROM thumb_cache WHERE cache_key = ?`,
		key,
	).Scan(&relPath, &contentType, &lastAccess, &exp)
	if err != nil {
		return "", "", false
	}

	fullPath := filepath.Join(s.thumbsDir, relPath)
	if exp <= now {
		_ = os.Remove(fullPath)
		_, _ = conn.ExecContext(context.Background(), `DELETE FROM thumb_cache WHERE cache_key = ?`, key)
		return "", "", false
	}
	if info, statErr := os.Stat(fullPath); statErr != nil || info.IsDir() || info.Size() == 0 {
		_, _ = conn.ExecContext(context.Background(), `DELETE FROM thumb_cache WHERE cache_key = ?`, key)
		return "", "", false
	}

	if now-lastAccess >= lastAccessTouchGap {
		_, _ = conn.ExecContext(context.Background(), `UPDATE thumb_cache SET last_access = ? WHERE cache_key = ?`, now, key)
	}
	return fullPath, contentType, true
}

// PutThumb atomically persists thumbnail bytes to disk, indexes them, and enforces the LRU size cap.
func (s *Store) PutThumb(ctx context.Context, key, contentType string, data []byte, ttl time.Duration) (string, error) {
	conn := s.conn()
	if conn == nil || key == "" || len(data) == 0 || ttl <= 0 {
		return "", nil
	}

	hashHex := sha256Hex(key)
	ext := extForContentType(contentType)
	shardDir := filepath.Join(s.thumbsDir, hashHex[:2])
	if err := os.MkdirAll(shardDir, 0o755); err != nil {
		return "", fmt.Errorf("create thumb shard dir: %w", err)
	}
	relPath := filepath.Join(hashHex[:2], hashHex+ext)
	fullPath := filepath.Join(s.thumbsDir, relPath)

	tmp, err := os.CreateTemp(shardDir, hashHex+".*.tmp")
	if err != nil {
		return "", fmt.Errorf("create temp thumb: %w", err)
	}
	tmpName := tmp.Name()
	cleanup := true
	defer func() {
		if cleanup {
			_ = os.Remove(tmpName)
		}
	}()
	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		return "", err
	}
	if err := tmp.Close(); err != nil {
		return "", err
	}
	if err := os.Rename(tmpName, fullPath); err != nil {
		return "", err
	}
	cleanup = false

	now := time.Now().Unix()
	exp := time.Now().Add(ttl).Unix()
	if exp <= now {
		exp = now + 1
	}

	if _, err := conn.ExecContext(ctx, `
		INSERT OR REPLACE INTO thumb_cache(cache_key, rel_path, content_type, size_bytes, last_access, expires_at)
		VALUES (?, ?, ?, ?, ?, ?)
	`, key, relPath, contentType, int64(len(data)), now, exp); err != nil {
		_ = os.Remove(fullPath)
		return "", err
	}

	s.evictThumbsIfNeeded(ctx, key)
	return fullPath, nil
}

// Stats returns counts and disk usage across cached KV namespaces and thumbnails.
func (s *Store) Stats(ctx context.Context) (ports.CacheStats, error) {
	conn := s.conn()
	if conn == nil {
		return ports.CacheStats{Enabled: false}, nil
	}
	now := time.Now().Unix()
	stats := ports.CacheStats{
		Enabled: true,
		Dir:     s.dir,
	}

	if info, err := os.Stat(s.dbPath); err == nil {
		stats.DatabaseBytes = info.Size()
	}

	rows, err := conn.QueryContext(ctx, `SELECT namespace, COUNT(*) FROM kv_cache WHERE expires_at > ? GROUP BY namespace`, now)
	if err != nil {
		return ports.CacheStats{}, err
	}
	defer rows.Close()
	for rows.Next() {
		var ns string
		var cnt int64
		if err := rows.Scan(&ns, &cnt); err != nil {
			return ports.CacheStats{}, err
		}
		stats.KVEntries += cnt
		switch ns {
		case "search":
			stats.SearchEntries = cnt
		case "game_meta":
			stats.GameMetaEntries = cnt
		case "ai_desc":
			stats.AIEntries = cnt
		}
	}
	if err := rows.Err(); err != nil {
		return ports.CacheStats{}, err
	}

	var thumbCount, thumbBytes sql.NullInt64
	if err := conn.QueryRowContext(ctx, `SELECT COUNT(*), COALESCE(SUM(size_bytes), 0) FROM thumb_cache WHERE expires_at > ?`, now).Scan(&thumbCount, &thumbBytes); err != nil {
		return ports.CacheStats{}, err
	}
	stats.ThumbEntries = thumbCount.Int64
	stats.ThumbBytes = thumbBytes.Int64
	stats.TotalBytes = stats.DatabaseBytes + stats.ThumbBytes
	return stats, nil
}

// Clear removes cached entries matching scope ("all", "thumbs", "data", "search", "game_meta", "ai_desc", or "console_logos").
func (s *Store) Clear(ctx context.Context, scope string) error {
	conn := s.conn()
	if conn == nil {
		return nil
	}
	normalized := strings.ToLower(strings.TrimSpace(scope))
	if normalized == "" {
		normalized = "all"
	}

	clearThumbs := func() error {
		if _, err := conn.ExecContext(ctx, `DELETE FROM thumb_cache`); err != nil {
			return err
		}
		if err := os.RemoveAll(s.thumbsDir); err != nil {
			return err
		}
		return os.MkdirAll(s.thumbsDir, 0o755)
	}

	switch normalized {
	case "all":
		if _, err := conn.ExecContext(ctx, `DELETE FROM kv_cache`); err != nil {
			return err
		}
		return clearThumbs()
	case "thumbs":
		return clearThumbs()
	case "data":
		_, err := conn.ExecContext(ctx, `DELETE FROM kv_cache`)
		return err
	case "search", "game_meta", "ai_desc", "console_logos":
		_, err := conn.ExecContext(ctx, `DELETE FROM kv_cache WHERE namespace = ?`, normalized)
		return err
	default:
		return fmt.Errorf("unknown cache scope %q", scope)
	}
}

func (s *Store) pruneExpired(ctx context.Context) error {
	conn := s.conn()
	if conn == nil {
		return nil
	}
	now := time.Now().Unix()
	_, _ = conn.ExecContext(ctx, `DELETE FROM kv_cache WHERE expires_at <= ?`, now)

	rows, err := conn.QueryContext(ctx, `SELECT cache_key, rel_path FROM thumb_cache WHERE expires_at <= ? LIMIT 256`, now)
	if err != nil {
		return err
	}
	var keys []string
	for rows.Next() {
		var k, rel string
		if rows.Scan(&k, &rel) == nil {
			keys = append(keys, k)
			_ = os.Remove(filepath.Join(s.thumbsDir, rel))
		}
	}
	_ = rows.Close()
	for _, k := range keys {
		_, _ = conn.ExecContext(ctx, `DELETE FROM thumb_cache WHERE cache_key = ?`, k)
	}
	return nil
}

func (s *Store) evictThumbsIfNeeded(ctx context.Context, protectKey string) {
	conn := s.conn()
	if conn == nil || s.maxThumbBytes <= 0 {
		return
	}

	s.evictMu.Lock()
	defer s.evictMu.Unlock()

	var total int64
	if err := conn.QueryRowContext(ctx, `SELECT COALESCE(SUM(size_bytes), 0) FROM thumb_cache`).Scan(&total); err != nil {
		return
	}
	if total <= s.maxThumbBytes {
		return
	}

	target := (s.maxThumbBytes * 9) / 10
	rows, err := conn.QueryContext(ctx, `
		SELECT cache_key, rel_path, size_bytes
		FROM thumb_cache
		WHERE cache_key != ?
		ORDER BY last_access ASC
		LIMIT 512
	`, protectKey)
	if err != nil {
		return
	}
	type evictItem struct {
		key  string
		rel  string
		size int64
	}
	var victims []evictItem
	for rows.Next() {
		var item evictItem
		if rows.Scan(&item.key, &item.rel, &item.size) == nil {
			victims = append(victims, item)
		}
	}
	_ = rows.Close()

	for _, v := range victims {
		if total <= target {
			break
		}
		_ = os.Remove(filepath.Join(s.thumbsDir, v.rel))
		_, _ = conn.ExecContext(ctx, `DELETE FROM thumb_cache WHERE cache_key = ?`, v.key)
		total -= v.size
	}
}

func sha256Hex(raw string) string {
	sum := sha256.Sum256([]byte(raw))
	return hex.EncodeToString(sum[:])
}

func extForContentType(ct string) string {
	lower := strings.ToLower(strings.TrimSpace(ct))
	switch {
	case strings.Contains(lower, "jpeg"), strings.Contains(lower, "jpg"):
		return ".jpg"
	case strings.Contains(lower, "png"):
		return ".png"
	case strings.Contains(lower, "gif"):
		return ".gif"
	case strings.Contains(lower, "webp"):
		return ".webp"
	default:
		return ".bin"
	}
}
