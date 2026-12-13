package handler

import (
	"net/http"

	"github.com/gin-gonic/gin"
)

// HealthHandler handles GET /api/health.
type HealthHandler struct {
	isGameRunning func() bool
}

// NewHealthHandler creates a HealthHandler.
func NewHealthHandler() *HealthHandler {
	return &HealthHandler{}
}

// WithGameRunningChecker attaches an optional callback reporting whether an emulator session is active.
func (h *HealthHandler) WithGameRunningChecker(fn func() bool) *HealthHandler {
	h.isGameRunning = fn
	return h
}

// Get responds with the API liveness status.
func (h *HealthHandler) Get(c *gin.Context) {
	running := false
	if h.isGameRunning != nil {
		running = h.isGameRunning()
	}
	c.JSON(http.StatusOK, gin.H{
		"status":       "ok",
		"game_running": running,
	})
}
