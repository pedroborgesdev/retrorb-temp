package declarative

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"strings"

	"gopkg.in/yaml.v3"
)

// ErrorCategory classifies declarative provider failures for structured logging and diagnostics.
type ErrorCategory string

const (
	CategoryManifestDecode       ErrorCategory = "manifest_decode"
	CategoryManifestValidation   ErrorCategory = "manifest_validation"
	CategoryRequestBuild         ErrorCategory = "request_build"
	CategoryUpstreamNetwork      ErrorCategory = "upstream_network"
	CategoryUpstreamStatus       ErrorCategory = "upstream_status"
	CategoryExtractRequiredField ErrorCategory = "extract_required_field"
	CategoryTransform            ErrorCategory = "transform"
	CategoryUnsafeURL            ErrorCategory = "unsafe_url"
)

// Error is a categorized error returned by the declarative provider engine.
type Error struct {
	Category ErrorCategory
	File     string
	Field    string
	Message  string
	Err      error
}

func (e *Error) Error() string {
	if e == nil {
		return ""
	}
	var parts []string
	if e.Category != "" {
		parts = append(parts, string(e.Category))
	}
	if e.File != "" {
		parts = append(parts, e.File)
	}
	if e.Field != "" {
		parts = append(parts, e.Field)
	}
	prefix := strings.Join(parts, ": ")
	if e.Message != "" && e.Err != nil {
		if prefix != "" {
			return fmt.Sprintf("%s: %s: %v", prefix, e.Message, e.Err)
		}
		return fmt.Sprintf("%s: %v", e.Message, e.Err)
	}
	if e.Message != "" {
		if prefix != "" {
			return fmt.Sprintf("%s: %s", prefix, e.Message)
		}
		return e.Message
	}
	if e.Err != nil {
		if prefix != "" {
			return fmt.Sprintf("%s: %v", prefix, e.Err)
		}
		return e.Err.Error()
	}
	return prefix
}

func (e *Error) Unwrap() error {
	if e == nil {
		return nil
	}
	return e.Err
}

// Manifest is the root YAML schema (schema_version: 1) for a declarative ROM provider.
type Manifest struct {
	SchemaVersion int                `yaml:"schema_version"`
	Provider      ProviderSpec       `yaml:"provider"`
	Network       NetworkSpec        `yaml:"network"`
	Captcha       *CaptchaSpec       `yaml:"captcha"`
	Search        SearchSpec         `yaml:"search"`
	ConsoleSearch *ConsoleSearchSpec `yaml:"console_search"`
	Details       DetailsSpec        `yaml:"details"`

	// SourceFile records the manifest basename when loaded from disk.
	SourceFile string `yaml:"-"`
}

// CaptchaSpec declares a provider challenge without provider-specific Go code.
// Credentials are supplied at runtime by the local UI and never stored in YAML.
type CaptchaSpec struct {
	Required          bool              `yaml:"required"`
	Solver            string            `yaml:"solver"`
	Type              string            `yaml:"type"`
	ChallengeStatuses []int             `yaml:"challenge_statuses"`
	PageURL           string            `yaml:"page_url"`
	SiteKey           FieldSpec         `yaml:"sitekey"`
	Action            string            `yaml:"action"`
	Data              string            `yaml:"data"`
	PageData          string            `yaml:"page_data"`
	UserAgent         string            `yaml:"user_agent"`
	Submit            CaptchaSubmitSpec `yaml:"submit"`
}

// CaptchaSubmitSpec describes how a solved token is returned to the challenged website.
type CaptchaSubmitSpec struct {
	Method  string            `yaml:"method"`
	URL     string            `yaml:"url"`
	Form    map[string]string `yaml:"form"`
	Headers map[string]string `yaml:"headers"`
}

// ProviderSpec defines provider identity, base URL, timeouts, headers, and UI presentation.
type ProviderSpec struct {
	CatalogSource       string            `yaml:"catalog_source"`
	ID                  string            `yaml:"id"`
	Label               string            `yaml:"label"`
	BaseURL             string            `yaml:"base_url"`
	Domain              string            `yaml:"domain"`
	Session             *bool             `yaml:"session"`
	TimeoutSeconds      int               `yaml:"timeout_seconds"`
	SearchBudgetSeconds int               `yaml:"search_budget_seconds"`
	Headers             map[string]string `yaml:"headers"`
	Presentation        PresentationSpec  `yaml:"presentation"`
}

// SessionEnabled reports whether requests for this provider share a stateful
// cookie session. Omission is intentionally stateful for backwards compatibility.
func (p ProviderSpec) SessionEnabled() bool {
	return p.Session == nil || *p.Session
}

// PresentationSpec selects UI theme tokens and optional artwork for a declarative provider.
type PresentationSpec struct {
	Palette string `yaml:"palette"`
	Texture string `yaml:"texture"`
	LogoURL string `yaml:"logo_url"`
}

// NetworkSpec declares explicit host allowlists or public-host policies for images and downloads.
type NetworkSpec struct {
	AllowedImageHosts          []string               `yaml:"allowed_image_hosts"`
	AllowedDownloadHosts       []string               `yaml:"allowed_download_hosts"`
	AllowAnyPublicImageHost    bool                   `yaml:"allow_any_public_image_host"`
	AllowAnyPublicDownloadHost bool                   `yaml:"allow_any_public_download_host"`
	DownloadChallenge          *DownloadChallengeSpec `yaml:"download_challenge"`
	DownloadRetry              *DownloadRetrySpec     `yaml:"download_retry"`
	DownloadProbe              *DownloadProbeSpec     `yaml:"download_probe"`
}

// DownloadProbeSpec configures pre-flight download availability probing on game details.
type DownloadProbeSpec struct {
	MaxConcurrency int  `yaml:"max_concurrency,omitempty"`
	DelayMs        int  `yaml:"delay_ms,omitempty"`
	TimeoutSeconds int  `yaml:"timeout_seconds,omitempty"`
	Skip           bool `yaml:"skip,omitempty"`
}

// DownloadRetrySpec applies only when opening or reading a selected file.
// Busy statuses keep a resolved file visible during the game-details probe.
type DownloadRetrySpec struct {
	Attempts                  int      `yaml:"attempts"`
	Hosts                     []string `yaml:"hosts"`
	BusyStatuses              []int    `yaml:"busy_statuses"`
	MaxConnections            int      `yaml:"max_connections,omitempty"`
	FailFastRetryAfterSeconds int      `yaml:"fail_fast_retry_after_seconds,omitempty"`
	ErrorJSONPath             string   `yaml:"error_json_path,omitempty"`
	BusyMessage               string   `yaml:"busy_message,omitempty"`
	IgnoreRetryAfter          bool     `yaml:"ignore_retry_after,omitempty"`
	RetryDelayMs              int      `yaml:"retry_delay_ms,omitempty"`
}

// DownloadChallengeSpec classifies intermittent challenges on external file hosts.
// It does not attempt to solve a challenge or change download availability.
type DownloadChallengeSpec struct {
	Type     string   `yaml:"type"`
	Required bool     `yaml:"required"`
	Hosts    []string `yaml:"hosts"`
	Resolver string   `yaml:"resolver"`
}

// SearchSpec configures global search requests, result extraction, pagination, and optional enrichment.
type SearchSpec struct {
	Request       RequestSpec        `yaml:"request"`
	Results       CollectionSpec     `yaml:"results"`
	Pagination    *PaginationSpec    `yaml:"pagination"`
	CatalogBrowse *CatalogBrowseSpec `yaml:"catalog_browse"`
	CatalogPath   string             `yaml:"catalog_path"`
	EmptyOn404    bool               `yaml:"empty_on_404"`
	Unpaginated   bool               `yaml:"unpaginated"`
	Enrich        *SearchEnrichSpec  `yaml:"enrich"`
}

// CatalogBrowseSpec selects an alternate browse strategy when a console is
// opened without a text query. It supports either a declared query sequence
// or a dedicated paginated endpoint with its own result extractor.
type CatalogBrowseSpec struct {
	QueryParam   string          `yaml:"query_param"`
	Values       []string        `yaml:"values"`
	Request      *RequestSpec    `yaml:"request"`
	Results      *CollectionSpec `yaml:"results"`
	MaxPages     int             `yaml:"max_pages"`
	HTMLFragment string          `yaml:"html_fragment"`
}

// SearchEnrichSpec enriches missing search result fields by opening each result page within budget.
type SearchEnrichSpec struct {
	MaxWorkers    int                  `yaml:"max_workers"`
	OnlyIfMissing []string             `yaml:"only_if_missing"`
	Fields        map[string]FieldSpec `yaml:"fields"`
}

// PaginationSpec configures next-page link detection.
type PaginationSpec struct {
	Next *FieldSpec `yaml:"next"`
}

// ConsoleSearchSpec configures console-filtered search and canonical console mappings.
type ConsoleSearchSpec struct {
	Request  RequestSpec   `yaml:"request"`
	Consoles []ConsoleSpec `yaml:"consoles"`
}

// ConsoleSpec maps a canonical catalog console name to the provider's console value.
type ConsoleSpec struct {
	CanonicalName string `yaml:"canonical_name"`
	Value         string `yaml:"value"`
}

// DetailsSpec configures game detail page fetching, metadata extraction, and downloads.
type DetailsSpec struct {
	FetchPage        *bool                 `yaml:"fetch_page"`
	Request          RequestSpec           `yaml:"request"`
	Vars             map[string]FieldSpec  `yaml:"vars"`
	Fields           map[string]FieldSpec  `yaml:"fields"`
	Downloads        *CollectionSpec       `yaml:"downloads"`
	DownloadPipeline *DownloadPipelineSpec `yaml:"download_pipeline"`
}

// DownloadPipelineSpec declares multi-step HTML/AJAX download discovery and link resolution.
type DownloadPipelineSpec struct {
	PageSteps          []PipelineStepSpec   `yaml:"page_steps"`
	Formats            *FormatVariantsSpec  `yaml:"formats"`
	Items              *CollectionSpec      `yaml:"items"`
	InitialItem        map[string]FieldSpec `yaml:"initial_item"`
	BeforeResolveSteps []PipelineStepSpec   `yaml:"before_resolve_steps"`
	PerItemSteps       []PipelineStepSpec   `yaml:"per_item_steps"`
	MaxWorkers         int                  `yaml:"max_workers"`
}

// FormatVariantsSpec declares how to discover selectable download formats (e.g. .wua/.wux/.rvz)
// from a page control such as a <select> dropdown and expand each base download item accordingly.
type FormatVariantsSpec struct {
	Selector                 string               `yaml:"selector"`
	Label                    FieldSpec            `yaml:"label"`
	Value                    FieldSpec            `yaml:"value"`
	ExcludeValues            []string             `yaml:"exclude_values"`
	QueryParam               string               `yaml:"query_param"`
	FormParam                string               `yaml:"form_param"`
	OmitParamValues          []string             `yaml:"omit_param_values"`
	SizeByValue              map[string]FieldSpec `yaml:"size_by_value"`
	AvailableByValue         map[string]FieldSpec `yaml:"available_by_value"`
	ReplaceFilenameExtension bool                 `yaml:"replace_filename_extension"`
}

// PipelineStepSpec defines one conditional HTTP/extraction step inside a download pipeline.
type PipelineStepSpec struct {
	IfPresent           string               `yaml:"if_present"`
	IfMissing           []string             `yaml:"if_missing"`
	Request             *RequestSpec         `yaml:"request"`
	ResponseType        string               `yaml:"response_type"`
	ExpectJSONTrue      string               `yaml:"expect_json_true"`
	ExtractVars         map[string]FieldSpec `yaml:"extract_vars"`
	ExtractFields       map[string]FieldSpec `yaml:"extract_fields"`
	ExtractFormSelector string               `yaml:"extract_form_selector"`
	SetProbeReferer     string               `yaml:"set_probe_referer"`
	SetDownloadURL      string               `yaml:"set_download_url"`
	SetProbeMethod      string               `yaml:"set_probe_method"`
	SetForm             map[string]string    `yaml:"set_form"`
	SetQuery            map[string]string    `yaml:"set_query"`
	UpdateDocument      *bool                `yaml:"update_document"`
}

// RequestSpec describes an HTTP request template (GET or POST form).
type RequestSpec struct {
	Method          string            `yaml:"method"`
	Path            string            `yaml:"path"`
	PagePath        string            `yaml:"page_path"`
	URL             string            `yaml:"url"`
	Query           map[string]string `yaml:"query"`
	Form            map[string]string `yaml:"form"`
	Headers         map[string]string `yaml:"headers"`
	OmitPageOnFirst bool              `yaml:"omit_page_on_first"`
}

// RegexCollectionSpec builds collection items directly from regex matches over HTML.
type RegexCollectionSpec struct {
	Pattern string `yaml:"pattern"`
	Group   int    `yaml:"group"`
	VarName string `yaml:"var_name"`
	Dedupe  bool   `yaml:"dedupe"`
}

// JSONCollectionSpec extracts an embedded JSON array/object from an HTML response.
type JSONCollectionSpec struct {
	Pattern string `yaml:"pattern"`
	Group   int    `yaml:"group"`
}

// CollectionSpec selects repeated HTML nodes or regex tokens and extracts fields and vars from each item.
type CollectionSpec struct {
	Selector              string               `yaml:"selector"`
	AfterText             string               `yaml:"after_text"`
	URLMustContain        string               `yaml:"url_must_contain"`
	URLMustContainAny     []string             `yaml:"url_must_contain_any"`
	ConsoleURLTemplate    string               `yaml:"console_url_template"`
	ConsoleURLTemplates   []string             `yaml:"console_url_templates"`
	PreFilterBeforeEnrich bool                 `yaml:"pre_filter_before_enrich"`
	FromRegex             *RegexCollectionSpec `yaml:"from_regex"`
	FromJSON              *JSONCollectionSpec  `yaml:"from_json"`
	MaxItems              int                  `yaml:"max_items"`
	Vars                  map[string]FieldSpec `yaml:"vars"`
	Fields                map[string]FieldSpec `yaml:"fields"`
}

// FieldSpec describes how a single domain field or variable is extracted and transformed.
type FieldSpec struct {
	Selector        string          `yaml:"selector"`
	From            string          `yaml:"from"`
	Attribute       string          `yaml:"attribute"`
	Value           string          `yaml:"value"`
	Pattern         string          `yaml:"pattern"`
	Group           int             `yaml:"group"`
	JSONPath        string          `yaml:"json_path"`
	RowSelector     string          `yaml:"row_selector"`
	LabelSelector   string          `yaml:"label_selector"`
	LabelContains   string          `yaml:"label_contains"`
	LabelExact      string          `yaml:"label_exact"`
	ValueSelector   string          `yaml:"value_selector"`
	SectionHeading  []string        `yaml:"section_heading"`
	TextContains    string          `yaml:"text_contains"`
	ExcludeContains []string        `yaml:"exclude_contains"`
	Required        bool            `yaml:"required"`
	All             bool            `yaml:"all"`
	Transforms      []TransformSpec `yaml:"transforms"`
	Fallback        *FieldSpec      `yaml:"fallback"`
}

// TransformSpec represents one pure bounded transform step.
type TransformSpec struct {
	Name      string
	Regex     *RegexTransformSpec
	Replace   *ReplaceTransformSpec
	Affix     *AffixTransformSpec
	MapValues map[string]string
}

// RegexTransformSpec configures a stdlib RE2 regex capture transform.
type RegexTransformSpec struct {
	Pattern string `yaml:"pattern"`
	Group   int    `yaml:"group"`
}

// ReplaceTransformSpec configures a literal string replacement transform.
type ReplaceTransformSpec struct {
	Old   string `yaml:"old"`
	New   string `yaml:"new"`
	Count *int   `yaml:"count"`
}

// AffixTransformSpec configures a literal prefix or suffix transform.
type AffixTransformSpec struct {
	Value string `yaml:"value"`
}

// UnmarshalYAML decodes either a scalar transform name ("trim") or a single-key map transform.
func (t *TransformSpec) UnmarshalYAML(value *yaml.Node) error {
	switch value.Kind {
	case yaml.ScalarNode:
		if value.Tag != "!!str" {
			return fmt.Errorf("transform scalar must be a string, got %s", value.Tag)
		}
		t.Name = value.Value
		t.Regex = nil
		t.Replace = nil
		t.Affix = nil
		t.MapValues = nil
		return nil
	case yaml.MappingNode:
		if len(value.Content) != 2 {
			return fmt.Errorf("transform mapping must have exactly one key")
		}
		keyNode := value.Content[0]
		valNode := value.Content[1]
		if keyNode.Kind != yaml.ScalarNode || keyNode.Tag != "!!str" {
			return fmt.Errorf("transform key must be a string")
		}
		name := keyNode.Value
		t.Name = name
		t.Regex = nil
		t.Replace = nil
		t.Affix = nil
		t.MapValues = nil

		switch name {
		case "regex":
			var cfg RegexTransformSpec
			if err := decodeNodeStrict(valNode, &cfg); err != nil {
				return fmt.Errorf("invalid regex transform: %w", err)
			}
			t.Regex = &cfg
			return nil
		case "replace":
			var cfg ReplaceTransformSpec
			if err := decodeNodeStrict(valNode, &cfg); err != nil {
				return fmt.Errorf("invalid replace transform: %w", err)
			}
			t.Replace = &cfg
			return nil
		case "prefix", "suffix":
			var cfg AffixTransformSpec
			if err := decodeNodeStrict(valNode, &cfg); err != nil {
				return fmt.Errorf("invalid %s transform: %w", name, err)
			}
			t.Affix = &cfg
			return nil
		case "map_values":
			var cfg map[string]string
			if err := decodeNodeStrict(valNode, &cfg); err != nil {
				return fmt.Errorf("invalid map_values transform: %w", err)
			}
			t.MapValues = cfg
			return nil
		default:
			return fmt.Errorf("unknown parameterized transform %q", name)
		}
	default:
		return fmt.Errorf("transform must be a string or single-key mapping")
	}
}

func decodeNodeStrict(node *yaml.Node, out any) error {
	if node.Kind != yaml.MappingNode {
		return fmt.Errorf("expected mapping")
	}
	raw, err := yaml.Marshal(node)
	if err != nil {
		return err
	}
	dec := yaml.NewDecoder(bytes.NewReader(raw))
	dec.KnownFields(true)
	if err := dec.Decode(out); err != nil {
		return err
	}
	return nil
}

// EffectiveImageHosts returns the normalized image host allowlist, returning nil when
// allow_any_public_image_host is true, or defaulting to [provider.domain] when omitted.
func (m Manifest) EffectiveImageHosts() []string {
	if m.Network.AllowAnyPublicImageHost {
		return nil
	}
	if m.Network.AllowedImageHosts == nil {
		domain := normalizeHost(m.Provider.Domain)
		if domain == "" {
			return nil
		}
		return []string{domain}
	}
	out := make([]string, 0, len(m.Network.AllowedImageHosts))
	for _, h := range m.Network.AllowedImageHosts {
		if norm := normalizeHost(h); norm != "" {
			out = append(out, norm)
		}
	}
	return out
}

// EffectiveDownloadHosts returns the normalized download host allowlist, returning nil when
// allow_any_public_download_host is true (preserving public-IP DNS pinning without static CDN pinning),
// or defaulting to [provider.domain] when omitted.
func (m Manifest) EffectiveDownloadHosts() []string {
	if m.Network.AllowAnyPublicDownloadHost {
		return nil
	}
	if m.Network.AllowedDownloadHosts == nil {
		domain := normalizeHost(m.Provider.Domain)
		if domain == "" {
			return nil
		}
		return []string{domain}
	}
	out := make([]string, 0, len(m.Network.AllowedDownloadHosts))
	for _, h := range m.Network.AllowedDownloadHosts {
		if norm := normalizeHost(h); norm != "" {
			out = append(out, norm)
		}
	}
	return out
}

// DecodeManifest strictly decodes a single YAML document into a Manifest.
// It rejects aliases, anchors, custom tags, merge keys, duplicate keys, multiple documents, and unknown fields.
func DecodeManifest(r io.Reader) (Manifest, error) {
	data, err := io.ReadAll(io.LimitReader(r, MaxManifestBytes+1))
	if err != nil {
		return Manifest{}, &Error{
			Category: CategoryManifestDecode,
			Message:  "failed to read manifest",
			Err:      err,
		}
	}
	if len(data) > MaxManifestBytes {
		return Manifest{}, &Error{
			Category: CategoryManifestDecode,
			Message:  fmt.Sprintf("manifest exceeds maximum size of %d bytes", MaxManifestBytes),
		}
	}
	return DecodeManifestBytes(data)
}

// DecodeManifestBytes strictly decodes a single YAML document from raw bytes.
func DecodeManifestBytes(data []byte) (Manifest, error) {
	if len(data) > MaxManifestBytes {
		return Manifest{}, &Error{
			Category: CategoryManifestDecode,
			Message:  fmt.Sprintf("manifest exceeds maximum size of %d bytes", MaxManifestBytes),
		}
	}

	var doc yaml.Node
	astDec := yaml.NewDecoder(bytes.NewReader(data))
	if err := astDec.Decode(&doc); err != nil {
		if errors.Is(err, io.EOF) {
			return Manifest{}, &Error{
				Category: CategoryManifestDecode,
				Message:  "manifest is empty",
			}
		}
		return Manifest{}, &Error{
			Category: CategoryManifestDecode,
			Message:  "invalid YAML syntax",
			Err:      err,
		}
	}
	if doc.Kind == 0 || len(doc.Content) == 0 {
		return Manifest{}, &Error{
			Category: CategoryManifestDecode,
			Message:  "manifest document is empty",
		}
	}

	// Reject multi-document streams.
	var extra yaml.Node
	if err := astDec.Decode(&extra); err != io.EOF {
		return Manifest{}, &Error{
			Category: CategoryManifestDecode,
			Message:  "multiple YAML documents are not allowed",
		}
	}

	if err := validateYAMLNode(&doc, 0); err != nil {
		return Manifest{}, &Error{
			Category: CategoryManifestDecode,
			Message:  err.Error(),
		}
	}

	var manifest Manifest
	dec := yaml.NewDecoder(bytes.NewReader(data))
	dec.KnownFields(true)
	if err := dec.Decode(&manifest); err != nil {
		return Manifest{}, &Error{
			Category: CategoryManifestDecode,
			Message:  "failed to decode manifest fields",
			Err:      err,
		}
	}

	return manifest, nil
}

const maxYAMLDepth = 32

func validateYAMLNode(node *yaml.Node, depth int) error {
	if node == nil {
		return nil
	}
	if depth > maxYAMLDepth {
		return fmt.Errorf("YAML nesting exceeds maximum depth of %d", maxYAMLDepth)
	}
	if node.Anchor != "" {
		return fmt.Errorf("YAML anchors are not allowed (line %d)", node.Line)
	}
	if node.Kind == yaml.AliasNode {
		return fmt.Errorf("YAML aliases are not allowed (line %d)", node.Line)
	}
	if !isAllowedYAMLTag(node.Tag) {
		return fmt.Errorf("custom YAML tag %q is not allowed (line %d)", node.Tag, node.Line)
	}

	if node.Kind == yaml.MappingNode {
		seen := make(map[string]struct{}, len(node.Content)/2)
		for i := 0; i+1 < len(node.Content); i += 2 {
			k := node.Content[i]
			v := node.Content[i+1]
			if k.Tag == "!!merge" || (k.Kind == yaml.ScalarNode && k.Value == "<<" && k.Tag == "!!merge") {
				return fmt.Errorf("YAML merge keys are not allowed (line %d)", k.Line)
			}
			if k.Kind != yaml.ScalarNode {
				return fmt.Errorf("YAML mapping key must be scalar (line %d)", k.Line)
			}
			if _, dup := seen[k.Value]; dup {
				return fmt.Errorf("duplicate YAML key %q (line %d)", k.Value, k.Line)
			}
			seen[k.Value] = struct{}{}
			if err := validateYAMLNode(k, depth+1); err != nil {
				return err
			}
			if err := validateYAMLNode(v, depth+1); err != nil {
				return err
			}
		}
		return nil
	}

	for _, child := range node.Content {
		if err := validateYAMLNode(child, depth+1); err != nil {
			return err
		}
	}
	return nil
}

func isAllowedYAMLTag(tag string) bool {
	switch tag {
	case "", "!!map", "!!seq", "!!str", "!!int", "!!float", "!!bool", "!!null":
		return true
	default:
		return false
	}
}
