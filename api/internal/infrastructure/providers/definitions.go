package providers

import (
	"errors"
	"fmt"
	"regexp"
	"strings"
	"sync"

	"retromancy/api/internal/domain"
	"retromancy/api/internal/ports"
)

var (
	_ ports.ProviderDefinitionRegistry = (*DefinitionRegistry)(nil)

	providerIDPattern = regexp.MustCompile(`^[a-z][a-z0-9_]{1,31}$`)

	allowedPalettes = map[string]struct{}{
		"coral":  {},
		"orange": {},
		"teal":   {},
		"gold":   {},
		"blue":   {},
		"green":  {},
	}

	allowedTextures = map[string]struct{}{
		"dots": {},
		"grid": {},
	}
)

var builtinProviderDefinitions []domain.ProviderDefinition

// BuiltinDefinitions returns an empty slice because all ROM providers are loaded dynamically from YAML.
func BuiltinDefinitions() []domain.ProviderDefinition {
	return []domain.ProviderDefinition{}
}

// DefinitionRegistry stores validated public ProviderDefinition entries in deterministic
// registration order, matched 1:1 with a ports.ProviderRegistry.
type DefinitionRegistry struct {
	mu    sync.RWMutex
	order []string
	items map[string]domain.ProviderDefinition
}

// NewDefinitionRegistry validates and builds a DefinitionRegistry whose entries match
// the registered providers in registry 1:1 and in identical order.
func NewDefinitionRegistry(registry ports.ProviderRegistry, defs ...domain.ProviderDefinition) (*DefinitionRegistry, error) {
	r := &DefinitionRegistry{}
	if err := r.Replace(registry, defs...); err != nil {
		return nil, err
	}
	return r, nil
}

// Replace validates defs against registry and atomically replaces the stored definitions.
func (r *DefinitionRegistry) Replace(registry ports.ProviderRegistry, defs ...domain.ProviderDefinition) error {
	if registry == nil {
		return errors.New("provider registry is required")
	}

	registered := registry.All()
	items := make(map[string]domain.ProviderDefinition, len(defs))
	order := make([]string, 0, len(defs))

	for i, def := range defs {
		if err := validateProviderDefinition(def); err != nil {
			return fmt.Errorf("provider definition[%d] (%q): %w", i, def.ID, err)
		}
		if _, exists := items[def.ID]; exists {
			return fmt.Errorf("duplicate provider definition id %q", def.ID)
		}
		items[def.ID] = def
		order = append(order, def.ID)
	}

	registeredSet := make(map[string]ports.Provider, len(registered))
	for _, prov := range registered {
		id := prov.ID()
		registeredSet[id] = prov
		if _, ok := items[id]; !ok {
			return fmt.Errorf("missing provider definition for registered provider %q", id)
		}
	}

	for _, id := range order {
		if _, ok := registeredSet[id]; !ok {
			return fmt.Errorf("extra provider definition %q has no matching registered provider", id)
		}
	}

	if len(order) != len(registered) {
		return fmt.Errorf("provider definition count %d does not match registered provider count %d", len(order), len(registered))
	}

	for i, prov := range registered {
		id := order[i]
		if id != prov.ID() {
			return fmt.Errorf("provider definition order mismatch at index %d: got %q, want %q", i, id, prov.ID())
		}
		def := items[id]
		if def.Label != prov.Label() {
			return fmt.Errorf("provider definition %q label %q does not match provider label %q", id, def.Label, prov.Label())
		}
		if def.Domain != prov.Domain() {
			return fmt.Errorf("provider definition %q domain %q does not match provider domain %q", id, def.Domain, prov.Domain())
		}
	}

	r.mu.Lock()
	r.order = order
	r.items = items
	r.mu.Unlock()
	return nil
}

// Get returns the public provider definition for id, if registered.
func (r *DefinitionRegistry) Get(id string) (domain.ProviderDefinition, bool) {
	if r == nil {
		return domain.ProviderDefinition{}, false
	}
	r.mu.RLock()
	def, ok := r.items[id]
	r.mu.RUnlock()
	return def, ok
}

// Keys returns provider definition identifiers in registration order.
func (r *DefinitionRegistry) Keys() []string {
	if r == nil {
		return []string{}
	}
	r.mu.RLock()
	out := make([]string, len(r.order))
	copy(out, r.order)
	r.mu.RUnlock()
	return out
}

// All returns all provider definitions in registration order.
func (r *DefinitionRegistry) All() []domain.ProviderDefinition {
	if r == nil {
		return []domain.ProviderDefinition{}
	}
	r.mu.RLock()
	out := make([]domain.ProviderDefinition, 0, len(r.order))
	for _, id := range r.order {
		out = append(out, r.items[id])
	}
	r.mu.RUnlock()
	return out
}

func validateProviderDefinition(def domain.ProviderDefinition) error {
	if !providerIDPattern.MatchString(def.ID) {
		return fmt.Errorf("invalid id %q", def.ID)
	}
	label := strings.TrimSpace(def.Label)
	if len(label) == 0 || len(label) > 80 {
		return fmt.Errorf("invalid label length %d", len(label))
	}
	if strings.TrimSpace(def.Domain) == "" {
		return errors.New("domain is required")
	}
	if _, ok := allowedPalettes[def.Palette]; !ok {
		return fmt.Errorf("unsupported palette %q", def.Palette)
	}
	if _, ok := allowedTextures[def.Texture]; !ok {
		return fmt.Errorf("unsupported texture %q", def.Texture)
	}
	return nil
}
