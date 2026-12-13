package handler

import (
	"net/http"

	"github.com/gin-gonic/gin"

	"retrorb/api/internal/domain"
	"retrorb/api/internal/ports"
)

type LocalAIHandler struct{ controller ports.LocalAIController }

func NewLocalAIHandler(c ports.LocalAIController) *LocalAIHandler {
	return &LocalAIHandler{controller: c}
}
func (h *LocalAIHandler) Status(c *gin.Context) { c.JSON(http.StatusOK, h.controller.Status()) }
func (h *LocalAIHandler) Configure(c *gin.Context) {
	var options domain.LocalAIOptions
	if c.ShouldBindJSON(&options) != nil || options.Threads < 1 || options.Threads > 8 || options.IdleSeconds < 5 || options.IdleSeconds > 300 {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Invalid local AI settings."})
		return
	}
	if err := h.controller.Configure(options); err != nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"error": "Could not configure local AI."})
		return
	}
	c.JSON(http.StatusOK, h.controller.Status())
}
func (h *LocalAIHandler) Install(c *gin.Context) {
	if err := h.controller.Install(); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	c.JSON(http.StatusAccepted, h.controller.Status())
}
func (h *LocalAIHandler) Stop(c *gin.Context) {
	if err := h.controller.Stop(); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Could not stop local AI."})
		return
	}
	c.JSON(http.StatusOK, h.controller.Status())
}
func (h *LocalAIHandler) Uninstall(c *gin.Context) {
	if err := h.controller.Uninstall(); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Could not remove local AI."})
		return
	}
	c.JSON(http.StatusOK, h.controller.Status())
}
