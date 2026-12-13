package handler

import (
	"log/slog"
	"net/http"
	"strconv"
	"strings"

	"github.com/gin-gonic/gin"

	"retrorb/api/internal/infrastructure/launchbox"
	"retrorb/api/internal/ports"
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
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Could not query LaunchBox statistics."})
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
		c.JSON(http.StatusServiceUnavailable, gin.H{"error": "LaunchBox integration not configured."})
		return
	}
	var body struct {
		ForceDownload bool `json:"force_download"`
	}
	if c.Request.ContentLength > 0 {
		if err := c.ShouldBindJSON(&body); err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": "Invalid JSON for LaunchBox refresh."})
			return
		}
	}

	res, err := h.enricher.Refresh(c.Request.Context(), body.ForceDownload)
	if err != nil {
		if h.logger != nil {
			h.logger.Error("launchbox refresh failed", "error", err)
		}
		c.JSON(http.StatusBadGateway, gin.H{"error": "Failed to update LaunchBox metadata database."})
		return
	}
	if h.onRefresh != nil {
		h.onRefresh()
	}
	c.JSON(http.StatusOK, res)
}

// RefreshStream streams progress events for the long-running initial import/update operation.
func (h *LaunchBoxHandler) RefreshStream(c *gin.Context) {
	if h.enricher == nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"error": "LaunchBox integration not configured."})
		return
	}
	var body struct {
		ForceDownload bool `json:"force_download"`
	}
	if c.Request.ContentLength > 0 {
		if err := c.ShouldBindJSON(&body); err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": "Invalid JSON for LaunchBox refresh."})
			return
		}
	}
	beginResourceStream(c)
	res, err := h.enricher.RefreshWithProgress(c.Request.Context(), body.ForceDownload, func(progress launchbox.ImportProgress) {
		writeResourceEvent(c, "progress", progress)
	})
	if err != nil {
		if h.logger != nil {
			h.logger.Error("launchbox refresh failed", "error", err)
		}
		writeResourceEvent(c, "error", gin.H{"error": "Failed to update LaunchBox metadata database."})
		return
	}
	if h.onRefresh != nil {
		h.onRefresh()
	}
	writeResourceEvent(c, "done", gin.H{"stage": "complete", "result": res})
}

func parseGameLookupHint(c *gin.Context) ports.GameLookupHint {
	var lbID int64
	if rawID := strings.TrimSpace(c.Query("launchbox_id")); rawID != "" {
		if parsed, err := strconv.ParseInt(rawID, 10, 64); err == nil && parsed > 0 {
			lbID = parsed
		}
	}
	return ports.GameLookupHint{
		Title:       strings.TrimSpace(c.Query("title")),
		Platform:    strings.TrimSpace(c.Query("platform")),
		LaunchBoxID: lbID,
	}
}

// Media resolves LaunchBox artwork URLs for a game hint without scraping provider pages.
func (h *LaunchBoxHandler) Media(c *gin.Context) {
	if h.enricher == nil || !h.enricher.IsReady() {
		c.JSON(http.StatusOK, launchbox.GameMedia{Found: false})
		return
	}

	hint := parseGameLookupHint(c)
	if hint.LaunchBoxID <= 0 && hint.Title == "" {
		c.JSON(http.StatusOK, launchbox.GameMedia{Found: false})
		return
	}

	media := h.enricher.ResolveGameMedia(c.Request.Context(), hint)
	c.Header("Cache-Control", "private, max-age=600")
	c.JSON(http.StatusOK, media)
}

// Game resolves canonical LaunchBox details and artwork for a game hint without scraping any provider.
func (h *LaunchBoxHandler) Game(c *gin.Context) {
	if h.enricher == nil || !h.enricher.IsReady() {
		c.JSON(http.StatusOK, gin.H{"found": false, "game": nil})
		return
	}

	hint := parseGameLookupHint(c)
	if hint.LaunchBoxID <= 0 && hint.Title == "" {
		c.JSON(http.StatusOK, gin.H{"found": false, "game": nil})
		return
	}

	details, ok := h.enricher.ResolveGameDetails(c.Request.Context(), hint)
	if !ok {
		c.JSON(http.StatusOK, gin.H{"found": false, "game": nil})
		return
	}
	c.Header("Cache-Control", "private, max-age=600")
	c.JSON(http.StatusOK, gin.H{"found": true, "game": details})
}
