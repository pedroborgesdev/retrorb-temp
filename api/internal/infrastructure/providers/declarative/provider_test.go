package declarative

import (
	"context"
	"crypto/tls"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"retrorb/api/internal/domain"
)

type staticTestResolver struct {
	ips map[string][]string
}

func (r staticTestResolver) LookupIPAddr(_ context.Context, host string) ([]string, error) {
	if ips, ok := r.ips[strings.ToLower(host)]; ok {
		return ips, nil
	}
	return nil, &net.DNSError{Err: "no such host", Name: host}
}

func newLocalTLSRunner(t *testing.T, srv *httptest.Server, allowedHosts []string, headers map[string]string) *RequestRunner {
	t.Helper()
	srvAddr := srv.Listener.Addr().String()
	// Use a public documentation IP (93.184.216.34) for DNS pinning validation,
	// while the test TransportFactory dials the local httptest.NewTLSServer address.
	ipMap := make(map[string][]string, len(allowedHosts))
	for _, h := range allowedHosts {
		ipMap[strings.ToLower(h)] = []string{"93.184.216.34"}
	}

	return NewRequestRunner(RequestRunnerOptions{
		Resolver: staticTestResolver{ips: ipMap},
		TransportFactory: func(_, _ string) http.RoundTripper {
			return &http.Transport{
				DialContext: func(ctx context.Context, network, _ string) (net.Conn, error) {
					var d net.Dialer
					return d.DialContext(ctx, network, srvAddr)
				},
				TLSClientConfig: &tls.Config{
					InsecureSkipVerify: true, // local httptest self-signed cert only
				},
			}
		},
		AllowedHosts: allowedHosts,
		Headers:      headers,
		Timeout:      5 * time.Second,
		MaxRedirects: MaxRedirects,
		MaxBodyBytes: MaxResponseBodyBytes,
	})
}

func TestProvider_SearchDetailsConsoleAndContracts(t *testing.T) {
	searchHTML, err := os.ReadFile(filepath.Join("testdata", "search.html"))
	if err != nil {
		t.Fatalf("read search.html: %v", err)
	}
	detailsHTML, err := os.ReadFile(filepath.Join("testdata", "details.html"))
	if err != nil {
		t.Fatalf("read details.html: %v", err)
	}

	var lastPath, lastQuery string
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		lastPath = r.URL.Path
		lastQuery = r.URL.RawQuery
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		switch r.URL.Path {
		case "/search", "/roms/gba":
			_, _ = w.Write(searchHTML)
		case "/roms/gba/chrono-trigger":
			_, _ = w.Write(detailsHTML)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	m := mustDecodeNormative(t)
	runner := newLocalTLSRunner(t, srv, []string{"example.com"}, m.Provider.Headers)
	prov, err := NewProviderWithRunner(m, runner)
	if err != nil {
		t.Fatalf("NewProviderWithRunner failed: %v", err)
	}

	// Metadata & policy checks.
	if prov.ID() != "example_roms" || prov.Label() != "Example ROMs" || prov.Domain() != "example.com" {
		t.Fatalf("unexpected metadata: id=%q label=%q domain=%q", prov.ID(), prov.Label(), prov.Domain())
	}
	if prov.CatalogHost() != "example.com" || prov.PreFilterBeforeEnrich() {
		t.Fatalf("unexpected console rule config")
	}
	dlHosts := prov.AllowedDownloadHosts()
	if len(dlHosts) != 2 || dlHosts[0] != "downloads.example.com" || dlHosts[1] != "cdn.example.com" {
		t.Fatalf("unexpected AllowedDownloadHosts: %v", dlHosts)
	}
	if !prov.ValidateResultURL("https://example.com/roms/gba/chrono-trigger") {
		t.Fatalf("expected valid result URL to pass")
	}
	if prov.ValidateResultURL("https://example.com.evil/roms/gba/chrono-trigger") {
		t.Fatalf("expected evil suffix host to fail ValidateResultURL")
	}

	// Global search.
	page, err := prov.Search(context.Background(), "chrono trigger", 2)
	if err != nil {
		t.Fatalf("Search failed: %v", err)
	}
	if lastPath != "/search" || !strings.Contains(lastQuery, "page=2") || !strings.Contains(lastQuery, "q=chrono+trigger") {
		t.Fatalf("unexpected search request path=%q query=%q", lastPath, lastQuery)
	}
	if len(page.Results) != 2 || !page.HasNext || page.Page != 2 {
		t.Fatalf("unexpected search page: len=%d hasNext=%v page=%d", len(page.Results), page.HasNext, page.Page)
	}

	// Console search.
	consolePage, err := prov.SearchConsole(
		context.Background(),
		domain.ConsoleEntry{Name: "Game Boy Advance"},
		domain.ConsoleProvider{Name: "example_roms", ConsoleName: "gba"},
		"chrono",
		1,
	)
	if err != nil {
		t.Fatalf("SearchConsole failed: %v", err)
	}
	if lastPath != "/roms/gba" {
		t.Fatalf("expected /roms/gba, got %q", lastPath)
	}
	if len(consolePage.Results) != 2 {
		t.Fatalf("expected 2 console results, got %d", len(consolePage.Results))
	}

	// Undeclared console rejected.
	if _, err := prov.SearchConsole(
		context.Background(),
		domain.ConsoleEntry{Name: "Unknown"},
		domain.ConsoleProvider{Name: "example_roms", ConsoleName: "ps5"},
		"chrono",
		1,
	); err == nil {
		t.Fatalf("expected error for undeclared console value")
	}

	// Details.
	details, err := prov.Details(context.Background(), "https://example.com/roms/gba/chrono-trigger")
	if err != nil {
		t.Fatalf("Details failed: %v", err)
	}
	if details.Name == nil || *details.Name != "Chrono Trigger (USA)" {
		t.Fatalf("unexpected details name: %v", details.Name)
	}
	if len(details.Downloads) != 2 {
		t.Fatalf("expected 2 valid downloads, got %d", len(details.Downloads))
	}

	// Details with unsafe host rejected before network call.
	if _, err := prov.Details(context.Background(), "https://evil.org/roms/gba/chrono-trigger"); err == nil {
		t.Fatalf("expected unsafe details URL error")
	}

	// ParseSearchResults & HasNextPage & EnrichConsoleResults.
	parsed := prov.ParseSearchResults(string(searchHTML))
	if len(parsed) != 2 {
		t.Fatalf("expected 2 parsed results, got %d", len(parsed))
	}
	if !prov.HasNextPage(string(searchHTML), 1) {
		t.Fatalf("expected HasNextPage true")
	}
	enriched := prov.EnrichConsoleResults(context.Background(), parsed, func() bool { return true })
	if len(enriched) != len(parsed) {
		t.Fatalf("expected EnrichConsoleResults no-op to preserve slice")
	}
}

func TestProvider_SearchConsoleWithoutConfigReturnsError(t *testing.T) {
	m := mustDecodeNormative(t)
	m.ConsoleSearch = nil
	prov, err := NewProvider(m, nil)
	if err != nil {
		t.Fatalf("NewProvider failed: %v", err)
	}
	_, err = prov.SearchConsole(
		context.Background(),
		domain.ConsoleEntry{Name: "Game Boy Advance"},
		domain.ConsoleProvider{Name: "example_roms", ConsoleName: "gba"},
		"chrono",
		1,
	)
	if err == nil {
		t.Fatalf("expected error when console_search is not configured")
	}
}

func TestProvider_SearchCatalogConsoleUsesDeclaredBrowseSequenceForEmptyQuery(t *testing.T) {
	searchHTML, err := os.ReadFile(filepath.Join("testdata", "search.html"))
	if err != nil {
		t.Fatalf("read search.html: %v", err)
	}

	var requestCount int
	var lastQuery string
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requestCount++
		lastQuery = r.URL.RawQuery
		_, _ = w.Write(searchHTML)
	}))
	defer srv.Close()

	m := mustDecodeNormative(t)
	m.ConsoleSearch = nil
	m.Search.CatalogBrowse = &CatalogBrowseSpec{
		QueryParam: "section",
		Values:     []string{"A", "B", "C"},
	}
	runner := newLocalTLSRunner(t, srv, []string{"example.com"}, m.Provider.Headers)
	prov, err := NewProviderWithRunner(m, runner)
	if err != nil {
		t.Fatalf("NewProviderWithRunner failed: %v", err)
	}

	paginated := false
	mapping := domain.ConsoleProvider{
		Name:        "example_roms",
		ConsoleName: "gba",
		Consult: domain.ConsultConfig{
			Method: "GET",
			URL:    "https://example.com/roms/gba",
			Params: map[string]string{"p": "list", "system": "GBA"},
			Pagination: domain.PaginationConfig{
				Mode:      "query",
				PageParam: "page",
			},
			Search: &domain.SearchConfig{Param: "q", Paginated: &paginated},
		},
	}

	result, err := prov.SearchConsole(context.Background(), domain.ConsoleEntry{}, mapping, "", 2)
	if err != nil {
		t.Fatalf("SearchConsole failed: %v", err)
	}
	if !strings.Contains(lastQuery, "section=B") || strings.Contains(lastQuery, "page=") || strings.Contains(lastQuery, "q=") {
		t.Fatalf("unexpected browse query: %q", lastQuery)
	}
	if !result.HasNext || result.Page != 2 || len(result.Results) != 2 {
		t.Fatalf("unexpected browse result: %+v", result)
	}

	result, err = prov.SearchConsole(context.Background(), domain.ConsoleEntry{}, mapping, "", 4)
	if err != nil {
		t.Fatalf("out-of-range SearchConsole failed: %v", err)
	}
	if requestCount != 1 || len(result.Results) != 0 || result.HasNext {
		t.Fatalf("expected empty result without another request, count=%d result=%+v", requestCount, result)
	}
}

func TestBuildSet_CompilesDefinitionsAndConsoleMappings(t *testing.T) {
	m1 := mustDecodeNormative(t)
	m1.Provider.Presentation.LogoURL = "https://images.example.com/logo.png"
	m2 := mustDecodeNormative(t)
	m2.Provider.ID = "unpaginated_roms"
	m2.Provider.Label = "Unpaginated ROMs"
	delete(m2.ConsoleSearch.Request.Query, "page")
	m2.ConsoleSearch.Request.Query["lang"] = "en"
	m2.ConsoleSearch.Consoles = []ConsoleSpec{
		{CanonicalName: "Game Boy Advance", Value: "gba-us"},
	}

	set, err := BuildSet([]Manifest{m1, m2}, nil)
	if err != nil {
		t.Fatalf("BuildSet failed: %v", err)
	}
	if len(set.Providers) != 2 || len(set.Definitions) != 2 {
		t.Fatalf("expected 2 providers and 2 definitions, got %d / %d", len(set.Providers), len(set.Definitions))
	}
	if set.Definitions[0].ID != "example_roms" || set.Definitions[0].Palette != "blue" || set.Definitions[0].Texture != "dots" {
		t.Fatalf("unexpected first definition: %+v", set.Definitions[0])
	}
	if set.Definitions[0].LogoURL != m1.Provider.Presentation.LogoURL || set.Definitions[1].LogoURL != "" {
		t.Fatalf("unexpected logo URLs: %+v", set.Definitions)
	}

	gbaMappings := set.ConsoleMappings["Game Boy Advance"]
	if len(gbaMappings) != 2 {
		t.Fatalf("expected 2 GBA mappings, got %d", len(gbaMappings))
	}

	// First provider: paginated.
	p1 := gbaMappings[0]
	if p1.Consult.URL != "https://example.com/roms/gba" || p1.Consult.Search == nil || p1.Consult.Search.Param != "q" {
		t.Fatalf("unexpected paginated consult config: %+v", p1.Consult)
	}
	if p1.Consult.Search.Paginated == nil || !*p1.Consult.Search.Paginated || p1.Consult.Pagination.PageParam != "page" {
		t.Fatalf("expected paginated query param 'page', got %+v", p1.Consult)
	}

	// Second provider: unpaginated uses reserved __page and preserves constant params.
	p2 := gbaMappings[1]
	if p2.Consult.Search == nil || p2.Consult.Search.Paginated == nil || *p2.Consult.Search.Paginated {
		t.Fatalf("expected unpaginated search config, got %+v", p2.Consult.Search)
	}
	if p2.Consult.Pagination.PageParam != "__page" {
		t.Fatalf("expected reserved __page, got %q", p2.Consult.Pagination.PageParam)
	}
	if p2.Consult.Params["lang"] != "en" {
		t.Fatalf("expected constant param lang=en, got %+v", p2.Consult.Params)
	}
}
