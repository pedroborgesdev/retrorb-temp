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

// PauseDownload pauses an active backend-managed download while keeping partial files for resume.
func (h *InstalledHandler) PauseDownload(c *gin.Context) {
	id := c.Param("id")
	task, err := h.service.PauseDownload(id)
	if err != nil {
		status, msg := domain.StatusFromError(err, "Não foi possível pausar este download.")
		c.JSON(status, gin.H{"error": msg})
		return
	}
	c.JSON(http.StatusOK, task)
}

// ResumeDownload resumes a paused or failed backend-managed download task.
func (h *InstalledHandler) ResumeDownload(c *gin.Context) {
	id := c.Param("id")
	task, err := h.service.ResumeDownload(c.Request.Context(), id)
	if err != nil {
		status, msg := domain.StatusFromError(err, "Não foi possível retomar este download.")
		c.JSON(status, gin.H{"error": msg})
		return
	}
	c.JSON(http.StatusAccepted, task)
}

// RetryDownload resumes or retries a failed backend-managed download task.
func (h *InstalledHandler) RetryDownload(c *gin.Context) {
	id := c.Param("id")
	task, err := h.service.RetryDownload(c.Request.Context(), id)
	if err != nil {
		status, msg := domain.StatusFromError(err, "Não foi possível retomar este download.")
		c.JSON(status, gin.H{"error": msg})
		return
	}
	c.JSON(http.StatusAccepted, task)
}

// AntivirusStatus returns the local antivirus engine metadata and quarantine directory status.
func (h *InstalledHandler) AntivirusStatus(c *gin.Context) {
	c.JSON(http.StatusOK, h.service.AntivirusStatus())
}

// Rescan triggers a manual antivirus verification on an installed game's primary file.
func (h *InstalledHandler) Rescan(c *gin.Context) {
	code := c.Param("code")
	manifest, err := h.service.RescanInstalled(c.Request.Context(), code)
	if err != nil {
		status, msg := domain.StatusFromError(err, "Não foi possível verificar este jogo.")
		c.JSON(status, gin.H{"error": msg})
		return
	}
	c.JSON(http.StatusOK, manifest)
}

// KeepRisky restores a quarantined file to its ROMS folder after the user explicitly accepts responsibility.
func (h *InstalledHandler) KeepRisky(c *gin.Context) {
	code := c.Param("code")
	var req struct {
		AcceptRisk bool `json:"accept_risk"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Confirmação de responsabilidade inválida."})
		return
	}
	manifest, err := h.service.KeepRiskyInstalled(c.Request.Context(), code, req.AcceptRisk)
	if err != nil {
		status, msg := domain.StatusFromError(err, "Não foi possível restaurar o arquivo.")
		c.JSON(status, gin.H{"error": msg})
		return
	}
	c.JSON(http.StatusOK, manifest)
}

// Discard removes a quarantined/risky game and cleans up its ROMS/<Console>/<Code>/ directory.
func (h *InstalledHandler) Discard(c *gin.Context) {
	code := c.Param("code")
	if err := h.service.DiscardQuarantinedInstalled(c.Request.Context(), code); err != nil {
		status, msg := domain.StatusFromError(err, "Não foi possível remover o arquivo.")
		c.JSON(status, gin.H{"error": msg})
		return
	}
	c.JSON(http.StatusOK, gin.H{"status": "deleted"})
}

// Uninstall permanently removes an installed game's directory and cleans up empty console directories.
func (h *InstalledHandler) Uninstall(c *gin.Context) {
	code := c.Param("code")
	keepSaves := c.Query("keep_saves") == "true" || c.Query("keep_saves") == "1"
	if err := h.service.UninstallInstalledWithOptions(c.Request.Context(), code, keepSaves); err != nil {
		status, msg := domain.StatusFromError(err, "Não foi possível desinstalar o jogo.")
		c.JSON(status, gin.H{"error": msg})
		return
	}
	c.JSON(http.StatusOK, gin.H{"status": "deleted", "keep_saves": keepSaves})
}

// OpenFolder opens the installed game's folder in the host operating system's file manager.
func (h *InstalledHandler) OpenFolder(c *gin.Context) {
	code := c.Param("code")
	folder, err := h.service.OpenInstalledFolder(c.Request.Context(), code)
	if err != nil {
		status, msg := domain.StatusFromError(err, "Não foi possível abrir o local do arquivo.")
		c.JSON(status, gin.H{"error": msg})
		return
	}
	c.JSON(http.StatusOK, gin.H{"status": "opened", "path": folder})
}

// SaveAccent persists a validated dominant accent hex color (#rrggbb) in the installed game's retrorb.json.
func (h *InstalledHandler) SaveAccent(c *gin.Context) {
	code := c.Param("code")
	var req struct {
		AccentColor string `json:"accent_color"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Cor de destaque inválida."})
		return
	}
	manifest, err := h.service.SaveInstalledAccent(c.Request.Context(), code, req.AccentColor)
	if err != nil {
		status, msg := domain.StatusFromError(err, "Não foi possível salvar a cor do jogo.")
		c.JSON(status, gin.H{"error": msg})
		return
	}
	c.JSON(http.StatusOK, manifest)
}
