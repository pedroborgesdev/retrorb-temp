package application

import (
	"context"
	"encoding/xml"
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"retromancy/api/internal/domain"
	"retromancy/api/internal/infrastructure/cache"
	"retromancy/api/internal/infrastructure/catalog"
	"retromancy/api/internal/infrastructure/providers"
	"retromancy/api/internal/infrastructure/providers/romsfun"
	"retromancy/api/internal/infrastructure/providers/romsgames"
	"retromancy/api/internal/infrastructure/providers/romspure"
	"retromancy/api/internal/infrastructure/providers/wowroms"
	"retromancy/api/internal/ports"
)

type fakeProvider struct {
	id        string
	label     string
	domain    string
	searchFn  func(ctx context.Context, query string, page int) (domain.SearchPage, error)
	detailsFn func(ctx context.Context, url string) (domain.GameDetails, error)
	parseFn   func(html string) []domain.SearchResult
	hasNextFn func(html string, page int) bool
	enrichFn  func(ctx context.Context, results []domain.SearchResult, hasMore func() bool) []domain.SearchResult
	resolveFn func(ctx context.Context, url string, idx int, expected *string) (domain.ProviderDownload, error)
}

func (f fakeProvider) ID() string                 { return f.id }
func (f fakeProvider) Label() string              { return f.label }
func (f fakeProvider) Domain() string             { return f.domain }
func (f fakeProvider) SearchBudgetSeconds() int   { return 18 }
func (f fakeProvider) RequestTimeoutSeconds() int { return 15 }
func (f fakeProvider) RequestHeaders() map[string]string {
	return map[string]string{"User-Agent": providers.BrowserUserAgent}
}
func (f fakeProvider) Search(ctx context.Context, q string, p int) (domain.SearchPage, error) {
	return f.searchFn(ctx, q, p)
}
func (f fakeProvider) Details(ctx context.Context, u string) (domain.GameDetails, error) {
	return f.detailsFn(ctx, u)
}
func (f fakeProvider) ParseSearchResults(h string) []domain.SearchResult { return f.parseFn(h) }
func (f fakeProvider) HasNextPage(h string, p int) bool                  { return f.hasNextFn(h, p) }
func (f fakeProvider) EnrichConsoleResults(ctx context.Context, r []domain.SearchResult, hm func() bool) []domain.SearchResult {
	if f.enrichFn != nil {
		return f.enrichFn(ctx, r, hm)
	}
	return r
}

type fakeAIClient struct {
	fn func(ctx context.Context, apiKey string, model *string, title string, console *string, src *string) (domain.DescribeResponse, error)
}

func (f fakeAIClient) GenerateDescription(ctx context.Context, apiKey string, model *string, title string, console *string, src *string) (domain.DescribeResponse, error) {
	return f.fn(ctx, apiKey, model, title, console, src)
}

type doerFunc func(*http.Request) (*http.Response, error)

func (f doerFunc) Do(r *http.Request) (*http.Response, error) { return f(r) }

func TestSearchService_PartialFailureDoesNotFailAggregateOrLeakSecret(t *testing.T) {
	reg := providers.NewRegistry(
		fakeProvider{
			id: "romsfun", label: "RomsFun", domain: "romsfun.com",
			searchFn: func(_ context.Context, _ string, page int) (domain.SearchPage, error) {
				title := "A"
				return domain.SearchPage{Results: []domain.SearchResult{{Title: &title}}, Page: page}, nil
			},
		},
		fakeProvider{
			id: "romspure", label: "RomsPure", domain: "romspure.cc",
			searchFn: func(_ context.Context, _ string, _ int) (domain.SearchPage, error) {
				return domain.SearchPage{}, errors.New("Internal token should not be exposed")
			},
		},
	)

	svc := NewSearchService(reg, nil, nil)
	resp, err := svc.Search(context.Background(), domain.ConsoleQuery{Query: "Pokemon", Page: 1})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(resp.Sources) != 2 {
		t.Fatalf("expected 2 sources, got %d", len(resp.Sources))
	}
	if resp.Sources["romspure"].Error == nil || strings.Contains(*resp.Sources["romspure"].Error, "Internal token") {
		t.Fatalf("expected safe error message, got %v", resp.Sources["romspure"].Error)
	}
	if len(resp.Sources["romsfun"].Results) != 1 || *resp.Sources["romsfun"].Results[0].Title != "A" {
		t.Fatalf("unexpected romsfun results: %+v", resp.Sources["romsfun"].Results)
	}
}

func TestSearchService_ConsoleFilteredQueriesAndPreFilters(t *testing.T) {
	catalogPath := filepath.Join("..", "..", "..", "contexto", "consoles-definitive.json")
	if _, err := os.Stat(catalogPath); err != nil {
		t.Fatalf("missing catalog fixture: %v", err)
	}
	repo := catalog.NewFileRepository(catalogPath)

	var seenRequests []string
	mockClient := func(_ time.Duration) ports.HTTPDoer {
		return doerFunc(func(req *http.Request) (*http.Response, error) {
			seenRequests = append(seenRequests, req.URL.String())
			u := req.URL.String()
			switch {
			case strings.Contains(u, "romspure.cc/browse-roms/"):
				return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader("<html></html>"))}, nil
			case strings.Contains(u, "wowroms.com/en/roms/list"):
				body := `<li class="element"><a class="title-5" title="Black Sigil" href="https://wowroms.com/en/roms/nintendo-ds/black-sigil/123.html">Black Sigil</a></li><li class="element"><a class="title-5" title="Wrong" href="https://wowroms.com/en/roms/gameboy/black/456.html">Wrong</a></li><li class="next"><a href="?search=black&amp;page=2">Next</a></li>`
				return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(body))}, nil
			case strings.Contains(u, "www.romsgames.net/search/"):
				body := `<a class="shadow-lg" href="/nintendo-ds-rom-pokemon-black/"><img alt="Pokemon Black"></a><a class="shadow-lg" href="/playstation-2-rom-black/"><img alt="Black"></a>`
				return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(body))}, nil
			default:
				return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader("<html>No JSON-LD</html>"))}, nil
			}
		})
	}

	reg := providers.NewRegistry(
		romsfun.NewProvider(mockClient),
		romspure.NewProvider(mockClient),
		romsgames.NewProvider(mockClient),
		wowroms.NewProvider(mockClient),
	)
	svc := NewSearchService(reg, repo, mockClient)

	t.Run("romspure forwards hidden console id and popular sort", func(t *testing.T) {
		seenRequests = nil
		src := "romspure"
		resp, err := svc.Search(context.Background(), domain.ConsoleQuery{Query: "black", ConsoleName: "PS2", Source: &src, Page: 2})
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if resp.Sources["romspure"].Error != nil || len(seenRequests) != 1 {
			t.Fatalf("unexpected response/requests: resp=%+v seen=%v", resp, seenRequests)
		}
		if !strings.Contains(seenRequests[0], "romspure.cc/browse-roms/page/2/") ||
			!strings.Contains(seenRequests[0], "console=2990") ||
			!strings.Contains(seenRequests[0], "sort=popular") {
			t.Fatalf("missing console filter params in URL: %s", seenRequests[0])
		}
	})

	t.Run("wowroms keeps console from URL when card omits it", func(t *testing.T) {
		src := "wowroms"
		resp, err := svc.Search(context.Background(), domain.ConsoleQuery{Query: "black", ConsoleName: "Nintendo DS", Source: &src, Page: 1})
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		ds := resp.Sources["wowroms"]
		if !ds.Pagination.HasNext || len(ds.Results) != 1 || *ds.Results[0].Title != "Black Sigil" {
			t.Fatalf("unexpected wowroms results: %+v", ds)
		}
	})

	t.Run("romsgames filters URLs before enrichment and skips page 2", func(t *testing.T) {
		seenRequests = nil
		src := "romsgames"
		resp, err := svc.Search(context.Background(), domain.ConsoleQuery{Query: "black", ConsoleName: "PS2", Source: &src, Page: 1})
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		rg := resp.Sources["romsgames"]
		if rg.Pagination.HasNext || len(rg.Results) != 1 || *rg.Results[0].Title != "Black" {
			t.Fatalf("unexpected romsgames results: %+v", rg)
		}
		if len(seenRequests) != 2 || !strings.HasSuffix(seenRequests[1], "/playstation-2-rom-black/") {
			t.Fatalf("expected enrichment only for PS2 URL, got %v", seenRequests)
		}

		seenRequests = nil
		resp2, err := svc.Search(context.Background(), domain.ConsoleQuery{Query: "black", ConsoleName: "PS2", Source: &src, Page: 2})
		if err != nil || len(seenRequests) != 0 || len(resp2.Sources["romsgames"].Results) != 0 {
			t.Fatalf("expected unpaginated page 2 to avoid HTTP calls, got seen=%v resp=%+v", seenRequests, resp2)
		}
	})
}

func TestAIService_TokenPrecedenceAndValidation(t *testing.T) {
	var seenKey string
	svc := NewAIService(fakeAIClient{
		fn: func(_ context.Context, apiKey string, _ *string, _ string, _ *string, _ *string) (domain.DescribeResponse, error) {
			seenKey = apiKey
			desc := "ok"
			return domain.DescribeResponse{Available: true, Description: &desc, Model: "openai/gpt-oss-120b"}, nil
		},
	}, "hf_env_secret")

	title := "EarthBound"
	if _, err := svc.DescribeGame(context.Background(), domain.DescribeRequest{Title: &title}); err != nil || seenKey != "hf_env_secret" {
		t.Fatalf("expected env fallback token, got key=%q err=%v", seenKey, err)
	}

	bodyKey := "hf_body"
	if _, err := svc.DescribeGame(context.Background(), domain.DescribeRequest{HeaderToken: "hf_hdr", APIKey: &bodyKey, Title: &title}); err != nil || seenKey != "hf_hdr" {
		t.Fatalf("expected header precedence, got key=%q err=%v", seenKey, err)
	}

	var _ xml.Attr
}

type progressiveFakeProvider struct {
	fakeProvider
	streamFn func(ctx context.Context, url string, emit func(domain.GameDetails)) (domain.GameDetails, error)
}

func (p progressiveFakeProvider) DetailsStream(
	ctx context.Context,
	url string,
	emit func(domain.GameDetails),
) (domain.GameDetails, error) {
	return p.streamFn(ctx, url, emit)
}

func TestGameService_StreamDetailsStagesCodesAndCache(t *testing.T) {
	calls := 0
	name := "Chrono Trigger"
	file := "chrono.zip"
	dlURL := "https://files.romsfun.com/chrono.zip"

	reg := providers.NewRegistry(progressiveFakeProvider{
		fakeProvider: fakeProvider{id: "romsfun", label: "RomsFun", domain: "romsfun.com"},
		streamFn: func(_ context.Context, _ string, emit func(domain.GameDetails)) (domain.GameDetails, error) {
			calls++
			base := domain.GameDetails{Name: &name}
			if emit != nil {
				emit(base)
			}
			withList := base
			withList.Downloads = []domain.DownloadDetails{{Filename: &file}}
			if emit != nil {
				emit(withList)
			}
			final := base
			final.Downloads = []domain.DownloadDetails{{Filename: &file, DownloadURL: &dlURL}}
			return final, nil
		},
	})

	svc := NewGameService(reg, nil)
	gameURL := "https://romsfun.com/roms/super-nintendo/chrono-trigger.html"

	var stages []string
	var payloads []domain.GameResponse
	resp, err := svc.StreamDetails(context.Background(), "romsfun", gameURL, func(stage string, r domain.GameResponse) {
		stages = append(stages, stage)
		payloads = append(payloads, r)
	})
	if err != nil {
		t.Fatalf("StreamDetails failed: %v", err)
	}
	if calls != 1 {
		t.Fatalf("expected 1 provider call, got %d", calls)
	}
	if strings.Join(stages, ",") != "details,downloads,done" {
		t.Fatalf("expected stages details,downloads,done; got %v", stages)
	}
	if len(payloads[0].Game.Downloads) != 0 {
		t.Fatalf("expected no downloads in details stage, got %+v", payloads[0].Game.Downloads)
	}
	if len(payloads[1].Game.Downloads) != 1 || payloads[1].Game.Downloads[0].Code != nil {
		t.Fatalf("expected unresolved download without code in downloads stage, got %+v", payloads[1].Game.Downloads)
	}
	if len(resp.Game.Downloads) != 1 || resp.Game.Downloads[0].Code == nil || !strings.HasPrefix(*resp.Game.Downloads[0].Code, "RO1-") {
		t.Fatalf("expected RO1 code in final response, got %+v", resp.Game.Downloads)
	}

	var cachedStages []string
	cachedResp, err := svc.StreamDetails(context.Background(), "romsfun", gameURL, func(stage string, _ domain.GameResponse) {
		cachedStages = append(cachedStages, stage)
	})
	if err != nil {
		t.Fatalf("cached StreamDetails failed: %v", err)
	}
	if calls != 1 {
		t.Fatalf("expected cache hit without second provider call, got calls=%d", calls)
	}
	if strings.Join(cachedStages, ",") != "done" || cachedResp.Game.Name == nil || *cachedResp.Game.Name != name {
		t.Fatalf("unexpected cached stream result: stages=%v resp=%+v", cachedStages, cachedResp)
	}
}

func TestGameService_DoesNotCodeDownloadWithoutURL(t *testing.T) {
	name := "Mario Kart 7"
	filename := "Mario Kart 7.3ds"
	reg := providers.NewRegistry(fakeProvider{
		id: "vimm", label: "Vimm's Lair", domain: "vimm.net",
		detailsFn: func(context.Context, string) (domain.GameDetails, error) {
			return domain.GameDetails{
				Name: &name,
				Downloads: []domain.DownloadDetails{{
					Filename: &filename,
				}},
			}, nil
		},
	})

	response, err := NewGameService(reg, nil).GetDetails(
		context.Background(),
		"vimm",
		"https://vimm.net/vault/97893",
	)
	if err != nil {
		t.Fatalf("GetDetails() error = %v", err)
	}
	if len(response.Game.Downloads) != 1 {
		t.Fatalf("Downloads = %+v, want one managed file", response.Game.Downloads)
	}
	download := response.Game.Downloads[0]
	if download.DownloadURL != nil || download.Code != nil {
		t.Fatalf("unavailable download must have neither URL nor code: %+v", download)
	}
}

type trackingReadCloser struct {
	readCalled   atomic.Bool
	closedCalled atomic.Bool
}

func (t *trackingReadCloser) Read(_ []byte) (int, error) {
	t.readCalled.Store(true)
	return 0, io.EOF
}

func (t *trackingReadCloser) Close() error {
	t.closedCalled.Store(true)
	return nil
}

type fakeDownloadOpener func(ctx context.Context, url string, opts ports.OpenPinnedOptions) (io.ReadCloser, int, http.Header, error)

func (f fakeDownloadOpener) OpenPinned(ctx context.Context, url string, opts ports.OpenPinnedOptions) (io.ReadCloser, int, http.Header, error) {
	return f(ctx, url, opts)
}

func TestGameService_ProbesDownloadsAndMarksRefusedUnavailable(t *testing.T) {
	name := "Super Metroid"
	f0 := "metroid-ok.zip"
	f1 := "metroid-403.zip"
	u0 := "https://cdn.romsfun.com/metroid-ok.zip"
	u1 := "https://cdn.romsfun.com/metroid-403.zip"

	reg := providers.NewRegistry(progressiveFakeProvider{
		fakeProvider: fakeProvider{id: "romsfun", label: "RomsFun", domain: "romsfun.com"},
		streamFn: func(_ context.Context, _ string, emit func(domain.GameDetails)) (domain.GameDetails, error) {
			d := domain.GameDetails{Name: &name}
			if emit != nil {
				emit(providers.CloneGameDetails(d))
			}
			d.Downloads = []domain.DownloadDetails{
				{Filename: &f0},
				{Filename: &f1},
			}
			if emit != nil {
				emit(providers.CloneGameDetails(d))
			}
			d.Downloads[1].DownloadURL = &u1
			if emit != nil {
				emit(providers.CloneGameDetails(d))
			}
			d.Downloads[0].DownloadURL = &u0
			if emit != nil {
				emit(providers.CloneGameDetails(d))
			}
			return d, nil
		},
	})

	tracker := &trackingReadCloser{}
	opener := fakeDownloadOpener(func(_ context.Context, target string, _ ports.OpenPinnedOptions) (io.ReadCloser, int, http.Header, error) {
		if target == u1 {
			return nil, 0, nil, domain.BadGateway("O servidor remoto recusou o download (HTTP 403).", nil)
		}
		return tracker, http.StatusOK, http.Header{}, nil
	})

	svc := NewGameService(reg, opener)
	gameURL := "https://romsfun.com/roms/super-nintendo/super-metroid.html"

	var emitted []domain.GameResponse
	finalResp, err := svc.StreamDetails(context.Background(), "romsfun", gameURL, func(_ string, r domain.GameResponse) {
		emitted = append(emitted, r)
	})
	if err != nil {
		t.Fatalf("StreamDetails failed: %v", err)
	}

	if !tracker.closedCalled.Load() || tracker.readCalled.Load() {
		t.Fatalf("expected probe to close body without reading bytes: closed=%v read=%v", tracker.closedCalled.Load(), tracker.readCalled.Load())
	}

	for idx, ev := range emitted {
		if len(ev.Game.Downloads) > 1 {
			if ev.Game.Downloads[1].DownloadURL != nil || ev.Game.Downloads[1].Code != nil {
				t.Fatalf("event %d leaked refused download_url or code: %+v", idx, ev.Game.Downloads[1])
			}
		}
	}

	if len(finalResp.Game.Downloads) != 2 {
		t.Fatalf("expected 2 downloads, got %d", len(finalResp.Game.Downloads))
	}
	if finalResp.Game.Downloads[0].DownloadURL == nil || *finalResp.Game.Downloads[0].DownloadURL != u0 || finalResp.Game.Downloads[0].Code == nil {
		t.Fatalf("expected file 0 verified with URL and RO1 code, got %+v", finalResp.Game.Downloads[0])
	}
	if finalResp.Game.Downloads[1].DownloadURL != nil || finalResp.Game.Downloads[1].Code != nil {
		t.Fatalf("expected file 1 marked unavailable (nil URL and nil Code), got %+v", finalResp.Game.Downloads[1])
	}
}

type customConsoleProvider struct {
	fakeProvider
	consoleSearchFn func(ctx context.Context, entry domain.ConsoleEntry, mapping domain.ConsoleProvider, query string, page int) (domain.SearchPage, error)
}

func (c customConsoleProvider) SearchConsole(
	ctx context.Context,
	entry domain.ConsoleEntry,
	mapping domain.ConsoleProvider,
	query string,
	page int,
) (domain.SearchPage, error) {
	return c.consoleSearchFn(ctx, entry, mapping, query, page)
}

func TestPlugAndPlayFifthProvider_SearchConsoleGameAndRomCode(t *testing.T) {
	gameURL := "https://customroms.example/games/gba/golden-sun"
	dlURL := "https://cdn.customroms.example/golden-sun.zip"
	title := "Golden Sun"
	consoleName := "Game Boy Advance"
	file := "Golden Sun.zip"

	fifth := customConsoleProvider{
		fakeProvider: fakeProvider{
			id:     "customsrc",
			label:  "CustomSrc",
			domain: "customroms.example",
			searchFn: func(_ context.Context, _ string, page int) (domain.SearchPage, error) {
				return domain.SearchPage{
					Results: []domain.SearchResult{{Title: &title, URL: &gameURL, Console: &consoleName}},
					Page:    page,
				}, nil
			},
			detailsFn: func(_ context.Context, _ string) (domain.GameDetails, error) {
				return domain.GameDetails{
					Name:      &title,
					Downloads: []domain.DownloadDetails{{Filename: &file, DownloadURL: &dlURL}},
				}, nil
			},
		},
		consoleSearchFn: func(_ context.Context, _ domain.ConsoleEntry, _ domain.ConsoleProvider, _ string, page int) (domain.SearchPage, error) {
			return domain.SearchPage{
				Results: []domain.SearchResult{{Title: &title, URL: &gameURL, Console: &consoleName}},
				Page:    page,
			}, nil
		},
	}

	reg := providers.NewRegistry(fifth)

	// Custom catalog containing the 5th provider validates cleanly through NewFileRepositoryForRegistry
	tmpDir := t.TempDir()
	catFile := filepath.Join(tmpDir, "consoles.json")
	catJSON := `{"consoles":[{"name":"Game Boy Advance","correlative_names":["GBA"],"providers":[{"name":"customsrc","console_name":"GBA","consult":{"method":"GET","url":"https://customroms.example/list","params":{"sys":"GBA"},"search":{"param":"keyword"},"pagination":{"mode":"query","page_param":"p"}}}]}]}`
	if err := os.WriteFile(catFile, []byte(catJSON), 0o600); err != nil {
		t.Fatalf("write temp catalog: %v", err)
	}
	repo := catalog.NewFileRepositoryForRegistry(catFile, reg)

	searchSvc := NewSearchService(reg, repo, nil)
	resConsole, err := searchSvc.Search(context.Background(), domain.ConsoleQuery{Query: "golden", ConsoleName: "GBA", Page: 1})
	if err != nil {
		t.Fatalf("console search for 5th provider failed: %v", err)
	}
	if len(resConsole.Sources["customsrc"].Results) != 1 {
		t.Fatalf("expected 1 console result from 5th provider, got %+v", resConsole.Sources["customsrc"])
	}

	gameSvc := NewGameService(reg, nil)
	downloadSvc := NewDownloadService(reg, nil)
	romSvc := NewRomCodeService(reg, gameSvc, downloadSvc)

	gameResp, err := gameSvc.GetDetails(context.Background(), "customsrc", gameURL)
	if err != nil {
		t.Fatalf("GetDetails for 5th provider failed: %v", err)
	}
	if len(gameResp.Game.Downloads) != 1 || gameResp.Game.Downloads[0].Code == nil {
		t.Fatalf("expected automatic RO1 code on 5th provider, got %+v", gameResp.Game.Downloads)
	}
	code := *gameResp.Game.Downloads[0].Code
	if !strings.HasPrefix(code, "RO1-") {
		t.Fatalf("expected unified RO1- prefix, got %q", code)
	}

	decoded, err := romSvc.Decode(code)
	if err != nil {
		t.Fatalf("RomCodeService.Decode failed on 5th provider code: %v", err)
	}
	if decoded.Source != "customsrc" || decoded.GameURL != gameURL || decoded.Label != "CustomSrc" {
		t.Fatalf("unexpected decoded RomRef: %+v", decoded)
	}
}

type policyFakeProvider struct {
	fakeProvider
	allowedDownloadHosts []string
}

func (p policyFakeProvider) AllowedDownloadHosts() []string {
	out := make([]string, len(p.allowedDownloadHosts))
	copy(out, p.allowedDownloadHosts)
	return out
}

func TestDownloadAndGameServices_PropagateAllowedDownloadHosts(t *testing.T) {
	gameURL := "https://example.com/games/chrono"
	dlURL := "https://downloads.example.com/chrono.zip"
	title := "Chrono"
	file := "chrono.zip"
	wantHosts := []string{"downloads.example.com", "cdn.example.com"}

	policyProv := policyFakeProvider{
		fakeProvider: fakeProvider{
			id:     "example_roms",
			label:  "Example ROMs",
			domain: "example.com",
			detailsFn: func(_ context.Context, _ string) (domain.GameDetails, error) {
				return domain.GameDetails{
					Name: &title,
					Downloads: []domain.DownloadDetails{{
						Filename:    &file,
						DownloadURL: &dlURL,
					}},
				}, nil
			},
		},
		allowedDownloadHosts: wantHosts,
	}
	plainProv := fakeProvider{
		id:     "plain_roms",
		label:  "Plain ROMs",
		domain: "plain.example",
		detailsFn: func(_ context.Context, _ string) (domain.GameDetails, error) {
			u := "https://cdn.plain.example/file.zip"
			return domain.GameDetails{
				Name: &title,
				Downloads: []domain.DownloadDetails{{
					Filename:    &file,
					DownloadURL: &u,
				}},
			}, nil
		},
	}

	reg := providers.NewRegistry(policyProv, plainProv)

	t.Run("DownloadService forwards AllowedHosts for policy provider", func(t *testing.T) {
		var gotOpts ports.OpenPinnedOptions
		opener := fakeDownloadOpener(func(_ context.Context, _ string, opts ports.OpenPinnedOptions) (io.ReadCloser, int, http.Header, error) {
			gotOpts = opts
			return io.NopCloser(strings.NewReader("zip")), http.StatusOK, http.Header{}, nil
		})
		svc := NewDownloadService(reg, opener)
		stream, err := svc.OpenDownload(context.Background(), "example_roms", gameURL, 0, nil, "")
		if err != nil {
			t.Fatalf("OpenDownload failed: %v", err)
		}
		_ = stream.Body.Close()
		if len(gotOpts.AllowedHosts) != 2 || gotOpts.AllowedHosts[0] != wantHosts[0] || gotOpts.AllowedHosts[1] != wantHosts[1] {
			t.Fatalf("AllowedHosts = %v, want %v", gotOpts.AllowedHosts, wantHosts)
		}
	})

	t.Run("DownloadService leaves AllowedHosts empty for non-policy provider", func(t *testing.T) {
		var gotOpts ports.OpenPinnedOptions
		opener := fakeDownloadOpener(func(_ context.Context, _ string, opts ports.OpenPinnedOptions) (io.ReadCloser, int, http.Header, error) {
			gotOpts = opts
			return io.NopCloser(strings.NewReader("zip")), http.StatusOK, http.Header{}, nil
		})
		svc := NewDownloadService(reg, opener)
		stream, err := svc.OpenDownload(context.Background(), "plain_roms", "https://plain.example/game/1", 0, nil, "")
		if err != nil {
			t.Fatalf("OpenDownload failed: %v", err)
		}
		_ = stream.Body.Close()
		if len(gotOpts.AllowedHosts) != 0 {
			t.Fatalf("AllowedHosts = %v, want empty", gotOpts.AllowedHosts)
		}
	})

	t.Run("GameService probes forward AllowedHosts for policy provider", func(t *testing.T) {
		var gotOpts ports.OpenPinnedOptions
		opener := fakeDownloadOpener(func(_ context.Context, _ string, opts ports.OpenPinnedOptions) (io.ReadCloser, int, http.Header, error) {
			gotOpts = opts
			return io.NopCloser(strings.NewReader("")), http.StatusOK, http.Header{}, nil
		})
		svc := NewGameService(reg, opener)
		resp, err := svc.GetDetails(context.Background(), "example_roms", gameURL)
		if err != nil {
			t.Fatalf("GetDetails failed: %v", err)
		}
		if len(resp.Game.Downloads) != 1 || resp.Game.Downloads[0].DownloadURL == nil {
			t.Fatalf("expected verified download, got %+v", resp.Game.Downloads)
		}
		if len(gotOpts.AllowedHosts) != 2 || gotOpts.AllowedHosts[0] != wantHosts[0] || gotOpts.AllowedHosts[1] != wantHosts[1] {
			t.Fatalf("probe AllowedHosts = %v, want %v", gotOpts.AllowedHosts, wantHosts)
		}
		if resp.Game.Downloads[0].Provider != "example_roms" || resp.Game.Downloads[0].ProviderLabel != "Example ROMs" {
			t.Fatalf("expected provider attribution on DownloadDetails, got %+v", resp.Game.Downloads[0])
		}
	})
}

func TestSearchService_ReturnsSimilarityGroupsAndGroupResults(t *testing.T) {
	t1 := "Pokémon Sapphire Version (USA)"
	t2 := "Pokemon Saphire"
	c := "Game Boy Advance"
	u1 := "https://romsfun.com/roms/gba/sapphire.html"
	u2 := "https://romspure.cc/roms/gba/saphire/"

	p1 := fakeProvider{
		id: "romsfun", label: "RomsFun", domain: "romsfun.com",
		searchFn: func(_ context.Context, _ string, p int) (domain.SearchPage, error) {
			return domain.SearchPage{
				Page:    p,
				Results: []domain.SearchResult{{Title: &t1, URL: &u1, Console: &c}},
			}, nil
		},
	}
	p2 := fakeProvider{
		id: "romspure", label: "RomsPure", domain: "romspure.cc",
		searchFn: func(_ context.Context, _ string, p int) (domain.SearchPage, error) {
			return domain.SearchPage{
				Page:    p,
				Results: []domain.SearchResult{{Title: &t2, URL: &u2, Console: &c}},
			}, nil
		},
	}

	svc := NewSearchService(providers.NewRegistry(p1, p2), nil, nil)
	resp, err := svc.Search(context.Background(), domain.ConsoleQuery{Query: "sapphire", Page: 1})
	if err != nil {
		t.Fatalf("Search failed: %v", err)
	}
	if len(resp.Groups) != 1 || len(resp.Groups[0].Variants) != 2 {
		t.Fatalf("expected 1 merged group across providers, got %+v", resp.Groups)
	}
	if resp.Groups[0].MetadataSource.Policy != "first_provider" || resp.Groups[0].MetadataSource.Provider != "romsfun" {
		t.Fatalf("expected first_provider=romsfun policy, got %+v", resp.Groups[0].MetadataSource)
	}
	if resp.Groups[0].CanonicalQuery == "" {
		t.Fatalf("expected canonical_query populated for LaunchBox lookup readiness")
	}

	grouped := svc.GroupResults(context.Background(), domain.GroupRequest{
		Items: []domain.GroupInputItem{
			{Provider: "romsfun", Result: domain.SearchResult{Title: &t1, URL: &u1, Console: &c}},
			{Provider: "romspure", Result: domain.SearchResult{Title: &t2, URL: &u2, Console: &c}},
		},
	})
	if grouped.MetadataPolicy != "first_provider" || len(grouped.Groups) != 1 {
		t.Fatalf("unexpected GroupResults response: %+v", grouped)
	}
}

func TestSearchGlobalCanonicalizesConsoleNamesAndGroupsAcrossAliases(t *testing.T) {
	catalogPath := filepath.Join("..", "..", "..", "contexto", "consoles-definitive.json")
	repo := catalog.NewFileRepository(catalogPath)

	title1 := "Pokemon Sapphire (USA)"
	title2 := "Pokemon Sapphire"
	aliasVimm := "Nintendo Game Boy Advance"
	aliasRomsfun := "Gameboy Advance"
	u1 := "https://vimm.net/vault/5629"
	u2 := "https://romsfun.com/roms/game-boy-advance/pokemon-sapphire.html"

	p1 := fakeProvider{
		id: "vimm", label: "Vimm's Lair", domain: "vimm.net",
		searchFn: func(_ context.Context, _ string, p int) (domain.SearchPage, error) {
			return domain.SearchPage{
				Page:    p,
				Results: []domain.SearchResult{{Title: &title1, URL: &u1, Console: &aliasVimm}},
			}, nil
		},
	}
	p2 := fakeProvider{
		id: "romsfun", label: "RomsFun", domain: "romsfun.com",
		searchFn: func(_ context.Context, _ string, p int) (domain.SearchPage, error) {
			return domain.SearchPage{
				Page:    p,
				Results: []domain.SearchResult{{Title: &title2, URL: &u2, Console: &aliasRomsfun}},
			}, nil
		},
	}

	svc := NewSearchService(providers.NewRegistry(p1, p2), repo, nil)
	resp, err := svc.Search(context.Background(), domain.ConsoleQuery{Query: "sapphire", Page: 1})
	if err != nil {
		t.Fatalf("Search failed: %v", err)
	}
	for _, src := range []string{"vimm", "romsfun"} {
		got := resp.Sources[src].Results[0].Console
		if got == nil || *got != "Game Boy Advance" {
			t.Fatalf("source %s Console = %v, want %q", src, got, "Game Boy Advance")
		}
	}
	if len(resp.Groups) != 1 {
		t.Fatalf("expected 1 merged group across canonicalized aliases, got %d (%+v)", len(resp.Groups), resp.Groups)
	}
	if resp.Groups[0].Platform == nil || *resp.Groups[0].Platform != "Game Boy Advance" || len(resp.Groups[0].Variants) != 2 {
		t.Fatalf("unexpected merged group: platform=%v variants=%d", resp.Groups[0].Platform, len(resp.Groups[0].Variants))
	}
}

func TestGroupResultsCanonicalizesConsoleAliases(t *testing.T) {
	catalogPath := filepath.Join("..", "..", "..", "contexto", "consoles-definitive.json")
	repo := catalog.NewFileRepository(catalogPath)
	svc := NewSearchService(providers.NewRegistry(), repo, nil)

	title1 := "Pokemon Sapphire (USA)"
	title2 := "Pokemon Sapphire"
	alias1 := "Nintendo Game Boy Advance"
	alias2 := "GBA"
	u1 := "https://vimm.net/vault/5629"
	u2 := "https://romsfun.com/roms/game-boy-advance/pokemon-sapphire.html"

	grouped := svc.GroupResults(context.Background(), domain.GroupRequest{
		Items: []domain.GroupInputItem{
			{Provider: "vimm", ProviderLabel: "Vimm's Lair", Result: domain.SearchResult{Title: &title1, URL: &u1, Console: &alias1}},
			{Provider: "romsfun", ProviderLabel: "RomsFun", Result: domain.SearchResult{Title: &title2, URL: &u2, Console: &alias2}},
		},
	})
	if len(grouped.Groups) != 1 || grouped.Groups[0].Platform == nil || *grouped.Groups[0].Platform != "Game Boy Advance" || len(grouped.Groups[0].Variants) != 2 {
		t.Fatalf("expected 1 merged group with Platform=\"Game Boy Advance\" and 2 variants, got %+v", grouped.Groups)
	}
}

type ruleCustomConsoleProvider struct {
	customConsoleProvider
}

func (ruleCustomConsoleProvider) CatalogHost() string { return "custom.example" }
func (ruleCustomConsoleProvider) MatchesConsoleURL(_ string, _ domain.ConsoleProvider) bool {
	return true
}
func (ruleCustomConsoleProvider) PreFilterBeforeEnrich() bool { return false }

func TestSearchService_ConsoleSearchRestoresCanonicalNameWhenMappingUsesShortCode(t *testing.T) {
	gameURL := "https://custom.example/vault/1234"
	title := "Pokemon Platinum Version"

	prov := ruleCustomConsoleProvider{
		customConsoleProvider: customConsoleProvider{
			fakeProvider: fakeProvider{
				id:     "short_code_prov",
				label:  "ShortCode",
				domain: "custom.example",
			},
			consoleSearchFn: func(_ context.Context, _ domain.ConsoleEntry, _ domain.ConsoleProvider, _ string, page int) (domain.SearchPage, error) {
				// Simulate a provider returning Console == nil (e.g. Vimm search table)
				return domain.SearchPage{
					Results: []domain.SearchResult{{Title: &title, URL: &gameURL}},
					Page:    page,
					HasNext: true,
				}, nil
			},
		},
	}

	reg := providers.NewRegistry(prov)
	tmpDir := t.TempDir()
	catFile := filepath.Join(tmpDir, "consoles.json")
	catJSON := `{"consoles":[{"name":"Nintendo DS","correlative_names":["Nintendo DS"],"providers":[{"name":"short_code_prov","console_name":"DS","consult":{"method":"GET","url":"https://custom.example/vault/DS","params":{"p":"list","system":"DS"},"pagination":{"mode":"query","page_param":"page"},"search":{"param":"q","paginated":false}}}]}]}`
	if err := os.WriteFile(catFile, []byte(catJSON), 0o600); err != nil {
		t.Fatalf("write temp catalog: %v", err)
	}
	repo := catalog.NewFileRepositoryForRegistry(catFile, reg)
	svc := NewSearchService(reg, repo, nil)

	resp, err := svc.Search(context.Background(), domain.ConsoleQuery{
		Query:       "",
		ConsoleName: "Nintendo DS",
		Page:        1,
	})
	if err != nil {
		t.Fatalf("Search(Nintendo DS) failed: %v", err)
	}
	src := resp.Sources["short_code_prov"]
	if len(src.Results) != 1 {
		t.Fatalf("expected 1 preserved result when mapping uses short code 'DS', got %+v", src.Results)
	}
	if src.Results[0].Console == nil || *src.Results[0].Console != "Nintendo DS" {
		t.Fatalf("expected canonical console 'Nintendo DS', got %v", src.Results[0].Console)
	}
}

type fakeEnricher struct {
	ready   bool
	calls   int
	lastHint ports.GameLookupHint
}

func (f *fakeEnricher) IsReady() bool { return f.ready }

func (f *fakeEnricher) EnrichGroupedGames(_ context.Context, groups []domain.GroupedGame) []domain.GroupedGame {
	out := make([]domain.GroupedGame, len(groups))
	copy(out, groups)
	lbIcon := "https://images.launchbox-app.com/pokemon-sapphire.jpg"
	lbID := int64(555)
	stars := 4.8
	for i := range out {
		out[i].Icon = &lbIcon
		out[i].LaunchBoxID = &lbID
		out[i].StarsRate = &stars
		out[i].MetadataSource = domain.GroupMetadataSource{
			Provider: "launchbox",
			Label:    "LaunchBox",
			Policy:   "launchbox_with_fallback",
			Note:     "Metadados enriquecidos via LaunchBox",
		}
	}
	return out
}

func (f *fakeEnricher) EnrichGameDetails(_ context.Context, details domain.GameDetails, hint ports.GameLookupHint) domain.GameDetails {
	f.calls++
	f.lastHint = hint
	lbName := "Pokémon Sapphire Version"
	lbDesc := "LaunchBox canonical overview"
	lbID := int64(555)
	src := "launchbox"
	details.Name = &lbName
	details.Description = &lbDesc
	details.LaunchBoxID = &lbID
	details.MetadataSource = &src
	return details
}

func TestSearchAndGameService_LaunchBoxEnricherPolicyAndStagePreservation(t *testing.T) {
	t1 := "Pokemon Sapphire (USA)"
	c := "Game Boy Advance"
	u1 := "https://romsfun.com/roms/gba/sapphire.html"
	provIcon := "https://romsfun.com/sapphire.jpg"

	enricher := &fakeEnricher{ready: true}
	p1 := progressiveFakeProvider{
		fakeProvider: fakeProvider{
			id: "romsfun", label: "RomsFun", domain: "romsfun.com",
			searchFn: func(_ context.Context, _ string, p int) (domain.SearchPage, error) {
				return domain.SearchPage{
					Page:    p,
					Results: []domain.SearchResult{{Title: &t1, URL: &u1, Console: &c, Icon: &provIcon}},
				}, nil
			},
		},
		streamFn: func(_ context.Context, _ string, emit func(domain.GameDetails)) (domain.GameDetails, error) {
			name := "Pokemon Sapphire (USA)"
			pub := "Nintendo"
			fn := "sapphire.gba"
			dl := "https://files.romsfun.com/sapphire.gba"
			d1 := domain.GameDetails{Name: &name, Publisher: &pub}
			emit(providers.CloneGameDetails(d1))
			d2 := d1
			d2.Downloads = []domain.DownloadDetails{{Filename: &fn, DownloadURL: &dl}}
			emit(providers.CloneGameDetails(d2))
			return d2, nil
		},
	}

	reg := providers.NewRegistry(p1)
	searchSvc := NewSearchService(reg, nil, nil).WithMetadataEnricher(enricher)
	grouped := searchSvc.GroupResults(context.Background(), domain.GroupRequest{
		Items: []domain.GroupInputItem{
			{Provider: "romsfun", Result: domain.SearchResult{Title: &t1, URL: &u1, Console: &c, Icon: &provIcon}},
		},
	})
	if grouped.MetadataPolicy != "launchbox_with_fallback" || len(grouped.Groups) != 1 {
		t.Fatalf("expected launchbox_with_fallback policy, got %+v", grouped)
	}
	if grouped.Groups[0].MetadataSource.Provider != "launchbox" || grouped.Groups[0].LaunchBoxID == nil || *grouped.Groups[0].LaunchBoxID != 555 {
		t.Fatalf("expected LaunchBox enriched group metadata, got %+v", grouped.Groups[0])
	}

	gameSvc := NewGameService(reg, nil).WithMetadataEnricher(enricher)
	hint := ports.GameLookupHint{Title: "Pokemon Sapphire", Platform: "Game Boy Advance"}
	var stages []string
	resp, err := gameSvc.StreamDetailsWithHint(context.Background(), "romsfun", u1, hint, func(stage string, r domain.GameResponse) {
		stages = append(stages, stage)
		if r.Game.LaunchBoxID == nil || *r.Game.LaunchBoxID != 555 {
			t.Fatalf("stage %s expected LaunchBox enrichment, got %+v", stage, r.Game)
		}
	})
	if err != nil {
		t.Fatalf("StreamDetailsWithHint failed: %v", err)
	}
	if len(stages) != 3 {
		t.Fatalf("expected 3 streamed stages, got %v", stages)
	}
	if enricher.calls != 1 {
		t.Fatalf("expected LaunchBox enricher called once per request, got %d", enricher.calls)
	}
	if enricher.lastHint.Platform != "Game Boy Advance" {
		t.Fatalf("expected platform hint forwarded, got %+v", enricher.lastHint)
	}
	// LaunchBox overrides Name/Description, provider Publisher fallback & Downloads link/ROM code remain intact
	if resp.Game.Description == nil || *resp.Game.Description != "LaunchBox canonical overview" {
		t.Fatalf("expected LaunchBox description, got %v", resp.Game.Description)
	}
	if resp.Game.Publisher == nil || *resp.Game.Publisher != "Nintendo" {
		t.Fatalf("expected provider Publisher fallback kept, got %v", resp.Game.Publisher)
	}
	if len(resp.Game.Downloads) != 1 || resp.Game.Downloads[0].Code == nil {
		t.Fatalf("expected provider DownloadDetails + RO code preserved, got %+v", resp.Game.Downloads)
	}
}

type fakeCachedAIClient struct {
	calls atomic.Int32
}

func (f *fakeCachedAIClient) GenerateDescription(
	_ context.Context,
	_ string,
	model *string,
	title string,
	_ *string,
	_ *string,
) (domain.DescribeResponse, error) {
	n := f.calls.Add(1)
	m := "test-model"
	if model != nil && *model != "" {
		m = *model
	}
	desc := "Generated overview #" + string(rune('0'+n)) + " for " + title
	return domain.DescribeResponse{
		Available:   true,
		Description: &desc,
		Model:       m,
	}, nil
}

func TestLocalCache_SearchGameMetaWithoutDownloadsAndAI(t *testing.T) {
	localCache, err := cache.Open(t.TempDir(), 10<<20)
	if err != nil {
		t.Fatalf("open cache: %v", err)
	}
	defer localCache.Close()

	// 1. SearchService caches successful provider pages and skips cache when Refresh=true.
	var searchCalls atomic.Int32
	title := "Chrono Trigger"
	gameURL := "https://romsfun.com/roms/snes/chrono.html"
	prov := progressiveFakeProvider{
		fakeProvider: fakeProvider{
			id: "romsfun", label: "RomsFun", domain: "romsfun.com",
			searchFn: func(_ context.Context, _ string, p int) (domain.SearchPage, error) {
				searchCalls.Add(1)
				return domain.SearchPage{
					Page:    p,
					Results: []domain.SearchResult{{Title: &title, URL: &gameURL}},
				}, nil
			},
		},
		streamFn: func(_ context.Context, _ string, emit func(domain.GameDetails)) (domain.GameDetails, error) {
			name := "Chrono Trigger"
			desc := "Live provider overview"
			fn := "chrono.sfc"
			dlURL := "https://cdn.romsfun.com/fresh-token-123/chrono.sfc"
			d := domain.GameDetails{
				Name:        &name,
				Description: &desc,
				Downloads:   []domain.DownloadDetails{{Filename: &fn, DownloadURL: &dlURL}},
			}
			emit(providers.CloneGameDetails(d))
			return d, nil
		},
	}

	reg := providers.NewRegistry(prov)
	searchSvc := NewSearchService(reg, nil, nil).WithCache(localCache)

	ctx := context.Background()
	if _, err := searchSvc.Search(ctx, domain.ConsoleQuery{Query: "chrono", Page: 1}); err != nil {
		t.Fatalf("first search failed: %v", err)
	}
	if _, err := searchSvc.Search(ctx, domain.ConsoleQuery{Query: "chrono", Page: 1}); err != nil {
		t.Fatalf("cached search failed: %v", err)
	}
	if searchCalls.Load() != 1 {
		t.Fatalf("expected 1 upstream search call after cache hit, got %d", searchCalls.Load())
	}
	if _, err := searchSvc.Search(ctx, domain.ConsoleQuery{Query: "chrono", Page: 1, Refresh: true}); err != nil {
		t.Fatalf("refresh search failed: %v", err)
	}
	if searchCalls.Load() != 2 {
		t.Fatalf("expected Refresh=true to bypass cache and hit upstream again, got %d", searchCalls.Load())
	}

	// 2. GameService caches metadata WITHOUT download links, emits cached details first, and fetches fresh downloads.
	gameSvc := NewGameService(reg, nil).WithCache(localCache)
	if _, err := gameSvc.GetDetails(ctx, "romsfun", gameURL); err != nil {
		t.Fatalf("first GetDetails failed: %v", err)
	}

	var storedMeta domain.GameDetails
	if !localCache.GetJSON(ctx, "game_meta", gameMetaCacheKey("romsfun", gameURL), &storedMeta) {
		t.Fatalf("expected game_meta cached in localCache")
	}
	if len(storedMeta.Downloads) != 0 {
		t.Fatalf("download links must NEVER be persisted in localCache, got %+v", storedMeta.Downloads)
	}

	// Force clear RAM cache so second StreamDetails hits disk cache.GameService emits cached details immediately.
	gameSvc.ClearCache()
	var stageOrder []string
	var firstStageHasDownloads bool
	resp, err := gameSvc.StreamDetails(ctx, "romsfun", gameURL, func(stage string, r domain.GameResponse) {
		stageOrder = append(stageOrder, stage)
		if len(stageOrder) == 1 && len(r.Game.Downloads) > 0 {
			firstStageHasDownloads = true
		}
	})
	if err != nil {
		t.Fatalf("second StreamDetails failed: %v", err)
	}
	if len(stageOrder) < 2 || stageOrder[0] != "details" || firstStageHasDownloads {
		t.Fatalf("expected instant cached details stage with empty downloads first, got stages=%v firstDownloads=%v", stageOrder, firstStageHasDownloads)
	}
	if len(resp.Game.Downloads) != 1 || resp.Game.Downloads[0].DownloadURL == nil {
		t.Fatalf("expected fresh live downloads on final stage, got %+v", resp.Game.Downloads)
	}

	// 3. AIService caches description and bypasses cache on ForceRefresh=true.
	aiClient := &fakeCachedAIClient{}
	aiSvc := NewAIService(aiClient, "hf_server_token").WithCache(localCache)
	if _, err := aiSvc.DescribeGame(ctx, domain.DescribeRequest{Title: &title}); err != nil {
		t.Fatalf("first DescribeGame failed: %v", err)
	}
	if _, err := aiSvc.DescribeGame(ctx, domain.DescribeRequest{Title: &title}); err != nil {
		t.Fatalf("cached DescribeGame failed: %v", err)
	}
	if aiClient.calls.Load() != 1 {
		t.Fatalf("expected 1 AI call when served from cache, got %d", aiClient.calls.Load())
	}
	if _, err := aiSvc.DescribeGame(ctx, domain.DescribeRequest{Title: &title, ForceRefresh: true}); err != nil {
		t.Fatalf("ForceRefresh DescribeGame failed: %v", err)
	}
	if aiClient.calls.Load() != 2 {
		t.Fatalf("expected ForceRefresh=true to invoke AI again, got %d", aiClient.calls.Load())
	}

	// Cached entry is served offline/without API token (using fallback key regardless of model param).
	aiNoToken := NewAIService(&fakeCachedAIClient{}, "").WithCache(localCache)
	requestedModel := "other/model"
	cachedResp, err := aiNoToken.DescribeGame(ctx, domain.DescribeRequest{Title: &title, Model: &requestedModel})
	if err != nil {
		t.Fatalf("expected cached AI response without token, got err: %v", err)
	}
	if !cachedResp.Available || cachedResp.Description == nil {
		t.Fatalf("expected available cached AI description, got %+v", cachedResp)
	}
}
