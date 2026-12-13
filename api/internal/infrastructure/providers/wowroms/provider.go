package wowroms

import (
	"context"
	"crypto/md5"
	"encoding/hex"
	"encoding/json"
	"fmt"
	stdhtml "html"
	"maps"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode"

	"golang.org/x/net/html"

	"retrorb/api/internal/domain"
	"retrorb/api/internal/infrastructure/htmlutil"
	"retrorb/api/internal/infrastructure/netsec"
	"retrorb/api/internal/infrastructure/providers"
	"retrorb/api/internal/infrastructure/providers/declarative"
	"retrorb/api/internal/ports"
)

const (
	ListURL        = "https://wowroms.com/en/roms/list"
	ProviderID     = "wowroms"
	ProviderLabel  = "WowRoms"
	ProviderDomain = "wowroms.com"
	TimeoutSeconds = 15
	BudgetSeconds  = 18
)

var (
	fileSizeRe    = regexp.MustCompile(`(?is)File\s*Size\s*:.*?<b\b[^>]*>(.*?)</b>`)
	downloadsRe   = regexp.MustCompile(`(?is)Downlaod\s*:.*?<b\b[^>]*>([\d,.]+)</b>`)
	ajaxLinkRe    = regexp.MustCompile(`\bajaxLinkUrl\s*=\s*["']([^"']+)["']`)
	tagStripRe    = regexp.MustCompile(`<[^>]+>`)
)

// Provider implements ports.Provider and ports.CustomDownloadResolver for WowRoms.
type Provider struct {
	id             string
	label          string
	domain         string
	baseURL        string
	listURL        string
	queryParam     string
	pageParam      string
	staticParams   map[string]string
	timeoutSeconds int
	budgetSeconds  int
	clientFactory  providers.HTTPClientFactory
	headers        map[string]string
	nowMillis      func() int64
}

// NewProvider builds a WowRoms scraper using the injected HTTP client factory.
func NewProvider(factory providers.HTTPClientFactory) *Provider {
	if factory == nil {
		factory = providers.DefaultClientFactory
	}
	return &Provider{
		id:             ProviderID,
		label:          ProviderLabel,
		domain:         ProviderDomain,
		baseURL:        "https://" + ProviderDomain,
		listURL:        ListURL,
		queryParam:     "search",
		pageParam:      "page",
		timeoutSeconds: TimeoutSeconds,
		budgetSeconds:  BudgetSeconds,
		clientFactory:  factory,
		headers: map[string]string{
			"Accept":     "text/html,application/xhtml+xml",
			"Referer":    "https://wowroms.com/",
			"User-Agent": providers.BrowserUserAgent,
		},
		nowMillis: func() int64 { return time.Now().UnixMilli() },
	}
}

// NewFromManifest adapts a validated YAML manifest into the WowRoms form/MD5-AJAX Go provider.
func NewFromManifest(m declarative.Manifest, base *declarative.Provider, factory providers.HTTPClientFactory) (*Provider, error) {
	if base == nil {
		return nil, fmt.Errorf("wowroms adapter requires base declarative provider")
	}
	if factory == nil {
		factory = providers.DefaultClientFactory
	}
	baseOrigin := strings.TrimRight(m.Provider.BaseURL, "/")
	listPath := strings.TrimSpace(m.Search.Request.Path)
	if listPath == "" {
		listPath = "/en/roms/list"
	}
	queryParam := "search"
	pageParam := "page"
	staticParams := make(map[string]string, len(m.Search.Request.Query))
	for k, v := range m.Search.Request.Query {
		switch v {
		case "{{query}}":
			queryParam = k
		case "{{page}}":
			pageParam = k
		default:
			staticParams[k] = v
		}
	}
	return &Provider{
		id:             base.ID(),
		label:          base.Label(),
		domain:         base.Domain(),
		baseURL:        baseOrigin,
		listURL:        baseOrigin + listPath,
		queryParam:     queryParam,
		pageParam:      pageParam,
		staticParams:   staticParams,
		timeoutSeconds: base.RequestTimeoutSeconds(),
		budgetSeconds:  base.SearchBudgetSeconds(),
		clientFactory:  factory,
		headers:        base.RequestHeaders(),
		nowMillis:      func() int64 { return time.Now().UnixMilli() },
	}, nil
}

func (p *Provider) ID() string                 { return p.id }
func (p *Provider) Label() string              { return p.label }
func (p *Provider) Domain() string             { return p.domain }
func (p *Provider) SearchBudgetSeconds() int   { return p.budgetSeconds }
func (p *Provider) RequestTimeoutSeconds() int { return p.timeoutSeconds }
func (p *Provider) RequestHeaders() map[string]string {
	return providers.BuildHeaders(p.headers)
}

func (p *Provider) CatalogHost() string         { return p.domain }
func (p *Provider) PreFilterBeforeEnrich() bool { return false }

func (p *Provider) MatchesConsoleURL(gameURL string, mapping domain.ConsoleProvider) bool {
	slug, gamePath, ok := providers.ExtractConsoleSlugAndGamePath(gameURL, mapping.Consult.URL)
	return ok && strings.HasPrefix(gamePath, "en/roms/"+slug+"/")
}

func (p *Provider) Search(ctx context.Context, query string, page int) (domain.SearchPage, error) {
	normalized := strings.TrimSpace(query)
	if normalized == "" {
		return domain.SearchPage{}, domain.BadRequest("Enter the game name.")
	}
	if err := providers.ValidatePage(page); err != nil {
		return domain.SearchPage{}, err
	}

	params := make(map[string]string, len(p.staticParams)+2)
	maps.Copy(params, p.staticParams)
	params[p.queryParam] = normalized
	if page > 1 {
		params[p.pageParam] = strconv.Itoa(page)
	}

	client := p.clientFactory(time.Duration(p.timeoutSeconds) * time.Second)
	body, err := providers.DoGet(ctx, client, p.listURL, params, p.headers, p.label)
	if err != nil {
		return domain.SearchPage{}, fmt.Errorf("could not search %s: %w", p.label, err)
	}

	return domain.SearchPage{
		Results: p.ParseSearchResults(body),
		Page:    page,
		HasNext: p.HasNextPage(body, page),
	}, nil
}

func (p *Provider) ParseSearchResults(pageHTML string) []domain.SearchResult {
	doc, err := htmlutil.ParseHTML(pageHTML)
	if err != nil {
		return []domain.SearchResult{}
	}
	cards := htmlutil.FindAll(doc, func(n *html.Node) bool {
		return n.Data == "li" && htmlutil.HasClass(n, "element")
	})
	results := make([]domain.SearchResult, 0, len(cards))
	for _, card := range cards {
		if res := parseSearchCard(card, p.listURL, p.domain); res != nil {
			results = append(results, *res)
		}
	}
	return results
}

func (p *Provider) HasNextPage(pageHTML string, currentPage int) bool {
	doc, err := htmlutil.ParseHTML(pageHTML)
	if err != nil {
		return false
	}
	listParsed, err := url.Parse(p.listURL)
	if err != nil {
		return false
	}
	expectedPage := strconv.Itoa(currentPage + 1)
	for _, li := range htmlutil.FindAll(doc, func(n *html.Node) bool {
		return n.Data == "li" && htmlutil.HasClass(n, "next")
	}) {
		a := htmlutil.FindFirst(li, func(n *html.Node) bool { return n.Data == "a" })
		if a == nil {
			continue
		}
		href, ok := htmlutil.Attr(a, "href")
		if !ok || href == "" {
			continue
		}
		nextURL := htmlutil.SafeURLJoin(p.listURL, href)
		if nextURL == "" {
			continue
		}
		parsed, err := url.Parse(nextURL)
		if err != nil {
			continue
		}
		if parsed.Scheme == "https" &&
			parsed.Hostname() == p.domain &&
			parsed.Path == listParsed.Path &&
			parsed.Query().Get(p.pageParam) == expectedPage {
			return true
		}
	}
	return false
}

func (p *Provider) EnrichConsoleResults(_ context.Context, results []domain.SearchResult, _ func() bool) []domain.SearchResult {
	return results
}

func (p *Provider) Details(ctx context.Context, gameURL string) (domain.GameDetails, error) {
	return p.DetailsStream(ctx, gameURL, nil)
}

func (p *Provider) DetailsStream(
	ctx context.Context,
	gameURL string,
	emit func(domain.GameDetails),
) (domain.GameDetails, error) {
	if !validateHostURL(gameURL, p.domain) {
		return domain.GameDetails{}, domain.BadRequest(fmt.Sprintf("URL must use HTTPS and belong to %s.", p.domain))
	}
	client := p.clientFactory(time.Duration(p.timeoutSeconds) * time.Second)
	gameHTML, err := providers.DoGet(ctx, client, gameURL, nil, p.headers, p.label)
	if err != nil {
		return domain.GameDetails{}, fmt.Errorf("could not open game page on %s: %w", p.label, err)
	}

	details, ajaxURL, downloadPageURL := parseGamePage(gameHTML, gameURL)
	if emit != nil {
		emit(providers.CloneGameDetails(details))
	}

	formData := parseSubmitForm(gameHTML)
	ajaxReferer := gameURL
	if downloadPageURL != "" && validateHostURL(downloadPageURL, p.domain) && (ajaxURL == "" || len(formData) == 0) {
		dlHTML, err := providers.DoGet(
			ctx,
			client,
			downloadPageURL,
			nil,
			providers.BuildHeaders(p.headers, "Referer", gameURL),
			p.label,
		)
		if err == nil {
			if ajaxURL == "" {
				ajaxURL = findAjaxURL(dlHTML, downloadPageURL)
			}
			if len(formData) == 0 {
				formData = parseSubmitForm(dlHTML)
			}
			ajaxReferer = downloadPageURL
		}
	}
	if ajaxURL != "" && len(details.Downloads) > 0 {
		if direct := p.resolveDirectURL(ctx, client, ajaxURL, ajaxReferer); direct != "" {
			details.Downloads[0].DownloadURL = &direct
			details.Downloads[0].ProbeReferer = ajaxReferer
			if len(formData) > 0 {
				details.Downloads[0].ProbeMethod = "POST"
				details.Downloads[0].ProbeFormData = formData
			}
			if emit != nil {
				emit(providers.CloneGameDetails(details))
			}
		}
	}
	return details, nil
}

// ResolveDownload resolves the WowRoms direct file URL and any #submitForm POST fields.
func (p *Provider) ResolveDownload(ctx context.Context, gameURL string, fileIndex int, expectedFilename *string) (domain.ProviderDownload, error) {
	if fileIndex != 0 {
		return domain.ProviderDownload{}, domain.NotFound("File unavailable.")
	}
	if !validateHostURL(gameURL, p.domain) {
		return domain.ProviderDownload{}, domain.BadGateway(fmt.Sprintf("Could not open game page on %s.", p.label), nil)
	}

	client := p.clientFactory(time.Duration(p.timeoutSeconds) * time.Second)
	gameHTML, err := providers.DoGet(ctx, client, gameURL, nil, p.headers, p.label)
	if err != nil {
		return domain.ProviderDownload{}, domain.BadGateway(fmt.Sprintf("Could not open game page on %s.", p.label), err)
	}

	details, ajaxURL, downloadPageURL := parseGamePage(gameHTML, gameURL)
	formData := parseSubmitForm(gameHTML)
	ajaxReferer := gameURL

	if downloadPageURL != "" && (ajaxURL == "" || len(formData) == 0) {
		if !validateHostURL(downloadPageURL, p.domain) {
			return domain.ProviderDownload{}, domain.BadGateway(fmt.Sprintf("Could not open download page on %s.", p.label), nil)
		}
		dlHTML, err := providers.DoGet(
			ctx,
			client,
			downloadPageURL,
			nil,
			providers.BuildHeaders(p.headers, "Referer", gameURL),
			p.label,
		)
		if err != nil {
			return domain.ProviderDownload{}, domain.BadGateway(fmt.Sprintf("Could not open download page on %s.", p.label), err)
		}
		if ajaxURL == "" {
			ajaxURL = findAjaxURL(dlHTML, downloadPageURL)
		}
		if len(formData) == 0 {
			formData = parseSubmitForm(dlHTML)
		}
		ajaxReferer = downloadPageURL
	}

	var directURL string
	if ajaxURL != "" {
		directURL = p.resolveDirectURL(ctx, client, ajaxURL, ajaxReferer)
	}
	if directURL == "" || len(details.Downloads) == 0 {
		return domain.ProviderDownload{}, domain.NotFound("File unavailable.")
	}

	raw := details.Downloads[0]
	normalizedURL, err := netsec.NormalizeDownloadURL(directURL)
	if err != nil {
		return domain.ProviderDownload{}, err
	}
	rawFilename := netsec.SanitizeFilename(raw.Filename, "download.zip")
	filename := netsec.ResolveDownloadFilename(raw.Filename, &normalizedURL)
	if expectedFilename != nil {
		expectedClean := netsec.SanitizeFilename(expectedFilename, "download.zip")
		if expectedClean != filename && expectedClean != rawFilename {
			return domain.ProviderDownload{}, domain.Conflict("The file list has changed. Reload the game page.")
		}
	}

	method := "GET"
	if len(formData) > 0 {
		method = "POST"
	}
	return domain.ProviderDownload{
		URL:       normalizedURL,
		Filename:  filename,
		MediaType: raw.Type,
		Size:      raw.Size,
		Method:    method,
		FormData:  formData,
		Referer:   ajaxReferer,
	}, nil
}

func validateHostURL(raw, expectedHost string) bool {
	if raw == "" || strings.Contains(raw, "\\") {
		return false
	}
	for i := 0; i < len(raw); i++ {
		if raw[i] < 32 || raw[i] == 127 {
			return false
		}
	}
	parsed, err := url.Parse(raw)
	if err != nil {
		return false
	}
	return strings.EqualFold(parsed.Scheme, "https") &&
		strings.EqualFold(parsed.Hostname(), expectedHost) &&
		parsed.User == nil &&
		(parsed.Port() == "" || parsed.Port() == "443")
}

func parseSearchCard(card *html.Node, listURL, expectedHost string) *domain.SearchResult {
	titleAnchor := htmlutil.FindFirst(card, func(n *html.Node) bool {
		return n.Data == "a" && htmlutil.HasClass(n, "title-5")
	})
	if titleAnchor == nil {
		return nil
	}
	href, ok := htmlutil.Attr(titleAnchor, "href")
	if !ok || href == "" {
		return nil
	}
	gameURL := htmlutil.SafeURLJoin(listURL, href)
	if !validateHostURL(gameURL, expectedHost) {
		return nil
	}
	parsed, err := url.Parse(gameURL)
	if err != nil || !strings.HasPrefix(parsed.Path, "/en/roms/") {
		return nil
	}

	title, _ := htmlutil.Attr(titleAnchor, "title")
	if title == "" {
		title = htmlutil.Text(titleAnchor)
	}
	title = htmlutil.CollapseSpaces(title)

	var icon *string
	if img := htmlutil.FindFirst(card, func(n *html.Node) bool { return n.Data == "img" }); img != nil {
		src, _ := htmlutil.Attr(img, "data-src")
		if src == "" {
			src, _ = htmlutil.Attr(img, "src")
		}
		if src != "" {
			icon = providers.StrIfNotEmpty(htmlutil.SafeURLJoin(gameURL, src))
		}
	}

	var console *string
	if ca := htmlutil.FindFirst(card, func(n *html.Node) bool {
		return n.Data == "a" && htmlutil.HasClass(n, "colorRed")
	}); ca != nil {
		console = providers.StrIfNotEmpty(htmlutil.Text(ca))
	}

	rawCard := renderInnerHTML(card)
	var size *string
	if m := fileSizeRe.FindStringSubmatch(rawCard); len(m) == 2 {
		size = providers.StrIfNotEmpty(cleanFragment(m[1]))
	}
	var downloads *int
	if m := downloadsRe.FindStringSubmatch(rawCard); len(m) == 2 {
		if parsed, err := strconv.Atoi(strings.ReplaceAll(m[1], ",", "")); err == nil {
			downloads = &parsed
		}
	}

	return &domain.SearchResult{
		Title:     providers.StrIfNotEmpty(title),
		URL:       &gameURL,
		Icon:      icon,
		Console:   console,
		Size:      size,
		Downloads: downloads,
	}
}

func renderInnerHTML(n *html.Node) string {
	var b strings.Builder
	for c := n.FirstChild; c != nil; c = c.NextSibling {
		_ = html.Render(&b, c)
	}
	return b.String()
}

func cleanFragment(fragment string) string {
	return htmlutil.CollapseSpaces(stdhtml.UnescapeString(tagStripRe.ReplaceAllString(fragment, " ")))
}

func extractDetailsConsole(doc *html.Node, pageURL string) *string {
	if val := labeledValue(doc, "System"); val != nil {
		return val
	}
	if val := labeledValue(doc, "Console"); val != nil {
		return val
	}
	if ca := htmlutil.FindFirst(doc, func(n *html.Node) bool {
		return n.Data == "a" && htmlutil.HasClass(n, "colorRed")
	}); ca != nil {
		if val := providers.StrIfNotEmpty(htmlutil.Text(ca)); val != nil {
			return val
		}
	}
	parsed, err := url.Parse(pageURL)
	if err != nil {
		return nil
	}
	parts := strings.Split(strings.Trim(parsed.Path, "/"), "/")
	if len(parts) < 4 || parts[0] != "en" || parts[1] != "roms" {
		return nil
	}
	words := strings.Fields(strings.ReplaceAll(strings.TrimSpace(parts[2]), "-", " "))
	for i, w := range words {
		runes := []rune(strings.ToLower(w))
		if len(runes) > 0 {
			runes[0] = unicode.ToUpper(runes[0])
			words[i] = string(runes)
		}
	}
	return providers.StrIfNotEmpty(strings.Join(words, " "))
}

func parseGamePage(pageHTML, pageURL string) (domain.GameDetails, string, string) {
	doc, _ := htmlutil.ParseHTML(pageHTML)

	var name *string
	if h1 := htmlutil.FindFirst(doc, func(n *html.Node) bool {
		if n.Data != "h1" {
			return false
		}
		id, _ := htmlutil.Attr(n, "id")
		return id == "page-product-title"
	}); h1 != nil {
		name = providers.StrIfNotEmpty(htmlutil.Text(h1))
	}

	year := labeledValue(doc, "Year")
	var releaseDate *string
	if year != nil && *year != "0" {
		releaseDate = year
	}

	region := labeledValue(doc, "Region")
	var regions []string
	if region != nil && !strings.EqualFold(*region, "unknown") {
		regions = []string{*region}
	}

	filename := labeledValue(doc, "File Name")
	size := labeledValue(doc, "File Size")
	ajaxURL := findAjaxURL(pageHTML, pageURL)
	downloadPageURL := findDownloadPageURL(doc, pageURL)

	var downloads []domain.DownloadDetails
	if filename != nil || size != nil || ajaxURL != "" || downloadPageURL != "" {
		downloads = []domain.DownloadDetails{{
			Filename:    filename,
			Type:        nil,
			Size:        size,
			DownloadURL: nil,
		}}
	}

	details := domain.GameDetails{
		Name:         name,
		Console:      extractDetailsConsole(doc, pageURL),
		Description:  metaDescription(doc),
		ReleaseDate:  releaseDate,
		ReviewsCount: nil,
		StarsRate:    nil,
		Publisher:    nil,
		Regions:      regions,
		Icon:         findIcon(doc, pageURL),
		Screenshots:  nil,
		Downloads:    downloads,
	}
	return details, ajaxURL, downloadPageURL
}

func metaDescription(doc *html.Node) *string {
	for _, meta := range htmlutil.FindAll(doc, func(n *html.Node) bool { return n.Data == "meta" }) {
		name, _ := htmlutil.Attr(meta, "name")
		if strings.EqualFold(name, "description") {
			content, _ := htmlutil.Attr(meta, "content")
			return providers.StrIfNotEmpty(htmlutil.CollapseSpaces(content))
		}
	}
	return nil
}

func labeledValue(doc *html.Node, expected string) *string {
	target := strings.TrimSpace(strings.TrimSuffix(expected, ":"))
	for _, li := range htmlutil.FindAll(doc, func(n *html.Node) bool { return n.Data == "li" }) {
		span := htmlutil.FindFirst(li, func(n *html.Node) bool { return n.Data == "span" })
		if span == nil {
			continue
		}
		found := strings.TrimSpace(strings.TrimSuffix(htmlutil.Text(span), ":"))
		if !strings.EqualFold(found, target) {
			continue
		}
		if b := htmlutil.FindFirst(li, func(n *html.Node) bool { return n.Data == "b" }); b != nil {
			return providers.StrIfNotEmpty(htmlutil.Text(b))
		}
		return nil
	}
	return nil
}

func findIcon(doc *html.Node, pageURL string) *string {
	for _, img := range htmlutil.FindAll(doc, func(n *html.Node) bool { return n.Data == "img" }) {
		if !htmlutil.HasClass(img, "imgborder") {
			continue
		}
		src, _ := htmlutil.Attr(img, "src")
		if src == "" {
			src, _ = htmlutil.Attr(img, "data-src")
		}
		if src != "" {
			return providers.StrIfNotEmpty(htmlutil.SafeURLJoin(pageURL, src))
		}
	}
	return nil
}

func findAjaxURL(pageHTML, pageURL string) string {
	m := ajaxLinkRe.FindStringSubmatch(pageHTML)
	if len(m) != 2 {
		return ""
	}
	return htmlutil.SafeURLJoin(pageURL, stdhtml.UnescapeString(m[1]))
}

func findDownloadPageURL(doc *html.Node, pageURL string) string {
	for _, a := range htmlutil.FindAll(doc, func(n *html.Node) bool { return n.Data == "a" }) {
		if strings.EqualFold(htmlutil.Text(a), "download rom") {
			if href, ok := htmlutil.Attr(a, "href"); ok && href != "" {
				return htmlutil.SafeURLJoin(pageURL, href)
			}
		}
	}
	return ""
}

func parseSubmitForm(pageHTML string) map[string]string {
	doc, err := htmlutil.ParseHTML(pageHTML)
	if err != nil {
		return nil
	}
	form := htmlutil.FindFirst(doc, func(n *html.Node) bool {
		if n.Data != "form" {
			return false
		}
		id, _ := htmlutil.Attr(n, "id")
		return id == "submitForm"
	})
	if form == nil {
		return nil
	}
	data := make(map[string]string)
	for _, input := range htmlutil.FindAll(form, func(n *html.Node) bool { return n.Data == "input" }) {
		name, ok := htmlutil.Attr(input, "name")
		if !ok || name == "" {
			continue
		}
		val, _ := htmlutil.Attr(input, "value")
		data[name] = val
	}
	if len(data) == 0 {
		return nil
	}
	return data
}

func (p *Provider) resolveDirectURL(ctx context.Context, client ports.HTTPDoer, ajaxURL, referer string) string {
	if !validateHostURL(ajaxURL, p.domain) {
		return ""
	}
	key := strconv.FormatInt(p.nowMillis(), 10)
	sum := md5.Sum([]byte(key))
	token := hex.EncodeToString(sum[:])

	body, err := providers.DoPostForm(
		ctx,
		client,
		ajaxURL,
		map[string]string{"k": key, "t": token},
		nil,
		providers.BuildHeaders(p.headers,
			"Accept", "application/json",
			"Origin", p.baseURL,
			"Referer", referer,
			"X-Requested-With", "XMLHttpRequest",
		),
		p.label,
	)
	if err != nil {
		return ""
	}
	var payload struct {
		Success bool   `json:"s"`
		Link    string `json:"link"`
	}
	if err := json.Unmarshal([]byte(body), &payload); err != nil || !payload.Success {
		return ""
	}
	link := strings.TrimSpace(payload.Link)
	parsed, err := url.Parse(link)
	if err != nil || parsed.Scheme != "https" || parsed.Hostname() == "" {
		return ""
	}
	return link
}
