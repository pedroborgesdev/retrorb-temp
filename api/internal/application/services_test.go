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
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"retrorb/api/internal/domain"
	"retrorb/api/internal/infrastructure/cache"
	"retrorb/api/internal/infrastructure/catalog"
	"retrorb/api/internal/infrastructure/netsec"
	"retrorb/api/internal/infrastructure/providers"
	"retrorb/api/internal/infrastructure/providers/romsfun"
	"retrorb/api/internal/infrastructure/providers/romsgames"
	"retrorb/api/internal/infrastructure/providers/romspure"
	"retrorb/api/internal/infrastructure/providers/wowroms"
	captchasession "retrorb/api/internal/infrastructure/session"
	"retrorb/api/internal/ports"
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
	catalogPath := filepath.Join("..", "..", "..", "data", "consoles-definitive.json")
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
	if _, err := svc.DescribeGame(context.Background(), domain.DescribeRequest{Provider: "api", Title: &title}); err != nil || seenKey != "hf_env_secret" {
		t.Fatalf("expected env fallback token, got key=%q err=%v", seenKey, err)
	}

	bodyKey := "hf_body"
	if _, err := svc.DescribeGame(context.Background(), domain.DescribeRequest{Provider: "api", HeaderToken: "hf_hdr", APIKey: &bodyKey, Title: &title}); err != nil || seenKey != "hf_hdr" {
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

func TestDownloadProbeSession_CloudflareChallengeIsPerFileAndHost(t *testing.T) {
	urls := []string{
		"https://sto2.romsforever.co/working.zip",
		"https://sto2.romsforever.co/challenged.zip",
		"https://sto2.romsforever.co/forbidden.zip",
		"https://other.example.com/challenged.zip",
	}
	downloads := make([]domain.DownloadDetails, len(urls))
	for i := range urls {
		downloads[i].DownloadURL = &urls[i]
	}
	opener := fakeDownloadOpener(func(_ context.Context, target string, _ ports.OpenPinnedOptions) (io.ReadCloser, int, http.Header, error) {
		if target == urls[0] {
			return io.NopCloser(strings.NewReader("")), http.StatusOK, nil, nil
		}
		statusErr := &netsec.RemoteHTTPStatusError{
			StatusCode:          http.StatusForbidden,
			CloudflareChallenge: target != urls[2],
		}
		return nil, 0, nil, domain.BadGateway("O servidor remoto recusou o download.", statusErr)
	})
	session := newDownloadProbeSession(opener, nil, []string{"sto2.romsforever.co"}, "browser_2captcha", nil)
	session.waitAll(context.Background(), "https://romspure.cc/roms/example", downloads)
	verified := session.filterVerified(domain.GameDetails{Downloads: downloads}).Downloads

	if verified[0].DownloadURL == nil || *verified[0].DownloadURL != urls[0] || verified[0].AvailabilityReason != "" {
		t.Fatalf("working file should remain available: %+v", verified[0])
	}
	if verified[1].DownloadURL != nil || verified[1].AvailabilityReason != "cloudflare_challenge" {
		t.Fatalf("challenged declared host should show its reason: %+v", verified[1])
	}
	if !verified[1].CanResolveChallenge {
		t.Fatalf("configured challenge resolver should be offered for this file: %+v", verified[1])
	}
	for _, i := range []int{2, 3} {
		if verified[i].DownloadURL != nil || verified[i].AvailabilityReason != "" {
			t.Fatalf("file %d should be unavailable without a Cloudflare reason: %+v", i, verified[i])
		}
	}
}

func TestDownloadProbeSession_ResolvesCloudflareBeforeMakingFileAvailable(t *testing.T) {
	downloadURL := "https://sto2.romsforever.co/challenged.zip"
	downloads := []domain.DownloadDetails{{DownloadURL: &downloadURL}}
	var requests atomic.Int32
	opener := fakeDownloadOpener(func(_ context.Context, _ string, opts ports.OpenPinnedOptions) (io.ReadCloser, int, http.Header, error) {
		requests.Add(1)
		if opts.ChallengeResolver == "browser_2captcha" && len(opts.ChallengeHosts) == 1 && opts.ChallengeHosts[0] == "sto2.romsforever.co" {
			return io.NopCloser(strings.NewReader("")), http.StatusPartialContent, nil, nil
		}
		return nil, 0, nil, domain.BadGateway("challenge", &netsec.RemoteHTTPStatusError{StatusCode: http.StatusForbidden, CloudflareChallenge: true})
	})
	probe := newDownloadProbeSession(opener, nil, []string{"sto2.romsforever.co"}, "browser_2captcha", nil)
	ctx := captchasession.WithCaptchaAPIKey(context.Background(), "test-key")
	probe.waitAll(ctx, "https://romspure.cc/roms/example", downloads)
	verified := probe.filterVerified(domain.GameDetails{Downloads: downloads}).Downloads
	if len(verified) != 1 || verified[0].DownloadURL == nil || verified[0].AvailabilityReason != "" {
		t.Fatalf("file should be available after automatic resolution: %+v", verified)
	}
	if requests.Load() != 2 {
		t.Fatalf("expected initial probe and automatic retry, got %d requests", requests.Load())
	}
}

type fakeBusyRetryPolicy struct{}

func (fakeBusyRetryPolicy) DownloadRetryAttempts(host string) int {
	if host == "sto2.romsforever.co" {
		return 3
	}
	return 0
}

func (fakeBusyRetryPolicy) IsDownloadBusyStatus(host string, status int) bool {
	return host == "sto2.romsforever.co" && status == http.StatusServiceUnavailable
}

type fakeRetryProvider struct {
	fakeProvider
	fakeBusyRetryPolicy
}

func TestDownloadServicePassesProviderRetryLimitToEngineTarget(t *testing.T) {
	fileURL := "https://sto2.romsforever.co/file.zip"
	filename := "file.zip"
	provider := fakeRetryProvider{fakeProvider: fakeProvider{
		id: "romspure", label: "RomsPure", domain: "romspure.cc",
		detailsFn: func(context.Context, string) (domain.GameDetails, error) {
			return domain.GameDetails{Downloads: []domain.DownloadDetails{{Filename: &filename, DownloadURL: &fileURL}}}, nil
		},
	}}
	service := NewDownloadService(providers.NewRegistry(provider), nil)
	target, err := service.ResolveTarget(context.Background(), "romspure", "https://romspure.cc/roms/example/", 0, &filename)
	if err != nil {
		t.Fatalf("resolve target: %v", err)
	}
	if target.RetryAttempts != 3 {
		t.Fatalf("target retry attempts = %d, want 3", target.RetryAttempts)
	}
}

func TestDownloadProbeSession_KeepsConfiguredBusyFileAvailable(t *testing.T) {
	urls := []string{"https://sto2.romsforever.co/busy.zip", "https://other.example.com/busy.zip"}
	downloads := []domain.DownloadDetails{{DownloadURL: &urls[0]}, {DownloadURL: &urls[1]}}
	var probes atomic.Int32
	opener := fakeDownloadOpener(func(_ context.Context, _ string, _ ports.OpenPinnedOptions) (io.ReadCloser, int, http.Header, error) {
		probes.Add(1)
		return nil, 0, nil, domain.BadGateway("busy", &netsec.RemoteHTTPStatusError{StatusCode: http.StatusServiceUnavailable, RetryAfter: 300 * time.Second})
	})
	probe := newDownloadProbeSession(opener, nil, nil, "", fakeBusyRetryPolicy{})
	probe.waitAll(context.Background(), "https://romspure.cc/roms/example", downloads)
	verified := probe.filterVerified(domain.GameDetails{Downloads: downloads}).Downloads
	if verified[0].DownloadURL == nil || verified[0].AvailabilityReason != "" {
		t.Fatalf("declared busy file should remain available: %+v", verified[0])
	}
	if verified[1].DownloadURL != nil {
		t.Fatalf("undeclared host should remain unavailable: %+v", verified[1])
	}
	if probes.Load() != 2 {
		t.Fatalf("game-details probe retried busy responses: %d requests for 2 files", probes.Load())
	}
}

type fakeChallengeProvider struct{ fakeProvider }

func (fakeChallengeProvider) DownloadChallengeHosts() []string {
	return []string{"sto2.romsforever.co"}
}
func (fakeChallengeProvider) DownloadChallengeResolver() string { return "browser_2captcha" }

type progressiveChallengeProvider struct {
	fakeChallengeProvider
	providerFinished chan struct{}
}

func (p progressiveChallengeProvider) DetailsStream(_ context.Context, gameURL string, emit func(domain.GameDetails)) (domain.GameDetails, error) {
	details, err := p.Details(context.Background(), gameURL)
	if err != nil {
		return domain.GameDetails{}, err
	}
	emit(domain.GameDetails{Name: details.Name})
	emit(details)
	close(p.providerFinished)
	return details, nil
}

func TestGameService_DoesNotBlockProviderExtractionWhileSolvingChallenge(t *testing.T) {
	downloadURL := "https://sto2.romsforever.co/file.zip"
	providerFinished := make(chan struct{})
	provider := progressiveChallengeProvider{
		fakeChallengeProvider: fakeChallengeProvider{fakeProvider: fakeProvider{
			id: "romspure", label: "RomsPure", domain: "romspure.cc",
			detailsFn: func(context.Context, string) (domain.GameDetails, error) {
				return domain.GameDetails{Downloads: []domain.DownloadDetails{{DownloadURL: &downloadURL}}}, nil
			},
		}},
		providerFinished: providerFinished,
	}
	opener := fakeDownloadOpener(func(ctx context.Context, _ string, opts ports.OpenPinnedOptions) (io.ReadCloser, int, http.Header, error) {
		select {
		case <-providerFinished:
		case <-ctx.Done():
			return nil, 0, nil, ctx.Err()
		}
		return io.NopCloser(strings.NewReader("")), http.StatusOK, nil, nil
	})
	svc := NewGameService(providers.NewRegistry(provider), opener)
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	result, err := svc.GetDetails(ctx, "romspure", "https://romspure.cc/roms/example")
	if err != nil || len(result.Game.Downloads) != 1 || result.Game.Downloads[0].DownloadURL == nil {
		t.Fatalf("provider extraction and eventual verification should both finish: %+v, %v", result, err)
	}
}

func TestGameService_DoesNotReuseUnlockedDetailsWithoutCaptchaKey(t *testing.T) {
	downloadURL := "https://sto2.romsforever.co/file.zip"
	provider := fakeChallengeProvider{fakeProvider: fakeProvider{
		id: "romspure", label: "RomsPure", domain: "romspure.cc",
		detailsFn: func(context.Context, string) (domain.GameDetails, error) {
			return domain.GameDetails{Downloads: []domain.DownloadDetails{{DownloadURL: &downloadURL}}}, nil
		},
	}}
	opener := fakeDownloadOpener(func(ctx context.Context, _ string, opts ports.OpenPinnedOptions) (io.ReadCloser, int, http.Header, error) {
		if opts.ChallengeResolver == "browser_2captcha" && captchasession.CaptchaAPIKeyFromContext(ctx) != "" {
			return io.NopCloser(strings.NewReader("")), http.StatusPartialContent, nil, nil
		}
		return nil, 0, nil, domain.BadGateway("challenge", &netsec.RemoteHTTPStatusError{StatusCode: http.StatusForbidden, CloudflareChallenge: true})
	})
	svc := NewGameService(providers.NewRegistry(provider), opener)
	gameURL := "https://romspure.cc/roms/example"
	unlocked, err := svc.GetDetails(captchasession.WithCaptchaAPIKey(context.Background(), "test-key"), "romspure", gameURL)
	if err != nil || unlocked.Game.Downloads[0].DownloadURL == nil {
		t.Fatalf("configured key should unlock the file: %+v, %v", unlocked, err)
	}
	locked, err := svc.GetDetails(context.Background(), "romspure", gameURL)
	if err != nil || locked.Game.Downloads[0].DownloadURL != nil {
		t.Fatalf("unlocked details must not be reused without a key: %+v, %v", locked, err)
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
	if resp.Groups[0].MetadataSource.Policy != "none" || resp.Groups[0].MetadataSource.Provider != "none" {
		t.Fatalf("expected none metadata policy without LaunchBox, got %+v", resp.Groups[0].MetadataSource)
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
	if grouped.MetadataPolicy != "none" || len(grouped.Groups) != 1 {
		t.Fatalf("unexpected GroupResults response: %+v", grouped)
	}
}

func TestSearchGlobalCanonicalizesConsoleNamesAndGroupsAcrossAliases(t *testing.T) {
	catalogPath := filepath.Join("..", "..", "..", "data", "consoles-definitive.json")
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
	catalogPath := filepath.Join("..", "..", "..", "data", "consoles-definitive.json")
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
	ready    bool
	calls    int
	lastHint ports.GameLookupHint
}

func (f *fakeEnricher) IsReady() bool { return f.ready }

func (f *fakeEnricher) EnrichSearchResults(_ context.Context, results []domain.SearchResult, _ string) []domain.SearchResult {
	out := make([]domain.SearchResult, len(results))
	copy(out, results)
	lbTitle := "Pokémon Sapphire Version"
	lbIcon := "https://images.launchbox-app.com/pokemon-sapphire.jpg"
	lbID := int64(555)
	stars := 4.8
	src := "launchbox"
	for i := range out {
		r := out[i]
		if r.Title != nil && *r.Title != "" && r.OriginalTitle == nil {
			orig := *r.Title
			r.OriginalTitle = &orig
		}
		if r.Icon != nil && *r.Icon != "" && r.OriginalIcon == nil {
			origIcon := *r.Icon
			r.OriginalIcon = &origIcon
		}
		r.Title = &lbTitle
		r.Icon = &lbIcon
		r.LaunchBoxID = &lbID
		r.StarsRate = &stars
		r.MetadataSource = &src
		out[i] = r
	}
	return out
}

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
			Policy:   "launchbox",
			Note:     "Metadata provided by LaunchBox.",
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
	if grouped.MetadataPolicy != "launchbox" || len(grouped.Groups) != 1 {
		t.Fatalf("expected launchbox policy, got %+v", grouped)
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

	// Global search enriches per-source results (for by_provider mode) while keeping grouped variants raw.
	globalResp, err := searchSvc.Search(context.Background(), domain.ConsoleQuery{Query: "sapphire", Page: 1})
	if err != nil {
		t.Fatalf("global Search failed: %v", err)
	}
	srcItems := globalResp.Sources["romsfun"].Results
	if len(srcItems) != 1 {
		t.Fatalf("expected 1 global result, got %d", len(srcItems))
	}
	if srcItems[0].Title == nil || *srcItems[0].Title != "Pokémon Sapphire Version" {
		t.Fatalf("expected LaunchBox title on source result, got %v", srcItems[0].Title)
	}
	if srcItems[0].OriginalTitle == nil || *srcItems[0].OriginalTitle != t1 {
		t.Fatalf("expected OriginalTitle %q preserved, got %v", t1, srcItems[0].OriginalTitle)
	}
	if srcItems[0].Icon == nil || *srcItems[0].Icon != "https://images.launchbox-app.com/pokemon-sapphire.jpg" {
		t.Fatalf("expected LaunchBox icon on source result, got %v", srcItems[0].Icon)
	}
	if srcItems[0].OriginalIcon == nil || *srcItems[0].OriginalIcon != provIcon {
		t.Fatalf("expected OriginalIcon %q preserved, got %v", provIcon, srcItems[0].OriginalIcon)
	}
	if srcItems[0].LaunchBoxID == nil || *srcItems[0].LaunchBoxID != 555 || srcItems[0].MetadataSource == nil || *srcItems[0].MetadataSource != "launchbox" {
		t.Fatalf("expected LaunchBox metadata fields on source result, got %+v", srcItems[0])
	}
	if len(globalResp.Groups) != 1 || globalResp.Groups[0].Variants[0].OriginalTitle != t1 || globalResp.Groups[0].Variants[0].Icon == nil || *globalResp.Groups[0].Variants[0].Icon != provIcon {
		t.Fatalf("expected grouped variant to preserve raw provider title/icon, got %+v", globalResp.Groups)
	}

	// Console-filtered search also enriches per-source results.
	vimmURL := "https://vimm.net/vault/5627"
	vimmConsoleProv := customConsoleProvider{
		fakeProvider: fakeProvider{id: "vimm_flaresolverr", label: "Vimm", domain: "vimm.net"},
		consoleSearchFn: func(_ context.Context, _ domain.ConsoleEntry, _ domain.ConsoleProvider, _ string, page int) (domain.SearchPage, error) {
			return domain.SearchPage{
				Page:    page,
				Results: []domain.SearchResult{{Title: &t1, URL: &vimmURL, Console: &c, Icon: nil}},
			}, nil
		},
	}
	catReg := providers.NewRegistry(vimmConsoleProv)
	catDir := t.TempDir()
	catPath := filepath.Join(catDir, "consoles.json")
	catBody := `{"consoles":[{"name":"Game Boy Advance","correlative_names":["GBA"],"providers":[{"name":"vimm_flaresolverr","console_name":"GBA","consult":{"method":"GET","url":"https://vimm.net/vault/","params":{"p":"list","system":"GBA"},"search":{"param":"q"},"pagination":{"mode":"query","page_param":"page"}}}]}]}`
	if err := os.WriteFile(catPath, []byte(catBody), 0o600); err != nil {
		t.Fatalf("write temp catalog: %v", err)
	}
	catRepo := catalog.NewFileRepositoryForRegistry(catPath, catReg)
	consoleSearchSvc := NewSearchService(catReg, catRepo, nil).WithMetadataEnricher(enricher)
	consoleResp, err := consoleSearchSvc.Search(context.Background(), domain.ConsoleQuery{Query: "sapphire", ConsoleName: "GBA", Page: 1})
	if err != nil {
		t.Fatalf("console Search failed: %v", err)
	}
	consoleItems := consoleResp.Sources["vimm_flaresolverr"].Results
	if len(consoleItems) != 1 || consoleItems[0].LaunchBoxID == nil || *consoleItems[0].LaunchBoxID != 555 {
		t.Fatalf("expected LaunchBox-enriched console result, got %+v", consoleItems)
	}
	if consoleItems[0].OriginalIcon != nil {
		t.Fatalf("expected OriginalIcon to stay nil when provider returned nil icon, got %v", *consoleItems[0].OriginalIcon)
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
	if _, err := aiSvc.DescribeGame(ctx, domain.DescribeRequest{Provider: "api", Title: &title}); err != nil {
		t.Fatalf("first DescribeGame failed: %v", err)
	}
	if _, err := aiSvc.DescribeGame(ctx, domain.DescribeRequest{Provider: "api", Title: &title}); err != nil {
		t.Fatalf("cached DescribeGame failed: %v", err)
	}
	if aiClient.calls.Load() != 1 {
		t.Fatalf("expected 1 AI call when served from cache, got %d", aiClient.calls.Load())
	}
	if _, err := aiSvc.DescribeGame(ctx, domain.DescribeRequest{Provider: "api", Title: &title, ForceRefresh: true}); err != nil {
		t.Fatalf("ForceRefresh DescribeGame failed: %v", err)
	}
	if aiClient.calls.Load() != 2 {
		t.Fatalf("expected ForceRefresh=true to invoke AI again, got %d", aiClient.calls.Load())
	}

	// Exact cached input is served without a token; changing models must not reuse it.
	aiNoToken := NewAIService(&fakeCachedAIClient{}, "").WithCache(localCache)
	requestedModel := ""
	cachedResp, err := aiNoToken.DescribeGame(ctx, domain.DescribeRequest{Provider: "api", Title: &title, Model: &requestedModel})
	if err != nil {
		t.Fatalf("expected cached AI response without token, got err: %v", err)
	}
	if !cachedResp.Available || cachedResp.Description == nil {
		t.Fatalf("expected available cached AI description, got %+v", cachedResp)
	}
}

func TestFlareAvailabilityProbeUsesOneByteBeforeAndAfterChallenge(t *testing.T) {
	calls := 0
	opener := fakeDownloadOpener(func(ctx context.Context, target string, opts ports.OpenPinnedOptions) (io.ReadCloser, int, http.Header, error) {
		calls++
		if opts.RangeStart == nil || opts.RangeEnd == nil || *opts.RangeStart != 0 || *opts.RangeEnd != 0 {
			t.Error("availability probe must be a one-byte GET")
		}
		if opts.ChallengeResolver == "flaresolverr" {
			return io.NopCloser(strings.NewReader("x")), http.StatusPartialContent, nil, nil
		}
		return nil, 0, nil, domain.BadGateway("challenge", &netsec.RemoteHTTPStatusError{StatusCode: 403, CloudflareChallenge: true})
	})
	session := newDownloadProbeSession(opener, nil, []string{"files.example.com"}, "flaresolverr", nil)
	ok, reason := session.probeEntry(context.Background(), "https://example.com/game", "https://files.example.com/game.zip", domain.DownloadDetails{})
	if !ok || reason != "" || calls != 2 {
		t.Fatalf("ok=%v reason=%s calls=%d", ok, reason, calls)
	}
}

type fakeRetryDetailsProvider struct {
	fakeProvider
	policy domain.DownloadRetryPolicy
}

func (p fakeRetryDetailsProvider) DownloadRetryAttempts(host string) int {
	if host == "sto2.romsforever.co" {
		return p.policy.Attempts
	}
	return 0
}

func (p fakeRetryDetailsProvider) DownloadRetryPolicy(host string) (domain.DownloadRetryPolicy, bool) {
	if host == "sto2.romsforever.co" {
		return p.policy, true
	}
	return domain.DownloadRetryPolicy{}, false
}

func TestDownloadService_OpenDownloadIgnoreRetryAfterRetriesThreeTimesOnSameURL(t *testing.T) {
	fileURL := "https://sto2.romsforever.co/file.zip"
	filename := "file.zip"
	prov := fakeRetryDetailsProvider{
		fakeProvider: fakeProvider{
			id: "romspure_flaresolverr", label: "RomsPure", domain: "romspure.cc",
			detailsFn: func(context.Context, string) (domain.GameDetails, error) {
				return domain.GameDetails{Downloads: []domain.DownloadDetails{{Filename: &filename, DownloadURL: &fileURL}}}, nil
			},
		},
		policy: domain.DownloadRetryPolicy{
			Attempts:                  3,
			BusyStatuses:              []int{503},
			MaxConnections:            1,
			IgnoreRetryAfter:          true,
			RetryDelayMs:              100,
			FailFastRetryAfterSeconds: 60,
			ErrorJSONPath:             "error",
			BusyMessage:               "Servidor ocupado.",
		},
	}

	var calls atomic.Int32
	opener := fakeDownloadOpener(func(_ context.Context, targetURL string, _ ports.OpenPinnedOptions) (io.ReadCloser, int, http.Header, error) {
		if targetURL != fileURL {
			t.Errorf("targetURL = %q, want exact %q", targetURL, fileURL)
		}
		if calls.Add(1) <= 3 {
			return nil, 0, nil, domain.BadGateway("busy", &netsec.RemoteHTTPStatusError{
				StatusCode: http.StatusServiceUnavailable,
				RetryAfter: 300 * time.Second,
			})
		}
		return io.NopCloser(strings.NewReader("payload")), http.StatusOK, http.Header{}, nil
	})

	svc := NewDownloadService(providers.NewRegistry(prov), opener)
	stream, err := svc.OpenDownload(context.Background(), "romspure_flaresolverr", "https://romspure.cc/roms/example/", 0, &filename, "")
	if err != nil {
		t.Fatalf("OpenDownload failed: %v", err)
	}
	defer stream.Body.Close()

	body, readErr := io.ReadAll(stream.Body)
	if readErr != nil {
		t.Fatalf("read body: %v", readErr)
	}
	if string(body) != "payload" {
		t.Fatalf("body = %q, want %q", string(body), "payload")
	}
	if calls.Load() != 4 {
		t.Fatalf("expected 4 OpenPinned calls (1 initial + 3 retries), got %d", calls.Load())
	}
}

type fakeProbePolicyProvider struct {
	fakeProvider
	policy domain.DownloadProbePolicy
}

func (p fakeProbePolicyProvider) DownloadProbePolicy() domain.DownloadProbePolicy {
	return p.policy
}

func TestDownloadProbeSessionSerializesWhenMaxConcurrencyOne(t *testing.T) {
	u1 := "https://dl3.vimm.net/?mediaId=1"
	u2 := "https://dl3.vimm.net/?mediaId=2"
	var active atomic.Int32
	var maxSeen atomic.Int32

	opener := fakeDownloadOpener(func(_ context.Context, _ string, _ ports.OpenPinnedOptions) (io.ReadCloser, int, http.Header, error) {
		cur := active.Add(1)
		for {
			prev := maxSeen.Load()
			if cur <= prev || maxSeen.CompareAndSwap(prev, cur) {
				break
			}
		}
		time.Sleep(15 * time.Millisecond)
		active.Add(-1)
		return io.NopCloser(strings.NewReader("x")), http.StatusPartialContent, nil, nil
	})

	probe := newDownloadProbeSession(opener, nil, nil, "", nil).
		withProbePolicy(domain.DownloadProbePolicy{MaxConcurrency: 1})

	var wg sync.WaitGroup
	wg.Add(2)
	go func() {
		defer wg.Done()
		probe.probeNew(context.Background(), "https://vimm.net/vault/5626", []domain.DownloadDetails{{DownloadURL: &u1}})
	}()
	go func() {
		defer wg.Done()
		probe.probeNew(context.Background(), "https://vimm.net/vault/5626", []domain.DownloadDetails{{DownloadURL: &u2}})
	}()
	wg.Wait()

	all := []domain.DownloadDetails{{DownloadURL: &u1}, {DownloadURL: &u2}}
	probe.waitAll(context.Background(), "https://vimm.net/vault/5626", all)
	verified := probe.filterVerified(domain.GameDetails{Downloads: all}).Downloads
	if maxSeen.Load() != 1 {
		t.Fatalf("max concurrent probes = %d, want 1", maxSeen.Load())
	}
	if verified[0].DownloadURL == nil || verified[1].DownloadURL == nil {
		t.Fatalf("expected both downloads verified, got %+v", verified)
	}
}

func TestDownloadProbeSessionSingleSlotRetryRecoversTransientRejection(t *testing.T) {
	prevDelay := singleSlotProbeRetryDelay
	singleSlotProbeRetryDelay = 5 * time.Millisecond
	t.Cleanup(func() { singleSlotProbeRetryDelay = prevDelay })

	u := "https://dl3.vimm.net/?mediaId=42"
	var calls atomic.Int32
	opener := fakeDownloadOpener(func(_ context.Context, _ string, _ ports.OpenPinnedOptions) (io.ReadCloser, int, http.Header, error) {
		if calls.Add(1) == 1 {
			return nil, 0, nil, domain.BadGateway("The remote download returned an HTML page instead of the file.", nil)
		}
		return io.NopCloser(strings.NewReader("x")), http.StatusPartialContent, nil, nil
	})

	probe := newDownloadProbeSession(opener, nil, nil, "", nil).
		withProbePolicy(domain.DownloadProbePolicy{MaxConcurrency: 1})
	ok, reason := probe.probeEntry(context.Background(), "https://vimm.net/vault/5626", u, domain.DownloadDetails{})
	if !ok || reason != "" || calls.Load() != 2 {
		t.Fatalf("ok=%v reason=%q calls=%d, want true / \"\" / 2", ok, reason, calls.Load())
	}
}

func TestDownloadProbeSessionSkipBypassesHTTP(t *testing.T) {
	u1 := "https://dl3.vimm.net/?mediaId=1"
	u2 := "https://dl3.vimm.net/?mediaId=2"
	var calls atomic.Int32
	opener := fakeDownloadOpener(func(_ context.Context, _ string, _ ports.OpenPinnedOptions) (io.ReadCloser, int, http.Header, error) {
		calls.Add(1)
		return nil, 0, nil, errors.New("should not be called")
	})

	entries := []domain.DownloadDetails{{DownloadURL: &u1}, {DownloadURL: &u2}}
	probe := newDownloadProbeSession(opener, nil, nil, "", nil).
		withProbePolicy(domain.DownloadProbePolicy{Skip: true})
	probe.waitAll(context.Background(), "https://vimm.net/vault/5626", entries)
	verified := probe.filterVerified(domain.GameDetails{Downloads: entries}).Downloads
	if calls.Load() != 0 {
		t.Fatalf("expected 0 HTTP probe calls when Skip is true, got %d", calls.Load())
	}
	if verified[0].DownloadURL == nil || verified[1].DownloadURL == nil {
		t.Fatalf("expected downloads to stay available when Skip is true: %+v", verified)
	}
}

func TestGameServiceDoesNotCacheFailedProbeResponses(t *testing.T) {
	fileURL := "https://dl3.vimm.net/?mediaId=99"
	filename := "FireRed.gba"
	var detailsCalls atomic.Int32
	var probeCalls atomic.Int32

	prov := fakeProbePolicyProvider{
		fakeProvider: fakeProvider{
			id: "vimm_flaresolverr", label: "Vimm's Lair", domain: "vimm.net",
			detailsFn: func(context.Context, string) (domain.GameDetails, error) {
				detailsCalls.Add(1)
				return domain.GameDetails{Downloads: []domain.DownloadDetails{{Filename: &filename, DownloadURL: &fileURL}}}, nil
			},
		},
		policy: domain.DownloadProbePolicy{MaxConcurrency: 1},
	}

	opener := fakeDownloadOpener(func(_ context.Context, _ string, _ ports.OpenPinnedOptions) (io.ReadCloser, int, http.Header, error) {
		// Fail once with non-transient 403 (no single-slot retry) on the first GetDetails call.
		if probeCalls.Add(1) == 1 {
			return nil, 0, nil, domain.BadGateway("The remote server rejected the download (HTTP 403).", &netsec.RemoteHTTPStatusError{StatusCode: http.StatusForbidden})
		}
		return io.NopCloser(strings.NewReader("x")), http.StatusPartialContent, nil, nil
	})

	svc := NewGameService(providers.NewRegistry(prov), opener)
	first, err := svc.GetDetails(context.Background(), "vimm_flaresolverr", "https://vimm.net/vault/5626")
	if err != nil {
		t.Fatalf("first GetDetails error = %v", err)
	}
	if first.Game.Downloads[0].DownloadURL != nil {
		t.Fatalf("expected failed probe download to be nil on first call, got %v", *first.Game.Downloads[0].DownloadURL)
	}

	second, err := svc.GetDetails(context.Background(), "vimm_flaresolverr", "https://vimm.net/vault/5626")
	if err != nil {
		t.Fatalf("second GetDetails error = %v", err)
	}
	if detailsCalls.Load() != 2 {
		t.Fatalf("expected failed probe response not to be cached (detailsCalls=%d, want 2)", detailsCalls.Load())
	}
	if second.Game.Downloads[0].DownloadURL == nil || *second.Game.Downloads[0].DownloadURL != fileURL {
		t.Fatalf("expected second call to recover download URL %q, got %+v", fileURL, second.Game.Downloads[0])
	}
}
