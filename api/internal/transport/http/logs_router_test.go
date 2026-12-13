package http

import (
	"bytes"
	"encoding/json"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"retrorb/api/internal/config"
	"retrorb/api/internal/infrastructure/applog"
	"retrorb/api/internal/transport/http/handler"
)

func TestRouterLogsMiddlewareAndEndpoints(t *testing.T) {
	store, err := applog.Open(t.TempDir(), applog.DefaultOptions())
	if err != nil {
		t.Fatalf("open applog store: %v", err)
	}
	defer func() { _ = store.Close() }()

	logger := slog.New(applog.NewTeeHandler(nil, store))
	router := NewRouter(RouterDeps{
		Config: config.Config{
			CORSOrigins:  []string{"http://localhost:5173"},
			TrustedHosts: []string{"localhost", "127.0.0.1"},
		},
		Logger: logger,
		Logs:   handler.NewLogHandler(store),
		Health: handler.NewHealthHandler(),
	})

	// 1. Trigger a 404 request with sensitive query param -> should log ERROR with redacted query.
	req404 := httptest.NewRequest(http.MethodGet, "/api/unknown-route?api_key=secret123&foo=bar", nil)
	req404.Host = "127.0.0.1:5000"
	rec404 := httptest.NewRecorder()
	router.ServeHTTP(rec404, req404)
	if rec404.Code != http.StatusNotFound {
		t.Fatalf("expected 404, got %d", rec404.Code)
	}
	if rec404.Header().Get("X-Request-ID") == "" {
		t.Fatal("expected X-Request-ID header on response")
	}

	// 2. Healthy /api/health should not spam INFO entries.
	reqHealth := httptest.NewRequest(http.MethodGet, "/api/health", nil)
	reqHealth.Host = "127.0.0.1:5000"
	recHealth := httptest.NewRecorder()
	router.ServeHTTP(recHealth, reqHealth)
	if recHealth.Code != http.StatusOK {
		t.Fatalf("expected 200 on health, got %d", recHealth.Code)
	}

	// 3. POST /api/logs/client ingests UI clicks & errors.
	clientPayload := `{"events":[
		{"level":"INFO","category":"ui.click","msg":"Clicked: Explorar","route":"/","attrs":{"tag":"a"}},
		{"level":"ERROR","category":"ui.error","msg":"Render crash","route":"/library","attrs":{"token":"Bearer abc"}}
	]}`
	reqClient := httptest.NewRequest(http.MethodPost, "/api/logs/client", strings.NewReader(clientPayload))
	reqClient.Host = "127.0.0.1:5000"
	reqClient.Header.Set("Content-Type", "application/json")
	recClient := httptest.NewRecorder()
	router.ServeHTTP(recClient, reqClient)
	if recClient.Code != http.StatusAccepted {
		t.Fatalf("expected 202 from /api/logs/client, got %d (%s)", recClient.Code, recClient.Body.String())
	}

	// 4. GET /api/logs returns recorded entries without logging /api/logs itself.
	reqList := httptest.NewRequest(http.MethodGet, "/api/logs?limit=20", nil)
	reqList.Host = "127.0.0.1:5000"
	recList := httptest.NewRecorder()
	router.ServeHTTP(recList, reqList)
	if recList.Code != http.StatusOK {
		t.Fatalf("expected 200 from /api/logs, got %d", recList.Code)
	}

	var parsed applog.QueryResult
	if err := json.NewDecoder(bytes.NewReader(recList.Body.Bytes())).Decode(&parsed); err != nil {
		t.Fatalf("decode /api/logs response: %v", err)
	}
	if parsed.Total != 3 {
		t.Fatalf("expected 3 entries (1 HTTP 404 + 2 UI events), got %d: %+v", parsed.Total, parsed.Entries)
	}
	for _, entry := range parsed.Entries {
		if entry.Source == "http" {
			q, _ := entry.Attrs["query"].(string)
			if strings.Contains(q, "secret123") {
				t.Fatalf("expected api_key redacted in HTTP log query attr, got %q", q)
			}
		}
		if entry.Category == "ui.error" {
			if entry.Attrs["token"] != "[REDACTED]" {
				t.Fatalf("expected client log secret redacted, got %#v", entry.Attrs["token"])
			}
		}
	}

	// 5. DELETE /api/logs clears log history.
	reqClear := httptest.NewRequest(http.MethodDelete, "/api/logs", nil)
	reqClear.Host = "127.0.0.1:5000"
	recClear := httptest.NewRecorder()
	router.ServeHTTP(recClear, reqClear)
	if recClear.Code != http.StatusOK {
		t.Fatalf("expected 200 from DELETE /api/logs, got %d", recClear.Code)
	}
	after := store.Query(applog.QueryParams{})
	if after.Total != 1 || after.Entries[0].Category != "logs" {
		t.Fatalf("expected reset log history with single marker, got %+v", after.Entries)
	}
}
