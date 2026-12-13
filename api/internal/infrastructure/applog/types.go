package applog

import "context"

// Entry represents a single persisted INFO or ERROR log record.
type Entry struct {
	ID        int64          `json:"id"`
	Timestamp string         `json:"ts"`
	Level     string         `json:"level"`
	Source    string         `json:"source"`
	Category  string         `json:"category,omitempty"`
	Message   string         `json:"msg"`
	Attrs     map[string]any `json:"attrs,omitempty"`
}

// QueryParams configures log filtering when querying the store.
type QueryParams struct {
	Level   string
	Source  string
	Query   string
	SinceID int64
	Limit   int
}

// Counts summarizes buffered entries by severity level.
type Counts struct {
	Info  int `json:"info"`
	Error int `json:"error"`
}

// QueryResult is returned by Store.Query and GET /api/logs.
type QueryResult struct {
	Entries       []Entry `json:"entries"`
	Total         int     `json:"total"`
	Counts        Counts  `json:"counts"`
	LogFile       string  `json:"log_file"`
	LogsDir       string  `json:"logs_dir"`
	FileSizeBytes int64   `json:"file_size_bytes"`
}

type requestIDCtxKey struct{}

// WithRequestID attaches an HTTP request correlation ID to ctx.
func WithRequestID(ctx context.Context, reqID string) context.Context {
	if ctx == nil || reqID == "" {
		return ctx
	}
	return context.WithValue(ctx, requestIDCtxKey{}, reqID)
}

// RequestIDFromContext retrieves the HTTP request correlation ID from ctx, if present.
func RequestIDFromContext(ctx context.Context) string {
	if ctx == nil {
		return ""
	}
	if v, ok := ctx.Value(requestIDCtxKey{}).(string); ok {
		return v
	}
	return ""
}
