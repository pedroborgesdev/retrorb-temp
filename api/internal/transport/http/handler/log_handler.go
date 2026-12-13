package handler

import (
	"net/http"
	"strconv"
	"strings"

	"github.com/gin-gonic/gin"

	"retrorb/api/internal/infrastructure/applog"
)

const maxClientLogBatch = 100

// LogHandler exposes persistent application logs and client telemetry ingestion.
type LogHandler struct {
	store *applog.Store
}

// NewLogHandler constructs a LogHandler backed by store.
func NewLogHandler(store *applog.Store) *LogHandler {
	return &LogHandler{store: store}
}

type clientLogEvent struct {
	Timestamp string         `json:"ts"`
	Level     string         `json:"level"`
	Category  string         `json:"category"`
	Message   string         `json:"msg"`
	Route     string         `json:"route"`
	Attrs     map[string]any `json:"attrs"`
}

type clientLogBatchRequest struct {
	Events []clientLogEvent `json:"events"`
}

// List returns filtered persistent logs newest-first.
func (h *LogHandler) List(c *gin.Context) {
	if h == nil || h.store == nil {
		c.JSON(http.StatusOK, applog.QueryResult{Entries: []applog.Entry{}})
		return
	}

	limit := 500
	if rawLimit := strings.TrimSpace(c.Query("limit")); rawLimit != "" {
		if parsed, err := strconv.Atoi(rawLimit); err == nil && parsed > 0 {
			limit = parsed
		}
	}
	var sinceID int64
	if rawSince := strings.TrimSpace(c.Query("since_id")); rawSince != "" {
		if parsed, err := strconv.ParseInt(rawSince, 10, 64); err == nil && parsed > 0 {
			sinceID = parsed
		}
	}

	result := h.store.Query(applog.QueryParams{
		Level:   c.Query("level"),
		Source:  c.Query("source"),
		Query:   c.Query("q"),
		SinceID: sinceID,
		Limit:   limit,
	})
	c.JSON(http.StatusOK, result)
}

// IngestClient records batched UI events (clicks, navigation, client errors) into the shared .log file.
func (h *LogHandler) IngestClient(c *gin.Context) {
	var req clientLogBatchRequest
	if err := c.ShouldBindJSON(&req); err != nil || len(req.Events) == 0 {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Invalid log batch."})
		return
	}
	if h == nil || h.store == nil {
		c.JSON(http.StatusAccepted, gin.H{"accepted": 0})
		return
	}

	events := req.Events
	if len(events) > maxClientLogBatch {
		events = events[:maxClientLogBatch]
	}

	accepted := 0
	for _, ev := range events {
		msg := strings.TrimSpace(ev.Message)
		if msg == "" {
			continue
		}
		attrs := make(map[string]any, len(ev.Attrs)+1)
		for k, v := range ev.Attrs {
			attrs[k] = v
		}
		if route := strings.TrimSpace(ev.Route); route != "" {
			if _, exists := attrs["route"]; !exists {
				attrs["route"] = route
			}
		}
		h.store.Record(applog.Entry{
			Timestamp: strings.TrimSpace(ev.Timestamp),
			Level:     applog.NormalizeLevel(ev.Level),
			Source:    "ui",
			Category:  strings.TrimSpace(ev.Category),
			Message:   msg,
			Attrs:     attrs,
		})
		accepted++
	}

	c.JSON(http.StatusAccepted, gin.H{"accepted": accepted})
}

// Clear truncates the active .log file and clears the in-memory log buffer.
func (h *LogHandler) Clear(c *gin.Context) {
	if h == nil || h.store == nil {
		c.JSON(http.StatusOK, gin.H{"status": "cleared"})
		return
	}
	if err := h.store.Clear(); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Could not clear logs."})
		return
	}
	c.JSON(http.StatusOK, gin.H{"status": "cleared"})
}
