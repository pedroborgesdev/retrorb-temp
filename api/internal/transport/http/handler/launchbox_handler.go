package handler

import (
	"log/slog"
	"net/http"
	"strconv"
	"strings"

	"github.com/gin-gonic/gin"

	"retromancy/api/internal/infrastructure/launchbox"
	"retromancy/api/internal/ports"
)

// LaunchBoxHandler exposes status and manual refresh endpoints for the offline LaunchBox metadata database.
type LaunchBoxHandler struct {
	enricher  *launchbox.Enricher
	onRefresh func()
	logger    *slog.Logger
}

// NewLaunchBoxHandler constructs a LaunchBoxHandler backed by an initialized Enricher.
func NewLaunchBoxHandler(enricher *launchbox.Enricher, onRefresh func(), logger *slog.Logger) *LaunchBoxHandler {
	return &LaunchBoxHandler{
		enricher:  enricher,
		onRefresh: onRefresh,
		logger:    logger,
	}
}

// Stats returns whether the LaunchBox SQLite DB is ready along with database metrics when loaded.
func (h *LaunchBoxHandler) Stats(c *gin.Context) {
	if h.enricher == nil || !h.enricher.IsReady() {
		dataDir := ""
		if h.enricher != nil {
			dataDir = h.enricher.DataDir()
		}
		c.JSON(http.StatusOK, gin.H{
			"ready":    false,
			"data_dir": dataDir,
		})
		return
	}

	stats, err := h.enricher.Service().GetStats(c.Request.Context())
	if err != nil {
		if h.logger != nil {
			h.logger.Error("launchbox stats failed", "error", err)
		}
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Não foi possível consultar as estatísticas do LaunchBox."})
		return
	}

	c.JSON(http.StatusOK, gin.H{
		"ready":    true,
		"data_dir": h.enricher.DataDir(),
		"stats":    stats,
	})
}

// Refresh triggers an atomic re-import (or initial import/download) of LaunchBox Metadata.zip.
func (h *LaunchBoxHandler) Refresh(c *gin.Context) {
	if h.enricher == nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"error": "Integração LaunchBox não configurada."})
		return
	}
	var body struct {
		ForceDownload bool `json:"force_download"`
	}
	if c.Request.ContentLength > 0 {
		if err := c.ShouldBindJSON(&body); err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": "JSON inválido para atualização do LaunchBox."})
			return
		}
	}

	res, err := h.enricher.Refresh(c.Request.Context(), body.ForceDownload)
	if err != nil {
		if h.logger != nil {
			h.logger.Error("launchbox refresh failed", "error", err)
		}
		c.JSON(http.StatusBadGateway, gin.H{"error": "Falha ao atualizar a base de metadados do LaunchBox."})
		return
	}
	if h.onRefresh != nil {
		h.onRefresh()
	}
	c.JSON(http.StatusOK, res)
}

// Media resolves LaunchBox artwork URLs for a game hint without scraping provider pages.
func (h *LaunchBoxHandler) Media(c *gin.Context) {
	if h.enricher == nil || !h.enricher.IsReady() {
		c.JSON(http.StatusOK, launchbox.GameMedia{Found: false})
		return
	}

	var lbID int64
	if rawID := strings.TrimSpace(c.Query("launchbox_id")); rawID != "" {
		if parsed, err := strconv.ParseInt(rawID, 10, 64); err == nil && parsed > 0 {
			lbID = parsed
		}
	}

	hint := ports.GameLookupHint{
		Title:       strings.TrimSpace(c.Query("title")),
		Platform:    strings.TrimSpace(c.Query("platform")),
		LaunchBoxID: lbID,
	}
	if hint.LaunchBoxID <= 0 && hint.Title == "" {
		c.JSON(http.StatusOK, launchbox.GameMedia{Found: false})
		return
	}

	media := h.enricher.ResolveGameMedia(c.Request.Context(), hint)
	c.Header("Cache-Control", "private, max-age=600")
	c.JSON(http.StatusOK, media)
}
