package session

import (
	"context"
	"strings"
)

type captchaAPIKeyContextKey struct{}

// WithCaptchaAPIKey attaches the user-provided captcha solver credential to one API request.
// The value is never forwarded to provider websites.
func WithCaptchaAPIKey(ctx context.Context, apiKey string) context.Context {
	return context.WithValue(ctx, captchaAPIKeyContextKey{}, strings.TrimSpace(apiKey))
}

// CaptchaAPIKeyFromContext returns the captcha solver credential attached by the HTTP boundary.
func CaptchaAPIKeyFromContext(ctx context.Context) string {
	if ctx == nil {
		return ""
	}
	value, _ := ctx.Value(captchaAPIKeyContextKey{}).(string)
	return strings.TrimSpace(value)
}
