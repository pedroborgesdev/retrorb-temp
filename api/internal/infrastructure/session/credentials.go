package session

import (
	"context"
	"strings"
)

type captchaAPIKeyContextKey struct{}

func WithCaptchaAPIKey(ctx context.Context, apiKey string) context.Context {
	return context.WithValue(ctx, captchaAPIKeyContextKey{}, strings.TrimSpace(apiKey))
}

func CaptchaAPIKeyFromContext(ctx context.Context) string {
	if ctx == nil {
		return ""
	}
	value, _ := ctx.Value(captchaAPIKeyContextKey{}).(string)
	return strings.TrimSpace(value)
}
