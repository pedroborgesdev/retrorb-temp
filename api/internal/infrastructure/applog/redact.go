package applog

import (
	"fmt"
	"net/url"
	"strings"
)

const redactedMask = "[REDACTED]"

var sensitiveKeyTokens = []string{
	"token",
	"secret",
	"password",
	"passwd",
	"apikey",
	"api_key",
	"authorization",
	"cookie",
	"credential",
	"signature",
	"captcha_api_key",
	"captchaapikey",
}

var sensitiveQueryParams = map[string]struct{}{
	"token":           {},
	"access_token":    {},
	"refresh_token":   {},
	"key":             {},
	"api_key":         {},
	"apikey":          {},
	"captcha_api_key": {},
	"sig":             {},
	"signature":       {},
	"auth":            {},
	"authorization":   {},
	"password":        {},
	"secret":          {},
}

func isSensitiveKey(key string) bool {
	lower := strings.ToLower(strings.TrimSpace(key))
	if lower == "" {
		return false
	}
	if lower == "sig" || strings.HasSuffix(lower, ".sig") || strings.HasSuffix(lower, "_sig") {
		return true
	}
	for _, tok := range sensitiveKeyTokens {
		if strings.Contains(lower, tok) {
			return true
		}
	}
	return false
}

func isSensitiveStringValue(val string) bool {
	trimmed := strings.TrimSpace(val)
	if trimmed == "" {
		return false
	}
	lower := strings.ToLower(trimmed)
	if strings.HasPrefix(lower, "bearer ") {
		return true
	}
	if strings.HasPrefix(trimmed, "hf_") && len(trimmed) > 8 {
		return true
	}
	if (strings.HasPrefix(trimmed, "ghp_") || strings.HasPrefix(trimmed, "github_pat_")) && len(trimmed) > 8 {
		return true
	}
	return false
}

func truncateRunes(value string, maxRunes int) string {
	if maxRunes <= 0 {
		return ""
	}
	count := 0
	for idx := range value {
		if count == maxRunes {
			return value[:idx] + "…"
		}
		count++
	}
	return value
}

// SanitizeValue redacts sensitive keys/values and truncates overly long strings.
func SanitizeValue(key string, val any) any {
	if isSensitiveKey(key) {
		return redactedMask
	}
	switch v := val.(type) {
	case nil:
		return nil
	case string:
		if isSensitiveStringValue(v) {
			return redactedMask
		}
		return truncateRunes(v, 1000)
	case error:
		if isSensitiveStringValue(v.Error()) {
			return redactedMask
		}
		return truncateRunes(v.Error(), 1000)
	case fmt.Stringer:
		str := v.String()
		if isSensitiveStringValue(str) {
			return redactedMask
		}
		return truncateRunes(str, 1000)
	case map[string]any:
		return SanitizeAttrs(v)
	case []string:
		out := make([]string, len(v))
		for i, item := range v {
			if isSensitiveStringValue(item) {
				out[i] = redactedMask
			} else {
				out[i] = truncateRunes(item, 500)
			}
		}
		return out
	case []any:
		out := make([]any, len(v))
		for i, item := range v {
			out[i] = SanitizeValue("", item)
		}
		return out
	default:
		return val
	}
}

// SanitizeAttrs returns a shallow-sanitized copy of attrs with secrets redacted.
func SanitizeAttrs(attrs map[string]any) map[string]any {
	if len(attrs) == 0 {
		return nil
	}
	out := make(map[string]any, len(attrs))
	for k, v := range attrs {
		cleanedKey := strings.TrimSpace(k)
		if cleanedKey == "" {
			continue
		}
		out[cleanedKey] = SanitizeValue(cleanedKey, v)
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

// SanitizeQuery parses raw URL query parameters and masks sensitive values.
func SanitizeQuery(rawQuery string) string {
	trimmed := strings.TrimSpace(rawQuery)
	if trimmed == "" {
		return ""
	}
	values, err := url.ParseQuery(trimmed)
	if err != nil {
		return truncateRunes(trimmed, 400)
	}
	for k, vals := range values {
		lower := strings.ToLower(k)
		_, isSensitiveParam := sensitiveQueryParams[lower]
		if isSensitiveParam || isSensitiveKey(k) {
			values[k] = []string{"REDACTED"}
			continue
		}
		for i, item := range vals {
			if isSensitiveStringValue(item) {
				vals[i] = "REDACTED"
			} else if strings.HasPrefix(item, "https://") || strings.HasPrefix(item, "http://") {
				if parsed, uErr := url.Parse(item); uErr == nil && parsed.RawQuery != "" {
					parsed.RawQuery = SanitizeQuery(parsed.RawQuery)
					vals[i] = parsed.String()
				}
			}
		}
	}
	return truncateRunes(values.Encode(), 600)
}

// NormalizeLevel maps arbitrary level strings onto strictly "INFO" or "ERROR".
func NormalizeLevel(level string) string {
	switch strings.ToUpper(strings.TrimSpace(level)) {
	case "ERROR", "ERR", "FATAL", "PANIC", "CRITICAL":
		return "ERROR"
	default:
		return "INFO"
	}
}

// NormalizeSource maps arbitrary source strings onto known categories, defaulting to "api".
func NormalizeSource(source string) string {
	switch strings.ToLower(strings.TrimSpace(source)) {
	case "http":
		return "http"
	case "emulation":
		return "emulation"
	case "ui":
		return "ui"
	case "api":
		return "api"
	default:
		return "api"
	}
}
