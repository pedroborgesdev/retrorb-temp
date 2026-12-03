package providers_test

import (
	"context"
	"strings"
	"testing"

	"retromancy/api/internal/domain"
	"retromancy/api/internal/infrastructure/providers"
	"retromancy/api/internal/ports"
)

type fakeProvider struct {
	id     string
	label  string
	domain string
}

func (f fakeProvider) ID() string                        { return f.id }
func (f fakeProvider) Label() string                     { return f.label }
func (f fakeProvider) Domain() string                    { return f.domain }
func (f fakeProvider) SearchBudgetSeconds() int          { return 15 }
func (f fakeProvider) RequestTimeoutSeconds() int        { return 10 }
func (f fakeProvider) RequestHeaders() map[string]string { return nil }
func (f fakeProvider) Search(_ context.Context, _ string, _ int) (domain.SearchPage, error) {
	return domain.SearchPage{}, nil
}
func (f fakeProvider) Details(_ context.Context, _ string) (domain.GameDetails, error) {
	return domain.GameDetails{}, nil
}
func (f fakeProvider) ParseSearchResults(_ string) []domain.SearchResult { return nil }
func (f fakeProvider) HasNextPage(_ string, _ int) bool                  { return false }
func (f fakeProvider) EnrichConsoleResults(_ context.Context, r []domain.SearchResult, _ func() bool) []domain.SearchResult {
	return r
}

func TestBuiltinDefinitions_AreEmpty(t *testing.T) {
	builtins := providers.BuiltinDefinitions()
	if len(builtins) != 0 {
		t.Fatalf("expected 0 built-in definitions (all providers are YAML-driven), got %d", len(builtins))
	}

	reg := providers.NewRegistry()
	defReg, err := providers.NewDefinitionRegistry(reg, builtins...)
	if err != nil {
		t.Fatalf("NewDefinitionRegistry failed for empty registry: %v", err)
	}
	if len(defReg.All()) != 0 {
		t.Fatalf("expected 0 registered definitions, got %d", len(defReg.All()))
	}
}

func TestDefinitionRegistry_PreservesOrderAndImmutability(t *testing.T) {
	reg := providers.NewRegistry(
		fakeProvider{id: "example_roms", label: "Example ROMs", domain: "example.com"},
		fakeProvider{id: "zeta_archive", label: "Zeta Archive", domain: "zeta.example"},
	)

	defs := []domain.ProviderDefinition{
		{
			ID:      "example_roms",
			Label:   "Example ROMs",
			Domain:  "example.com",
			Palette: "green",
			Texture: "dots",
		},
		{
			ID:      "zeta_archive",
			Label:   "Zeta Archive",
			Domain:  "zeta.example",
			Palette: "blue",
			Texture: "grid",
		},
	}

	defReg, err := providers.NewDefinitionRegistry(reg, defs...)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	all := defReg.All()
	if len(all) != 2 {
		t.Fatalf("expected 2 definitions, got %d", len(all))
	}
	if all[0].ID != "example_roms" || all[1].ID != "zeta_archive" {
		t.Fatalf("definitions out of order: %+v", all)
	}

	got, ok := defReg.Get("example_roms")
	if !ok || got.Label != "Example ROMs" || got.Palette != "green" || got.Texture != "dots" {
		t.Fatalf("unexpected lookup result: ok=%v def=%+v", ok, got)
	}

	if _, ok := defReg.Get("nonexistent"); ok {
		t.Fatalf("expected missing provider lookup to return false")
	}

	// Mutating returned slice must not affect registry
	all[0].Label = "tampered"
	if check, _ := defReg.Get("example_roms"); check.Label != "Example ROMs" {
		t.Fatalf("registry state was mutated via All() slice")
	}

	// Verify Replace atomically swaps definitions.
	if err := defReg.Replace(providers.NewRegistry(fakeProvider{id: "zeta_archive", label: "Zeta Archive", domain: "zeta.example"}), defs[1]); err != nil {
		t.Fatalf("Replace failed: %v", err)
	}
	if len(defReg.Keys()) != 1 || defReg.Keys()[0] != "zeta_archive" {
		t.Fatalf("unexpected keys after Replace: %v", defReg.Keys())
	}
}

func TestDefinitionRegistry_RejectsInvalidComposition(t *testing.T) {
	p1 := fakeProvider{id: "alpha_roms", label: "Alpha", domain: "alpha.example"}
	p2 := fakeProvider{id: "beta_roms", label: "Beta", domain: "beta.example"}
	d1 := domain.ProviderDefinition{ID: "alpha_roms", Label: "Alpha", Domain: "alpha.example", Palette: "coral", Texture: "dots"}
	d2 := domain.ProviderDefinition{ID: "beta_roms", Label: "Beta", Domain: "beta.example", Palette: "blue", Texture: "grid"}

	tests := []struct {
		name    string
		reg     ports.ProviderRegistry
		defs    []domain.ProviderDefinition
		wantErr string
	}{
		{
			name:    "nil registry",
			reg:     nil,
			defs:    []domain.ProviderDefinition{d1},
			wantErr: "registry is required",
		},
		{
			name:    "missing definition",
			reg:     providers.NewRegistry(p1, p2),
			defs:    []domain.ProviderDefinition{d1},
			wantErr: "missing provider definition",
		},
		{
			name:    "extra definition",
			reg:     providers.NewRegistry(p1),
			defs:    []domain.ProviderDefinition{d1, d2},
			wantErr: "extra provider definition",
		},
		{
			name:    "duplicate definition",
			reg:     providers.NewRegistry(p1, p2),
			defs:    []domain.ProviderDefinition{d1, d1},
			wantErr: "duplicate provider definition",
		},
		{
			name:    "order mismatch",
			reg:     providers.NewRegistry(p1, p2),
			defs:    []domain.ProviderDefinition{d2, d1},
			wantErr: "order mismatch",
		},
		{
			name: "label mismatch",
			reg:  providers.NewRegistry(p1),
			defs: []domain.ProviderDefinition{{ID: "alpha_roms", Label: "Wrong", Domain: "alpha.example", Palette: "coral", Texture: "dots"}},
			wantErr: "label",
		},
		{
			name: "domain mismatch",
			reg:  providers.NewRegistry(p1),
			defs: []domain.ProviderDefinition{{ID: "alpha_roms", Label: "Alpha", Domain: "wrong.example", Palette: "coral", Texture: "dots"}},
			wantErr: "domain",
		},
		{
			name: "invalid id",
			reg:  providers.NewRegistry(fakeProvider{id: "BAD-ID", label: "Bad", domain: "bad.example"}),
			defs: []domain.ProviderDefinition{{ID: "BAD-ID", Label: "Bad", Domain: "bad.example", Palette: "coral", Texture: "dots"}},
			wantErr: "invalid id",
		},
		{
			name: "unsupported palette",
			reg:  providers.NewRegistry(p1),
			defs: []domain.ProviderDefinition{{ID: "alpha_roms", Label: "Alpha", Domain: "alpha.example", Palette: "neon-red", Texture: "dots"}},
			wantErr: "unsupported palette",
		},
		{
			name: "unsupported texture",
			reg:  providers.NewRegistry(p1),
			defs: []domain.ProviderDefinition{{ID: "alpha_roms", Label: "Alpha", Domain: "alpha.example", Palette: "coral", Texture: "stripes"}},
			wantErr: "unsupported texture",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			_, err := providers.NewDefinitionRegistry(tc.reg, tc.defs...)
			if err == nil {
				t.Fatalf("expected error containing %q, got nil", tc.wantErr)
			}
			if !strings.Contains(err.Error(), tc.wantErr) {
				t.Fatalf("expected error containing %q, got %q", tc.wantErr, err.Error())
			}
		})
	}
}
