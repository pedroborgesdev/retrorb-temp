package handler

import (
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"strconv"
	"strings"
	"sync"

	"github.com/gin-gonic/gin"

	"retromancy/api/internal/domain"
	"retromancy/api/internal/ports"
)

const (
	maxImageBatchRequestBytes = 64 << 10
	maxImageBatchItems        = 24
)

// ImageHandler handles GET /api/image?url=... for safe cover image fetching.
type ImageHandler struct {
	service ports.ImageProxyService
	logger  *slog.Logger
}

// NewImageHandler creates an ImageHandler with an injected ImageProxyService.
func NewImageHandler(service ports.ImageProxyService, logger *slog.Logger) *ImageHandler {
	return &ImageHandler{service: service, logger: logger}
}

// Get validates url and streams image bytes with restrictive headers.
func (h *ImageHandler) Get(c *gin.Context) {
	targetURL := strings.TrimSpace(c.Query("url"))
	if targetURL == "" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Informe a URL da imagem."})
		return
	}

	var opts ports.ImageFetchOptions
	if rawW := strings.TrimSpace(c.Query("w")); rawW != "" {
		if parsed, err := strconv.Atoi(rawW); err == nil && parsed > 0 {
			opts.Width = parsed
		}
	}
	if rawQ := strings.TrimSpace(c.Query("q")); rawQ != "" {
		if parsed, err := strconv.Atoi(rawQ); err == nil && parsed > 0 && parsed <= 95 {
			opts.Quality = parsed
		}
	}

	body, contentType, err := h.service.FetchImageWithOptions(c.Request.Context(), targetURL, opts)
	if err != nil {
		status, msg := domain.StatusFromError(err, "Não foi possível carregar a imagem.")
		if status >= 500 && h.logger != nil {
			h.logger.Error("image proxy failed", "error", err)
		}
		c.JSON(status, gin.H{"error": msg})
		return
	}
	defer body.Close()

	c.Header("Content-Type", contentType)
	if opts.Width > 0 {
		c.Header("Cache-Control", "public, max-age=2592000, immutable")
	} else {
		c.Header("Cache-Control", "private, max-age=3600")
	}
	c.Header("X-Content-Type-Options", "nosniff")
	c.Status(http.StatusOK)

	buf := make([]byte, 32*1024)
	_, _ = io.CopyBuffer(c.Writer, body, buf)
}

// Batch handles POST /api/images/batch and streams resized/cached images as NDJSON lines.
func (h *ImageHandler) Batch(c *gin.Context) {
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, maxImageBatchRequestBytes)
	var req struct {
		Items []ports.ImageBatchItem `json:"items"`
	}
	if err := json.NewDecoder(c.Request.Body).Decode(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Payload de lote de imagens inválido."})
		return
	}
	if len(req.Items) == 0 || len(req.Items) > maxImageBatchItems {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Informe entre 1 e 24 imagens no lote."})
		return
	}

	c.Header("Content-Type", "application/x-ndjson; charset=utf-8")
	c.Header("Cache-Control", "no-store")
	c.Header("X-Content-Type-Options", "nosniff")
	c.Header("X-Accel-Buffering", "no")
	c.Status(http.StatusOK)

	var writeMu sync.Mutex
	err := h.service.FetchImageBatch(c.Request.Context(), req.Items, func(res ports.ImageBatchResult) {
		encoded, marshalErr := json.Marshal(res)
		if marshalErr != nil {
			return
		}
		writeMu.Lock()
		_, _ = c.Writer.Write(encoded)
		_, _ = c.Writer.Write([]byte{'\n'})
		c.Writer.Flush()
		writeMu.Unlock()
	})
	if err != nil && h.logger != nil && c.Request.Context().Err() == nil {
		h.logger.Warn("image batch stream finished with error", "error", err)
	}
}
