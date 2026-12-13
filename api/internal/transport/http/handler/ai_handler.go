package handler

import (
	"encoding/json"
	"io"
	"log/slog"
	"net/http"

	"github.com/gin-gonic/gin"

	"retrorb/api/internal/domain"
	"retrorb/api/internal/ports"
)

// AIHandler handles POST /api/ai/describe.
type AIHandler struct {
	service ports.AIService
	logger  *slog.Logger
}

// NewAIHandler creates an AIHandler with an injected AIService.
func NewAIHandler(service ports.AIService, logger *slog.Logger) *AIHandler {
	return &AIHandler{service: service, logger: logger}
}

// Describe validates the JSON request body and delegates AI description generation.
func (h *AIHandler) Describe(c *gin.Context) {
	raw, err := io.ReadAll(io.LimitReader(c.Request.Body, 1<<20))
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Invalid request body."})
		return
	}

	var decoded any
	if err := json.Unmarshal(raw, &decoded); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Invalid request body."})
		return
	}
	payload, ok := decoded.(map[string]any)
	if !ok || payload == nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Invalid request body."})
		return
	}

	apiKey, ok := optionalStringField(payload, "api_key")
	if !ok {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Invalid Hugging Face key."})
		return
	}
	title, ok := optionalStringField(payload, "title")
	if !ok || title == nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Provide the game title to generate a description."})
		return
	}
	model, ok := optionalStringField(payload, "model")
	if !ok {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Invalid Hugging Face model."})
		return
	}
	consoleName, ok := optionalStringField(payload, "console")
	if !ok {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Invalid platform."})
		return
	}
	sourceDescription, ok := optionalStringField(payload, "source_description")
	if !ok {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Invalid source description."})
		return
	}

	forceRefresh := false
	if rawRefresh, exists := payload["force_refresh"]; exists && rawRefresh != nil {
		b, ok := rawRefresh.(bool)
		if !ok {
			c.JSON(http.StatusBadRequest, gin.H{"error": "Invalid force_refresh parameter."})
			return
		}
		forceRefresh = b
	}
	provider, ok := optionalStringField(payload, "provider")
	if !ok {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Invalid AI provider."})
		return
	}
	gameID, ok := optionalStringField(payload, "game_id")
	if !ok {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Invalid game identifier."})
		return
	}
	language, ok := optionalStringField(payload, "language")
	if !ok {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Invalid language."})
		return
	}
	var metadata domain.DescriptionMetadata
	if value, exists := payload["metadata"]; exists && value != nil {
		encoded, _ := json.Marshal(value)
		if len(encoded) > 8000 || json.Unmarshal(encoded, &metadata) != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": "Invalid description metadata."})
			return
		}
	}
	var localOptions domain.LocalAIOptions
	if value, exists := payload["local_options"]; exists && value != nil {
		encoded, _ := json.Marshal(value)
		if json.Unmarshal(encoded, &localOptions) != nil || localOptions.Threads < 0 || localOptions.Threads > 8 || localOptions.IdleSeconds < 0 || localOptions.IdleSeconds > 300 {
			c.JSON(http.StatusBadRequest, gin.H{"error": "Invalid local AI settings."})
			return
		}
	}

	req := domain.DescribeRequest{
		HeaderToken:       c.GetHeader("X-HF-Token"),
		APIKey:            apiKey,
		Model:             model,
		Title:             title,
		Console:           consoleName,
		SourceDescription: sourceDescription,
		ForceRefresh:      forceRefresh,
		Metadata:          metadata,
		LocalOptions:      localOptions,
	}
	if provider != nil {
		req.Provider = *provider
	}
	if gameID != nil {
		req.GameID = *gameID
	}
	if language != nil {
		req.Language = *language
	}

	resp, err := h.service.DescribeGame(c.Request.Context(), req)
	if err != nil {
		status, msg := domain.StatusFromError(err, "Could not generate the AI description.")
		if status >= 500 {
			logUpstreamFailure(h.logger, c.Request.Context(), "ai description failed", err)
		}
		c.JSON(status, gin.H{"error": msg})
		return
	}
	c.JSON(http.StatusOK, resp)
}

func optionalStringField(payload map[string]any, key string) (*string, bool) {
	val, exists := payload[key]
	if !exists || val == nil {
		return nil, true
	}
	s, ok := val.(string)
	if !ok {
		return nil, false
	}
	return &s, true
}
