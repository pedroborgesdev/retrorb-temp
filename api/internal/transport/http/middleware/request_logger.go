package middleware

import (
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"github.com/gin-gonic/gin"

	"retrorb/api/internal/infrastructure/applog"
)

func generateRequestID() string {
	var raw [4]byte
	if _, err := rand.Read(raw[:]); err != nil {
		return fmt.Sprintf("%08x", time.Now().UnixNano()&0xffffffff)
	}
	return hex.EncodeToString(raw[:])
}

// RecoveryLogger recovers from panics, logs an ERROR entry with request metadata, and returns JSON 500.
func RecoveryLogger(logger *slog.Logger) gin.HandlerFunc {
	return gin.CustomRecovery(func(c *gin.Context, recovered any) {
		if logger != nil {
			logger.ErrorContext(
				c.Request.Context(),
				"http request panicked",
				"source", "http",
				"category", "http.panic",
				"method", c.Request.Method,
				"path", c.Request.URL.Path,
				"panic", fmt.Sprint(recovered),
			)
		}
		if !c.Writer.Written() {
			c.AbortWithStatusJSON(http.StatusInternalServerError, gin.H{"error": "Unexpected internal error."})
		} else {
			c.Abort()
		}
	})
}

// RequestLogger logs incoming HTTP requests with duration, status, size, and sanitized query parameters.
// It logs INFO for 2xx/3xx and ERROR for 4xx/5xx while avoiding recursive logging on /api/logs endpoints.
func RequestLogger(logger *slog.Logger) gin.HandlerFunc {
	return func(c *gin.Context) {
		reqID := strings.TrimSpace(c.GetHeader("X-Request-ID"))
		if reqID == "" || len(reqID) > 64 {
			reqID = generateRequestID()
		}
		c.Writer.Header().Set("X-Request-ID", reqID)
		c.Request = c.Request.WithContext(applog.WithRequestID(c.Request.Context(), reqID))

		if logger == nil {
			c.Next()
			return
		}

		start := time.Now()
		path := c.Request.URL.Path
		method := c.Request.Method
		rawQuery := c.Request.URL.RawQuery
		clientIP := c.ClientIP()

		c.Next()

		duration := time.Since(start)
		status := c.Writer.Status()

		// Prevent self-referential log storms on the log viewer polling & client ingestion endpoints.
		if (path == "/api/logs" || strings.HasPrefix(path, "/api/logs/")) && status < http.StatusInternalServerError {
			return
		}
		// Skip high-frequency health pings and download list polling when healthy.
		if (path == "/api/health" || path == "/api/library/downloads") && status < http.StatusBadRequest {
			return
		}
		// Skip fast healthy image thumbnail proxies to avoid flooding the log during catalog scrolling.
		if path == "/api/image" && status < http.StatusBadRequest && duration < 2*time.Second {
			return
		}

		bytesOut := c.Writer.Size()
		if bytesOut < 0 {
			bytesOut = 0
		}

		durationMs := duration.Milliseconds()
		route := c.FullPath()
		sanitizedQuery := applog.SanitizeQuery(rawQuery)
		ginErr := strings.TrimSpace(c.Errors.String())

		attrs := []any{
			"source", "http",
			"category", "http.request",
			"req_id", reqID,
			"method", method,
			"path", path,
			"status", status,
			"duration_ms", durationMs,
			"bytes", bytesOut,
			"client_ip", clientIP,
		}
		if route != "" {
			attrs = append(attrs, "route", route)
		}
		if sanitizedQuery != "" {
			attrs = append(attrs, "query", sanitizedQuery)
		}
		if ginErr != "" {
			attrs = append(attrs, "error", ginErr)
		}

		msg := fmt.Sprintf("%s %s -> %d (%dms)", method, path, status, durationMs)
		if status >= http.StatusBadRequest {
			logger.ErrorContext(c.Request.Context(), msg, attrs...)
		} else {
			logger.InfoContext(c.Request.Context(), msg, attrs...)
		}
	}
}
