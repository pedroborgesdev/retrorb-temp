package applog

import (
	"context"
	"log/slog"
	"strings"
)

type teeHandler struct {
	console slog.Handler
	store   *Store
	groups  []string
	attrs   []slog.Attr
}

// NewTeeHandler returns an slog.Handler that writes to console and persists INFO/ERROR records in store.
func NewTeeHandler(console slog.Handler, store *Store) slog.Handler {
	if store == nil && console != nil {
		return console
	}
	return &teeHandler{
		console: console,
		store:   store,
	}
}

func (h *teeHandler) Enabled(ctx context.Context, level slog.Level) bool {
	if h.store != nil && level >= slog.LevelInfo {
		return true
	}
	if h.console != nil {
		return h.console.Enabled(ctx, level)
	}
	return false
}

func (h *teeHandler) Handle(ctx context.Context, r slog.Record) error {
	var consoleErr error
	if h.console != nil && h.console.Enabled(ctx, r.Level) {
		consoleErr = h.console.Handle(ctx, r)
	}

	if h.store != nil && r.Level >= slog.LevelInfo {
		attrs := make(map[string]any, len(h.attrs)+r.NumAttrs()+2)
		for _, a := range h.attrs {
			collectAttr(attrs, "", a)
		}
		prefix := strings.Join(h.groups, ".")
		r.Attrs(func(a slog.Attr) bool {
			collectAttr(attrs, prefix, a)
			return true
		})

		level := "INFO"
		if r.Level >= slog.LevelError {
			level = "ERROR"
		} else if r.Level >= slog.LevelWarn {
			if _, exists := attrs["severity"]; !exists {
				attrs["severity"] = "warn"
			}
		}

		source := "api"
		if rawSource, ok := attrs["source"].(string); ok && strings.TrimSpace(rawSource) != "" {
			source = NormalizeSource(rawSource)
			delete(attrs, "source")
		} else if rawComp, ok := attrs["component"].(string); ok {
			comp := strings.ToLower(strings.TrimSpace(rawComp))
			if strings.Contains(comp, "emulation") || strings.Contains(comp, "retroarch") {
				source = "emulation"
			}
		}

		category := ""
		if rawCat, ok := attrs["category"].(string); ok && strings.TrimSpace(rawCat) != "" {
			category = strings.TrimSpace(rawCat)
			delete(attrs, "category")
		}

		if reqID := RequestIDFromContext(ctx); reqID != "" {
			if _, exists := attrs["req_id"]; !exists {
				attrs["req_id"] = reqID
			}
		}

		if len(attrs) == 0 {
			attrs = nil
		}

		ts := r.Time
		tsStr := ""
		if !ts.IsZero() {
			tsStr = ts.UTC().Format("2006-01-02T15:04:05.999999999Z07:00")
		}

		h.store.Record(Entry{
			Timestamp: tsStr,
			Level:     level,
			Source:    source,
			Category:  category,
			Message:   r.Message,
			Attrs:     attrs,
		})
	}

	return consoleErr
}

func (h *teeHandler) WithAttrs(attrs []slog.Attr) slog.Handler {
	if len(attrs) == 0 {
		return h
	}
	var nextConsole slog.Handler
	if h.console != nil {
		nextConsole = h.console.WithAttrs(attrs)
	}
	prefix := strings.Join(h.groups, ".")
	combined := make([]slog.Attr, len(h.attrs), len(h.attrs)+len(attrs))
	copy(combined, h.attrs)
	for _, a := range attrs {
		if prefix != "" && a.Key != "" {
			combined = append(combined, slog.Attr{Key: prefix + "." + a.Key, Value: a.Value})
		} else {
			combined = append(combined, a)
		}
	}
	return &teeHandler{
		console: nextConsole,
		store:   h.store,
		groups:  h.groups,
		attrs:   combined,
	}
}

func (h *teeHandler) WithGroup(name string) slog.Handler {
	trimmed := strings.TrimSpace(name)
	if trimmed == "" {
		return h
	}
	var nextConsole slog.Handler
	if h.console != nil {
		nextConsole = h.console.WithGroup(trimmed)
	}
	nextGroups := make([]string, len(h.groups)+1)
	copy(nextGroups, h.groups)
	nextGroups[len(h.groups)] = trimmed
	return &teeHandler{
		console: nextConsole,
		store:   h.store,
		groups:  nextGroups,
		attrs:   h.attrs,
	}
}

func collectAttr(dst map[string]any, prefix string, attr slog.Attr) {
	attr.Value = attr.Value.Resolve()
	if attr.Equal(slog.Attr{}) {
		return
	}
	key := attr.Key
	if prefix != "" {
		if key != "" {
			key = prefix + "." + key
		} else {
			key = prefix
		}
	}
	if attr.Value.Kind() == slog.KindGroup {
		for _, sub := range attr.Value.Group() {
			collectAttr(dst, key, sub)
		}
		return
	}
	if key == "" {
		return
	}
	switch attr.Value.Kind() {
	case slog.KindString:
		dst[key] = attr.Value.String()
	case slog.KindInt64:
		dst[key] = attr.Value.Int64()
	case slog.KindUint64:
		dst[key] = attr.Value.Uint64()
	case slog.KindFloat64:
		dst[key] = attr.Value.Float64()
	case slog.KindBool:
		dst[key] = attr.Value.Bool()
	case slog.KindDuration:
		dst[key] = attr.Value.Duration().Milliseconds()
	case slog.KindTime:
		dst[key] = attr.Value.Time().UTC().Format("2006-01-02T15:04:05.999999999Z07:00")
	default:
		dst[key] = attr.Value.Any()
	}
}
