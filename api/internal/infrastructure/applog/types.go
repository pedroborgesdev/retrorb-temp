package applog

import "context"

type Entry struct {
	ID        int64          `json:"id"`
	Timestamp string         `json:"ts"`
	Level     string         `json:"level"`
	Source    string         `json:"source"`
	Category  string         `json:"category,omitempty"`
	Message   string         `json:"msg"`
	Attrs     map[string]any `json:"attrs,omitempty"`
}

type QueryParams struct {
	Level   string
	Source  string
	Query   string
	SinceID int64
	Limit   int
}

type Counts struct {
	Info  int `json:"info"`
	Error int `json:"error"`
}

type QueryResult struct {
	Entries       []Entry `json:"entries"`
	Total         int     `json:"total"`
	Counts        Counts  `json:"counts"`
	LogFile       string  `json:"log_file"`
	LogsDir       string  `json:"logs_dir"`
	FileSizeBytes int64   `json:"file_size_bytes"`
}

type requestIDCtxKey struct{}

func WithRequestID(ctx context.Context, reqID string) context.Context {
	if ctx == nil || reqID == "" {
		return ctx
	}
	return context.WithValue(ctx, requestIDCtxKey{}, reqID)
}

func RequestIDFromContext(ctx context.Context) string {
	if ctx == nil {
		return ""
	}
	if v, ok := ctx.Value(requestIDCtxKey{}).(string); ok {
		return v
	}
	return ""
}
