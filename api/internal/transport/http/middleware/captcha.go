package middleware

import (
	"net/http"
	"strings"

	"github.com/gin-gonic/gin"

	"retromancy/api/internal/infrastructure/session"
)

const (
	CaptchaAPIKeyHeader   = "X-Captcha-API-Key"
	maxCaptchaAPIKeyBytes = 4096
)

// CaptchaCredential moves the local UI credential into request context without exposing it
// to provider URLs, logs, query strings, or declarative template variables.
func CaptchaCredential() gin.HandlerFunc {
	return func(c *gin.Context) {
		key := strings.TrimSpace(c.GetHeader(CaptchaAPIKeyHeader))
		if len(key) > maxCaptchaAPIKeyBytes {
			c.AbortWithStatusJSON(http.StatusBadRequest, gin.H{"error": "Chave do resolvedor de CAPTCHA inválida."})
			return
		}
		if key != "" {
			c.Request = c.Request.WithContext(session.WithCaptchaAPIKey(c.Request.Context(), key))
		}
		c.Next()
	}
}
