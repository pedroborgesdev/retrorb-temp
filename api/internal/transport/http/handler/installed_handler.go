package handler

import (
	"net/http"

	"github.com/gin-gonic/gin"

	"retrorb/api/internal/domain"
	"retrorb/api/internal/ports"
)

type InstalledHandler struct {
	service ports.InstalledLibraryService
}

func NewInstalledHandler(service ports.InstalledLibraryService) *InstalledHandler {
	return &InstalledHandler{service: service}
}

func (h *InstalledHandler) Prepare(c *gin.Context) {
	var req domain.InstallPrepareRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Invalid preparation data."})
		return
	}
	resp, err := h.service.PrepareInstall(c.Request.Context(), req)
	if err != nil {
		status, msg := domain.StatusFromError(err, "Could not prepare the game directory.")
		c.JSON(status, gin.H{"error": msg})
		return
	}
	c.JSON(http.StatusOK, resp)
}

func (h *InstalledHandler) Register(c *gin.Context) {
	var req domain.RegisterInstalledRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Invalid game registration data."})
		return
	}
	manifest, err := h.service.RegisterInstalled(c.Request.Context(), req)
	if err != nil {
		status, msg := domain.StatusFromError(err, "Could not register the installed game.")
		c.JSON(status, gin.H{"error": msg})
		return
	}
	c.JSON(http.StatusOK, manifest)
}

func (h *InstalledHandler) ListInstalled(c *gin.Context) {
	resp, err := h.service.ListInstalled(c.Request.Context())
	if err != nil {
		status, msg := domain.StatusFromError(err, "Could not list installed games.")
		c.JSON(status, gin.H{"error": msg})
		return
	}
	c.JSON(http.StatusOK, resp)
}

func (h *InstalledHandler) GetInstalled(c *gin.Context) {
	code := c.Param("code")
	manifest, err := h.service.GetInstalled(c.Request.Context(), code)
	if err != nil {
		status, msg := domain.StatusFromError(err, "Installed game not found.")
		c.JSON(status, gin.H{"error": msg})
		return
	}
	c.JSON(http.StatusOK, manifest)
}

func (h *InstalledHandler) StartDownload(c *gin.Context) {
	var req domain.RegisterInstalledRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Invalid download request."})
		return
	}
	task, err := h.service.StartDownload(c.Request.Context(), req)
	if err != nil {
		status, msg := domain.StatusFromError(err, "Could not start the download.")
		c.JSON(status, gin.H{"error": msg})
		return
	}
	c.JSON(http.StatusAccepted, task)
}

func (h *InstalledHandler) ListDownloads(c *gin.Context) {
	c.JSON(http.StatusOK, gin.H{"downloads": h.service.ListDownloads()})
}

func (h *InstalledHandler) CancelDownload(c *gin.Context) {
	id := c.Param("id")
	task, err := h.service.CancelDownload(id)
	if err != nil {
		status, msg := domain.StatusFromError(err, "Download not found.")
		c.JSON(status, gin.H{"error": msg})
		return
	}
	c.JSON(http.StatusOK, task)
}

func (h *InstalledHandler) PauseDownload(c *gin.Context) {
	id := c.Param("id")
	task, err := h.service.PauseDownload(id)
	if err != nil {
		status, msg := domain.StatusFromError(err, "Could not pause this download.")
		c.JSON(status, gin.H{"error": msg})
		return
	}
	c.JSON(http.StatusOK, task)
}

func (h *InstalledHandler) ResumeDownload(c *gin.Context) {
	id := c.Param("id")
	task, err := h.service.ResumeDownload(c.Request.Context(), id)
	if err != nil {
		status, msg := domain.StatusFromError(err, "Could not resume this download.")
		c.JSON(status, gin.H{"error": msg})
		return
	}
	c.JSON(http.StatusAccepted, task)
}

func (h *InstalledHandler) RetryDownload(c *gin.Context) {
	id := c.Param("id")
	task, err := h.service.RetryDownload(c.Request.Context(), id)
	if err != nil {
		status, msg := domain.StatusFromError(err, "Could not resume this download.")
		c.JSON(status, gin.H{"error": msg})
		return
	}
	c.JSON(http.StatusAccepted, task)
}

func (h *InstalledHandler) AntivirusStatus(c *gin.Context) {
	c.JSON(http.StatusOK, h.service.AntivirusStatus())
}

func (h *InstalledHandler) Rescan(c *gin.Context) {
	code := c.Param("code")
	manifest, err := h.service.RescanInstalled(c.Request.Context(), code)
	if err != nil {
		status, msg := domain.StatusFromError(err, "Could not verify this game.")
		c.JSON(status, gin.H{"error": msg})
		return
	}
	c.JSON(http.StatusOK, manifest)
}

func (h *InstalledHandler) KeepRisky(c *gin.Context) {
	code := c.Param("code")
	var req struct {
		AcceptRisk bool `json:"accept_risk"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Invalid risk confirmation."})
		return
	}
	manifest, err := h.service.KeepRiskyInstalled(c.Request.Context(), code, req.AcceptRisk)
	if err != nil {
		status, msg := domain.StatusFromError(err, "Could not restore the file.")
		c.JSON(status, gin.H{"error": msg})
		return
	}
	c.JSON(http.StatusOK, manifest)
}

func (h *InstalledHandler) Discard(c *gin.Context) {
	code := c.Param("code")
	if err := h.service.DiscardQuarantinedInstalled(c.Request.Context(), code); err != nil {
		status, msg := domain.StatusFromError(err, "Could not remove the file.")
		c.JSON(status, gin.H{"error": msg})
		return
	}
	c.JSON(http.StatusOK, gin.H{"status": "deleted"})
}

func (h *InstalledHandler) Uninstall(c *gin.Context) {
	code := c.Param("code")
	keepSaves := c.Query("keep_saves") == "true" || c.Query("keep_saves") == "1"
	if err := h.service.UninstallInstalledWithOptions(c.Request.Context(), code, keepSaves); err != nil {
		status, msg := domain.StatusFromError(err, "Could not uninstall the game.")
		c.JSON(status, gin.H{"error": msg})
		return
	}
	c.JSON(http.StatusOK, gin.H{"status": "deleted", "keep_saves": keepSaves})
}

func (h *InstalledHandler) OpenFolder(c *gin.Context) {
	code := c.Param("code")
	folder, err := h.service.OpenInstalledFolder(c.Request.Context(), code)
	if err != nil {
		status, msg := domain.StatusFromError(err, "Could not open file location.")
		c.JSON(status, gin.H{"error": msg})
		return
	}
	c.JSON(http.StatusOK, gin.H{"status": "opened", "path": folder})
}

func (h *InstalledHandler) SaveAccent(c *gin.Context) {
	code := c.Param("code")
	var req struct {
		AccentColor string `json:"accent_color"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Invalid accent color."})
		return
	}
	manifest, err := h.service.SaveInstalledAccent(c.Request.Context(), code, req.AccentColor)
	if err != nil {
		status, msg := domain.StatusFromError(err, "Could not save the game color.")
		c.JSON(status, gin.H{"error": msg})
		return
	}
	c.JSON(http.StatusOK, manifest)
}
