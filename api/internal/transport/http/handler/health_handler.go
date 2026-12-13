package handler

import (
	"net/http"

	"github.com/gin-gonic/gin"
)

type HealthHandler struct {
	isGameRunning func() bool
}

func NewHealthHandler() *HealthHandler {
	return &HealthHandler{}
}

func (h *HealthHandler) WithGameRunningChecker(fn func() bool) *HealthHandler {
	h.isGameRunning = fn
	return h
}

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
