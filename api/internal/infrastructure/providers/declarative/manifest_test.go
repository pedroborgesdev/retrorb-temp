package declarative

import (
	"errors"
	"strings"
	"testing"
)

const normativeManifestYAML = `schema_version: 1

provider:
  id: example_roms
  label: Example ROMs
  base_url: https://example.com
  domain: example.com
  timeout_seconds: 20
  search_budget_seconds: 30
  headers:
    Accept: text/html,application/xhtml+xml
    Accept-Language: en-US,en;q=0.9
  presentation:
    palette: blue
    texture: dots

network:
  allowed_image_hosts: [images.example.com]
  allowed_download_hosts: [downloads.example.com, cdn.example.com]

search:
  request:
    method: GET
    path: /search
    query:
      q: "{{query}}"
      page: "{{page}}"
  results:
    selector: .game-card
    max_items: 100
    fields:
      title:
        selector: .game-title
        from: text
        required: true
        transforms: [trim, collapse_whitespace]
      url:
        selector: a
        from: attribute
        attribute: href
        required: true
        transforms: [absolute_url]
      icon:
        selector: img
        from: attribute
        attribute: src
        transforms: [absolute_url]
      console:
        selector: .platform
        from: text
        transforms: [trim, collapse_whitespace]
      size:
        selector: .file-size
        from: text
        transforms: [trim, collapse_whitespace]
  pagination:
    next:
      selector: a.next-page
      from: attribute
      attribute: href

console_search:
  request:
    method: GET
    path: /roms/{{console}}
    query:
      q: "{{query}}"
      page: "{{page}}"
  consoles:
    - canonical_name: Game Boy Advance
      value: gba
    - canonical_name: Nintendo DS
      value: nds

details:
  request:
    method: GET
    url: "{{game_url}}"
  fields:
    name:
      selector: h1
      from: text
      required: true
      transforms: [trim, collapse_whitespace]
    description:
      selector: .description
      from: text
      transforms: [trim, collapse_whitespace]
    publisher:
      selector: "[data-field='publisher']"
      from: text
      transforms: [trim]
    icon:
      selector: .cover img
      from: attribute
      attribute: src
      transforms: [absolute_url]
    screenshots:
      selector: .screenshots img
      from: attribute
      attribute: src
      all: true
      transforms: [absolute_url]
    reviews_count:
      selector: .reviews-count
      from: text
      transforms:
        - regex:
            pattern: "([0-9]+)"
            group: 1
        - parse_int
    stars_rate:
      selector: .rating
      from: attribute
      attribute: data-rating
      transforms: [parse_float]
  downloads:
    selector: .download-row
    max_items: 50
    fields:
      filename:
        selector: .filename
        from: text
        transforms: [trim]
      type:
        selector: .format
        from: text
        transforms: [trim]
      size:
        selector: .size
        from: text
        transforms: [trim]
      download_url:
        selector: a.download
        from: attribute
        attribute: href
        required: true
        transforms: [absolute_url]
`

func TestManifestDecode_NormativeExample(t *testing.T) {
	m, err := DecodeManifest(strings.NewReader(normativeManifestYAML))
	if err != nil {
		t.Fatalf("DecodeManifest failed: %v", err)
	}
	if err := Validate(m); err != nil {
		t.Fatalf("Validate failed: %v", err)
	}

	if m.SchemaVersion != 1 {
		t.Fatalf("expected schema_version 1, got %d", m.SchemaVersion)
	}
	if m.Provider.ID != "example_roms" {
		t.Fatalf("expected id example_roms, got %q", m.Provider.ID)
	}
	if !m.Provider.SessionEnabled() {
		t.Fatal("provider session should default to enabled")
	}
	if m.ConsoleSearch == nil || len(m.ConsoleSearch.Consoles) != 2 {
		t.Fatalf("expected 2 console mappings, got %+v", m.ConsoleSearch)
	}
	reviewsField := m.Details.Fields["reviews_count"]
	if len(reviewsField.Transforms) != 2 || reviewsField.Transforms[0].Regex == nil || reviewsField.Transforms[1].Name != "parse_int" {
		t.Fatalf("unexpected reviews_count transforms: %+v", reviewsField.Transforms)
	}
}

func TestManifestDecode_ProviderSessionCanBeDisabled(t *testing.T) {
	yaml := strings.Replace(normativeManifestYAML, "domain: example.com", "domain: example.com\n  session: false", 1)
	m, err := DecodeManifest(strings.NewReader(yaml))
	if err != nil {
		t.Fatalf("DecodeManifest failed: %v", err)
	}
	if m.Provider.SessionEnabled() {
		t.Fatal("provider session should be disabled when explicitly false")
	}
}

func TestManifestDecode_ProviderLogoURL(t *testing.T) {
	for _, tc := range []struct {
		name  string
		url   string
		valid bool
	}{
		{"omitted", "", true},
		{"provider host", "https://example.com/logo.png", true},
		{"external CDN with query", "https://cdn.example.org/brand.svg?v=2", true},
		{"relative", "/logo.png", false},
		{"HTTP", "http://example.com/logo.png", false},
		{"data", "data:image/png;base64,AAAA", false},
		{"script", "javascript:alert(1)", false},
		{"userinfo", "https://user:pass@example.com/logo.png", false},
		{"port", "https://example.com:8080/logo.png", false},
		{"missing host", "https:///logo.png", false},
		{"backslash", `https://example.com/\logo.png`, false},
		{"whitespace", "https://example.com/logo name.png", false},
		{"too long", "https://example.com/" + strings.Repeat("a", 2048), false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			yaml := normativeManifestYAML
			if tc.url != "" {
				yaml = strings.Replace(yaml, "    texture: dots", "    texture: dots\n    logo_url: '"+tc.url+"'", 1)
			}
			m, err := DecodeManifest(strings.NewReader(yaml))
			if err != nil {
				t.Fatalf("DecodeManifest failed: %v", err)
			}
			if m.Provider.Presentation.LogoURL != tc.url {
				t.Fatalf("logo URL not preserved: %q", m.Provider.Presentation.LogoURL)
			}
			err = Validate(m)
			if tc.valid && err != nil {
				t.Fatalf("Validate failed: %v", err)
			}
			if !tc.valid {
				var manifestErr *Error
				if !errors.As(err, &manifestErr) || manifestErr.Field != "provider.presentation.logo_url" {
					t.Fatalf("expected logo_url validation error, got %v", err)
				}
			}
		})
	}
}

func TestManifestDecode_RejectsInvalidYAMLFeatures(t *testing.T) {
	tests := []struct {
		name string
		yaml string
	}{
		{
			name: "empty document",
			yaml: "   \n",
		},
		{
			name: "unknown top-level field",
			yaml: normativeManifestYAML + "\nextra_field: 123\n",
		},
		{
			name: "unknown nested field",
			yaml: strings.Replace(normativeManifestYAML, "texture: dots", "texture: dots\n    css: red", 1),
		},
		{
			name: "multiple documents",
			yaml: normativeManifestYAML + "\n---\nschema_version: 1\n",
		},
		{
			name: "duplicate keys",
			yaml: strings.Replace(normativeManifestYAML, "palette: blue", "palette: blue\n    palette: green", 1),
		},
		{
			name: "yaml anchor and alias",
			yaml: strings.Replace(normativeManifestYAML, "palette: blue", "palette: &p blue", 1),
		},
		{
			name: "custom yaml tag",
			yaml: strings.Replace(normativeManifestYAML, "label: Example ROMs", "label: !secret Example ROMs", 1),
		},
		{
			name: "unknown transform parameter",
			yaml: strings.Replace(normativeManifestYAML, "group: 1", "group: 1\n            flags: i", 1),
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			_, err := DecodeManifest(strings.NewReader(tc.yaml))
			if err == nil {
				t.Fatalf("expected DecodeManifest error for %s, got nil", tc.name)
			}
			var decErr *Error
			if !errors.As(err, &decErr) || decErr.Category != CategoryManifestDecode {
				t.Fatalf("expected CategoryManifestDecode, got %v", err)
			}
		})
	}
}

func TestBuildSetAndRejectRemovedAdapterField(t *testing.T) {
	m, err := DecodeManifest(strings.NewReader(normativeManifestYAML))
	if err != nil {
		t.Fatalf("DecodeManifest failed: %v", err)
	}
	m.SourceFile = "example.yaml"
	set, err := BuildSet([]Manifest{m}, nil)
	if err != nil {
		t.Fatalf("BuildSet failed: %v", err)
	}
	if len(set.Providers) != 1 || len(set.Definitions) != 1 || set.Definitions[0].ID != "example_roms" {
		t.Fatalf("unexpected compiled provider set: %+v", set)
	}
	if set.SourceFiles["example_roms"] != "example.yaml" {
		t.Fatalf("unexpected SourceFiles map: %+v", set.SourceFiles)
	}

	legacyAdapter := strings.Replace(normativeManifestYAML, "domain: example.com", "domain: example.com\n  adapter: romsfun_ajax", 1)
	if _, err := DecodeManifest(strings.NewReader(legacyAdapter)); err == nil {
		t.Fatalf("expected legacy provider.adapter field to be rejected as unknown")
	}
}

func TestNetworkDownloadProbeValidationAndRetryFallback(t *testing.T) {
	withProbe := strings.Replace(
		normativeManifestYAML,
		"  allowed_download_hosts: [downloads.example.com, cdn.example.com]",
		"  allowed_download_hosts: [downloads.example.com, cdn.example.com]\n  download_probe:\n    max_concurrency: 1\n    delay_ms: 250\n    timeout_seconds: 10",
		1,
	)
	m, err := DecodeManifest(strings.NewReader(withProbe))
	if err != nil {
		t.Fatalf("DecodeManifest(download_probe) failed: %v", err)
	}
	if err := Validate(m); err != nil {
		t.Fatalf("Validate(download_probe) failed: %v", err)
	}
	prov, err := NewProvider(m, nil)
	if err != nil {
		t.Fatalf("NewProvider failed: %v", err)
	}
	policy := prov.DownloadProbePolicy()
	if policy.MaxConcurrency != 1 || policy.Delay.Milliseconds() != 250 || policy.Timeout.Seconds() != 10 || policy.Skip {
		t.Fatalf("unexpected DownloadProbePolicy: %+v", policy)
	}

	invalidBounds := strings.Replace(
		normativeManifestYAML,
		"  allowed_download_hosts: [downloads.example.com, cdn.example.com]",
		"  allowed_download_hosts: [downloads.example.com, cdn.example.com]\n  download_probe:\n    max_concurrency: 9",
		1,
	)
	badM, err := DecodeManifest(strings.NewReader(invalidBounds))
	if err != nil {
		t.Fatalf("DecodeManifest failed: %v", err)
	}
	if err := Validate(badM); err == nil {
		t.Fatalf("expected Validate to reject download_probe.max_concurrency=9")
	}

	retryFallback := strings.Replace(
		normativeManifestYAML,
		"  allowed_download_hosts: [downloads.example.com, cdn.example.com]",
		"  allowed_download_hosts: [downloads.example.com, cdn.example.com]\n  download_retry:\n    attempts: 2\n    hosts: [downloads.example.com]\n    busy_statuses: [503]\n    max_connections: 1",
		1,
	)
	retryM, err := DecodeManifest(strings.NewReader(retryFallback))
	if err != nil {
		t.Fatalf("DecodeManifest(retry fallback) failed: %v", err)
	}
	if err := Validate(retryM); err != nil {
		t.Fatalf("Validate(retry fallback) failed: %v", err)
	}
	retryProv, err := NewProvider(retryM, nil)
	if err != nil {
		t.Fatalf("NewProvider(retry fallback) failed: %v", err)
	}
	if got := retryProv.DownloadProbePolicy().MaxConcurrency; got != 1 {
		t.Fatalf("expected DownloadProbePolicy.MaxConcurrency to fall back to download_retry.max_connections=1, got %d", got)
	}
}
