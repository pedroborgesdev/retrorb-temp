package handler

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"strconv"
	"strings"
	"sync"

	"github.com/gin-gonic/gin"

	"retromancy/api/internal/domain"
	"retromancy/api/internal/ports"
)

func logUpstreamFailure(logger *slog.Logger, ctx context.Context, msg string, err error, attrs ...any) {
	if logger == nil || errors.Is(err, context.Canceled) || errors.Is(ctx.Err(), context.Canceled) {
		return
	}
	cause := err
	for {
		var appErr *domain.AppError
		if !errors.As(cause, &appErr) || appErr == nil || appErr.Err == nil {
			break
		}
		cause = appErr.Err
	}
	args := make([]any, 0, len(attrs)+4)
	args = append(args, attrs...)
	args = append(args, "error", err, "cause", cause)
	logger.Error(msg, args...)
}

// GameHandler handles GET /api/game (both JSON and progressive SSE streaming).
type GameHandler struct {
	service ports.GameService
	logger  *slog.Logger
}

// NewGameHandler creates a GameHandler with an injected GameService.
func NewGameHandler(service ports.GameService, logger *slog.Logger) *GameHandler {
	return &GameHandler{service: service, logger: logger}
}

// Get fetches and normalizes details for a single game page.
// When the client accepts text/event-stream (or passes stream=1), progressive stages are streamed via SSE.
func (h *GameHandler) Get(c *gin.Context) {
	source := c.Query("source")
	gameURL := c.Query("url")
	var lbID int64
	if rawID := strings.TrimSpace(c.Query("launchbox_id")); rawID != "" {
		if parsed, err := strconv.ParseInt(rawID, 10, 64); err == nil && parsed > 0 {
			lbID = parsed
		}
	}
	hint := ports.GameLookupHint{
		Title:       strings.TrimSpace(c.Query("title")),
		Platform:    strings.TrimSpace(c.Query("platform")),
		LaunchBoxID: lbID,
	}

	wantsStream := strings.Contains(c.GetHeader("Accept"), "text/event-stream") || c.Query("stream") == "1"
	if !wantsStream {
		resp, err := h.service.GetDetailsWithHint(c.Request.Context(), source, gameURL, hint)
		if err != nil {
			status, msg := domain.StatusFromError(err, "Não foi possível carregar este jogo. Tente novamente.")
			if status >= 500 {
				logUpstreamFailure(h.logger, c.Request.Context(), "game details failed", err, "source", source, "url", gameURL)
			}
			c.JSON(status, gin.H{"error": msg})
			return
		}
		c.JSON(http.StatusOK, resp)
		return
	}

	var writeMu sync.Mutex
	headersWritten := false
	writeEvent := func(event string, payload any) {
		writeMu.Lock()
		defer writeMu.Unlock()
		if !headersWritten {
			c.Header("Content-Type", "text/event-stream; charset=utf-8")
			c.Header("Cache-Control", "no-cache, no-transform")
			c.Header("Connection", "keep-alive")
			c.Header("X-Accel-Buffering", "no")
			c.Status(http.StatusOK)
			headersWritten = true
		}
		encoded, err := json.Marshal(payload)
		if err != nil {
			return
		}
		_, _ = fmt.Fprintf(c.Writer, "event: %s\ndata: %s\n\n", event, encoded)
		c.Writer.Flush()
	}

	_, err := h.service.StreamDetailsWithHint(c.Request.Context(), source, gameURL, hint, func(stage string, resp domain.GameResponse) {
		writeEvent(stage, resp)
	})
	if err != nil {
		status, msg := domain.StatusFromError(err, "Não foi possível carregar este jogo. Tente novamente.")
		if status >= 500 {
			logUpstreamFailure(h.logger, c.Request.Context(), "game details stream failed", err, "source", source, "url", gameURL)
		}
		if !headersWritten {
			c.JSON(status, gin.H{"error": msg})
			return
		}
		writeEvent("error", gin.H{"error": msg})
	}
}
