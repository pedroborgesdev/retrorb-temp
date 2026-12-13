package handler

import (
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"strconv"

	"github.com/gin-gonic/gin"

	"retrorb/api/internal/domain"
	"retrorb/api/internal/ports"
)

// SearchHandler handles GET /api/search.
type SearchHandler struct {
	service ports.SearchService
	logger  *slog.Logger
}

// NewSearchHandler creates a SearchHandler with an injected SearchService.
func NewSearchHandler(service ports.SearchService, logger *slog.Logger) *SearchHandler {
	return &SearchHandler{service: service, logger: logger}
}

// Search queries global or console-filtered game catalogs.
func (h *SearchHandler) Search(c *gin.Context) {
	page := 1
	if rawPage, hasPage := c.GetQuery("page"); hasPage {
		parsed, err := strconv.Atoi(rawPage)
		if err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": "Invalid page."})
			return
		}
		page = parsed
	}

	var source *string
	if rawSource, hasSource := c.GetQuery("source"); hasSource {
		source = &rawSource
	}

	req := domain.ConsoleQuery{
		Query:       c.Query("q"),
		ConsoleName: c.Query("console"),
		Source:      source,
		Page:        page,
		Refresh:     c.Query("refresh") == "1" || c.Query("refresh") == "true",
	}

	result, err := h.service.Search(c.Request.Context(), req)
	if err != nil {
		status, msg := domain.StatusFromError(err, "Could not complete search.")
		if status >= 500 && h.logger != nil {
			h.logger.Error("search failed", "error", err)
		}
		c.JSON(status, gin.H{"error": msg})
		return
	}
	c.JSON(http.StatusOK, result)
}

const maxGroupRequestBytes = 2 << 20 // 2 MiB

// Group clusters submitted provider search results by title similarity in memory.
func (h *SearchHandler) Group(c *gin.Context) {
	body, err := io.ReadAll(io.LimitReader(c.Request.Body, maxGroupRequestBytes+1))
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Could not read request body."})
		return
	}
	if len(body) > maxGroupRequestBytes {
		c.JSON(http.StatusRequestEntityTooLarge, gin.H{"error": "Result list is too large for grouping."})
		return
	}
	var req domain.GroupRequest
	if err := json.Unmarshal(body, &req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Invalid JSON for grouping."})
		return
	}
	if len(req.Items) > 1000 {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Maximum of 1000 results per grouping request."})
		return
	}
	c.JSON(http.StatusOK, h.service.GroupResults(c.Request.Context(), req))
}
