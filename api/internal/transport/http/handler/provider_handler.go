package handler

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"

	"github.com/gin-gonic/gin"

	"retromancy/api/internal/domain"
	"retromancy/api/internal/infrastructure/providers/declarative"
	"retromancy/api/internal/ports"
)

// ProviderHandler handles GET /api/providers and runtime YAML provider management.
type ProviderHandler struct {
	service ports.ProviderService
}

// NewProviderHandler creates a ProviderHandler with an injected ProviderService.
func NewProviderHandler(service ports.ProviderService) *ProviderHandler {
	return &ProviderHandler{service: service}
}

// List returns public discovery metadata for all registered providers in registration order.
func (h *ProviderHandler) List(c *gin.Context) {
	c.JSON(http.StatusOK, h.service.ListProviders(c.Request.Context()))
}

// Import validates and persists a YAML provider manifest and reloads the active provider registry.
func (h *ProviderHandler) Import(c *gin.Context) {
	mgr, ok := h.service.(ports.ProviderManager)
	if !ok {
		c.JSON(http.StatusNotImplemented, gin.H{"error": "Gerenciamento dinâmico de fontes não configurado."})
		return
	}

	filename, rawYAML, errStatus, errMsg := readImportPayload(c)
	if errStatus != 0 {
		c.JSON(errStatus, gin.H{"error": errMsg})
		return
	}

	resp, err := mgr.ImportProvider(c.Request.Context(), filename, rawYAML)
	if err != nil {
		status, msg := domain.StatusFromError(err, "Não foi possível importar o arquivo YAML.")
		c.JSON(status, gin.H{"error": msg})
		return
	}
	c.JSON(http.StatusCreated, resp)
}

// Delete removes a YAML provider manifest by ID and reloads active registries.
func (h *ProviderHandler) Delete(c *gin.Context) {
	mgr, ok := h.service.(ports.ProviderManager)
	if !ok {
		c.JSON(http.StatusNotImplemented, gin.H{"error": "Gerenciamento dinâmico de fontes não configurado."})
		return
	}

	resp, err := mgr.DeleteProvider(c.Request.Context(), c.Param("id"))
	if err != nil {
		status, msg := domain.StatusFromError(err, "Não foi possível remover a fonte.")
		c.JSON(status, gin.H{"error": msg})
		return
	}
	c.JSON(http.StatusOK, resp)
}

// Reload rescans the configured YAML import directory and updates active providers.
func (h *ProviderHandler) Reload(c *gin.Context) {
	mgr, ok := h.service.(ports.ProviderManager)
	if !ok {
		c.JSON(http.StatusNotImplemented, gin.H{"error": "Gerenciamento dinâmico de fontes não configurado."})
		return
	}

	resp, err := mgr.ReloadProviders(c.Request.Context())
	if err != nil {
		status, msg := domain.StatusFromError(err, "Não foi possível recarregar a pasta de fontes.")
		c.JSON(status, gin.H{"error": msg})
		return
	}
	c.JSON(http.StatusOK, resp)
}

type providerImportJSONRequest struct {
	Filename string `json:"filename"`
	YAML     string `json:"yaml"`
}

func readImportPayload(c *gin.Context) (filename string, raw []byte, errStatus int, errMsg string) {
	contentType := strings.ToLower(c.ContentType())

	if strings.HasPrefix(contentType, "multipart/form-data") {
		header, err := c.FormFile("file")
		if err != nil {
			return "", nil, http.StatusBadRequest, "Envie um arquivo .yaml no campo 'file'."
		}
		if header.Size > declarative.MaxManifestBytes {
			return "", nil, http.StatusRequestEntityTooLarge, fmt.Sprintf("O arquivo YAML excede o limite de %d bytes.", declarative.MaxManifestBytes)
		}
		f, err := header.Open()
		if err != nil {
			return "", nil, http.StatusBadRequest, "Não foi possível ler o arquivo enviado."
		}
		defer f.Close()

		data, err := io.ReadAll(io.LimitReader(f, declarative.MaxManifestBytes+1))
		if err != nil {
			return "", nil, http.StatusBadRequest, "Não foi possível ler o arquivo enviado."
		}
		if len(data) > declarative.MaxManifestBytes {
			return "", nil, http.StatusRequestEntityTooLarge, fmt.Sprintf("O arquivo YAML excede o limite de %d bytes.", declarative.MaxManifestBytes)
		}
		return header.Filename, data, 0, ""
	}

	body, err := io.ReadAll(io.LimitReader(c.Request.Body, declarative.MaxManifestBytes+1))
	if err != nil {
		return "", nil, http.StatusBadRequest, "Não foi possível ler o corpo da requisição."
	}
	if len(body) > declarative.MaxManifestBytes {
		return "", nil, http.StatusRequestEntityTooLarge, fmt.Sprintf("O conteúdo YAML excede o limite de %d bytes.", declarative.MaxManifestBytes)
	}

	if strings.Contains(contentType, "application/json") {
		var payload providerImportJSONRequest
		if err := json.Unmarshal(body, &payload); err != nil {
			return "", nil, http.StatusBadRequest, "JSON inválido para importação de fonte."
		}
		return payload.Filename, []byte(payload.YAML), 0, ""
	}

	return c.Query("filename"), body, 0, ""
}
