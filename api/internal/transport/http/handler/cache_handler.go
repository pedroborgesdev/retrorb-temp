package handler

import (
	"log/slog"
	"net/http"

	"github.com/gin-gonic/gin"

	"retromancy/api/internal/ports"
)

// CacheHandler exposes inspection and clearing endpoints for the local disk/SQLite cache.
type CacheHandler struct {
	cache   ports.LocalCache
	onClear func()
	logger  *slog.Logger
}

// NewCacheHandler constructs a CacheHandler backed by localCache (which may be nil when disabled).
func NewCacheHandler(localCache ports.LocalCache, onClear func(), logger *slog.Logger) *CacheHandler {
	return &CacheHandler{
		cache:   localCache,
		onClear: onClear,
		logger:  logger,
	}
}

// Stats returns counts and disk usage for thumbnails and cached KV namespaces.
func (h *CacheHandler) Stats(c *gin.Context) {
	if h.cache == nil {
		c.JSON(http.StatusOK, ports.CacheStats{Enabled: false})
		return
	}
	stats, err := h.cache.Stats(c.Request.Context())
	if err != nil {
		if h.logger != nil {
			h.logger.Error("cache stats failed", "error", err)
		}
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Não foi possível consultar as estatísticas de cache."})
		return
	}
	c.JSON(http.StatusOK, stats)
}

// Clear removes cached entries matching the optional JSON scope (default: "all") and clears in-memory caches.
func (h *CacheHandler) Clear(c *gin.Context) {
	if h.cache == nil {
		if h.onClear != nil {
			h.onClear()
		}
		c.JSON(http.StatusOK, ports.CacheStats{Enabled: false})
		return
	}

	var body struct {
		Scope string `json:"scope"`
	}
	if c.Request.ContentLength > 0 {
		if err := c.ShouldBindJSON(&body); err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": "JSON inválido para limpeza de cache."})
			return
		}
	}
	scope := body.Scope
	if scope == "" {
		scope = c.Query("scope")
	}

	if err := h.cache.Clear(c.Request.Context(), scope); err != nil {
		if h.logger != nil {
			h.logger.Error("cache clear failed", "scope", scope, "error", err)
		}
		c.JSON(http.StatusBadRequest, gin.H{"error": "Escopo de limpeza de cache inválido."})
		return
	}
	if h.onClear != nil {
		h.onClear()
	}

	stats, err := h.cache.Stats(c.Request.Context())
	if err != nil {
		c.JSON(http.StatusOK, ports.CacheStats{Enabled: true})
		return
	}
	c.JSON(http.StatusOK, stats)
}
