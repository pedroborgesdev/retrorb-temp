package handler

import (
	"log/slog"
	"net/http"

	"github.com/gin-gonic/gin"

	"retromancy/api/internal/infrastructure/launchbox"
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
