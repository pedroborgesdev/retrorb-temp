package handler

import (
	"encoding/json"
	"fmt"

	"github.com/gin-gonic/gin"
)

type resourceProgress struct {
	Stage         string `json:"stage"`
	ReceivedBytes int64  `json:"received_bytes,omitempty"`
	TotalBytes    int64  `json:"total_bytes,omitempty"`
	Percent       *int   `json:"percent,omitempty"`
}

func beginResourceStream(c *gin.Context) {
	c.Header("Content-Type", "text/event-stream; charset=utf-8")
	c.Header("Cache-Control", "no-cache, no-transform")
	c.Header("Connection", "keep-alive")
	c.Header("X-Accel-Buffering", "no")
	c.Status(200)
	c.Writer.Flush()
}

func writeResourceEvent(c *gin.Context, event string, payload any) bool {
	data, err := json.Marshal(payload)
	if err != nil {
		return false
	}
	if _, err := fmt.Fprintf(c.Writer, "event: %s\ndata: %s\n\n", event, data); err != nil {
		return false
	}
	c.Writer.Flush()
	return c.Request.Context().Err() == nil
}
