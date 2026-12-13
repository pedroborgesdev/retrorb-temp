package declarative

import (
	"fmt"
	"net/netip"
	"net/url"
	"regexp"
	"strings"

	"github.com/andybalholm/cascadia"
	"golang.org/x/net/idna"
)

const (
	SupportedSchemaVersion = 1

	MaxManifestBytes            = 256 << 10 // 256 KiB
	MaxManifests                = 64
	MaxSearchItems              = 200
	DefaultSearchItems          = 100
	MaxDownloadItems            = 50
	DefaultDownloadItems        = 50
	MaxImageItems               = 50
	MaxRegions                  = 64
	MaxTransformsPerField       = 16
	MaxIntermediateValueBytes   = 64 << 10 // 64 KiB
	MaxDocumentBudgetBytes      = 8 << 20  // 8 MiB
	MaxSelectorBytes            = 512
	MaxRegexPatternBytes        = 1024
	MaxAffixBytes               = 1024
	MaxReplaceBytes             = 1024
	MaxHeaders                  = 32
	MaxHeaderValueBytes         = 1024
	MaxQueryParams              = 32
	MaxCatalogBrowseValues      = 128
	MaxConsoles                 = 256
	MaxAllowedHosts             = 64
	MaxLabelLength              = 80
	MaxPathBytes                = 512
	MaxFallbackDepth            = 3
	MaxMapValuesEntries         = 64
	MaxPipelineSteps            = 8
	MaxEnrichWorkers            = 6
	MaxPipelineWorkers          = 4
	MaxCaptchaChallengeStatuses = 8
	MaxURLConstraints           = 16

	MinTimeoutSeconds      = 1
	MaxTimeoutSeconds      = 60
	MinSearchBudgetSeconds = 1
	MaxSearchBudgetSeconds = 120
)

var (
	providerIDRegex    = regexp.MustCompile(`^[a-z][a-z0-9_]{1,31}$`)
	hostLabelRegex     = regexp.MustCompile(`^[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?$`)
	placeholderRe      = regexp.MustCompile(`\{\{([a-z0-9_]+)\}\}`)
	varNameRegex       = regexp.MustCompile(`^[a-z][a-z0-9_]{0,63}$`)
	queryParamRegex    = regexp.MustCompile(`^[a-zA-Z0-9_-]{1,32}$`)
	errorJSONPathRegex = regexp.MustCompile(`^[a-zA-Z0-9_-]+(?:\.[a-zA-Z0-9_-]+)*$`)
)

var allowedPalettes = map[string]struct{}{
	"coral":  {},
	"orange": {},
	"teal":   {},
	"gold":   {},
	"blue":   {},
	"green":  {},
}

var allowedTextures = map[string]struct{}{
	"dots": {},
	"grid": {},
}

var allowedHeaderNames = map[string]struct{}{
	"accept":           {},
	"accept-language":  {},
	"cache-control":    {},
	"origin":           {},
	"referer":          {},
	"user-agent":       {},
	"x-requested-with": {},
}

var enrichAllowedFields = map[string]fieldKind{
	"console":   fieldKindText,
	"size":      fieldKindText,
	"downloads": fieldKindInt,
	"icon":      fieldKindImageURL,
}

type fieldKind int

const (
	fieldKindText fieldKind = iota
	fieldKindURL
	fieldKindImageURL
	fieldKindDownloadURL
	fieldKindInt
	fieldKindFloat
	fieldKindTextList
	fieldKindImageURLList
)

var searchResultFields = map[string]fieldKind{
	"title":     fieldKindText,
	"url":       fieldKindURL,
	"icon":      fieldKindImageURL,
	"console":   fieldKindText,
	"size":      fieldKindText,
	"downloads": fieldKindInt,
}

var detailsFields = map[string]fieldKind{
	"name":          fieldKindText,
	"console":       fieldKindText,
	"description":   fieldKindText,
	"release_date":  fieldKindText,
	"reviews_count": fieldKindInt,
	"stars_rate":    fieldKindFloat,
	"publisher":     fieldKindText,
	"regions":       fieldKindTextList,
	"icon":          fieldKindImageURL,
	"screenshots":   fieldKindImageURLList,
}

var downloadFields = map[string]fieldKind{
	"filename":     fieldKindText,
	"type":         fieldKindText,
	"size":         fieldKindText,
	"download_url": fieldKindDownloadURL,
}

func validationErr(file, field, msg string) error {
	return &Error{
		Category: CategoryManifestValidation,
		File:     file,
		Field:    field,
		Message:  msg,
	}
}

// Validate enforces all structural, semantic, and security invariants for a decoded Manifest.
func Validate(m Manifest) error {
	file := m.SourceFile

	if m.SchemaVersion != SupportedSchemaVersion {
		return validationErr(file, "schema_version", fmt.Sprintf("must be %d", SupportedSchemaVersion))
	}

	if err := validateProviderSpec(file, m.Provider); err != nil {
		return err
	}

	if err := validateNetworkSpec(file, m.Network, m.Details.Downloads != nil); err != nil {
		return err
	}
	if m.Captcha != nil {
		if (strings.EqualFold(m.Captcha.Solver, "flaresolverr") || strings.EqualFold(m.Captcha.Type, "cloudflare")) && !m.Provider.SessionEnabled() {
			return validationErr(m.SourceFile, "provider.session", "browser CAPTCHA solvers require a cookie session")
		}
		if err := validateCaptchaSpec(file, *m.Captcha); err != nil {
			return err
		}
	}

	if err := validateSearchSpec(file, m.Search); err != nil {
		return err
	}
	if m.Search.CatalogBrowse != nil && m.ConsoleSearch != nil {
		return validationErr(file, "search.catalog_browse", "cannot be combined with console_search")
	}

	if m.ConsoleSearch != nil {
		if err := validateConsoleSearchSpec(file, *m.ConsoleSearch); err != nil {
			return err
		}
	}

	if err := validateDetailsSpec(file, m.Details); err != nil {
		return err
	}

	return nil
}

func validateCaptchaSpec(file string, c CaptchaSpec) error {
	solver := strings.ToLower(strings.TrimSpace(c.Solver))
	kind := strings.ToLower(strings.TrimSpace(c.Type))
	if solver != "2captcha" && solver != "flaresolverr" {
		return validationErr(file, "captcha.solver", "must be 2captcha or flaresolverr")
	}
	if kind != "turnstile" && kind != "cloudflare" {
		return validationErr(file, "captcha.type", "must be turnstile or cloudflare")
	}
	if !c.Required && kind != "cloudflare" {
		return validationErr(file, "captcha.required", "must be true for turnstile")
	}
	if len(c.ChallengeStatuses) > MaxCaptchaChallengeStatuses {
		return validationErr(file, "captcha.challenge_statuses", fmt.Sprintf("must have at most %d entries", MaxCaptchaChallengeStatuses))
	}
	seenStatuses := make(map[int]struct{}, len(c.ChallengeStatuses))
	for _, status := range c.ChallengeStatuses {
		if status < 100 || status > 599 {
			return validationErr(file, "captcha.challenge_statuses", "values must be valid HTTP status codes between 100 and 599")
		}
		if _, duplicate := seenStatuses[status]; duplicate {
			return validationErr(file, "captcha.challenge_statuses", fmt.Sprintf("contains duplicate HTTP status %d", status))
		}
		seenStatuses[status] = struct{}{}
	}
	if solver == "flaresolverr" || kind == "cloudflare" {
		if c.PageURL != "" || c.SiteKey.From != "" || c.SiteKey.Selector != "" || c.Submit.Method != "" || c.Submit.URL != "" || len(c.Submit.Form) != 0 || len(c.Submit.Headers) != 0 || c.Action != "" || c.Data != "" || c.PageData != "" || c.UserAgent != "" {
			return validationErr(file, "captcha", "browser solvers navigate the challenged URL; token submission fields must be omitted")
		}
		return nil
	}
	if strings.TrimSpace(c.PageURL) == "" || hasControlChars(c.PageURL) {
		return validationErr(file, "captcha.page_url", "is required and must not contain control characters")
	}
	if err := validateDynamicTemplateTokens(c.PageURL, map[string]struct{}{"request_url": {}, "response_url": {}}); err != nil {
		return validationErr(file, "captcha.page_url", err.Error())
	}
	if err := validateFieldSpec(file, "captcha.sitekey", c.SiteKey, fieldKindText, false); err != nil {
		return err
	}
	if !c.SiteKey.Required {
		return validationErr(file, "captcha.sitekey.required", "must be true")
	}
	if hasControlChars(c.Action) || hasControlChars(c.Data) || hasControlChars(c.PageData) || hasControlChars(c.UserAgent) {
		return validationErr(file, "captcha", "challenge fields must not contain control characters")
	}
	if len(c.UserAgent) > MaxHeaderValueBytes {
		return validationErr(file, "captcha.user_agent", fmt.Sprintf("must not exceed %d bytes", MaxHeaderValueBytes))
	}
	if err := validateDynamicTemplateTokens(c.UserAgent, map[string]struct{}{"request_url": {}, "response_url": {}}); err != nil {
		return validationErr(file, "captcha.user_agent", err.Error())
	}
	if strings.ToUpper(strings.TrimSpace(c.Submit.Method)) != "POST" {
		return validationErr(file, "captcha.submit.method", "must be POST")
	}
	allowed := map[string]struct{}{
		"base_url": {}, "request_url": {}, "response_url": {}, "captcha_token": {},
	}
	if strings.TrimSpace(c.Submit.URL) == "" {
		return validationErr(file, "captcha.submit.url", "is required")
	}
	if err := validateDynamicTemplateTokens(c.Submit.URL, allowed); err != nil {
		return validationErr(file, "captcha.submit.url", err.Error())
	}
	if len(c.Submit.Form) == 0 || len(c.Submit.Form) > MaxQueryParams {
		return validationErr(file, "captcha.submit.form", "must contain between 1 and 32 fields")
	}
	hasToken := false
	for key, value := range c.Submit.Form {
		if key == "" || hasControlChars(key) || hasControlChars(value) {
			return validationErr(file, "captcha.submit.form."+key, "contains invalid characters")
		}
		if strings.Contains(value, "{{captcha_token}}") {
			hasToken = true
		}
		if err := validateDynamicTemplateTokens(value, allowed); err != nil {
			return validationErr(file, "captcha.submit.form."+key, err.Error())
		}
	}
	if !hasToken {
		return validationErr(file, "captcha.submit.form", "must reference {{captcha_token}}")
	}
	if len(c.Submit.Headers) > MaxHeaders {
		return validationErr(file, "captcha.submit.headers", fmt.Sprintf("must have at most %d headers", MaxHeaders))
	}
	for key, value := range c.Submit.Headers {
		if _, ok := allowedHeaderNames[strings.ToLower(strings.TrimSpace(key))]; !ok {
			return validationErr(file, "captcha.submit.headers."+key, "header is not in allowlist")
		}
		if err := validateDynamicTemplateTokens(value, allowed); err != nil {
			return validationErr(file, "captcha.submit.headers."+key, err.Error())
		}
	}
	return nil
}

func validateDynamicTemplateTokens(value string, allowed map[string]struct{}) error {
	tokens, err := extractPlaceholders(value)
	if err != nil {
		return err
	}
	for _, token := range tokens {
		if _, ok := allowed[token]; !ok {
			return fmt.Errorf("placeholder {{%s}} is not allowed", token)
		}
	}
	return nil
}

func validateProviderSpec(file string, p ProviderSpec) error {
	if p.CatalogSource != "" && (!providerIDRegex.MatchString(p.CatalogSource) || p.CatalogSource == p.ID) {
		return validationErr(file, "provider.catalog_source", "must reference a different valid provider ID")
	}
	if !providerIDRegex.MatchString(p.ID) {
		return validationErr(file, "provider.id", "must match ^[a-z][a-z0-9_]{1,31}$")
	}

	label := strings.TrimSpace(p.Label)
	if len(label) < 1 || len(label) > MaxLabelLength {
		return validationErr(file, "provider.label", fmt.Sprintf("length must be between 1 and %d", MaxLabelLength))
	}
	if hasControlChars(p.Label) {
		return validationErr(file, "provider.label", "must not contain control characters")
	}

	baseHost, err := validateManifestBaseURL(p.BaseURL)
	if err != nil {
		return validationErr(file, "provider.base_url", err.Error())
	}

	domainHost, err := validateHostname(p.Domain)
	if err != nil {
		return validationErr(file, "provider.domain", err.Error())
	}
	if domainHost != baseHost {
		return validationErr(file, "provider.domain", "must match normalized hostname of provider.base_url")
	}

	if p.TimeoutSeconds < MinTimeoutSeconds || p.TimeoutSeconds > MaxTimeoutSeconds {
		return validationErr(file, "provider.timeout_seconds", fmt.Sprintf("must be between %d and %d", MinTimeoutSeconds, MaxTimeoutSeconds))
	}
	if p.SearchBudgetSeconds < MinSearchBudgetSeconds || p.SearchBudgetSeconds > MaxSearchBudgetSeconds {
		return validationErr(file, "provider.search_budget_seconds", fmt.Sprintf("must be between %d and %d", MinSearchBudgetSeconds, MaxSearchBudgetSeconds))
	}

	if len(p.Headers) > MaxHeaders {
		return validationErr(file, "provider.headers", fmt.Sprintf("must have at most %d headers", MaxHeaders))
	}
	for k, v := range p.Headers {
		if hasControlChars(k) || hasControlChars(v) {
			return validationErr(file, "provider.headers."+k, "header name and value must not contain control characters")
		}
		lower := strings.ToLower(strings.TrimSpace(k))
		if strings.HasPrefix(lower, "proxy-") || strings.HasPrefix(lower, "sec-") {
			return validationErr(file, "provider.headers."+k, "header is forbidden")
		}
		if _, ok := allowedHeaderNames[lower]; !ok {
			return validationErr(file, "provider.headers."+k, "header is not in allowlist")
		}
		if len(v) > MaxHeaderValueBytes {
			return validationErr(file, "provider.headers."+k, fmt.Sprintf("header value exceeds %d bytes", MaxHeaderValueBytes))
		}
	}

	if _, ok := allowedPalettes[p.Presentation.Palette]; !ok {
		return validationErr(file, "provider.presentation.palette", "must be one of coral, orange, teal, gold, blue, green")
	}
	if _, ok := allowedTextures[p.Presentation.Texture]; !ok {
		return validationErr(file, "provider.presentation.texture", "must be one of dots, grid")
	}
	if raw := p.Presentation.LogoURL; raw != "" {
		field := "provider.presentation.logo_url"
		if len(raw) > 2048 || hasControlChars(raw) || strings.ContainsAny(raw, "\\ ") {
			return validationErr(file, field, "must be an HTTPS URL of at most 2048 bytes without whitespace or backslashes")
		}
		parsed, err := url.Parse(raw)
		if err != nil || parsed.Scheme != "https" || parsed.User != nil {
			return validationErr(file, field, "must be an absolute HTTPS URL without userinfo")
		}
		if _, err := validateHostname(parsed.Host); err != nil {
			return validationErr(file, field, "must use a valid hostname without a custom port")
		}
	}

	return nil
}

func validateNetworkSpec(file string, n NetworkSpec, hasDownloads bool) error {
	if retry := n.DownloadRetry; retry != nil {
		if retry.Attempts < 1 || retry.Attempts > 10 {
			return validationErr(file, "network.download_retry.attempts", "must be between 1 and 10")
		}
		if len(retry.Hosts) == 0 || len(retry.Hosts) > MaxAllowedHosts {
			return validationErr(file, "network.download_retry.hosts", fmt.Sprintf("must contain 1 to %d hosts", MaxAllowedHosts))
		}
		seenHosts := make(map[string]struct{}, len(retry.Hosts))
		for i, host := range retry.Hosts {
			normalized, err := validateHostname(host)
			if err != nil || strings.Contains(host, "*") {
				return validationErr(file, fmt.Sprintf("network.download_retry.hosts[%d]", i), "must be an exact hostname")
			}
			if _, exists := seenHosts[normalized]; exists {
				return validationErr(file, "network.download_retry.hosts", "contains duplicate hostname")
			}
			seenHosts[normalized] = struct{}{}
		}
		if len(retry.BusyStatuses) == 0 || len(retry.BusyStatuses) > 4 {
			return validationErr(file, "network.download_retry.busy_statuses", "must contain 1 to 4 statuses")
		}
		seenStatuses := make(map[int]struct{}, len(retry.BusyStatuses))
		for i, status := range retry.BusyStatuses {
			if status != 429 && status != 503 {
				return validationErr(file, fmt.Sprintf("network.download_retry.busy_statuses[%d]", i), "must be 429 or 503")
			}
			if _, exists := seenStatuses[status]; exists {
				return validationErr(file, "network.download_retry.busy_statuses", "contains duplicate status")
			}
			seenStatuses[status] = struct{}{}
		}
		if retry.MaxConnections != 0 && (retry.MaxConnections < 1 || retry.MaxConnections > 32) {
			return validationErr(file, "network.download_retry.max_connections", "must be between 1 and 32 when configured")
		}
		if retry.FailFastRetryAfterSeconds != 0 && (retry.FailFastRetryAfterSeconds < 5 || retry.FailFastRetryAfterSeconds > 3600) {
			return validationErr(file, "network.download_retry.fail_fast_retry_after_seconds", "must be between 5 and 3600 when configured")
		}
		if retry.RetryDelayMs != 0 && (retry.RetryDelayMs < 100 || retry.RetryDelayMs > 30000) {
			return validationErr(file, "network.download_retry.retry_delay_ms", "must be between 100 and 30000 when configured")
		}
		if path := strings.TrimSpace(retry.ErrorJSONPath); path != "" {
			if len(path) > 128 || !errorJSONPathRegex.MatchString(path) {
				return validationErr(file, "network.download_retry.error_json_path", "must be a dot-separated field path")
			}
		}
		if msg := strings.TrimSpace(retry.BusyMessage); msg != "" {
			if len([]rune(msg)) > 240 || hasControlChars(msg) {
				return validationErr(file, "network.download_retry.busy_message", "must be at most 240 characters without control characters")
			}
		}
	}
	if c := n.DownloadChallenge; c != nil {
		if c.Type != "cloudflare" {
			return validationErr(file, "network.download_challenge.type", "must be cloudflare")
		}
		if c.Required {
			return validationErr(file, "network.download_challenge.required", "must be false for intermittent file-host challenges")
		}
		if c.Resolver != "" && c.Resolver != "browser_2captcha" && c.Resolver != "2captcha" && c.Resolver != "flaresolverr" {
			return validationErr(file, "network.download_challenge.resolver", "must be 2captcha, browser_2captcha or flaresolverr when configured")
		}
		if len(c.Hosts) == 0 || len(c.Hosts) > MaxAllowedHosts {
			return validationErr(file, "network.download_challenge.hosts", fmt.Sprintf("must contain 1 to %d hosts", MaxAllowedHosts))
		}
		seen := make(map[string]struct{}, len(c.Hosts))
		for i, host := range c.Hosts {
			normalized, err := validateHostname(host)
			if err != nil || strings.Contains(host, "*") {
				return validationErr(file, fmt.Sprintf("network.download_challenge.hosts[%d]", i), "must be an exact hostname")
			}
			if _, exists := seen[normalized]; exists {
				return validationErr(file, "network.download_challenge.hosts", "contains duplicate hostname")
			}
			seen[normalized] = struct{}{}
		}
	}
	if p := n.DownloadProbe; p != nil {
		if p.MaxConcurrency != 0 && (p.MaxConcurrency < 1 || p.MaxConcurrency > 8) {
			return validationErr(file, "network.download_probe.max_concurrency", "must be between 1 and 8 when configured")
		}
		if p.DelayMs < 0 || p.DelayMs > 5000 {
			return validationErr(file, "network.download_probe.delay_ms", "must be between 0 and 5000 when configured")
		}
		if p.TimeoutSeconds != 0 && (p.TimeoutSeconds < 1 || p.TimeoutSeconds > 30) {
			return validationErr(file, "network.download_probe.timeout_seconds", "must be between 1 and 30 when configured")
		}
	}
	if len(n.AllowedImageHosts) > MaxAllowedHosts {
		return validationErr(file, "network.allowed_image_hosts", fmt.Sprintf("must have at most %d hosts", MaxAllowedHosts))
	}
	for i, h := range n.AllowedImageHosts {
		if _, err := validateHostname(h); err != nil {
			return validationErr(file, fmt.Sprintf("network.allowed_image_hosts[%d]", i), err.Error())
		}
	}

	if len(n.AllowedDownloadHosts) > MaxAllowedHosts {
		return validationErr(file, "network.allowed_download_hosts", fmt.Sprintf("must have at most %d hosts", MaxAllowedHosts))
	}
	if !n.AllowAnyPublicDownloadHost && n.AllowedDownloadHosts != nil && len(n.AllowedDownloadHosts) == 0 && hasDownloads {
		return validationErr(file, "network.allowed_download_hosts", "cannot be empty when details.downloads is configured")
	}
	for i, h := range n.AllowedDownloadHosts {
		if _, err := validateHostname(h); err != nil {
			return validationErr(file, fmt.Sprintf("network.allowed_download_hosts[%d]", i), err.Error())
		}
	}
	return nil
}

func validateSearchSpec(file string, s SearchSpec) error {
	if err := validateRequestSpec(file, "search.request", s.Request, "search"); err != nil {
		return err
	}
	if s.CatalogPath != "" {
		cp := strings.TrimSpace(s.CatalogPath)
		if !strings.HasPrefix(cp, "/") || len(cp) > MaxPathBytes || strings.ContainsAny(cp, "?#\\") || hasControlChars(s.CatalogPath) || strings.Contains(cp, "{{") || strings.Contains(cp, "}}") {
			return validationErr(file, "search.catalog_path", "must be a static path starting with '/' without query, fragment, backslash, or placeholders")
		}
	}
	if err := validateCollectionSpec(file, "search.results", s.Results, MaxSearchItems, searchResultFields, true); err != nil {
		return err
	}
	if s.Pagination != nil && s.Pagination.Next != nil {
		if err := validateFieldSpec(file, "search.pagination.next", *s.Pagination.Next, fieldKindText, false); err != nil {
			return err
		}
	}
	if s.CatalogBrowse != nil {
		if err := validateCatalogBrowseSpec(file, *s.CatalogBrowse); err != nil {
			return err
		}
	}
	if s.Enrich != nil {
		if err := validateSearchEnrichSpec(file, *s.Enrich); err != nil {
			return err
		}
	}
	return nil
}

func validateCatalogBrowseSpec(file string, b CatalogBrowseSpec) error {
	if b.Request != nil {
		if b.QueryParam != "" || len(b.Values) > 0 {
			return validationErr(file, "search.catalog_browse", "request cannot be combined with query_param or values")
		}
		if err := validateRequestSpec(file, "search.catalog_browse.request", *b.Request, "catalog_browse"); err != nil {
			return err
		}
		if b.Results == nil {
			return validationErr(file, "search.catalog_browse.results", "is required when request is configured")
		}
		if err := validateCollectionSpec(file, "search.catalog_browse.results", *b.Results, MaxSearchItems, searchResultFields, true); err != nil {
			return err
		}
		if b.MaxPages < 1 || b.MaxPages > 500 {
			return validationErr(file, "search.catalog_browse.max_pages", "must be between 1 and 500 when request is configured")
		}
		fragment := strings.ToLower(strings.TrimSpace(b.HTMLFragment))
		if fragment != "" && fragment != "table_rows" {
			return validationErr(file, "search.catalog_browse.html_fragment", "must be table_rows when configured")
		}
		return nil
	}
	if b.Results != nil || b.MaxPages != 0 || b.HTMLFragment != "" {
		return validationErr(file, "search.catalog_browse", "results, max_pages, and html_fragment require request")
	}
	if !queryParamRegex.MatchString(b.QueryParam) {
		return validationErr(file, "search.catalog_browse.query_param", "must match ^[a-zA-Z0-9_-]{1,32}$")
	}
	if len(b.Values) < 1 || len(b.Values) > MaxCatalogBrowseValues {
		return validationErr(file, "search.catalog_browse.values", fmt.Sprintf("must have between 1 and %d entries", MaxCatalogBrowseValues))
	}
	seen := make(map[string]struct{}, len(b.Values))
	for i, value := range b.Values {
		field := fmt.Sprintf("search.catalog_browse.values[%d]", i)
		if strings.TrimSpace(value) == "" || len(value) > MaxHeaderValueBytes || hasControlChars(value) {
			return validationErr(file, field, "must be non-empty, bounded, and contain no control characters")
		}
		if strings.Contains(value, "{{") || strings.Contains(value, "}}") {
			return validationErr(file, field, "placeholders are not allowed")
		}
		if _, duplicate := seen[value]; duplicate {
			return validationErr(file, field, "duplicate browse value")
		}
		seen[value] = struct{}{}
	}
	return nil
}

func validateSearchEnrichSpec(file string, e SearchEnrichSpec) error {
	if e.MaxWorkers < 0 || e.MaxWorkers > MaxEnrichWorkers {
		return validationErr(file, "search.enrich.max_workers", fmt.Sprintf("must be between 0 and %d", MaxEnrichWorkers))
	}
	for i, key := range e.OnlyIfMissing {
		if _, ok := enrichAllowedFields[key]; !ok {
			return validationErr(file, fmt.Sprintf("search.enrich.only_if_missing[%d]", i), fmt.Sprintf("unsupported enrich field %q", key))
		}
	}
	if len(e.Fields) == 0 {
		return validationErr(file, "search.enrich.fields", "must declare at least one field")
	}
	for name, spec := range e.Fields {
		kind, ok := enrichAllowedFields[name]
		if !ok {
			return validationErr(file, "search.enrich.fields."+name, "unknown search enrich field")
		}
		if err := validateFieldSpec(file, "search.enrich.fields."+name, spec, kind, true); err != nil {
			return err
		}
	}
	return nil
}

func validateConsoleSearchSpec(file string, cs ConsoleSearchSpec) error {
	if err := validateRequestSpec(file, "console_search.request", cs.Request, "console_search"); err != nil {
		return err
	}
	if len(cs.Consoles) < 1 || len(cs.Consoles) > MaxConsoles {
		return validationErr(file, "console_search.consoles", fmt.Sprintf("must have between 1 and %d entries", MaxConsoles))
	}

	seenCanonical := make(map[string]struct{}, len(cs.Consoles))
	seenValue := make(map[string]struct{}, len(cs.Consoles))
	for i, c := range cs.Consoles {
		fieldPrefix := fmt.Sprintf("console_search.consoles[%d]", i)
		canon := strings.TrimSpace(c.CanonicalName)
		val := strings.TrimSpace(c.Value)
		if canon == "" || hasControlChars(c.CanonicalName) {
			return validationErr(file, fieldPrefix+".canonical_name", "must be non-empty without control characters")
		}
		if val == "" || hasControlChars(c.Value) {
			return validationErr(file, fieldPrefix+".value", "must be non-empty without control characters")
		}
		canonKey := strings.ToLower(canon)
		if _, dup := seenCanonical[canonKey]; dup {
			return validationErr(file, fieldPrefix+".canonical_name", "duplicate canonical_name")
		}
		seenCanonical[canonKey] = struct{}{}

		valKey := strings.ToLower(val)
		if _, dup := seenValue[valKey]; dup {
			return validationErr(file, fieldPrefix+".value", "duplicate console value")
		}
		seenValue[valKey] = struct{}{}
	}
	return nil
}

func validateDetailsSpec(file string, d DetailsSpec) error {
	if err := validateRequestSpec(file, "details.request", d.Request, "details"); err != nil {
		return err
	}
	for varName, spec := range d.Vars {
		if !varNameRegex.MatchString(varName) {
			return validationErr(file, "details.vars."+varName, "invalid variable name")
		}
		if err := validateFieldSpec(file, "details.vars."+varName, spec, fieldKindText, true); err != nil {
			return err
		}
	}
	if len(d.Fields) == 0 {
		return validationErr(file, "details.fields", "must declare at least one field")
	}
	for name, spec := range d.Fields {
		kind, ok := detailsFields[name]
		if !ok {
			return validationErr(file, "details.fields."+name, "unknown details field")
		}
		if err := validateFieldSpec(file, "details.fields."+name, spec, kind, true); err != nil {
			return err
		}
	}
	if d.Downloads != nil {
		if d.DownloadPipeline != nil {
			return validationErr(file, "details.download_pipeline", "cannot combine details.downloads and details.download_pipeline")
		}
		if err := validateCollectionSpec(file, "details.downloads", *d.Downloads, MaxDownloadItems, downloadFields, true); err != nil {
			return err
		}
	}
	if d.DownloadPipeline != nil {
		if err := validateDownloadPipelineSpec(file, *d.DownloadPipeline); err != nil {
			return err
		}
	}
	return nil
}

func validateDownloadPipelineSpec(file string, p DownloadPipelineSpec) error {
	if p.MaxWorkers < 0 || p.MaxWorkers > MaxPipelineWorkers {
		return validationErr(file, "details.download_pipeline.max_workers", fmt.Sprintf("must be between 0 and %d", MaxPipelineWorkers))
	}
	if len(p.PageSteps) > MaxPipelineSteps {
		return validationErr(file, "details.download_pipeline.page_steps", fmt.Sprintf("must have at most %d steps", MaxPipelineSteps))
	}
	for i, step := range p.PageSteps {
		if err := validatePipelineStepSpec(file, fmt.Sprintf("details.download_pipeline.page_steps[%d]", i), step, true); err != nil {
			return err
		}
	}
	if p.Formats != nil {
		if err := validateFormatVariantsSpec(file, "details.download_pipeline.formats", *p.Formats); err != nil {
			return err
		}
	}
	if p.Items != nil {
		if err := validateCollectionSpec(file, "details.download_pipeline.items", *p.Items, MaxDownloadItems, downloadFields, false); err != nil {
			return err
		}
	}
	if p.InitialItem != nil {
		if len(p.InitialItem) == 0 {
			return validationErr(file, "details.download_pipeline.initial_item", "must declare at least one field when present")
		}
		for name, spec := range p.InitialItem {
			kind, ok := downloadFields[name]
			if !ok {
				return validationErr(file, "details.download_pipeline.initial_item."+name, "unknown download field")
			}
			if err := validateFieldSpec(file, "details.download_pipeline.initial_item."+name, spec, kind, true); err != nil {
				return err
			}
		}
	}
	if p.Items == nil && len(p.InitialItem) == 0 {
		return validationErr(file, "details.download_pipeline", "must configure items or initial_item")
	}
	if len(p.BeforeResolveSteps) > MaxPipelineSteps {
		return validationErr(file, "details.download_pipeline.before_resolve_steps", fmt.Sprintf("must have at most %d steps", MaxPipelineSteps))
	}
	for i, step := range p.BeforeResolveSteps {
		if err := validatePipelineStepSpec(file, fmt.Sprintf("details.download_pipeline.before_resolve_steps[%d]", i), step, false); err != nil {
			return err
		}
	}
	if len(p.PerItemSteps) > MaxPipelineSteps {
		return validationErr(file, "details.download_pipeline.per_item_steps", fmt.Sprintf("must have at most %d steps", MaxPipelineSteps))
	}
	for i, step := range p.PerItemSteps {
		if err := validatePipelineStepSpec(file, fmt.Sprintf("details.download_pipeline.per_item_steps[%d]", i), step, false); err != nil {
			return err
		}
	}
	return nil
}

func validateFormatVariantsSpec(file, prefix string, f FormatVariantsSpec) error {
	if strings.TrimSpace(f.Selector) == "" {
		return validationErr(file, prefix+".selector", "is required")
	}
	if err := validateCSSSelector(f.Selector); err != nil {
		return validationErr(file, prefix+".selector", err.Error())
	}
	if err := validateFieldSpec(file, prefix+".label", f.Label, fieldKindText, true); err != nil {
		return err
	}
	if err := validateFieldSpec(file, prefix+".value", f.Value, fieldKindText, true); err != nil {
		return err
	}
	for i, val := range f.ExcludeValues {
		if hasControlChars(val) {
			return validationErr(file, fmt.Sprintf("%s.exclude_values[%d]", prefix, i), "contains control characters")
		}
	}
	for i, val := range f.OmitParamValues {
		if hasControlChars(val) {
			return validationErr(file, fmt.Sprintf("%s.omit_param_values[%d]", prefix, i), "contains control characters")
		}
	}
	if f.QueryParam != "" && !queryParamRegex.MatchString(f.QueryParam) {
		return validationErr(file, prefix+".query_param", "invalid query parameter name")
	}
	if f.FormParam != "" && !queryParamRegex.MatchString(f.FormParam) {
		return validationErr(file, prefix+".form_param", "invalid form parameter name")
	}
	if len(f.SizeByValue) > MaxQueryParams {
		return validationErr(file, prefix+".size_by_value", fmt.Sprintf("must have at most %d entries", MaxQueryParams))
	}
	for k, spec := range f.SizeByValue {
		if k == "" || hasControlChars(k) {
			return validationErr(file, prefix+".size_by_value."+k, "invalid format value key")
		}
		if err := validateFieldSpec(file, prefix+".size_by_value."+k, spec, fieldKindText, true); err != nil {
			return err
		}
	}
	if len(f.AvailableByValue) > MaxQueryParams {
		return validationErr(file, prefix+".available_by_value", fmt.Sprintf("must have at most %d entries", MaxQueryParams))
	}
	for k, spec := range f.AvailableByValue {
		if k == "" || hasControlChars(k) {
			return validationErr(file, prefix+".available_by_value."+k, "invalid format value key")
		}
		if err := validateFieldSpec(file, prefix+".available_by_value."+k, spec, fieldKindText, true); err != nil {
			return err
		}
	}
	return nil
}

func validatePipelineStepSpec(file, prefix string, step PipelineStepSpec, isPageStep bool) error {
	if step.IfPresent != "" && !varNameRegex.MatchString(step.IfPresent) {
		return validationErr(file, prefix+".if_present", "invalid variable name")
	}
	for i, name := range step.IfMissing {
		if !varNameRegex.MatchString(name) {
			return validationErr(file, fmt.Sprintf("%s.if_missing[%d]", prefix, i), "invalid variable or field name")
		}
	}
	if step.Request != nil {
		if err := validateStepRequestSpec(file, prefix+".request", *step.Request); err != nil {
			return err
		}
	}
	respType := strings.ToLower(strings.TrimSpace(step.ResponseType))
	if respType != "" && respType != "html" && respType != "json" {
		return validationErr(file, prefix+".response_type", "must be html or json")
	}
	if step.ExpectJSONTrue != "" && respType != "json" {
		return validationErr(file, prefix+".expect_json_true", "requires response_type: json")
	}
	if step.ExtractFormSelector != "" {
		if isPageStep {
			return validationErr(file, prefix+".extract_form_selector", "is not allowed in page_steps")
		}
		if err := validateCSSSelector(step.ExtractFormSelector); err != nil {
			return validationErr(file, prefix+".extract_form_selector", err.Error())
		}
	}
	if hasControlChars(step.SetProbeReferer) {
		return validationErr(file, prefix+".set_probe_referer", "must not contain control characters")
	}
	if hasControlChars(step.SetDownloadURL) {
		return validationErr(file, prefix+".set_download_url", "must not contain control characters")
	}
	method := strings.ToUpper(strings.TrimSpace(step.SetProbeMethod))
	if method != "" && method != "GET" && method != "POST" {
		return validationErr(file, prefix+".set_probe_method", "must be GET or POST")
	}
	if len(step.SetForm) > MaxQueryParams {
		return validationErr(file, prefix+".set_form", fmt.Sprintf("must have at most %d fields", MaxQueryParams))
	}
	if len(step.SetQuery) > MaxQueryParams {
		return validationErr(file, prefix+".set_query", fmt.Sprintf("must have at most %d fields", MaxQueryParams))
	}
	for key, value := range step.SetQuery {
		if key == "" || hasControlChars(key) || hasControlChars(value) {
			return validationErr(file, prefix+".set_query."+key, "contains invalid characters")
		}
	}
	for key, value := range step.SetForm {
		if key == "" || hasControlChars(key) || hasControlChars(value) {
			return validationErr(file, prefix+".set_form."+key, "contains invalid characters")
		}
	}
	for k, spec := range step.ExtractVars {
		if !varNameRegex.MatchString(k) {
			return validationErr(file, prefix+".extract_vars."+k, "invalid variable name")
		}
		if err := validateFieldSpec(file, prefix+".extract_vars."+k, spec, fieldKindText, true); err != nil {
			return err
		}
	}
	for k, spec := range step.ExtractFields {
		kind, ok := downloadFields[k]
		if !ok {
			return validationErr(file, prefix+".extract_fields."+k, "unknown download field")
		}
		if err := validateFieldSpec(file, prefix+".extract_fields."+k, spec, kind, true); err != nil {
			return err
		}
	}
	return nil
}

func validateStepRequestSpec(file, prefix string, req RequestSpec) error {
	method := strings.ToUpper(strings.TrimSpace(req.Method))
	if method != "GET" && method != "POST" {
		return validationErr(file, prefix+".method", "must be GET or POST")
	}
	if strings.TrimSpace(req.URL) == "" && strings.TrimSpace(req.Path) == "" {
		return validationErr(file, prefix, "url or path is required")
	}
	if strings.TrimSpace(req.URL) != "" && strings.TrimSpace(req.Path) != "" {
		return validationErr(file, prefix, "cannot specify both url and path")
	}
	if req.Path != "" && !strings.HasPrefix(req.Path, "/") {
		return validationErr(file, prefix+".path", "must start with /")
	}
	if hasControlChars(req.URL) || strings.Contains(req.URL, "\\") || hasControlChars(req.Path) || strings.Contains(req.Path, "\\") {
		return validationErr(file, prefix, "contains forbidden control characters or backslashes")
	}
	for k, v := range req.Query {
		if k == "" || hasControlChars(k) || hasControlChars(v) {
			return validationErr(file, prefix+".query."+k, "invalid query param")
		}
	}
	for k, v := range req.Form {
		if k == "" || hasControlChars(k) || hasControlChars(v) {
			return validationErr(file, prefix+".form."+k, "invalid form param")
		}
	}
	if len(req.Headers) > MaxHeaders {
		return validationErr(file, prefix+".headers", fmt.Sprintf("must have at most %d headers", MaxHeaders))
	}
	for k, v := range req.Headers {
		if hasControlChars(k) || hasControlChars(v) {
			return validationErr(file, prefix+".headers."+k, "header contains control characters")
		}
		lower := strings.ToLower(strings.TrimSpace(k))
		if _, ok := allowedHeaderNames[lower]; !ok {
			return validationErr(file, prefix+".headers."+k, "header is not in allowlist")
		}
	}
	return nil
}

func validateRequestSpec(file, prefix string, req RequestSpec, scope string) error {
	if req.Method != "GET" && (req.Method != "POST" || (scope != "search" && scope != "console_search")) {
		return validationErr(file, prefix+".method", "must be GET, or POST for search/console_search")
	}
	if len(req.Form) > 0 && req.Method != "POST" {
		return validationErr(file, prefix+".form", "requires method POST")
	}
	if len(req.Headers) > 0 {
		return validationErr(file, prefix+".headers", "use provider.headers for search/details requests")
	}

	if scope == "details" {
		if req.URL != "{{game_url}}" {
			return validationErr(file, prefix+".url", "must be exactly {{game_url}}")
		}
		if req.Path != "" {
			return validationErr(file, prefix+".path", "must be empty for details request")
		}
		if req.PagePath != "" {
			return validationErr(file, prefix+".page_path", "must be empty for details request")
		}
		if len(req.Query) > 0 {
			return validationErr(file, prefix+".query", "must be empty for details request")
		}
		return nil
	}

	if req.URL != "" {
		return validationErr(file, prefix+".url", "must be empty; use path and query")
	}
	if req.Path == "" || !strings.HasPrefix(req.Path, "/") {
		return validationErr(file, prefix+".path", "must be a non-empty path starting with /")
	}
	if len(req.Path) > MaxPathBytes {
		return validationErr(file, prefix+".path", fmt.Sprintf("exceeds %d bytes", MaxPathBytes))
	}
	if strings.Contains(req.Path, "://") || strings.Contains(req.Path, "\\") || strings.Contains(req.Path, "#") || strings.Contains(req.Path, "?") || strings.HasPrefix(req.Path, "//") || hasControlChars(req.Path) {
		return validationErr(file, prefix+".path", "contains forbidden URL characters")
	}
	if req.PagePath != "" {
		if !strings.HasPrefix(req.PagePath, "/") {
			return validationErr(file, prefix+".page_path", "must start with /")
		}
		if len(req.PagePath) > MaxPathBytes {
			return validationErr(file, prefix+".page_path", fmt.Sprintf("exceeds %d bytes", MaxPathBytes))
		}
		if strings.Contains(req.PagePath, "://") || strings.Contains(req.PagePath, "\\") || strings.Contains(req.PagePath, "#") || strings.Contains(req.PagePath, "?") || strings.HasPrefix(req.PagePath, "//") || hasControlChars(req.PagePath) {
			return validationErr(file, prefix+".page_path", "contains forbidden URL characters")
		}
	}
	if len(req.Query)+len(req.Form) > MaxQueryParams {
		return validationErr(file, prefix, fmt.Sprintf("must have at most %d query/form parameters", MaxQueryParams))
	}

	allowedPlaceholders := map[string]struct{}{
		"query": {},
		"page":  {},
	}
	if scope == "console_search" || scope == "catalog_browse" {
		allowedPlaceholders["console"] = struct{}{}
	}

	validatePathTokens := func(field, pathVal string) error {
		tokens, err := extractPlaceholders(pathVal)
		if err != nil {
			return validationErr(file, field, err.Error())
		}
		for _, tok := range tokens {
			if _, ok := allowedPlaceholders[tok]; !ok {
				return validationErr(file, field, fmt.Sprintf("placeholder {{%s}} is not allowed in %s", tok, scope))
			}
			if (scope == "console_search" || scope == "catalog_browse") && (tok == "query" || tok == "page") {
				return validationErr(file, field, fmt.Sprintf("placeholder {{%s}} in %s must be a query parameter value", tok, scope))
			}
		}
		return nil
	}
	if err := validatePathTokens(prefix+".path", req.Path); err != nil {
		return err
	}
	if req.PagePath != "" {
		if err := validatePathTokens(prefix+".page_path", req.PagePath); err != nil {
			return err
		}
	}

	queryCount := 0
	pageCount := 0
	for _, params := range []struct {
		name   string
		values map[string]string
	}{{"query", req.Query}, {"form", req.Form}} {
		for k, v := range params.values {
			field := prefix + "." + params.name + "." + k
			if params.name == "form" {
				if _, exists := req.Query[k]; exists {
					return validationErr(file, field, "parameter keys must be distinct across query and form")
				}
			}
			if k == "" || hasControlChars(k) || hasControlChars(v) {
				return validationErr(file, field, "parameter key and value must be valid without control characters")
			}
			if strings.Contains(k, "{{") || strings.Contains(k, "}}") {
				return validationErr(file, field, "placeholders are not allowed in parameter keys")
			}
			tokens, err := extractPlaceholders(v)
			if err != nil {
				return validationErr(file, field, err.Error())
			}
			for _, tok := range tokens {
				if _, ok := allowedPlaceholders[tok]; !ok {
					return validationErr(file, field, fmt.Sprintf("placeholder {{%s}} is not allowed in %s", tok, scope))
				}
				if scope == "console_search" || scope == "catalog_browse" {
					if tok == "query" {
						if v != "{{query}}" {
							return validationErr(file, field, scope+" search parameter value must be exactly {{query}}")
						}
						queryCount++
					}
					if tok == "page" {
						if v != "{{page}}" {
							return validationErr(file, field, "console_search page parameter value must be exactly {{page}}")
						}
						pageCount++
					}
				}
			}
		}
	}

	if scope == "console_search" {
		paramsField := prefix + ".query"
		if len(req.Form) > 0 {
			paramsField = prefix + ".form"
		}
		if queryCount != 1 {
			return validationErr(file, paramsField, "console_search requires exactly one {{query}} query/form parameter")
		}
		if pageCount > 1 {
			return validationErr(file, paramsField, "console_search allows at most one {{page}} query/form parameter")
		}
	}
	if scope == "catalog_browse" {
		if queryCount != 0 {
			return validationErr(file, prefix+".query", "catalog_browse does not accept a {{query}} parameter")
		}
		if pageCount != 1 {
			return validationErr(file, prefix+".query", "catalog_browse requires exactly one {{page}} query parameter")
		}
	}

	return nil
}

func validateCollectionSpec(file, prefix string, col CollectionSpec, maxAllowed int, allowedFields map[string]fieldKind, requireFields bool) error {
	modes := 0
	if strings.TrimSpace(col.Selector) != "" {
		modes++
	}
	if col.FromRegex != nil {
		modes++
	}
	if col.FromJSON != nil {
		modes++
	}
	if modes != 1 {
		return validationErr(file, prefix, "must configure exactly one of selector, from_regex, or from_json")
	}
	if col.FromRegex != nil {
		if col.FromRegex.Pattern == "" || len(col.FromRegex.Pattern) > MaxRegexPatternBytes {
			return validationErr(file, prefix+".from_regex.pattern", fmt.Sprintf("regex pattern must be between 1 and %d bytes", MaxRegexPatternBytes))
		}
		re, err := regexp.Compile(col.FromRegex.Pattern)
		if err != nil {
			return validationErr(file, prefix+".from_regex.pattern", fmt.Sprintf("invalid RE2 pattern: %v", err))
		}
		if col.FromRegex.Group < 0 || col.FromRegex.Group > re.NumSubexp() {
			return validationErr(file, prefix+".from_regex.group", fmt.Sprintf("group %d out of range [0, %d]", col.FromRegex.Group, re.NumSubexp()))
		}
		if !varNameRegex.MatchString(col.FromRegex.VarName) {
			return validationErr(file, prefix+".from_regex.var_name", "var_name is required and must be lowercase identifier")
		}
	} else if col.FromJSON != nil {
		if col.FromJSON.Pattern == "" || len(col.FromJSON.Pattern) > MaxRegexPatternBytes {
			return validationErr(file, prefix+".from_json.pattern", fmt.Sprintf("regex pattern must be between 1 and %d bytes", MaxRegexPatternBytes))
		}
		re, err := regexp.Compile(col.FromJSON.Pattern)
		if err != nil {
			return validationErr(file, prefix+".from_json.pattern", fmt.Sprintf("invalid RE2 pattern: %v", err))
		}
		if col.FromJSON.Group < 0 || col.FromJSON.Group > re.NumSubexp() {
			return validationErr(file, prefix+".from_json.group", fmt.Sprintf("group %d out of range [0, %d]", col.FromJSON.Group, re.NumSubexp()))
		}
	} else {
		if err := validateCSSSelector(col.Selector); err != nil {
			return validationErr(file, prefix+".selector", err.Error())
		}
	}
	if hasControlChars(col.AfterText) || hasControlChars(col.URLMustContain) || hasControlChars(col.ConsoleURLTemplate) {
		return validationErr(file, prefix, "must not contain control characters")
	}
	if col.URLMustContain != "" && len(col.URLMustContainAny) > 0 {
		return validationErr(file, prefix, "url_must_contain and url_must_contain_any cannot be combined")
	}
	if len(col.URLMustContainAny) > MaxURLConstraints {
		return validationErr(file, prefix+".url_must_contain_any", fmt.Sprintf("must have at most %d entries", MaxURLConstraints))
	}
	for i, marker := range col.URLMustContainAny {
		if strings.TrimSpace(marker) == "" || len(marker) > MaxIntermediateValueBytes || hasControlChars(marker) {
			return validationErr(file, fmt.Sprintf("%s.url_must_contain_any[%d]", prefix, i), "must be non-empty, bounded, and contain no control characters")
		}
	}
	if col.ConsoleURLTemplate != "" && len(col.ConsoleURLTemplates) > 0 {
		return validationErr(file, prefix, "console_url_template and console_url_templates cannot be combined")
	}
	if len(col.ConsoleURLTemplates) > MaxURLConstraints {
		return validationErr(file, prefix+".console_url_templates", fmt.Sprintf("must have at most %d entries", MaxURLConstraints))
	}
	for i, tmpl := range col.ConsoleURLTemplates {
		if strings.TrimSpace(tmpl) == "" || len(tmpl) > MaxPathBytes || hasControlChars(tmpl) {
			return validationErr(file, fmt.Sprintf("%s.console_url_templates[%d]", prefix, i), "must be non-empty, bounded, and contain no control characters")
		}
	}
	if col.MaxItems < 0 || col.MaxItems > maxAllowed {
		return validationErr(file, prefix+".max_items", fmt.Sprintf("must be between 0 and %d", maxAllowed))
	}
	if requireFields && len(col.Fields) == 0 {
		return validationErr(file, prefix+".fields", "must declare at least one field")
	}
	for varName, spec := range col.Vars {
		if !varNameRegex.MatchString(varName) {
			return validationErr(file, prefix+".vars."+varName, "invalid variable name")
		}
		if err := validateFieldSpec(file, prefix+".vars."+varName, spec, fieldKindText, true); err != nil {
			return err
		}
	}
	for name, spec := range col.Fields {
		kind, ok := allowedFields[name]
		if !ok {
			return validationErr(file, prefix+".fields."+name, "unknown field")
		}
		if err := validateFieldSpec(file, prefix+".fields."+name, spec, kind, true); err != nil {
			return err
		}
	}
	return nil
}

func validateFieldSpec(file, prefix string, f FieldSpec, kind fieldKind, allowEmptySelector bool) error {
	return validateFieldSpecWithDepth(file, prefix, f, kind, allowEmptySelector, 0)
}

func validateFieldSpecWithDepth(file, prefix string, f FieldSpec, kind fieldKind, allowEmptySelector bool, depth int) error {
	if depth > MaxFallbackDepth {
		return validationErr(file, prefix+".fallback", fmt.Sprintf("fallback depth exceeds %d", MaxFallbackDepth))
	}
	isListKind := kind == fieldKindTextList || kind == fieldKindImageURLList
	if f.All && !isListKind {
		return validationErr(file, prefix+".all", "all: true is only permitted on list fields (regions, screenshots)")
	}

	switch f.From {
	case "text", "paragraph_text":
		if f.Attribute != "" || f.Value != "" {
			return validationErr(file, prefix, "attribute and value must be empty when from is text/paragraph_text")
		}
	case "html":
		if kind != fieldKindText && kind != fieldKindTextList {
			return validationErr(file, prefix+".from", "html extraction is only allowed for textual fields")
		}
		if f.Attribute != "" || f.Value != "" {
			return validationErr(file, prefix, "attribute and value must be empty when from is html")
		}
	case "attribute":
		if strings.TrimSpace(f.Attribute) == "" || hasControlChars(f.Attribute) {
			return validationErr(file, prefix+".attribute", "attribute is required when from is attribute")
		}
		if f.Value != "" {
			return validationErr(file, prefix+".value", "value must be empty when from is attribute")
		}
	case "constant":
		if kind != fieldKindText {
			return validationErr(file, prefix+".from", "constant extraction is only allowed for non-sensitive textual fields")
		}
		if f.Value == "" || len(f.Value) > MaxIntermediateValueBytes || hasControlChars(f.Value) {
			return validationErr(file, prefix+".value", "value is required for constant extraction and must be bounded without control characters")
		}
		if f.Attribute != "" || f.Selector != "" || f.All {
			return validationErr(file, prefix, "selector, attribute, and all must not be set when from is constant")
		}
	case "var":
		if !varNameRegex.MatchString(f.Value) {
			return validationErr(file, prefix+".value", "value must be a valid variable name when from is var")
		}
		if f.Attribute != "" || f.Selector != "" || f.All {
			return validationErr(file, prefix, "selector, attribute, and all must not be set when from is var")
		}
	case "page_url":
		if f.Attribute != "" || f.Value != "" || f.Selector != "" || f.All {
			return validationErr(file, prefix, "selector, attribute, value, and all must not be set when from is page_url")
		}
	case "regex":
		if f.Pattern == "" || len(f.Pattern) > MaxRegexPatternBytes {
			return validationErr(file, prefix+".pattern", fmt.Sprintf("regex pattern must be between 1 and %d bytes", MaxRegexPatternBytes))
		}
		re, err := regexp.Compile(f.Pattern)
		if err != nil {
			return validationErr(file, prefix+".pattern", fmt.Sprintf("invalid RE2 pattern: %v", err))
		}
		if f.Group < 0 || f.Group > re.NumSubexp() {
			return validationErr(file, prefix+".group", fmt.Sprintf("group %d out of range [0, %d]", f.Group, re.NumSubexp()))
		}
	case "json_ld", "json":
		if strings.TrimSpace(f.JSONPath) == "" || hasControlChars(f.JSONPath) {
			return validationErr(file, prefix+".json_path", "json_path is required when from is json_ld or json")
		}
	case "labeled_value":
		if err := validateCSSSelector(f.RowSelector); err != nil {
			return validationErr(file, prefix+".row_selector", err.Error())
		}
		if err := validateCSSSelector(f.LabelSelector); err != nil {
			return validationErr(file, prefix+".label_selector", err.Error())
		}
		if f.ValueSelector != "" {
			if err := validateCSSSelector(f.ValueSelector); err != nil {
				return validationErr(file, prefix+".value_selector", err.Error())
			}
		}
		if strings.TrimSpace(f.LabelContains) == "" && strings.TrimSpace(f.LabelExact) == "" {
			return validationErr(file, prefix, "label_contains or label_exact is required when from is labeled_value")
		}
	default:
		return validationErr(file, prefix+".from", "must be one of text, paragraph_text, html, attribute, constant, var, page_url, regex, json_ld, json, labeled_value")
	}

	switch f.From {
	case "text", "paragraph_text", "html", "attribute":
		if f.Selector == "" {
			if !allowEmptySelector {
				return validationErr(file, prefix+".selector", "selector is required")
			}
		} else if err := validateCSSSelector(f.Selector); err != nil {
			return validationErr(file, prefix+".selector", err.Error())
		}
	default:
		if f.Selector != "" {
			if err := validateCSSSelector(f.Selector); err != nil {
				return validationErr(file, prefix+".selector", err.Error())
			}
		}
	}

	if len(f.Transforms) > MaxTransformsPerField {
		return validationErr(file, prefix+".transforms", fmt.Sprintf("must have at most %d transforms", MaxTransformsPerField))
	}

	for i, tr := range f.Transforms {
		trField := fmt.Sprintf("%s.transforms[%d]", prefix, i)
		isLast := i == len(f.Transforms)-1
		switch tr.Name {
		case "trim", "collapse_whitespace", "lowercase", "uppercase", "title_case",
			"strip_tags", "url_unescape", "base64_decode", "strip_commas", "format_bytes", "absolute_url":
			if tr.Regex != nil || tr.Replace != nil || tr.Affix != nil || tr.MapValues != nil {
				return validationErr(file, trField, fmt.Sprintf("transform %q does not accept parameters", tr.Name))
			}
		case "parse_int":
			if kind != fieldKindInt {
				return validationErr(file, trField, "parse_int is only allowed on integer fields")
			}
			if !isLast {
				return validationErr(file, trField, "parse_int must be the final transform")
			}
		case "parse_float":
			if kind != fieldKindFloat {
				return validationErr(file, trField, "parse_float is only allowed on float fields")
			}
			if !isLast {
				return validationErr(file, trField, "parse_float must be the final transform")
			}
		case "regex":
			if tr.Regex == nil {
				return validationErr(file, trField, "regex transform requires pattern configuration")
			}
			if tr.Regex.Pattern == "" || len(tr.Regex.Pattern) > MaxRegexPatternBytes {
				return validationErr(file, trField+".pattern", fmt.Sprintf("regex pattern must be between 1 and %d bytes", MaxRegexPatternBytes))
			}
			re, err := regexp.Compile(tr.Regex.Pattern)
			if err != nil {
				return validationErr(file, trField+".pattern", fmt.Sprintf("invalid RE2 pattern: %v", err))
			}
			if tr.Regex.Group < 0 || tr.Regex.Group > re.NumSubexp() {
				return validationErr(file, trField+".group", fmt.Sprintf("group %d out of range [0, %d]", tr.Regex.Group, re.NumSubexp()))
			}
		case "replace":
			if tr.Replace == nil {
				return validationErr(file, trField, "replace transform requires old/new configuration")
			}
			if tr.Replace.Old == "" || len(tr.Replace.Old) > MaxReplaceBytes {
				return validationErr(file, trField+".old", fmt.Sprintf("old must be between 1 and %d bytes", MaxReplaceBytes))
			}
			if len(tr.Replace.New) > MaxReplaceBytes {
				return validationErr(file, trField+".new", fmt.Sprintf("new must be at most %d bytes", MaxReplaceBytes))
			}
		case "prefix", "suffix":
			if tr.Affix == nil {
				return validationErr(file, trField, fmt.Sprintf("%s transform requires value configuration", tr.Name))
			}
			if len(tr.Affix.Value) > MaxAffixBytes {
				return validationErr(file, trField+".value", fmt.Sprintf("value must be at most %d bytes", MaxAffixBytes))
			}
		case "map_values":
			if len(tr.MapValues) == 0 || len(tr.MapValues) > MaxMapValuesEntries {
				return validationErr(file, trField, fmt.Sprintf("map_values must have between 1 and %d entries", MaxMapValuesEntries))
			}
			for mk, mv := range tr.MapValues {
				if hasControlChars(mk) || hasControlChars(mv) || len(mv) > MaxIntermediateValueBytes {
					return validationErr(file, trField, "map_values entry is invalid")
				}
			}
		default:
			return validationErr(file, trField, fmt.Sprintf("unknown transform %q", tr.Name))
		}
	}

	if f.Fallback != nil {
		if err := validateFieldSpecWithDepth(file, prefix+".fallback", *f.Fallback, kind, true, depth+1); err != nil {
			return err
		}
	}

	return nil
}

func validateCSSSelector(sel string) error {
	trimmed := strings.TrimSpace(sel)
	if trimmed == "" {
		return fmt.Errorf("selector must be non-empty")
	}
	if len(sel) > MaxSelectorBytes {
		return fmt.Errorf("selector exceeds %d bytes", MaxSelectorBytes)
	}
	if hasControlChars(sel) {
		return fmt.Errorf("selector must not contain control characters")
	}
	if _, err := cascadia.Compile(trimmed); err != nil {
		return fmt.Errorf("invalid CSS selector: %v", err)
	}
	return nil
}

func validateManifestBaseURL(raw string) (string, error) {
	if raw == "" || hasControlChars(raw) || strings.Contains(raw, "\\") {
		return "", fmt.Errorf("must be a valid HTTPS URL without control characters or backslashes")
	}
	parsed, err := url.Parse(raw)
	if err != nil {
		return "", fmt.Errorf("invalid URL")
	}
	if parsed.Scheme != "https" {
		return "", fmt.Errorf("must use https scheme")
	}
	if parsed.User != nil {
		return "", fmt.Errorf("must not contain userinfo")
	}
	if parsed.Port() != "" {
		return "", fmt.Errorf("must not specify a custom port")
	}
	if parsed.RawQuery != "" || strings.Contains(raw, "?") {
		return "", fmt.Errorf("must not contain a query string")
	}
	if parsed.Fragment != "" || strings.Contains(raw, "#") {
		return "", fmt.Errorf("must not contain a fragment")
	}
	host, err := validateHostname(parsed.Host)
	if err != nil {
		return "", fmt.Errorf("invalid host: %w", err)
	}
	return host, nil
}

func validateHostname(raw string) (string, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return "", fmt.Errorf("hostname must be non-empty")
	}
	if hasControlChars(trimmed) {
		return "", fmt.Errorf("hostname must not contain control characters")
	}
	if strings.ContainsAny(trimmed, "/*?:@\\[] \t") {
		return "", fmt.Errorf("hostname must be a bare host without scheme, port, wildcard, or path")
	}
	if strings.HasPrefix(trimmed, ".") || strings.HasSuffix(trimmed, ".") {
		return "", fmt.Errorf("hostname must not have leading or trailing dots")
	}
	asciiHost, err := idna.Lookup.ToASCII(strings.ToLower(trimmed))
	if err != nil || asciiHost == "" {
		return "", fmt.Errorf("invalid IDNA hostname")
	}
	if _, err := netip.ParseAddr(asciiHost); err == nil {
		return "", fmt.Errorf("IP literals are not allowed")
	}
	if len(asciiHost) > 253 {
		return "", fmt.Errorf("hostname exceeds 253 characters")
	}
	labels := strings.Split(asciiHost, ".")
	if len(labels) < 2 {
		return "", fmt.Errorf("hostname must be a fully qualified domain name")
	}
	for _, label := range labels {
		if !hostLabelRegex.MatchString(label) {
			return "", fmt.Errorf("invalid hostname label %q", label)
		}
	}
	return asciiHost, nil
}

func normalizeHost(raw string) string {
	host, err := validateHostname(raw)
	if err != nil {
		return ""
	}
	return host
}

func extractPlaceholders(s string) ([]string, error) {
	cleaned := placeholderRe.ReplaceAllString(s, "")
	if strings.Contains(cleaned, "{{") || strings.Contains(cleaned, "}}") {
		return nil, fmt.Errorf("malformed or unknown placeholder syntax")
	}
	matches := placeholderRe.FindAllStringSubmatch(s, -1)
	out := make([]string, 0, len(matches))
	for _, m := range matches {
		out = append(out, m[1])
	}
	return out, nil
}

func hasControlChars(s string) bool {
	for i := 0; i < len(s); i++ {
		if s[i] < 32 || s[i] == 127 {
			return true
		}
	}
	return false
}
