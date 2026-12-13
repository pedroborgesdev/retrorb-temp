package catalog

import (
	"context"
	"encoding/json"
	"net/url"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"retrorb/api/internal/domain"
	"retrorb/api/internal/infrastructure/providers"
)

func TestDefinitiveCatalogContainsOnlySupportedVimmMappings(t *testing.T) {
	path := filepath.Join("..", "..", "..", "..", "data", "consoles-definitive.json")
	payload, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("ReadFile(%q) error = %v", path, err)
	}
	var catalog domain.ConsoleCatalog
	if err := json.Unmarshal(payload, &catalog); err != nil {
		t.Fatalf("Unmarshal(catalog) error = %v", err)
	}

	want := map[string]string{
		"Atari 2600": "Atari2600", "Atari 5200": "Atari5200", "Atari 7800": "Atari7800",
		"Atari Jaguar": "Jaguar", "Atari Lynx": "Lynx", "Game Boy": "GB",
		"Game Boy Advance": "GBA", "Game Boy Color": "GBC", "Nintendo 3DS": "3DS",
		"Nintendo 64": "N64", "Nintendo DS": "DS", "Nintendo Entertainment System": "NES",
		"Nintendo GameCube": "GameCube", "Nintendo Virtual Boy": "VB", "Nintendo Wii": "Wii",
		"Nintendo Wii U": "WiiU", "PlayStation": "PS1", "PlayStation 2": "PS2",
		"PlayStation 3": "PS3", "PlayStation Portable": "PSP", "Sega CD": "SegaCD",
		"Sega Dreamcast": "Dreamcast", "Sega Game Gear": "GG", "Sega Genesis / Mega Drive": "Genesis",
		"Sega Master System": "SMS", "Sega Saturn": "Saturn", "Super Nintendo Entertainment System": "SNES",
		"TurboGrafx-16 / PC Engine": "TG16", "TurboGrafx-CD / PC Engine CD": "TGCD",
		"Xbox": "Xbox", "Xbox 360": "Xbox360",
	}
	got := make(map[string]string)
	for _, console := range catalog.Consoles {
		for _, provider := range console.Providers {
			if provider.Name != "vimm" {
				continue
			}
			if _, duplicate := got[console.Name]; duplicate {
				t.Fatalf("console %q has duplicate Vimm mappings", console.Name)
			}
			got[console.Name] = provider.ConsoleName
			parsed, err := url.Parse(provider.Consult.URL)
			if err != nil || parsed.Scheme != "https" || parsed.Host != "vimm.net" || parsed.User != nil || parsed.Port() != "" {
				t.Errorf("console %q has unsafe Vimm URL %q", console.Name, provider.Consult.URL)
			}
			if provider.Consult.Method != "GET" || provider.Consult.Params["p"] != "list" ||
				provider.Consult.Params["system"] != provider.ConsoleName {
				t.Errorf("console %q has invalid Vimm request mapping: %+v", console.Name, provider.Consult)
			}
			if provider.Consult.Search == nil || provider.Consult.Search.Param != "q" ||
				provider.Consult.Search.Paginated == nil || *provider.Consult.Search.Paginated {
				t.Errorf("console %q has invalid Vimm search mapping: %+v", console.Name, provider.Consult.Search)
			}
		}
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("Vimm console mappings = %#v, want %#v", got, want)
	}
}

type catalogStubProvider struct {
	id     string
	domain string
}

func (s catalogStubProvider) ID() string                        { return s.id }
func (s catalogStubProvider) Label() string                     { return s.id }
func (s catalogStubProvider) Domain() string                    { return s.domain }
func (s catalogStubProvider) SearchBudgetSeconds() int          { return 15 }
func (s catalogStubProvider) RequestTimeoutSeconds() int        { return 10 }
func (s catalogStubProvider) RequestHeaders() map[string]string { return nil }
func (s catalogStubProvider) Search(_ context.Context, _ string, _ int) (domain.SearchPage, error) {
	return domain.SearchPage{}, nil
}
func (s catalogStubProvider) Details(_ context.Context, _ string) (domain.GameDetails, error) {
	return domain.GameDetails{}, nil
}
func (s catalogStubProvider) ParseSearchResults(_ string) []domain.SearchResult { return nil }
func (s catalogStubProvider) HasNextPage(_ string, _ int) bool                  { return false }
func (s catalogStubProvider) EnrichConsoleResults(_ context.Context, r []domain.SearchResult, _ func() bool) []domain.SearchResult {
	return r
}

func writeCatalogFixture(t *testing.T, cat domain.ConsoleCatalog) string {
	t.Helper()
	raw, err := json.Marshal(cat)
	if err != nil {
		t.Fatalf("marshal catalog: %v", err)
	}
	p := filepath.Join(t.TempDir(), "consoles.json")
	if err := os.WriteFile(p, raw, 0o600); err != nil {
		t.Fatalf("write catalog: %v", err)
	}
	return p
}

func baseCatalogFixture() domain.ConsoleCatalog {
	return domain.ConsoleCatalog{
		Consoles: []domain.ConsoleEntry{
			{
				Name:             "Game Boy Advance",
				CorrelativeNames: []string{"GBA"},
				Providers: []domain.ConsoleProvider{
					{
						Name:        "romsfun",
						ConsoleName: "game-boy-advance",
						Consult: domain.ConsultConfig{
							Method: "GET",
							URL:    "https://romsfun.com/roms/game-boy-advance/",
							Params: map[string]string{},
							Pagination: domain.PaginationConfig{
								Mode:        "path",
								URLTemplate: "https://romsfun.com/roms/game-boy-advance/page/{page}/",
							},
						},
					},
				},
			},
		},
	}
}

func TestFileRepository_WithProviderMappings_ValidImmutableAndRepeatedLoads(t *testing.T) {
	catPath := writeCatalogFixture(t, baseCatalogFixture())
	reg := providers.NewRegistry(
		catalogStubProvider{id: "example_roms", domain: "example.com"},
	)

	baseRepo := NewFileRepositoryForRegistry(catPath, reg)
	paginated := false
	inputMappings := map[string][]domain.ConsoleProvider{
		"Game Boy Advance": {
			{
				Name:        "example_roms",
				ConsoleName: "gba",
				Consult: domain.ConsultConfig{
					Method: "GET",
					URL:    "https://example.com/roms/gba",
					Params: map[string]string{"fmt": "zip"},
					Pagination: domain.PaginationConfig{
						Mode:      "query",
						PageParam: "__page",
					},
					Search: &domain.SearchConfig{
						Param:     "q",
						Paginated: &paginated,
					},
				},
			},
		},
	}

	overlayRepo := baseRepo.WithProviderMappings(inputMappings)

	// Mutating caller map after WithProviderMappings must not affect overlayRepo.
	inputMappings["Game Boy Advance"][0].Consult.Params["fmt"] = "tampered"
	paginated = true

	// Base repo must remain untouched.
	baseCat, err := baseRepo.Load()
	if err != nil {
		t.Fatalf("baseRepo.Load() error = %v", err)
	}
	if len(baseCat.Consoles[0].Providers) != 1 {
		t.Fatalf("baseRepo was mutated: got %d providers, want 1", len(baseCat.Consoles[0].Providers))
	}

	// Repeated Load() calls on overlayRepo must return identical results without duplication.
	for attempt := 1; attempt <= 3; attempt++ {
		got, err := overlayRepo.Load()
		if err != nil {
			t.Fatalf("overlayRepo.Load() attempt %d error = %v", attempt, err)
		}
		provs := got.Consoles[0].Providers
		if len(provs) != 2 {
			t.Fatalf("attempt %d: got %d providers, want 2", attempt, len(provs))
		}
		if provs[1].Name != "example_roms" || provs[1].ConsoleName != "gba" {
			t.Fatalf("attempt %d: unexpected overlay provider: %+v", attempt, provs[1])
		}
		if provs[1].Consult.Params["fmt"] != "zip" {
			t.Fatalf("attempt %d: caller mutation leaked into overlay params: %+v", attempt, provs[1].Consult.Params)
		}
		if provs[1].Consult.Search == nil || provs[1].Consult.Search.Paginated == nil || *provs[1].Consult.Search.Paginated {
			t.Fatalf("attempt %d: caller mutation leaked into Paginated flag", attempt)
		}
	}
}

func TestFileRepository_WithProviderMappings_RejectsErrors(t *testing.T) {
	reg := providers.NewRegistry(
		catalogStubProvider{id: "example_roms", domain: "example.com"},
	)

	validOverlayProvider := func(name string) domain.ConsoleProvider {
		return domain.ConsoleProvider{
			Name:        name,
			ConsoleName: "gba",
			Consult: domain.ConsultConfig{
				Method: "GET",
				URL:    "https://example.com/roms/gba",
				Params: map[string]string{},
				Pagination: domain.PaginationConfig{
					Mode:      "query",
					PageParam: "page",
				},
				Search: &domain.SearchConfig{Param: "q"},
			},
		}
	}

	t.Run("missing canonical console", func(t *testing.T) {
		catPath := writeCatalogFixture(t, baseCatalogFixture())
		repo := NewFileRepositoryForRegistry(catPath, reg).WithProviderMappings(map[string][]domain.ConsoleProvider{
			"Nonexistent Console": {validOverlayProvider("example_roms")},
		})
		_, err := repo.Load()
		if err == nil || !strings.Contains(err.Error(), "not found") {
			t.Fatalf("expected missing canonical error, got %v", err)
		}
	})

	t.Run("ambiguous canonical console", func(t *testing.T) {
		ambig := baseCatalogFixture()
		ambig.Consoles = append(ambig.Consoles, ambig.Consoles[0])
		catPath := writeCatalogFixture(t, ambig)
		repo := NewFileRepositoryForRegistry(catPath, reg).WithProviderMappings(map[string][]domain.ConsoleProvider{
			"Game Boy Advance": {validOverlayProvider("example_roms")},
		})
		_, err := repo.Load()
		if err == nil || !strings.Contains(err.Error(), "Ambiguous") {
			t.Fatalf("expected ambiguous canonical error, got %v", err)
		}
	})

	t.Run("duplicate overlay mapping for same provider", func(t *testing.T) {
		catPath := writeCatalogFixture(t, baseCatalogFixture())
		repo := NewFileRepositoryForRegistry(catPath, reg).WithProviderMappings(map[string][]domain.ConsoleProvider{
			"Game Boy Advance": {validOverlayProvider("example_roms"), validOverlayProvider("example_roms")},
		})
		_, err := repo.Load()
		if err == nil || !strings.Contains(err.Error(), "Duplicate mapping") {
			t.Fatalf("expected duplicate error, got %v", err)
		}
	})

	t.Run("collision with existing JSON Go provider", func(t *testing.T) {
		catPath := writeCatalogFixture(t, baseCatalogFixture())
		repo := NewFileRepositoryForRegistry(catPath, reg).WithProviderMappings(map[string][]domain.ConsoleProvider{
			"Game Boy Advance": {
				{
					Name:        "romsfun",
					ConsoleName: "gba",
					Consult: domain.ConsultConfig{
						Method: "GET",
						URL:    "https://romsfun.com/roms/gba",
						Params: map[string]string{},
						Pagination: domain.PaginationConfig{
							Mode:      "query",
							PageParam: "page",
						},
					},
				},
			},
		})
		_, err := repo.Load()
		if err == nil || !strings.Contains(err.Error(), "collision") {
			t.Fatalf("expected collision error, got %v", err)
		}
	})

	t.Run("unregistered provider host rejected on final validation", func(t *testing.T) {
		catPath := writeCatalogFixture(t, baseCatalogFixture())
		repo := NewFileRepositoryForRegistry(catPath, nil).WithProviderMappings(map[string][]domain.ConsoleProvider{
			"Game Boy Advance": {validOverlayProvider("unknown_roms")},
		})
		_, err := repo.Load()
		if err == nil || !strings.Contains(err.Error(), "Unknown provider") {
			t.Fatalf("expected unknown provider error, got %v", err)
		}
	})
}

func TestCatalogVariantsReuseMappingsWithoutSharingMutableParams(t *testing.T) {
	cat := domain.ConsoleCatalog{Consoles: []domain.ConsoleEntry{{Name: "3DS", Providers: []domain.ConsoleProvider{{Name: "vimm", ConsoleName: "3DS", Consult: domain.ConsultConfig{Params: map[string]string{"system": "3DS"}}}}}}}
	aliases := map[string]string{"vimm_flaresolverr": "vimm", "vimm_2captcha": "vimm"}
	hosts := map[string]string{"vimm": "vimm.net", "vimm_flaresolverr": "vimm.net", "vimm_2captcha": "vimm.net"}
	if err := applyCatalogAliases(&cat, aliases, hosts); err != nil {
		t.Fatal(err)
	}
	if len(cat.Consoles[0].Providers) != 3 {
		t.Fatal("missing variant mappings")
	}
	cat.Consoles[0].Providers[1].Consult.Params["system"] = "other"
	if cat.Consoles[0].Providers[0].Consult.Params["system"] != "3DS" {
		t.Fatal("shared mutable mapping")
	}
	hosts["vimm_2captcha"] = "evil.example"
	if err := applyCatalogAliases(&cat, aliases, hosts); err == nil {
		t.Fatal("accepted cross-host alias")
	}
}
