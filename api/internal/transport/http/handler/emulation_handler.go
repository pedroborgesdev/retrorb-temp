package handler

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/gin-gonic/gin"

	"retrorb/api/internal/domain"
	"retrorb/api/internal/ports"
)

// EmulationHandler exposes HTTP & SSE endpoints for RetroArch runtime, cores, firmware, saves migration, and execution.
type EmulationHandler struct {
	service ports.EmulationService
}

func NewEmulationHandler(service ports.EmulationService) *EmulationHandler {
	return &EmulationHandler{service: service}
}

func (h *EmulationHandler) Storage(c *gin.Context) {
	res, err := h.service.StorageSummary(c.Request.Context())
	if err != nil {
		status, msg := domain.StatusFromError(err, "Could not calculate emulation storage.")
		c.JSON(status, gin.H{"error": msg})
		return
	}
	c.JSON(http.StatusOK, res)
}

func (h *EmulationHandler) ListRuntimes(c *gin.Context) {
	res, err := h.service.ListRuntimes(c.Request.Context())
	if err != nil {
		status, msg := domain.StatusFromError(err, "Could not query RetroArch runtime.")
		c.JSON(status, gin.H{"error": msg})
		return
	}
	c.JSON(http.StatusOK, res)
}

func (h *EmulationHandler) InstallRuntime(c *gin.Context) {
	var req domain.InstallRuntimeRequest
	if c.Request.ContentLength > 0 {
		if err := c.ShouldBindJSON(&req); err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": "Invalid parameters for RetroArch installation."})
			return
		}
	}
	res, err := h.service.InstallRuntime(c.Request.Context(), req)
	if err != nil {
		status, msg := domain.StatusFromError(err, "Could not install RetroArch.")
		c.JSON(status, gin.H{"error": msg})
		return
	}
	c.JSON(http.StatusOK, res)
}

func (h *EmulationHandler) SetPreferredRuntime(c *gin.Context) {
	var req struct {
		InstallKey string `json:"install_key"`
	}
	if err := c.ShouldBindJSON(&req); err != nil || req.InstallKey == "" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Specify the preferred RetroArch version."})
		return
	}
	res, err := h.service.SetPreferredRuntime(c.Request.Context(), req.InstallKey)
	if err != nil {
		status, msg := domain.StatusFromError(err, "Could not set the preferred RetroArch version.")
		c.JSON(status, gin.H{"error": msg})
		return
	}
	c.JSON(http.StatusOK, res)
}

func (h *EmulationHandler) UninstallRuntime(c *gin.Context) {
	versionKey := c.Param("version")
	if err := h.service.UninstallRuntime(c.Request.Context(), versionKey); err != nil {
		status, msg := domain.StatusFromError(err, "Could not remove RetroArch version.")
		c.JSON(status, gin.H{"error": msg})
		return
	}
	c.JSON(http.StatusOK, gin.H{"status": "deleted"})
}

func (h *EmulationHandler) ListCores(c *gin.Context) {
	refresh := c.Query("refresh") == "true" || c.Query("refresh") == "1"
	res, err := h.service.ListCores(c.Request.Context(), refresh)
	if err != nil {
		status, msg := domain.StatusFromError(err, "Could not list emulation cores.")
		c.JSON(status, gin.H{"error": msg})
		return
	}
	c.JSON(http.StatusOK, res)
}

func (h *EmulationHandler) ListCoreVersions(c *gin.Context) {
	coreID := c.Param("id")
	refresh := c.Query("refresh") == "true" || c.Query("refresh") == "1"
	res, err := h.service.ListCoreVersions(c.Request.Context(), coreID, refresh)
	if err != nil {
		status, msg := domain.StatusFromError(err, "Could not query versions for this core.")
		c.JSON(status, gin.H{"error": msg})
		return
	}
	c.JSON(http.StatusOK, res)
}

func (h *EmulationHandler) InstallCore(c *gin.Context) {
	coreID := c.Param("id")
	var req domain.InstallCoreRequest
	if c.Request.ContentLength > 0 {
		if err := c.ShouldBindJSON(&req); err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": "Invalid parameters for core installation."})
			return
		}
	}
	res, err := h.service.InstallCore(c.Request.Context(), coreID, req)
	if err != nil {
		status, msg := domain.StatusFromError(err, "Could not install the core.")
		c.JSON(status, gin.H{"error": msg})
		return
	}
	c.JSON(http.StatusOK, res)
}

func (h *EmulationHandler) SetPreferredCore(c *gin.Context) {
	coreID := c.Param("id")
	var req struct {
		InstallKey string `json:"install_key"`
	}
	if err := c.ShouldBindJSON(&req); err != nil || req.InstallKey == "" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Specify the preferred core version."})
		return
	}
	res, err := h.service.SetPreferredCoreVersion(c.Request.Context(), coreID, req.InstallKey)
	if err != nil {
		status, msg := domain.StatusFromError(err, "Could not update the preferred core version.")
		c.JSON(status, gin.H{"error": msg})
		return
	}
	c.JSON(http.StatusOK, res)
}

func (h *EmulationHandler) ImportCore(c *gin.Context) {
	coreID := c.Param("id")
	fileHeader, err := c.FormFile("file")
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Upload the core binary or .zip file."})
		return
	}
	f, err := fileHeader.Open()
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Could not open the uploaded file."})
		return
	}
	defer f.Close()

	res, err := h.service.ImportCoreBinary(c.Request.Context(), coreID, fileHeader.Filename, f)
	if err != nil {
		status, msg := domain.StatusFromError(err, "Could not manually import the core.")
		c.JSON(status, gin.H{"error": msg})
		return
	}
	c.JSON(http.StatusOK, res)
}

func (h *EmulationHandler) UninstallCoreVersion(c *gin.Context) {
	coreID := c.Param("id")
	versionKey := c.Param("version")
	if err := h.service.UninstallCoreVersion(c.Request.Context(), coreID, versionKey); err != nil {
		status, msg := domain.StatusFromError(err, "Could not uninstall this core version.")
		c.JSON(status, gin.H{"error": msg})
		return
	}
	c.JSON(http.StatusOK, gin.H{"status": "deleted"})
}

func (h *EmulationHandler) CheckUpdates(c *gin.Context) {
	res, err := h.service.CheckUpdates(c.Request.Context())
	if err != nil {
		status, msg := domain.StatusFromError(err, "Could not check for updates.")
		c.JSON(status, gin.H{"error": msg})
		return
	}
	c.JSON(http.StatusOK, res)
}

func (h *EmulationHandler) InstallUpdates(c *gin.Context) {
	var req domain.UpdateInstallRequest
	if c.Request.ContentLength > 0 {
		if err := c.ShouldBindJSON(&req); err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": "Invalid parameters for update."})
			return
		}
	}
	res, err := h.service.InstallUpdates(c.Request.Context(), req)
	if err != nil {
		status, msg := domain.StatusFromError(err, "Could not install updates.")
		c.JSON(status, gin.H{"error": msg})
		return
	}
	c.JSON(http.StatusOK, res)
}

func (h *EmulationHandler) ListFirmware(c *gin.Context) {
	res, err := h.service.ListFirmware(c.Request.Context())
	if err != nil {
		status, msg := domain.StatusFromError(err, "Could not list BIOS and firmware files.")
		c.JSON(status, gin.H{"error": msg})
		return
	}
	c.JSON(http.StatusOK, res)
}

func (h *EmulationHandler) ImportFirmware(c *gin.Context) {
	fileHeader, err := c.FormFile("file")
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Select a BIOS or firmware file."})
		return
	}
	f, err := fileHeader.Open()
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Could not open the uploaded file."})
		return
	}
	defer f.Close()

	targetPath := strings.TrimSpace(c.PostForm("target_path"))
	res, err := h.service.ImportFirmware(c.Request.Context(), fileHeader.Filename, targetPath, f)
	if err != nil {
		status, msg := domain.StatusFromError(err, "Could not import the firmware file.")
		c.JSON(status, gin.H{"error": msg})
		return
	}
	c.JSON(http.StatusOK, res)
}

func (h *EmulationHandler) DeleteFirmware(c *gin.Context) {
	filename := strings.TrimLeft(c.Param("filename"), "/")
	if err := h.service.DeleteFirmware(c.Request.Context(), filename); err != nil {
		status, msg := domain.StatusFromError(err, "Could not remove this firmware.")
		c.JSON(status, gin.H{"error": msg})
		return
	}
	c.JSON(http.StatusOK, gin.H{"status": "deleted"})
}

func (h *EmulationHandler) ListSupportBundles(c *gin.Context) {
	res, err := h.service.ListSupportBundles(c.Request.Context())
	if err != nil {
		status, msg := domain.StatusFromError(err, "Could not list support bundles.")
		c.JSON(status, gin.H{"error": msg})
		return
	}
	c.JSON(http.StatusOK, res)
}

func (h *EmulationHandler) InstallSupportBundle(c *gin.Context) {
	bundleID := c.Param("id")
	res, err := h.service.InstallSupportBundle(c.Request.Context(), bundleID)
	if err != nil {
		status, msg := domain.StatusFromError(err, "Could not install this support bundle.")
		c.JSON(status, gin.H{"error": msg})
		return
	}
	c.JSON(http.StatusOK, res)
}

func (h *EmulationHandler) GetGameProfiles(c *gin.Context) {
	code := c.Param("id")
	res, err := h.service.GetGameProfiles(c.Request.Context(), code)
	if err != nil {
		status, msg := domain.StatusFromError(err, "Could not load emulation profiles for this game.")
		c.JSON(status, gin.H{"error": msg})
		return
	}
	c.JSON(http.StatusOK, res)
}

func (h *EmulationHandler) SwitchGameProfile(c *gin.Context) {
	code := c.Param("id")
	var req domain.SwitchGameProfileRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Invalid data to switch emulator version."})
		return
	}
	res, err := h.service.SwitchGameProfile(c.Request.Context(), code, req)
	if err != nil {
		status, msg := domain.StatusFromError(err, "Could not change emulation profile.")
		c.JSON(status, gin.H{"error": msg})
		return
	}
	if res.Status == "conflict" {
		c.JSON(http.StatusConflict, res)
		return
	}
	c.JSON(http.StatusOK, res)
}

func (h *EmulationHandler) LaunchGame(c *gin.Context) {
	code := c.Param("id")
	var req domain.LaunchGameRequest
	if c.Request.Body != nil {
		if err := c.ShouldBindJSON(&req); err != nil && !errors.Is(err, io.EOF) {
			c.JSON(http.StatusBadRequest, gin.H{"error": "Invalid data to launch game."})
			return
		}
	}
	res, err := h.service.LaunchGameWithOptions(c.Request.Context(), code, req)
	if err != nil {
		status, msg := domain.StatusFromError(err, "Could not launch the game in RetroArch.")
		c.JSON(status, gin.H{
			"error":            msg,
			"missing_firmware": res.MissingFirmware,
			"status":           res,
		})
		return
	}
	if res.State == "preparing" || res.State == "downloading" {
		c.JSON(http.StatusAccepted, res)
		return
	}
	c.JSON(http.StatusOK, res)
}

func (h *EmulationHandler) StopGame(c *gin.Context) {
	code := c.Param("id")
	force := c.Query("force") == "true" || c.Query("force") == "1"
	if !force && c.Request.ContentLength > 0 {
		var req struct {
			Force bool `json:"force"`
		}
		if err := c.ShouldBindJSON(&req); err == nil {
			force = req.Force
		}
	}
	res, err := h.service.StopGame(c.Request.Context(), code, force)
	if err != nil {
		status, msg := domain.StatusFromError(err, "Could not stop the game session.")
		c.JSON(status, gin.H{"error": msg})
		return
	}
	c.JSON(http.StatusOK, res)
}

func (h *EmulationHandler) GameStatus(c *gin.Context) {
	code := c.Param("id")
	c.JSON(http.StatusOK, h.service.GameStatus(code))
}

func (h *EmulationHandler) Events(c *gin.Context) {
	ch, cancel := h.service.SubscribeEvents(c.Request.Context())
	defer cancel()

	c.Writer.Header().Set("Content-Type", "text/event-stream; charset=utf-8")
	c.Writer.Header().Set("Cache-Control", "no-cache")
	c.Writer.Header().Set("Connection", "keep-alive")
	c.Writer.Header().Set("X-Accel-Buffering", "no")

	keepalive := time.NewTicker(15 * time.Second)
	defer keepalive.Stop()

	c.Stream(func(w io.Writer) bool {
		select {
		case <-c.Request.Context().Done():
			return false
		case <-keepalive.C:
			_, _ = w.Write([]byte(": keepalive\n\n"))
			c.Writer.Flush()
			return true
		case evt, ok := <-ch:
			if !ok {
				return false
			}
			encoded, err := json.Marshal(evt)
			if err != nil {
				return true
			}
			_, _ = w.Write([]byte("event: " + evt.Type + "\ndata: "))
			_, _ = w.Write(encoded)
			_, _ = w.Write([]byte("\n\n"))
			c.Writer.Flush()
			return true
		}
	})
}
