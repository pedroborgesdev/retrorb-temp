package handler

import (
	"encoding/json"
	"io"
	"net/http"
	"time"

	"github.com/gin-gonic/gin"

	"retromancy/api/internal/domain"
	"retromancy/api/internal/ports"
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
		status, msg := domain.StatusFromError(err, "Não foi possível calcular o armazenamento de emulação.")
		c.JSON(status, gin.H{"error": msg})
		return
	}
	c.JSON(http.StatusOK, res)
}

func (h *EmulationHandler) ListRuntimes(c *gin.Context) {
	res, err := h.service.ListRuntimes(c.Request.Context())
	if err != nil {
		status, msg := domain.StatusFromError(err, "Não foi possível consultar o runtime do RetroArch.")
		c.JSON(status, gin.H{"error": msg})
		return
	}
	c.JSON(http.StatusOK, res)
}

func (h *EmulationHandler) InstallRuntime(c *gin.Context) {
	var req domain.InstallRuntimeRequest
	if c.Request.ContentLength > 0 {
		if err := c.ShouldBindJSON(&req); err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": "Parâmetros inválidos para instalação do RetroArch."})
			return
		}
	}
	res, err := h.service.InstallRuntime(c.Request.Context(), req)
	if err != nil {
		status, msg := domain.StatusFromError(err, "Não foi possível instalar o RetroArch.")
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
		c.JSON(http.StatusBadRequest, gin.H{"error": "Informe a versão preferencial do RetroArch."})
		return
	}
	res, err := h.service.SetPreferredRuntime(c.Request.Context(), req.InstallKey)
	if err != nil {
		status, msg := domain.StatusFromError(err, "Não foi possível definir a versão preferencial do RetroArch.")
		c.JSON(status, gin.H{"error": msg})
		return
	}
	c.JSON(http.StatusOK, res)
}

func (h *EmulationHandler) UninstallRuntime(c *gin.Context) {
	versionKey := c.Param("version")
	if err := h.service.UninstallRuntime(c.Request.Context(), versionKey); err != nil {
		status, msg := domain.StatusFromError(err, "Não foi possível remover a versão do RetroArch.")
		c.JSON(status, gin.H{"error": msg})
		return
	}
	c.JSON(http.StatusOK, gin.H{"status": "deleted"})
}

func (h *EmulationHandler) ListCores(c *gin.Context) {
	refresh := c.Query("refresh") == "true" || c.Query("refresh") == "1"
	res, err := h.service.ListCores(c.Request.Context(), refresh)
	if err != nil {
		status, msg := domain.StatusFromError(err, "Não foi possível listar os cores de emulação.")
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
		status, msg := domain.StatusFromError(err, "Não foi possível consultar as versões deste core.")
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
			c.JSON(http.StatusBadRequest, gin.H{"error": "Parâmetros inválidos para instalação do core."})
			return
		}
	}
	res, err := h.service.InstallCore(c.Request.Context(), coreID, req)
	if err != nil {
		status, msg := domain.StatusFromError(err, "Não foi possível instalar o core.")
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
		c.JSON(http.StatusBadRequest, gin.H{"error": "Informe a versão preferencial do core."})
		return
	}
	res, err := h.service.SetPreferredCoreVersion(c.Request.Context(), coreID, req.InstallKey)
	if err != nil {
		status, msg := domain.StatusFromError(err, "Não foi possível atualizar a versão preferencial do core.")
		c.JSON(status, gin.H{"error": msg})
		return
	}
	c.JSON(http.StatusOK, res)
}

func (h *EmulationHandler) ImportCore(c *gin.Context) {
	coreID := c.Param("id")
	fileHeader, err := c.FormFile("file")
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Envie o arquivo binário ou .zip do core."})
		return
	}
	f, err := fileHeader.Open()
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Não foi possível abrir o arquivo enviado."})
		return
	}
	defer f.Close()

	res, err := h.service.ImportCoreBinary(c.Request.Context(), coreID, fileHeader.Filename, f)
	if err != nil {
		status, msg := domain.StatusFromError(err, "Não foi possível importar o core manualmente.")
		c.JSON(status, gin.H{"error": msg})
		return
	}
	c.JSON(http.StatusOK, res)
}

func (h *EmulationHandler) UninstallCoreVersion(c *gin.Context) {
	coreID := c.Param("id")
	versionKey := c.Param("version")
	if err := h.service.UninstallCoreVersion(c.Request.Context(), coreID, versionKey); err != nil {
		status, msg := domain.StatusFromError(err, "Não foi possível desinstalar esta versão do core.")
		c.JSON(status, gin.H{"error": msg})
		return
	}
	c.JSON(http.StatusOK, gin.H{"status": "deleted"})
}

func (h *EmulationHandler) CheckUpdates(c *gin.Context) {
	res, err := h.service.CheckUpdates(c.Request.Context())
	if err != nil {
		status, msg := domain.StatusFromError(err, "Não foi possível verificar atualizações.")
		c.JSON(status, gin.H{"error": msg})
		return
	}
	c.JSON(http.StatusOK, res)
}

func (h *EmulationHandler) InstallUpdates(c *gin.Context) {
	var req domain.UpdateInstallRequest
	if c.Request.ContentLength > 0 {
		if err := c.ShouldBindJSON(&req); err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": "Parâmetros inválidos para atualização."})
			return
		}
	}
	res, err := h.service.InstallUpdates(c.Request.Context(), req)
	if err != nil {
		status, msg := domain.StatusFromError(err, "Não foi possível instalar atualizações.")
		c.JSON(status, gin.H{"error": msg})
		return
	}
	c.JSON(http.StatusOK, res)
}

func (h *EmulationHandler) ListFirmware(c *gin.Context) {
	res, err := h.service.ListFirmware(c.Request.Context())
	if err != nil {
		status, msg := domain.StatusFromError(err, "Não foi possível listar arquivos de BIOS e firmware.")
		c.JSON(status, gin.H{"error": msg})
		return
	}
	c.JSON(http.StatusOK, res)
}

func (h *EmulationHandler) ImportFirmware(c *gin.Context) {
	fileHeader, err := c.FormFile("file")
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Selecione um arquivo de BIOS ou firmware."})
		return
	}
	f, err := fileHeader.Open()
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Não foi possível abrir o arquivo enviado."})
		return
	}
	defer f.Close()

	res, err := h.service.ImportFirmware(c.Request.Context(), fileHeader.Filename, f)
	if err != nil {
		status, msg := domain.StatusFromError(err, "Não foi possível importar o arquivo de firmware.")
		c.JSON(status, gin.H{"error": msg})
		return
	}
	c.JSON(http.StatusOK, res)
}

func (h *EmulationHandler) DeleteFirmware(c *gin.Context) {
	filename := c.Param("filename")
	if err := h.service.DeleteFirmware(c.Request.Context(), filename); err != nil {
		status, msg := domain.StatusFromError(err, "Não foi possível remover este firmware.")
		c.JSON(status, gin.H{"error": msg})
		return
	}
	c.JSON(http.StatusOK, gin.H{"status": "deleted"})
}

func (h *EmulationHandler) GetGameProfiles(c *gin.Context) {
	code := c.Param("id")
	res, err := h.service.GetGameProfiles(c.Request.Context(), code)
	if err != nil {
		status, msg := domain.StatusFromError(err, "Não foi possível carregar perfis de emulação deste jogo.")
		c.JSON(status, gin.H{"error": msg})
		return
	}
	c.JSON(http.StatusOK, res)
}

func (h *EmulationHandler) SwitchGameProfile(c *gin.Context) {
	code := c.Param("id")
	var req domain.SwitchGameProfileRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Dados inválidos para alterar a versão do emulador."})
		return
	}
	res, err := h.service.SwitchGameProfile(c.Request.Context(), code, req)
	if err != nil {
		status, msg := domain.StatusFromError(err, "Não foi possível alterar o perfil de emulação.")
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
	res, err := h.service.LaunchGame(c.Request.Context(), code)
	if err != nil {
		status, msg := domain.StatusFromError(err, "Não foi possível iniciar o jogo no RetroArch.")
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
		status, msg := domain.StatusFromError(err, "Não foi possível encerrar a execução do jogo.")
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
