package handler

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"

	"github.com/gin-gonic/gin"

	"retrorb/api/internal/domain"
	"retrorb/api/internal/infrastructure/providers/declarative"
	"retrorb/api/internal/ports"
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
		c.JSON(http.StatusNotImplemented, gin.H{"error": "Dynamic source management is not configured."})
		return
	}

	filename, rawYAML, errStatus, errMsg := readImportPayload(c)
	if errStatus != 0 {
		c.JSON(errStatus, gin.H{"error": errMsg})
		return
	}

	resp, err := mgr.ImportProvider(c.Request.Context(), filename, rawYAML)
	if err != nil {
		status, msg := domain.StatusFromError(err, "Could not import the YAML file.")
		c.JSON(status, gin.H{"error": msg})
		return
	}
	c.JSON(http.StatusCreated, resp)
}

// Delete removes a YAML provider manifest by ID and reloads active registries.
func (h *ProviderHandler) Delete(c *gin.Context) {
	mgr, ok := h.service.(ports.ProviderManager)
	if !ok {
		c.JSON(http.StatusNotImplemented, gin.H{"error": "Dynamic source management is not configured."})
		return
	}

	resp, err := mgr.DeleteProvider(c.Request.Context(), c.Param("id"))
	if err != nil {
		status, msg := domain.StatusFromError(err, "Could not remove the source.")
		c.JSON(status, gin.H{"error": msg})
		return
	}
	c.JSON(http.StatusOK, resp)
}

// Reload rescans the configured YAML import directory and updates active providers.
func (h *ProviderHandler) Reload(c *gin.Context) {
	mgr, ok := h.service.(ports.ProviderManager)
	if !ok {
		c.JSON(http.StatusNotImplemented, gin.H{"error": "Dynamic source management is not configured."})
		return
	}

	resp, err := mgr.ReloadProviders(c.Request.Context())
	if err != nil {
		status, msg := domain.StatusFromError(err, "Could not reload the sources directory.")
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
			return "", nil, http.StatusBadRequest, "Upload a .yaml file in the 'file' field."
		}
		if header.Size > declarative.MaxManifestBytes {
			return "", nil, http.StatusRequestEntityTooLarge, fmt.Sprintf("YAML file exceeds the %d-byte limit.", declarative.MaxManifestBytes)
		}
		f, err := header.Open()
		if err != nil {
			return "", nil, http.StatusBadRequest, "Could not read the uploaded file."
		}
		defer f.Close()

		data, err := io.ReadAll(io.LimitReader(f, declarative.MaxManifestBytes+1))
		if err != nil {
			return "", nil, http.StatusBadRequest, "Could not read the uploaded file."
		}
		if len(data) > declarative.MaxManifestBytes {
			return "", nil, http.StatusRequestEntityTooLarge, fmt.Sprintf("YAML file exceeds the %d-byte limit.", declarative.MaxManifestBytes)
		}
		return header.Filename, data, 0, ""
	}

	body, err := io.ReadAll(io.LimitReader(c.Request.Body, declarative.MaxManifestBytes+1))
	if err != nil {
		return "", nil, http.StatusBadRequest, "Could not read the request body."
	}
	if len(body) > declarative.MaxManifestBytes {
		return "", nil, http.StatusRequestEntityTooLarge, fmt.Sprintf("YAML content exceeds the %d-byte limit.", declarative.MaxManifestBytes)
	}

	if strings.Contains(contentType, "application/json") {
		var payload providerImportJSONRequest
		if err := json.Unmarshal(body, &payload); err != nil {
			return "", nil, http.StatusBadRequest, "Invalid JSON for source import."
		}
		return payload.Filename, []byte(payload.YAML), 0, ""
	}

	return c.Query("filename"), body, 0, ""
}
