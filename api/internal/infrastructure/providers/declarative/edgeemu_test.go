package declarative

import (
	"context"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"retrorb/api/internal/domain"
	"retrorb/api/internal/infrastructure/netsec"
)

func edgeEmuManifest(t *testing.T) Manifest {
	t.Helper()
	data, err := os.ReadFile(filepath.Join("testdata", "edgeemu", "edgeemu.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	m, err := DecodeManifest(strings.NewReader(string(data)))
	if err != nil {
		t.Fatal(err)
	}
	if err := Validate(m); err != nil {
		t.Fatal(err)
	}
	return m
}

func TestEdgeEmuDetailsSupportsDirectFileFormats(t *testing.T) {
	m := edgeEmuManifest(t)
	runner := NewRequestRunner(RequestRunnerOptions{
		AllowedHosts: []string{"edgeemu.net"},
		Resolver:     staticResolver(map[string][]string{"edgeemu.net": {"93.184.216.34"}}),
		TransportFactory: func(_, _ string) http.RoundTripper {
			t.Fatal("details must not fetch the game file as HTML")
			return nil
		},
	})
	p, err := NewProviderWithRunner(m, runner)
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		path, name, console, fileType string
	}{
		{"nintendo-gamecube/Super%20Mario%20Strikers%20%28USA%29.rvz", "Super Mario Strikers (USA)", "Nintendo GameCube", "RVZ"},
		{"nintendo-gameboy-advance/Legend%20of%20Zelda%2C%20The%20-%20The%20Minish%20Cap%20%28USA%29.zip", "Legend of Zelda, The - The Minish Cap (USA)", "Game Boy Advance", "ZIP"},
		// Synthetic title verifies that only the final extension is removed.
		{"nintendo-gamecube/Game.Version%202%20%28USA%29.RVZ", "Game.Version 2 (USA)", "Nintendo GameCube", "RVZ"},
	} {
		t.Run(tc.path, func(t *testing.T) {
			gameURL := "https://edgeemu.net/download/" + tc.path
			details, err := p.Details(context.Background(), gameURL)
			if err != nil {
				t.Fatal(err)
			}
			if details.Name == nil || *details.Name != tc.name || details.Console == nil || *details.Console != tc.console || len(details.Downloads) != 1 {
				t.Fatalf("unexpected direct file details: %+v", details)
			}
			file := details.Downloads[0]
			u, err := url.Parse(gameURL)
			if err != nil {
				t.Fatal(err)
			}
			wantFilename := u.Path[strings.LastIndex(u.Path, "/")+1:]
			if file.Filename == nil || *file.Filename != wantFilename || file.Type == nil || *file.Type != tc.fileType || file.DownloadURL == nil || *file.DownloadURL != gameURL {
				t.Fatalf("unexpected direct file: %+v", file)
			}
			resolved, err := p.ResolveDownload(context.Background(), gameURL, 0, file.Filename)
			wantURL, normalizeErr := netsec.NormalizeDownloadURL(gameURL)
			if normalizeErr != nil {
				t.Fatal(normalizeErr)
			}
			if err != nil || resolved.Filename != wantFilename || resolved.URL != wantURL {
				t.Fatalf("unexpected resolution: %+v, %v", resolved, err)
			}
		})
	}
}

func TestEdgeEmuCapturedSearchAndDirectDownloads(t *testing.T) {
	m := edgeEmuManifest(t)
	var requests []url.Values
	runner := NewRequestRunner(RequestRunnerOptions{
		Resolver:     staticResolver(map[string][]string{"edgeemu.net": {"2606:4700:4700::1111", "93.184.216.34"}}),
		AllowedHosts: []string{"edgeemu.net"},
		Headers:      m.Provider.Headers,
		TransportFactory: func(ip, hostname string) http.RoundTripper {
			if ip != "93.184.216.34" || hostname != "edgeemu.net" {
				t.Fatalf("expected pinned IPv4 for dual-stack host, got %s %s", ip, hostname)
			}
			return roundTripFunc(func(req *http.Request) (*http.Response, error) {
				if req.Method != http.MethodPost || req.URL.String() != "https://edgeemu.net/search.php" {
					t.Fatalf("unexpected request (must never fetch a ZIP as HTML): %s %s", req.Method, req.URL)
				}
				if req.Header.Get("Content-Type") != "application/x-www-form-urlencoded" || req.Header.Get("Origin") != "https://edgeemu.net" {
					t.Fatalf("unexpected form headers: %v", req.Header)
				}
				if err := req.ParseForm(); err != nil {
					t.Fatal(err)
				}
				requests = append(requests, req.PostForm)
				fixture := "search.html"
				switch req.PostForm.Get("search") {
				case "zelda":
					if req.PostForm.Get("system") != "nintendo-gameboy-advance" {
						t.Fatalf("console filter was lost: %v", req.PostForm)
					}
					fixture = "console-search.html"
				case "":
					fixture = "console-empty.html"
				case "retrorb-no-result-82b957c4":
					fixture = "empty.html"
				}
				body, err := os.ReadFile(filepath.Join("testdata", "edgeemu", fixture))
				if err != nil {
					t.Fatal(err)
				}
				return &http.Response{StatusCode: 200, Header: http.Header{"Content-Type": {"text/html; charset=utf-8"}}, Body: io.NopCloser(strings.NewReader(string(body)))}, nil
			})
		},
	})
	p, err := NewProviderWithRunner(m, runner)
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	global, err := p.Search(ctx, "pokemon", 1)
	if err != nil {
		t.Fatal(err)
	}
	if len(global.Results) != 100 || global.HasNext || requests[0].Get("system") != "all" {
		t.Fatalf("unexpected global search: results=%d hasNext=%v form=%v", len(global.Results), global.HasNext, requests[0])
	}
	first := global.Results[0]
	if first.Title == nil || *first.Title != "Pokemon - Black Version (USA, Europe) (NDSi Enhanced)" || first.Console == nil || *first.Console != "Nintendo DS" || first.Size == nil || *first.Size != "105.58MB" || first.Downloads == nil || *first.Downloads != 6500 {
		t.Fatalf("unexpected first result: %+v", first)
	}

	set, err := BuildSet([]Manifest{m}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(set.ConsoleMappings) != 44 || set.Definitions[0].LogoURL != "https://edgeemu.net/img/logo.png" {
		t.Fatalf("unexpected console mappings or logo: %+v", set.Definitions)
	}
	mapping := set.ConsoleMappings["Game Boy Advance"][0]
	if mapping.Consult.Search.Param != "search" || mapping.Consult.Params["system"] != "nintendo-gameboy-advance" || *mapping.Consult.Search.Paginated {
		t.Fatalf("invalid console discovery metadata: %+v", mapping)
	}
	console := domain.ConsoleEntry{Name: "Game Boy Advance"}
	filtered, err := p.SearchConsole(ctx, console, mapping, "zelda", 1)
	if err != nil {
		t.Fatal(err)
	}
	if len(filtered.Results) != 12 || filtered.HasNext {
		t.Fatalf("unexpected console search: results=%d hasNext=%v", len(filtered.Results), filtered.HasNext)
	}
	game := filtered.Results[0]
	if game.Console == nil || *game.Console != "Game Boy Advance" || game.Size == nil || *game.Size != "7.23MB" || game.Downloads == nil || *game.Downloads != 1534 || game.URL == nil {
		t.Fatalf("unexpected console result: %+v", game)
	}
	url := *game.URL
	beforeDetails := len(requests)
	var snapshots int
	details, err := p.DetailsStream(ctx, url, func(domain.GameDetails) { snapshots++ })
	if err != nil {
		t.Fatal(err)
	}
	if snapshots == 0 || len(requests) != beforeDetails || details.Name == nil || *details.Name != "Legend of Zelda, The - The Minish Cap (USA)" || details.Console == nil || *details.Console != "Game Boy Advance" || len(details.Downloads) != 1 {
		t.Fatalf("unexpected direct file details: %+v", details)
	}
	download := details.Downloads[0]
	if download.Filename == nil || *download.Filename != "Legend of Zelda, The - The Minish Cap (USA).zip" || download.Type == nil || *download.Type != "ZIP" || download.DownloadURL == nil || *download.DownloadURL != url {
		t.Fatalf("unexpected download: %+v", download)
	}
	resolved, err := p.ResolveDownload(ctx, url, 0, download.Filename)
	if err != nil {
		t.Fatal(err)
	}
	if resolved.URL != url || resolved.Method != "GET" || resolved.Filename != *download.Filename || len(requests) != beforeDetails {
		t.Fatalf("invalid direct file resolution: %+v", resolved)
	}
	if _, err := p.ResolveDownload(ctx, url, 1, nil); err == nil {
		t.Fatal("out-of-bounds file accepted")
	}
	wrongName := "other.zip"
	if _, err := p.ResolveDownload(ctx, url, 0, &wrongName); err == nil {
		t.Fatal("changed filename accepted")
	}
	if _, err := p.Details(ctx, strings.Replace(url, "edgeemu.net", "evil.example", 1)); err == nil {
		t.Fatal("external result host accepted")
	}
	if _, err := p.Details(ctx, "https://edgeemu.net/browse/nintendo-gameboy-advance"); err == nil {
		t.Fatal("non-download URL accepted")
	}
	if len(p.AllowedDownloadHosts()) != 1 || p.AllowedDownloadHosts()[0] != "edgeemu.net" || p.DownloadProbePolicy().Skip {
		t.Fatal("download host/availability protections must remain enabled")
	}

	browse, err := p.SearchConsole(ctx, console, mapping, "", 1)
	if err != nil || len(browse.Results) != 2 || requests[len(requests)-1].Get("search") != "" || requests[len(requests)-1].Get("system") != "nintendo-gameboy-advance" {
		t.Fatalf("empty-query console browse failed: %+v %v", browse, err)
	}
	empty, err := p.Search(ctx, "retrorb-no-result-82b957c4", 1)
	if err != nil || len(empty.Results) != 0 || empty.HasNext {
		t.Fatalf("empty search failed: %+v %v", empty, err)
	}

	// URL-encoded user input must remain one form value, never override system.
	query := "zelda & system=all+é?"
	if _, err := p.SearchConsole(ctx, console, mapping, query, 1); err != nil {
		t.Fatal(err)
	}
	form := requests[len(requests)-1]
	if len(form) != 2 || form.Get("search") != query || form.Get("system") != "nintendo-gameboy-advance" {
		t.Fatalf("form input escaped incorrectly: %v", form)
	}
	beforePage2 := len(requests)
	page2, err := p.Search(ctx, "pokemon", 2)
	if err != nil || len(page2.Results) != 0 || page2.HasNext {
		t.Fatalf("unexpected second global page: %+v %v", page2, err)
	}
	page2, err = p.SearchConsole(ctx, console, mapping, "zelda", 2)
	if err != nil || len(page2.Results) != 0 || page2.HasNext || len(requests) != beforePage2 {
		t.Fatalf("unpaginated console search repeated the request: %+v %v", page2, err)
	}
}
