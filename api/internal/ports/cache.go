package ports

import (
	"context"
	"time"
)

// CacheStats reports local hybrid cache usage across structured SQLite KV entries and disk thumbnails.
type CacheStats struct {
	Enabled         bool   `json:"enabled"`
	Dir             string `json:"dir"`
	TotalBytes      int64  `json:"total_bytes"`
	DatabaseBytes   int64  `json:"database_bytes"`
	KVEntries       int64  `json:"kv_entries"`
	SearchEntries   int64  `json:"search_entries"`
	GameMetaEntries int64  `json:"game_meta_entries"`
	AIEntries       int64  `json:"ai_entries"`
	ThumbEntries    int64  `json:"thumb_entries"`
	ThumbBytes      int64  `json:"thumb_bytes"`
}

// LocalCache provides persistent local storage for JSON responses (excluding download links)
// and resized image thumbnails on disk.
type LocalCache interface {
	GetJSON(ctx context.Context, namespace, key string, dst any) bool
	SetJSON(ctx context.Context, namespace, key string, val any, ttl time.Duration)
	DeleteNamespace(ctx context.Context, namespaces ...string) error
	GetThumb(ctx context.Context, key string) (filePath string, contentType string, ok bool)
	PutThumb(ctx context.Context, key, contentType string, data []byte, ttl time.Duration) (string, error)
	Stats(ctx context.Context) (CacheStats, error)
	Clear(ctx context.Context, scope string) error
}
