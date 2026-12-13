package application

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"retrorb/api/internal/domain"
	"retrorb/api/internal/infrastructure/cache"
)

func strPtr(s string) *string { return &s }

type stubCatalogRepo struct {
	cat domain.ConsoleCatalog
	err error
}

func (s stubCatalogRepo) Load() (domain.ConsoleCatalog, error) {
	if s.err != nil {
		return domain.ConsoleCatalog{}, s.err
	}
	out := domain.ConsoleCatalog{
		Consoles: make([]domain.ConsoleEntry, len(s.cat.Consoles)),
	}
	for i, entry := range s.cat.Consoles {
		cp := entry
		if entry.Image != nil {
			img := *entry.Image
			cp.Image = &img
		}
		out.Consoles[i] = cp
	}
	return out, nil
}

func (s stubCatalogRepo) ResolveConsole(string) (domain.ConsoleEntry, error) {
	return domain.ConsoleEntry{}, nil
}

func TestConsoleLogoResolver_ConservativeMatchingAndPriorities(t *testing.T) {
	resolver := NewConsoleLogoResolver(nil, nil, "", nil)
	repos := [][]indexedConsoleLogo{
		{
			{
				Name:    "Nintendo Wii U.png",
				Path:    "Recommended Versions (Normal) (1 Per Platform) v2.1/Light - Color/Consoles/Nintendo Wii U.png",
				URL:     "https://raw.example/color/Nintendo%20Wii%20U.png",
				RelPath: "light - color/consoles/nintendo wii u.png",
			},
			{
				Name:    "Nintendo Wii.png",
				Path:    "Recommended Versions (Normal) (1 Per Platform) v2.1/Light - Color/Consoles/Nintendo Wii.png",
				URL:     "https://raw.example/color/Nintendo%20Wii.png",
				RelPath: "light - color/consoles/nintendo wii.png",
			},
			{
				Name:    "Nintendo Game Boy Color.png",
				Path:    "Recommended Versions (Normal) (1 Per Platform) v2.1/Light - Color/Handhelds/Nintendo Game Boy Color.png",
				URL:     "https://raw.example/color/Nintendo%20Game%20Boy%20Color.png",
				RelPath: "light - color/handhelds/nintendo game boy color.png",
			},
			{
				Name:    "Nintendo Game Boy.png",
				Path:    "Recommended Versions (Normal) (1 Per Platform) v2.1/Light - Color/Handhelds/Nintendo Game Boy.png",
				URL:     "https://raw.example/color/Nintendo%20Game%20Boy.png",
				RelPath: "light - color/handhelds/nintendo game boy.png",
			},
			{
				Name:    "Nintendo Switch 2.png",
				Path:    "Recommended Versions (Normal) (1 Per Platform) v2.1/Light - Color/Consoles/Nintendo Switch 2.png",
				URL:     "https://raw.example/color/Nintendo%20Switch%202.png",
				RelPath: "light - color/consoles/nintendo switch 2.png",
			},
			{
				Name:    "Sony PlayStation 2.png",
				Path:    "Recommended Versions (Normal) (1 Per Platform) v2.1/Black & White/Consoles/Sony PlayStation 2.png",
				URL:     "https://raw.example/bw/Sony%20PlayStation%202.png",
				RelPath: "black & white/consoles/sony playstation 2.png",
			},
			{
				Name:    "Sony PlayStation 2.png",
				Path:    "Recommended Versions (Normal) (1 Per Platform) v2.1/Light - Color/Consoles/Sony PlayStation 2.png",
				URL:     "https://raw.example/color/Sony%20PlayStation%202.png",
				RelPath: "light - color/consoles/sony playstation 2.png",
			},
			{
				Name:    "Sega Genesis.png",
				Path:    "Recommended Versions (Normal) (1 Per Platform) v2.1/Light - Color/Consoles/Sega Genesis.png",
				URL:     "https://raw.example/color/Sega%20Genesis.png",
				RelPath: "light - color/consoles/sega genesis.png",
			},
			{
				Name:    "Nintendo 3DS.png",
				Path:    "Recommended Versions (Normal) (1 Per Platform) v2.1/Light - Color/Handhelds/Nintendo 3DS.png",
				URL:     "https://raw.example/color/Nintendo%203DS.png",
				RelPath: "light - color/handhelds/nintendo 3ds.png",
			},
		},
		{
			{
				Name:    "Nintendo 3DS.png",
				Path:    "png/Nintendo 3DS.png",
				URL:     "https://raw.example/mono/Nintendo%203DS.png",
				RelPath: "nintendo 3ds.png",
			},
			{
				Name:    "Nintendo Switch.png",
				Path:    "png/Nintendo Switch.png",
				URL:     "https://raw.example/mono/Nintendo%20Switch.png",
				RelPath: "nintendo switch.png",
			},
			{
				Name:    "Atari Jaguar.png",
				Path:    "png/Atari Jaguar.png",
				URL:     "https://raw.example/mono/Atari%20Jaguar.png",
				RelPath: "atari jaguar.png",
			},
		},
	}

	cases := []struct {
		name    string
		aliases []string
		wantURL string
	}{
		{
			name:    "Nintendo Wii",
			aliases: []string{"Wii"},
			wantURL: "https://raw.example/color/Nintendo%20Wii.png",
		},
		{
			name:    "Nintendo Wii U",
			aliases: []string{"Wii U"},
			wantURL: "https://raw.example/color/Nintendo%20Wii%20U.png",
		},
		{
			name:    "Game Boy",
			aliases: []string{"Game Boy"},
			wantURL: "https://raw.example/color/Nintendo%20Game%20Boy.png",
		},
		{
			name:    "Game Boy Color",
			aliases: []string{"GBC"},
			wantURL: "https://raw.example/color/Nintendo%20Game%20Boy%20Color.png",
		},
		{
			name:    "Nintendo Switch",
			aliases: []string{"Switch"},
			wantURL: "https://raw.example/mono/Nintendo%20Switch.png",
		},
		{
			name:    "PlayStation 2",
			aliases: []string{"PS2"},
			wantURL: "https://raw.example/color/Sony%20PlayStation%202.png",
		},
		{
			name:    "Sega Genesis / Mega Drive",
			aliases: []string{"Sega Genesis / Mega Drive"},
			wantURL: "https://raw.example/color/Sega%20Genesis.png",
		},
		{
			name:    "Nintendo 3DS",
			aliases: []string{"3DS"},
			wantURL: "https://raw.example/color/Nintendo%203DS.png",
		},
		{
			name:    "Atari Jaguar",
			aliases: []string{"Atari Jaguar"},
			wantURL: "https://raw.example/mono/Atari%20Jaguar.png",
		},
		{
			name:    "Acorn 8 bit",
			aliases: []string{"Acorn 8 bit"},
			wantURL: "",
		},
	}

	for _, tc := range cases {
		entry := domain.ConsoleEntry{Name: tc.name, CorrelativeNames: tc.aliases}
		got := resolver.matchConsole(entry, repos)
		if got != tc.wantURL {
			t.Errorf("matchConsole(%q) = %q, want %q", tc.name, got, tc.wantURL)
		}
	}
}

func TestConsoleLogoResolver_TreeFallbackAndPersistentCache(t *testing.T) {
	var hits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/repos/PRO100BYTE/console-logos/git/trees/main":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"truncated": false,
				"tree": []map[string]any{
					{
						"path": "Recommended Versions (Normal) (1 Per Platform) v2.1/Light - Color/Consoles/Nintendo GameCube.png",
						"type": "blob",
					},
					{
						"path": "README.md",
						"type": "blob",
					},
				},
			})
		case "/repos/HVR88/Monochrome-Gaming-Logos/git/trees/main":
			// Force fallback to /contents recursive walker when tree is truncated.
			_ = json.NewEncoder(w).Encode(map[string]any{
				"truncated": true,
				"tree":      []any{},
			})
		case "/repos/HVR88/Monochrome-Gaming-Logos/contents/png":
			_ = json.NewEncoder(w).Encode([]map[string]any{
				{"name": "sub", "path": "png/sub", "type": "dir"},
			})
		case "/repos/HVR88/Monochrome-Gaming-Logos/contents/png/sub":
			_ = json.NewEncoder(w).Encode([]map[string]any{
				{
					"name":         "Vectrex.png",
					"path":         "png/sub/Vectrex.png",
					"type":         "file",
					"download_url": "https://cdn.example/mono/Vectrex.png",
				},
			})
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	st, err := cache.Open(t.TempDir(), 0)
	if err != nil {
		t.Fatalf("cache.Open() error = %v", err)
	}
	defer func() { _ = st.Close() }()

	newResolver := func() *ConsoleLogoResolver {
		res := NewConsoleLogoResolver(srv.Client(), st, "", nil)
		res.apiBaseURL = srv.URL
		res.rawBaseURL = srv.URL + "/raw"
		return res
	}

	entries := []domain.ConsoleEntry{
		{Name: "Nintendo GameCube", CorrelativeNames: []string{"GameCube"}, Image: strPtr("https://stale.example/gc.png")},
		{Name: "Vectrex", CorrelativeNames: []string{"Vectrex"}},
		{Name: "Unknown System", CorrelativeNames: []string{"Unknown"}, Image: strPtr("https://stale.example/unknown.png")},
	}

	r1 := newResolver()
	r1.ResolveCatalog(context.Background(), entries)

	wantGC := srv.URL + "/raw/PRO100BYTE/console-logos/main/Recommended%20Versions%20%28Normal%29%20%281%20Per%20Platform%29%20v2.1/Light%20-%20Color/Consoles/Nintendo%20GameCube.png"
	if entries[0].Image == nil || *entries[0].Image != wantGC {
		t.Fatalf("GameCube image = %v, want %q", entries[0].Image, wantGC)
	}
	if entries[1].Image == nil || *entries[1].Image != "https://cdn.example/mono/Vectrex.png" {
		t.Fatalf("Vectrex image = %v, want fallback contents URL", entries[1].Image)
	}
	if entries[2].Image != nil {
		t.Fatalf("Unknown System image = %q, want nil", *entries[2].Image)
	}
	firstRunHits := hits.Load()
	if firstRunHits == 0 {
		t.Fatalf("expected HTTP requests on cold cache")
	}

	// New resolver instance with the same LocalCache must serve 100% from disk cache (0 HTTP hits).
	r2 := newResolver()
	entries2 := []domain.ConsoleEntry{{Name: "Nintendo GameCube", CorrelativeNames: []string{"GameCube"}}}
	r2.ResolveCatalog(context.Background(), entries2)
	if hits.Load() != firstRunHits {
		t.Fatalf("expected 0 HTTP hits from persistent cache, got %d -> %d", firstRunHits, hits.Load())
	}
	if entries2[0].Image == nil || *entries2[0].Image != wantGC {
		t.Fatalf("cached GameCube image = %v, want %q", entries2[0].Image, wantGC)
	}

	// Clearing both in-memory cache and console_logos namespace forces a fresh upstream fetch.
	if err := st.Clear(context.Background(), consoleLogosCacheNamespace); err != nil {
		t.Fatalf("st.Clear(console_logos) error = %v", err)
	}
	r2.ClearCache()
	r2.ResolveCatalog(context.Background(), entries2)
	if hits.Load() <= firstRunHits {
		t.Fatalf("expected fresh HTTP requests after clearing console_logos cache")
	}
}

func TestConsoleService_WithLogoResolverAndOfflineFallback(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case strings.Contains(r.URL.Path, "PRO100BYTE/console-logos/git/trees"):
			_ = json.NewEncoder(w).Encode(map[string]any{
				"truncated": false,
				"tree": []map[string]any{
					{
						"path": "Recommended Versions (Normal) (1 Per Platform) v2.1/Light - Color/Handhelds/Nintendo DS.png",
						"type": "blob",
					},
				},
			})
		default:
			http.Error(w, "rate limited", http.StatusTooManyRequests)
		}
	}))
	defer srv.Close()

	resolver := NewConsoleLogoResolver(srv.Client(), nil, "", nil)
	resolver.apiBaseURL = srv.URL
	resolver.rawBaseURL = srv.URL + "/raw"

	repo := stubCatalogRepo{
		cat: domain.ConsoleCatalog{
			Consoles: []domain.ConsoleEntry{
				{Name: "Nintendo DS", CorrelativeNames: []string{"NDS"}, Providers: []domain.ConsoleProvider{}},
			},
		},
	}

	svc := NewConsoleService(repo).WithLogoResolver(resolver)
	got, err := svc.ListConsoles(context.Background())
	if err != nil {
		t.Fatalf("ListConsoles() error = %v", err)
	}
	if got.Consoles[0].Image == nil || !strings.Contains(*got.Consoles[0].Image, "Nintendo%20DS.png") {
		t.Fatalf("expected dynamically resolved Nintendo DS URL, got %v", got.Consoles[0].Image)
	}

	// Offline fallback: when no source responds and cache is cold, existing image field is preserved.
	offlineSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		http.Error(w, "offline", http.StatusServiceUnavailable)
	}))
	defer offlineSrv.Close()

	offlineResolver := NewConsoleLogoResolver(offlineSrv.Client(), nil, "", nil)
	offlineResolver.apiBaseURL = offlineSrv.URL
	fallbackRepo := stubCatalogRepo{
		cat: domain.ConsoleCatalog{
			Consoles: []domain.ConsoleEntry{
				{
					Name:             "Nintendo DS",
					CorrelativeNames: []string{"NDS"},
					Image:            strPtr("https://fallback.example/nds.png"),
					Providers:        []domain.ConsoleProvider{},
				},
			},
		},
	}
	offlineSvc := NewConsoleService(fallbackRepo).WithLogoResolver(offlineResolver)
	offlineCat, err := offlineSvc.ListConsoles(context.Background())
	if err != nil {
		t.Fatalf("offline ListConsoles() error = %v", err)
	}
	if offlineCat.Consoles[0].Image == nil || *offlineCat.Consoles[0].Image != "https://fallback.example/nds.png" {
		t.Fatalf("expected graceful fallback image preserved, got %v", offlineCat.Consoles[0].Image)
	}
}
