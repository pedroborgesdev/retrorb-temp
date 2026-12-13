package declarative

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func mustDecodeNormative(t *testing.T) Manifest {
	t.Helper()
	m, err := DecodeManifest(strings.NewReader(normativeManifestYAML))
	if err != nil {
		t.Fatalf("decode normative manifest: %v", err)
	}
	return m
}

func TestProviderDownloadRetryPolicyIsHostScoped(t *testing.T) {
	manifest := mustDecodeNormative(t)
	manifest.Network.DownloadRetry = &DownloadRetrySpec{
		Attempts:                  3,
		Hosts:                     []string{"files.example.com"},
		BusyStatuses:              []int{503},
		MaxConnections:            1,
		FailFastRetryAfterSeconds: 60,
		ErrorJSONPath:             "data.error",
		BusyMessage:               "Servidor ocupado no momento.",
		IgnoreRetryAfter:          true,
		RetryDelayMs:              1500,
	}
	provider, err := NewProviderWithRunner(manifest, nil)
	if err != nil {
		t.Fatalf("new provider: %v", err)
	}
	if got := provider.DownloadRetryAttempts("FILES.EXAMPLE.COM"); got != 3 {
		t.Fatalf("retry attempts = %d, want 3", got)
	}
	if got := provider.DownloadRetryAttempts("other.example.com"); got != 0 {
		t.Fatalf("other host retry attempts = %d, want 0", got)
	}
	pol, matched := provider.DownloadRetryPolicy("FILES.EXAMPLE.COM")
	if !matched || pol.MaxConnections != 1 || pol.FailFastRetryAfterSeconds != 60 || pol.ErrorJSONPath != "data.error" || pol.BusyMessage != "Servidor ocupado no momento." || !pol.IgnoreRetryAfter || pol.RetryDelayMs != 1500 || len(pol.BusyStatuses) != 1 || pol.BusyStatuses[0] != 503 {
		t.Fatalf("unexpected DownloadRetryPolicy: matched=%v pol=%+v", matched, pol)
	}
	if _, matchedOther := provider.DownloadRetryPolicy("other.example.com"); matchedOther {
		t.Fatal("expected other host DownloadRetryPolicy not to match")
	}
	if !provider.IsDownloadBusyStatus("files.example.com", 503) || provider.IsDownloadBusyStatus("files.example.com", 403) || provider.IsDownloadBusyStatus("other.example.com", 503) {
		t.Fatal("busy status was not limited to the declared host and HTTP status")
	}
}

func TestValidate_Table(t *testing.T) {
	tests := []struct {
		name    string
		mutate  func(*Manifest)
		wantErr string
	}{
		{
			name:    "valid normative manifest",
			mutate:  func(m *Manifest) {},
			wantErr: "",
		},
		{
			name: "conflicting URL constraint forms",
			mutate: func(m *Manifest) {
				m.Search.Results.URLMustContain = "/game/"
				m.Search.Results.URLMustContainAny = []string{"/roms/", "/isos/"}
			},
			wantErr: "search.results",
		},
		{
			name:    "invalid schema version",
			mutate:  func(m *Manifest) { m.SchemaVersion = 2 },
			wantErr: "schema_version",
		},
		{
			name:    "invalid provider id uppercase",
			mutate:  func(m *Manifest) { m.Provider.ID = "ExampleRoms" },
			wantErr: "provider.id",
		},
		{
			name:    "invalid provider id too short",
			mutate:  func(m *Manifest) { m.Provider.ID = "a" },
			wantErr: "provider.id",
		},
		{
			name:    "empty label",
			mutate:  func(m *Manifest) { m.Provider.Label = "   " },
			wantErr: "provider.label",
		},
		{
			name:    "label too long",
			mutate:  func(m *Manifest) { m.Provider.Label = strings.Repeat("a", 81) },
			wantErr: "provider.label",
		},
		{
			name:    "http base_url rejected",
			mutate:  func(m *Manifest) { m.Provider.BaseURL = "http://example.com" },
			wantErr: "provider.base_url",
		},
		{
			name:    "base_url with userinfo rejected",
			mutate:  func(m *Manifest) { m.Provider.BaseURL = "https://user:pass@example.com" },
			wantErr: "provider.base_url",
		},
		{
			name:    "base_url with custom port rejected",
			mutate:  func(m *Manifest) { m.Provider.BaseURL = "https://example.com:8443" },
			wantErr: "provider.base_url",
		},
		{
			name:    "base_url with query rejected",
			mutate:  func(m *Manifest) { m.Provider.BaseURL = "https://example.com?a=1" },
			wantErr: "provider.base_url",
		},
		{
			name:    "base_url with fragment rejected",
			mutate:  func(m *Manifest) { m.Provider.BaseURL = "https://example.com#top" },
			wantErr: "provider.base_url",
		},
		{
			name:    "domain mismatch with base_url",
			mutate:  func(m *Manifest) { m.Provider.Domain = "other.example.com" },
			wantErr: "provider.domain",
		},
		{
			name:    "timeout out of range",
			mutate:  func(m *Manifest) { m.Provider.TimeoutSeconds = 61 },
			wantErr: "provider.timeout_seconds",
		},
		{
			name:    "budget out of range",
			mutate:  func(m *Manifest) { m.Provider.SearchBudgetSeconds = 121 },
			wantErr: "provider.search_budget_seconds",
		},
		{
			name: "forbidden Authorization header",
			mutate: func(m *Manifest) {
				m.Provider.Headers["Authorization"] = "Bearer secret"
			},
			wantErr: "provider.headers",
		},
		{
			name: "forbidden Cookie header",
			mutate: func(m *Manifest) {
				m.Provider.Headers["Cookie"] = "session=1"
			},
			wantErr: "provider.headers",
		},
		{
			name: "forbidden Sec- header",
			mutate: func(m *Manifest) {
				m.Provider.Headers["Sec-Fetch-Mode"] = "navigate"
			},
			wantErr: "provider.headers",
		},
		{
			name: "forbidden Proxy- header",
			mutate: func(m *Manifest) {
				m.Provider.Headers["Proxy-Authorization"] = "Basic abc"
			},
			wantErr: "provider.headers",
		},
		{
			name:    "invalid palette",
			mutate:  func(m *Manifest) { m.Provider.Presentation.Palette = "purple" },
			wantErr: "provider.presentation.palette",
		},
		{
			name:    "invalid texture",
			mutate:  func(m *Manifest) { m.Provider.Presentation.Texture = "stripes" },
			wantErr: "provider.presentation.texture",
		},
		{
			name: "wildcard in allowed_download_hosts rejected",
			mutate: func(m *Manifest) {
				m.Network.AllowedDownloadHosts = []string{"*.example.com"}
			},
			wantErr: "network.allowed_download_hosts",
		},
		{
			name: "optional file challenge is valid",
			mutate: func(m *Manifest) {
				m.Network.DownloadChallenge = &DownloadChallengeSpec{Type: "cloudflare", Hosts: []string{"files.example.com"}, Resolver: "browser_2captcha"}
			},
		},
		{
			name: "download retry policy is valid",
			mutate: func(m *Manifest) {
				m.Network.DownloadRetry = &DownloadRetrySpec{Attempts: 3, Hosts: []string{"files.example.com"}, BusyStatuses: []int{503}}
			},
		},
		{
			name: "download retry policy requires exact hosts",
			mutate: func(m *Manifest) {
				m.Network.DownloadRetry = &DownloadRetrySpec{Attempts: 3, Hosts: []string{"*.example.com"}, BusyStatuses: []int{503}}
			},
			wantErr: "network.download_retry.hosts",
		},
		{
			name: "download retry policy rejects invalid max_connections",
			mutate: func(m *Manifest) {
				m.Network.DownloadRetry = &DownloadRetrySpec{Attempts: 3, Hosts: []string{"files.example.com"}, BusyStatuses: []int{503}, MaxConnections: 99}
			},
			wantErr: "network.download_retry.max_connections",
		},
		{
			name: "download retry policy rejects invalid fail_fast_retry_after_seconds",
			mutate: func(m *Manifest) {
				m.Network.DownloadRetry = &DownloadRetrySpec{Attempts: 3, Hosts: []string{"files.example.com"}, BusyStatuses: []int{503}, FailFastRetryAfterSeconds: 2}
			},
			wantErr: "network.download_retry.fail_fast_retry_after_seconds",
		},
		{
			name: "download retry policy rejects invalid retry_delay_ms",
			mutate: func(m *Manifest) {
				m.Network.DownloadRetry = &DownloadRetrySpec{Attempts: 3, Hosts: []string{"files.example.com"}, BusyStatuses: []int{503}, RetryDelayMs: 50}
			},
			wantErr: "network.download_retry.retry_delay_ms",
		},
		{
			name: "download retry policy rejects invalid error_json_path",
			mutate: func(m *Manifest) {
				m.Network.DownloadRetry = &DownloadRetrySpec{Attempts: 3, Hosts: []string{"files.example.com"}, BusyStatuses: []int{503}, ErrorJSONPath: "bad..path!"}
			},
			wantErr: "network.download_retry.error_json_path",
		},
		{
			name: "download retry policy rejects control chars in busy_message",
			mutate: func(m *Manifest) {
				m.Network.DownloadRetry = &DownloadRetrySpec{Attempts: 3, Hosts: []string{"files.example.com"}, BusyStatuses: []int{503}, BusyMessage: "line1\nline2"}
			},
			wantErr: "network.download_retry.busy_message",
		},
		{
			name: "download retry policy rejects permanent status",
			mutate: func(m *Manifest) {
				m.Network.DownloadRetry = &DownloadRetrySpec{Attempts: 3, Hosts: []string{"files.example.com"}, BusyStatuses: []int{404}}
			},
			wantErr: "network.download_retry.busy_statuses",
		},
		{
			name: "unsupported file challenge resolver rejected",
			mutate: func(m *Manifest) {
				m.Network.DownloadChallenge = &DownloadChallengeSpec{Type: "cloudflare", Hosts: []string{"files.example.com"}, Resolver: "unknown"}
			},
			wantErr: "network.download_challenge.resolver",
		},
		{
			name: "file challenge cannot be required for the entire provider",
			mutate: func(m *Manifest) {
				m.Network.DownloadChallenge = &DownloadChallengeSpec{Type: "cloudflare", Required: true, Hosts: []string{"files.example.com"}}
			},
			wantErr: "network.download_challenge.required",
		},
		{
			name: "file challenge requires exact hosts",
			mutate: func(m *Manifest) {
				m.Network.DownloadChallenge = &DownloadChallengeSpec{Type: "cloudflare", Hosts: []string{"*.example.com"}}
			},
			wantErr: "network.download_challenge.hosts",
		},
		{
			name: "IP literal in allowed_image_hosts rejected",
			mutate: func(m *Manifest) {
				m.Network.AllowedImageHosts = []string{"127.0.0.1"}
			},
			wantErr: "network.allowed_image_hosts",
		},
		{
			name: "empty allowed_download_hosts rejected when downloads configured",
			mutate: func(m *Manifest) {
				m.Network.AllowedDownloadHosts = []string{}
			},
			wantErr: "network.allowed_download_hosts",
		},
		{
			name: "empty allowed_download_hosts allowed when downloads omitted",
			mutate: func(m *Manifest) {
				m.Network.AllowedDownloadHosts = []string{}
				m.Details.Downloads = nil
			},
			wantErr: "",
		},
		{
			name: "omitted host allowlists default to provider domain",
			mutate: func(m *Manifest) {
				m.Network.AllowedImageHosts = nil
				m.Network.AllowedDownloadHosts = nil
			},
			wantErr: "",
		},
		{
			name:    "PUT method rejected",
			mutate:  func(m *Manifest) { m.Search.Request.Method = "PUT" },
			wantErr: "search.request.method",
		},
		{
			name:    "unknown placeholder in search path rejected",
			mutate:  func(m *Manifest) { m.Search.Request.Path = "/search/{{secret}}" },
			wantErr: "search.request.path",
		},
		{
			name:    "game_url placeholder in search query rejected",
			mutate:  func(m *Manifest) { m.Search.Request.Query["u"] = "{{game_url}}" },
			wantErr: "search.request.query",
		},
		{
			name: "valid catalog browse sequence",
			mutate: func(m *Manifest) {
				m.ConsoleSearch = nil
				m.Search.CatalogBrowse = &CatalogBrowseSpec{QueryParam: "section", Values: []string{"A", "B"}}
			},
			wantErr: "",
		},
		{
			name: "catalog browse cannot coexist with explicit console search",
			mutate: func(m *Manifest) {
				m.Search.CatalogBrowse = &CatalogBrowseSpec{QueryParam: "section", Values: []string{"A"}}
			},
			wantErr: "search.catalog_browse",
		},
		{
			name: "catalog browse rejects invalid query parameter",
			mutate: func(m *Manifest) {
				m.ConsoleSearch = nil
				m.Search.CatalogBrowse = &CatalogBrowseSpec{QueryParam: "section[]", Values: []string{"A"}}
			},
			wantErr: "search.catalog_browse.query_param",
		},
		{
			name: "details request url must be {{game_url}}",
			mutate: func(m *Manifest) {
				m.Details.Request.URL = "https://example.com/game"
			},
			wantErr: "details.request.url",
		},
		{
			name: "unknown search result field rejected",
			mutate: func(m *Manifest) {
				m.Search.Results.Fields["custom"] = FieldSpec{Selector: ".x", From: "text"}
			},
			wantErr: "search.results.fields.custom",
		},
		{
			name: "max_items above 200 rejected",
			mutate: func(m *Manifest) {
				m.Search.Results.MaxItems = 201
			},
			wantErr: "search.results.max_items",
		},
		{
			name: "downloads max_items above 50 rejected",
			mutate: func(m *Manifest) {
				m.Details.Downloads.MaxItems = 51
			},
			wantErr: "details.downloads.max_items",
		},
		{
			name: "more than 16 transforms rejected",
			mutate: func(m *Manifest) {
				f := m.Details.Fields["name"]
				f.Transforms = make([]TransformSpec, 17)
				for i := range f.Transforms {
					f.Transforms[i] = TransformSpec{Name: "trim"}
				}
				m.Details.Fields["name"] = f
			},
			wantErr: "transforms",
		},
		{
			name: "parse_int not last rejected",
			mutate: func(m *Manifest) {
				f := m.Details.Fields["reviews_count"]
				f.Transforms = []TransformSpec{{Name: "parse_int"}, {Name: "trim"}}
				m.Details.Fields["reviews_count"] = f
			},
			wantErr: "parse_int",
		},
		{
			name: "parse_int on text field rejected",
			mutate: func(m *Manifest) {
				f := m.Details.Fields["name"]
				f.Transforms = []TransformSpec{{Name: "parse_int"}}
				m.Details.Fields["name"] = f
			},
			wantErr: "parse_int",
		},
		{
			name: "all true on scalar field rejected",
			mutate: func(m *Manifest) {
				f := m.Details.Fields["name"]
				f.All = true
				m.Details.Fields["name"] = f
			},
			wantErr: "all",
		},
		{
			name: "attribute missing when from attribute",
			mutate: func(m *Manifest) {
				f := m.Search.Results.Fields["url"]
				f.Attribute = ""
				m.Search.Results.Fields["url"] = f
			},
			wantErr: "attribute",
		},
		{
			name: "invalid CSS selector rejected",
			mutate: func(m *Manifest) {
				m.Search.Results.Selector = "div[unclosed"
			},
			wantErr: "search.results.selector",
		},
		{
			name: "duplicate console canonical_name rejected",
			mutate: func(m *Manifest) {
				m.ConsoleSearch.Consoles = append(m.ConsoleSearch.Consoles, ConsoleSpec{
					CanonicalName: "game boy advance",
					Value:         "gba2",
				})
			},
			wantErr: "console_search.consoles",
		},
		{
			name: "console_search missing query placeholder rejected",
			mutate: func(m *Manifest) {
				delete(m.ConsoleSearch.Request.Query, "q")
			},
			wantErr: "console_search.request.query",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			m := mustDecodeNormative(t)
			tc.mutate(&m)
			err := Validate(m)
			if tc.wantErr == "" {
				if err != nil {
					t.Fatalf("expected valid manifest, got error: %v", err)
				}
				return
			}
			if err == nil {
				t.Fatalf("expected error containing %q, got nil", tc.wantErr)
			}
			if !strings.Contains(err.Error(), tc.wantErr) {
				t.Fatalf("expected error containing %q, got %v", tc.wantErr, err)
			}
		})
	}
}

func TestLoader_AtomicAndLexicographical(t *testing.T) {
	dir := t.TempDir()

	manifestB := strings.ReplaceAll(normativeManifestYAML, "example_roms", "beta_roms")
	manifestA := strings.ReplaceAll(normativeManifestYAML, "example_roms", "alpha_roms")

	if err := os.WriteFile(filepath.Join(dir, "02-beta.yaml"), []byte(manifestB), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "01-alpha.yml"), []byte(manifestA), 0o600); err != nil {
		t.Fatal(err)
	}
	// Non-YAML files and subdirectories (examples/, schema/) must be ignored.
	if err := os.WriteFile(filepath.Join(dir, "README.md"), []byte("# docs"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(dir, "examples"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "examples", "broken.yaml"), []byte(":::not valid:::"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(dir, "schema"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "schema", "ignored.yml"), []byte("invalid: true"), 0o600); err != nil {
		t.Fatal(err)
	}

	manifests, err := Loader{Dir: dir}.Load()
	if err != nil {
		t.Fatalf("Load failed: %v", err)
	}
	if len(manifests) != 2 {
		t.Fatalf("expected 2 manifests, got %d", len(manifests))
	}
	if manifests[0].Provider.ID != "alpha_roms" || manifests[0].SourceFile != "01-alpha.yml" {
		t.Fatalf("unexpected first manifest: %+v", manifests[0].Provider.ID)
	}
	if manifests[1].Provider.ID != "beta_roms" || manifests[1].SourceFile != "02-beta.yaml" {
		t.Fatalf("unexpected second manifest: %+v", manifests[1].Provider.ID)
	}
}

func TestLoader_RejectsDuplicateIDAtomically(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "a.yaml"), []byte(normativeManifestYAML), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "b.yaml"), []byte(normativeManifestYAML), 0o600); err != nil {
		t.Fatal(err)
	}

	manifests, err := Loader{Dir: dir}.Load()
	if err == nil {
		t.Fatalf("expected duplicate ID error, got nil")
	}
	if manifests != nil {
		t.Fatalf("expected nil manifests on atomic failure, got %d", len(manifests))
	}
	if !strings.Contains(err.Error(), "duplicate provider id") {
		t.Fatalf("unexpected error: %v", err)
	}
}

func TestLoader_RejectsOneInvalidAmongValidAtomically(t *testing.T) {
	dir := t.TempDir()
	manifestA := strings.ReplaceAll(normativeManifestYAML, "example_roms", "alpha_roms")
	manifestC := strings.ReplaceAll(normativeManifestYAML, "example_roms", "gamma_roms")

	if err := os.WriteFile(filepath.Join(dir, "a.yaml"), []byte(manifestA), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "b.yaml"), []byte("schema_version: 99\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "c.yaml"), []byte(manifestC), 0o600); err != nil {
		t.Fatal(err)
	}

	manifests, err := Loader{Dir: dir}.Load()
	if err == nil {
		t.Fatalf("expected atomic failure, got nil")
	}
	if manifests != nil {
		t.Fatalf("expected nil manifests on atomic failure, got %d", len(manifests))
	}
	if !strings.Contains(err.Error(), "b.yaml") {
		t.Fatalf("expected filename b.yaml in error, got %v", err)
	}
}

func TestLoader_RejectsSymlinkAndOversizedFile(t *testing.T) {
	t.Run("symlink rejected", func(t *testing.T) {
		dir := t.TempDir()
		target := filepath.Join(t.TempDir(), "real.yaml")
		if err := os.WriteFile(target, []byte(normativeManifestYAML), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(target, filepath.Join(dir, "link.yaml")); err != nil {
			t.Fatal(err)
		}
		manifests, err := Loader{Dir: dir}.Load()
		if err == nil {
			t.Fatalf("expected symlink error, got nil")
		}
		if manifests != nil {
			t.Fatalf("expected nil manifests, got %d", len(manifests))
		}
		if !strings.Contains(err.Error(), "symlink") {
			t.Fatalf("unexpected error: %v", err)
		}
	})

	t.Run("oversized file rejected", func(t *testing.T) {
		dir := t.TempDir()
		big := make([]byte, MaxManifestBytes+10)
		for i := range big {
			big[i] = ' '
		}
		if err := os.WriteFile(filepath.Join(dir, "huge.yaml"), big, 0o600); err != nil {
			t.Fatal(err)
		}
		manifests, err := Loader{Dir: dir}.Load()
		if err == nil {
			t.Fatalf("expected oversized error, got nil")
		}
		if manifests != nil {
			t.Fatalf("expected nil manifests, got %d", len(manifests))
		}
		var decErr *Error
		if !errors.As(err, &decErr) || !strings.Contains(err.Error(), "huge.yaml") {
			t.Fatalf("expected categorized error naming huge.yaml, got %v", err)
		}
	})

	t.Run("too many manifests rejected", func(t *testing.T) {
		dir := t.TempDir()
		for i := 0; i <= MaxManifests; i++ {
			id := fmt.Sprintf("prov_%03d", i)
			content := strings.ReplaceAll(normativeManifestYAML, "example_roms", id)
			if err := os.WriteFile(filepath.Join(dir, fmt.Sprintf("%03d.yaml", i)), []byte(content), 0o600); err != nil {
				t.Fatal(err)
			}
		}
		manifests, err := Loader{Dir: dir}.Load()
		if err == nil {
			t.Fatalf("expected max manifests error, got nil")
		}
		if manifests != nil {
			t.Fatalf("expected nil manifests, got %d", len(manifests))
		}
	})
}
