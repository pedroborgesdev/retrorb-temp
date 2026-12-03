package integration

import (
	"context"
	"crypto/tls"
	"encoding/json"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"retromancy/api/internal/application"
	"retromancy/api/internal/config"
	"retromancy/api/internal/domain"
	"retromancy/api/internal/infrastructure/catalog"
	"retromancy/api/internal/infrastructure/netsec"
	"retromancy/api/internal/infrastructure/providers"
	"retromancy/api/internal/infrastructure/providers/declarative"
	"retromancy/api/internal/ports"
	httptransport "retromancy/api/internal/transport/http"
	"retromancy/api/internal/transport/http/handler"
)

type pilotResolver struct {
	ips map[string][]string
}

func (r pilotResolver) LookupIPAddr(_ context.Context, host string) ([]string, error) {
	if addrs, ok := r.ips[strings.ToLower(host)]; ok {
		return addrs, nil
	}
	return []string{"93.184.216.34"}, nil
}

func TestDeclarativePilot_ControlledTLSEndToEnd(t *testing.T) {
	pilotDir := filepath.Join("..", "infrastructure", "providers", "declarative", "testdata", "pilot")
	searchHTML, err := os.ReadFile(filepath.Join(pilotDir, "search.html"))
	if err != nil {
		t.Fatalf("read pilot search.html: %v", err)
	}
	detailsHTML, err := os.ReadFile(filepath.Join(pilotDir, "details.html"))
	if err != nil {
		t.Fatalf("read pilot details.html: %v", err)
	}

	var consoleSearchPathSeen string
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/search":
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			_, _ = w.Write(searchHTML)
		case r.URL.Path == "/roms/gba":
			consoleSearchPathSeen = r.URL.RequestURI()
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			_, _ = w.Write(searchHTML)
		case r.URL.Path == "/roms/gba/golden-sun":
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			_, _ = w.Write(detailsHTML)
		case r.URL.Path == "/files/golden-sun-usa.zip":
			w.Header().Set("Content-Type", "application/zip")
			_, _ = w.Write([]byte("PK\x03\x04-golden-sun-rom"))
		case r.URL.Path == "/files/redirect-evil.zip":
			http.Redirect(w, r, "https://evil.example.test/pwn.zip", http.StatusFound)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	baseTransport := srv.Client().Transport.(*http.Transport).Clone()
	baseTransport.TLSClientConfig = &tls.Config{
		RootCAs:            baseTransport.TLSClientConfig.RootCAs,
		InsecureSkipVerify: true, // local httptest TLS cert
	}
	srvAddr := srv.Listener.Addr().String()
	pinnedFactory := func(_, _ string) http.RoundTripper {
		tr := baseTransport.Clone()
		tr.DialContext = func(ctx context.Context, network, _ string) (net.Conn, error) {
			var d net.Dialer
			return d.DialContext(ctx, network, srvAddr)
		}
		return tr
	}

	resolver := pilotResolver{ips: map[string][]string{
		"pilot.example.test":           {"93.184.216.34"},
		"downloads.pilot.example.test": {"93.184.216.35"},
		"images.pilot.example.test":    {"93.184.216.36"},
		"evil.example.test":            {"93.184.216.99"},
	}}

	manifests, err := declarative.Loader{Dir: pilotDir}.Load()
	if err != nil {
		t.Fatalf("declarative.Loader.Load() error = %v", err)
	}
	if len(manifests) != 1 {
		t.Fatalf("loaded %d manifests, want 1", len(manifests))
	}
	pilotManifest := manifests[0]

	compiledSet, err := declarative.BuildSet(manifests, nil)
	if err != nil {
		t.Fatalf("declarative.BuildSet() error = %v", err)
	}

	runner := declarative.NewRequestRunner(declarative.RequestRunnerOptions{
		Resolver:         resolver,
		TransportFactory: pinnedFactory,
		AllowedHosts:     []string{pilotManifest.Provider.Domain},
		Headers:          pilotManifest.Provider.Headers,
		Timeout:          5 * time.Second,
	})
	pilotProv, err := declarative.NewProviderWithRunner(pilotManifest, runner)
	if err != nil {
		t.Fatalf("NewProviderWithRunner() error = %v", err)
	}

	reg := providers.NewRegistry(pilotProv)
	defReg, err := providers.NewDefinitionRegistry(reg, compiledSet.Definitions...)
	if err != nil {
		t.Fatalf("NewDefinitionRegistry() error = %v", err)
	}

	// Minimal canonical catalog containing Game Boy Advance and Nintendo DS.
	tmpDir := t.TempDir()
	catalogPath := filepath.Join(tmpDir, "consoles.json")
	catalogJSON := `{"consoles":[{"name":"Game Boy Advance","correlative_names":["GBA"],"providers":[]},{"name":"Nintendo DS","correlative_names":["NDS"],"providers":[]}]}`
	if err := os.WriteFile(catalogPath, []byte(catalogJSON), 0o600); err != nil {
		t.Fatalf("write temp catalog: %v", err)
	}
	catalogRepo := catalog.NewFileRepositoryForRegistry(catalogPath, reg).WithProviderMappings(compiledSet.ConsoleMappings)

	downloader := netsec.NewPinnedDownloaderWithTransport(resolver, pinnedFactory)
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))

	searchSvc := application.NewSearchService(reg, catalogRepo, nil).WithLogger(logger)
	gameSvc := application.NewGameService(reg, downloader)
	consoleSvc := application.NewConsoleService(catalogRepo)
	providerSvc := application.NewProviderService(defReg)
	downloadSvc := application.NewDownloadService(reg, downloader)
	romCodeSvc := application.NewRomCodeService(reg, gameSvc, downloadSvc)

	cfg := config.Config{
		TrustedHosts: []string{"localhost", "127.0.0.1"},
		CORSOrigins:  []string{"http://localhost:5173"},
	}
	router := httptransport.NewRouter(httptransport.RouterDeps{
		Config:    cfg,
		Health:    handler.NewHealthHandler(),
		Consoles:  handler.NewConsoleHandler(consoleSvc, logger),
		Providers: handler.NewProviderHandler(providerSvc),
		Search:    handler.NewSearchHandler(searchSvc, logger),
		Game:      handler.NewGameHandler(gameSvc, logger),
		Download:  handler.NewDownloadHandler(downloadSvc, logger),
		Roms:      handler.NewRomHandler(romCodeSvc, logger),
	})

	doJSON := func(path string) (int, []byte) {
		t.Helper()
		req := httptest.NewRequest(http.MethodGet, path, nil)
		req.Host = "localhost"
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, req)
		return rec.Code, rec.Body.Bytes()
	}

	t.Run("GET /api/providers exposes pilot_roms with exact 5 public fields", func(t *testing.T) {
		code, body := doJSON("/api/providers")
		if code != http.StatusOK {
			t.Fatalf("status = %d, body = %s", code, body)
		}
		var raw struct {
			Providers []map[string]any `json:"providers"`
		}
		if err := json.Unmarshal(body, &raw); err != nil {
			t.Fatalf("unmarshal /api/providers: %v", err)
		}
		if len(raw.Providers) != 1 {
			t.Fatalf("providers len = %d, want 1", len(raw.Providers))
		}
		p := raw.Providers[0]
		if len(p) != 5 || p["id"] != "pilot_roms" || p["label"] != "Pilot ROMs" || p["domain"] != "pilot.example.test" || p["palette"] != "green" || p["texture"] != "grid" {
			t.Fatalf("unexpected provider descriptor: %+v", p)
		}
	})

	t.Run("GET /api/consoles includes pilot_roms mapping", func(t *testing.T) {
		code, body := doJSON("/api/consoles")
		if code != http.StatusOK {
			t.Fatalf("status = %d, body = %s", code, body)
		}
		var resp domain.ConsoleCatalog
		if err := json.Unmarshal(body, &resp); err != nil {
			t.Fatalf("unmarshal /api/consoles: %v", err)
		}
		found := false
		for _, c := range resp.Consoles {
			if c.Name == "Game Boy Advance" {
				for _, p := range c.Providers {
					if p.Name == "pilot_roms" {
						found = true
					}
				}
			}
		}
		if !found {
			t.Fatalf("pilot_roms not found in Game Boy Advance providers: %+v", resp.Consoles)
		}
	})

	t.Run("GET /api/search global and console-filtered return normalized results", func(t *testing.T) {
		code, body := doJSON("/api/search?q=golden&page=1&source=pilot_roms")
		if code != http.StatusOK {
			t.Fatalf("global search status = %d, body = %s", code, body)
		}
		var resp domain.SearchResponse
		if err := json.Unmarshal(body, &resp); err != nil {
			t.Fatalf("unmarshal /api/search: %v", err)
		}
		src := resp.Sources["pilot_roms"]
		if src.Error != nil || len(src.Results) != 1 || !src.Pagination.HasNext {
			t.Fatalf("unexpected global search source result: %+v", src)
		}
		if src.Results[0].Title == nil || *src.Results[0].Title != "Golden Sun" {
			t.Fatalf("unexpected title: %+v", src.Results[0])
		}

		code, body = doJSON("/api/search?q=golden&console=GBA&page=1&source=pilot_roms")
		if code != http.StatusOK {
			t.Fatalf("console search status = %d, body = %s", code, body)
		}
		if !strings.HasPrefix(consoleSearchPathSeen, "/roms/gba?") {
			t.Fatalf("expected console search to hit /roms/gba, got %q", consoleSearchPathSeen)
		}
	})

	t.Run("GET /api/game probes downloads with AllowedHosts and drops disallowed redirect", func(t *testing.T) {
		gameURL := url.QueryEscape("https://pilot.example.test/roms/gba/golden-sun")
		code, body := doJSON("/api/game?source=pilot_roms&url=" + gameURL)
		if code != http.StatusOK {
			t.Fatalf("status = %d, body = %s", code, body)
		}
		var resp domain.GameResponse
		if err := json.Unmarshal(body, &resp); err != nil {
			t.Fatalf("unmarshal /api/game: %v", err)
		}
		if resp.Game.Name == nil || *resp.Game.Name != "Golden Sun" {
			t.Fatalf("unexpected game name: %+v", resp.Game.Name)
		}
		if resp.Game.ReviewsCount == nil || *resp.Game.ReviewsCount != 142 {
			t.Fatalf("unexpected reviews_count: %+v", resp.Game.ReviewsCount)
		}
		if len(resp.Game.Screenshots) != 2 {
			t.Fatalf("expected 2 screenshots, got %d", len(resp.Game.Screenshots))
		}
		if len(resp.Game.Downloads) != 2 {
			t.Fatalf("expected 2 download entries, got %d", len(resp.Game.Downloads))
		}
		if resp.Game.Downloads[0].DownloadURL == nil || resp.Game.Downloads[0].Code == nil || !strings.HasPrefix(*resp.Game.Downloads[0].Code, "RO1-") {
			t.Fatalf("expected entry 0 verified with unified RO1 code, got %+v", resp.Game.Downloads[0])
		}
		if resp.Game.Downloads[1].DownloadURL != nil || resp.Game.Downloads[1].Code != nil {
			t.Fatalf("expected entry 1 (disallowed redirect) marked unavailable by probe, got %+v", resp.Game.Downloads[1])
		}
	})

	t.Run("GET /api/download streams allowed host and blocks disallowed redirect host", func(t *testing.T) {
		gameURL := url.QueryEscape("https://pilot.example.test/roms/gba/golden-sun")
		code, body := doJSON("/api/download?source=pilot_roms&url=" + gameURL + "&file=0")
		if code != http.StatusOK {
			t.Fatalf("allowed download status = %d, body = %s", code, body)
		}
		if string(body) != "PK\x03\x04-golden-sun-rom" {
			t.Fatalf("unexpected download payload: %q", string(body))
		}

		code, body = doJSON("/api/download?source=pilot_roms&url=" + gameURL + "&file=1")
		if code != http.StatusBadRequest {
			t.Fatalf("disallowed redirect download status = %d, want 400; body = %s", code, body)
		}
	})

	var _ ports.DownloadHostPolicyProvider = pilotProv
}
