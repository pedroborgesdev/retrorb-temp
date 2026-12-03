package handler

import (
	"net/http"

	"github.com/gin-gonic/gin"

	"retromancy/api/internal/domain"
	"retromancy/api/internal/ports"
)

// InstalledHandler exposes HTTP endpoints for ROM installation folders, retrorb.json manifests, and server downloads.
type InstalledHandler struct {
	service ports.InstalledLibraryService
}

// NewInstalledHandler constructs an InstalledHandler.
func NewInstalledHandler(service ports.InstalledLibraryService) *InstalledHandler {
	return &InstalledHandler{service: service}
}

// Prepare resolves canonical console directory + unified RO1- code before download starts.
func (h *InstalledHandler) Prepare(c *gin.Context) {
	var req domain.InstallPrepareRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Dados inválidos para preparação."})
		return
	}
	resp, err := h.service.PrepareInstall(c.Request.Context(), req)
	if err != nil {
		status, msg := domain.StatusFromError(err, "Não foi possível preparar o diretório do jogo.")
		c.JSON(status, gin.H{"error": msg})
		return
	}
	c.JSON(http.StatusOK, resp)
}

// Register saves or updates retrorb.json inside ROMS/<Console>/<Code>/.
func (h *InstalledHandler) Register(c *gin.Context) {
	var req domain.RegisterInstalledRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Dados inválidos para registro do jogo."})
		return
	}
	manifest, err := h.service.RegisterInstalled(c.Request.Context(), req)
	if err != nil {
		status, msg := domain.StatusFromError(err, "Não foi possível registrar o jogo instalado.")
		c.JSON(status, gin.H{"error": msg})
		return
	}
	c.JSON(http.StatusOK, manifest)
}

// ListInstalled returns all installed games discovered under ROMS/.
func (h *InstalledHandler) ListInstalled(c *gin.Context) {
	resp, err := h.service.ListInstalled(c.Request.Context())
	if err != nil {
		status, msg := domain.StatusFromError(err, "Não foi possível listar jogos instalados.")
		c.JSON(status, gin.H{"error": msg})
		return
	}
	c.JSON(http.StatusOK, resp)
}

// GetInstalled returns a single installed game's retrorb.json manifest by its RO1- code.
func (h *InstalledHandler) GetInstalled(c *gin.Context) {
	code := c.Param("code")
	manifest, err := h.service.GetInstalled(c.Request.Context(), code)
	if err != nil {
		status, msg := domain.StatusFromError(err, "Jogo instalado não encontrado.")
		c.JSON(status, gin.H{"error": msg})
		return
	}
	c.JSON(http.StatusOK, manifest)
}

// StartDownload triggers a backend-managed download into ROMS/<Console>/<RO1>/ (used in web mode).
func (h *InstalledHandler) StartDownload(c *gin.Context) {
	var req domain.RegisterInstalledRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Pedido de download inválido."})
		return
	}
	task, err := h.service.StartDownload(c.Request.Context(), req)
	if err != nil {
		status, msg := domain.StatusFromError(err, "Não foi possível iniciar o download.")
		c.JSON(status, gin.H{"error": msg})
		return
	}
	c.JSON(http.StatusAccepted, task)
}

// ListDownloads returns active and recent backend-managed downloads.
func (h *InstalledHandler) ListDownloads(c *gin.Context) {
	c.JSON(http.StatusOK, gin.H{"downloads": h.service.ListDownloads()})
}

// CancelDownload cancels a running backend-managed download task.
func (h *InstalledHandler) CancelDownload(c *gin.Context) {
	id := c.Param("id")
	task, err := h.service.CancelDownload(id)
	if err != nil {
		status, msg := domain.StatusFromError(err, "Download não encontrado.")
		c.JSON(status, gin.H{"error": msg})
		return
	}
	c.JSON(http.StatusOK, task)
}
