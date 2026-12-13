package application

import (
	"context"

	"retrorb/api/internal/domain"
	"retrorb/api/internal/ports"
)

// ConsoleService exposes the definitive validated console catalog, optionally filtered to live providers.
type ConsoleService struct {
	repo         ports.ConsoleCatalogRepository
	registry     ports.ProviderRegistry
	logoResolver *ConsoleLogoResolver
}

// NewConsoleService constructs a ConsoleService with an injected repository.
func NewConsoleService(repo ports.ConsoleCatalogRepository) *ConsoleService {
	return &ConsoleService{repo: repo}
}

// NewConsoleServiceWithRegistry constructs a ConsoleService that filters console providers
// to those currently registered in registry.
func NewConsoleServiceWithRegistry(repo ports.ConsoleCatalogRepository, registry ports.ProviderRegistry) *ConsoleService {
	return &ConsoleService{repo: repo, registry: registry}
}

// WithLogoResolver attaches a dynamic GitHub console logo resolver with local cache backing.
func (s *ConsoleService) WithLogoResolver(resolver *ConsoleLogoResolver) *ConsoleService {
	s.logoResolver = resolver
	return s
}

// ListConsoles loads and returns the console catalog filtered by live registered providers when present.
func (s *ConsoleService) ListConsoles(ctx context.Context) (domain.ConsoleCatalog, error) {
	cat, err := s.repo.Load()
	if err != nil {
		return domain.ConsoleCatalog{}, err
	}
	if s.registry != nil {
		filtered := make([]domain.ConsoleEntry, len(cat.Consoles))
		for i, entry := range cat.Consoles {
			activeProviders := make([]domain.ConsoleProvider, 0, len(entry.Providers))
			for _, prov := range entry.Providers {
				if _, ok := s.registry.Get(prov.Name); ok {
					activeProviders = append(activeProviders, prov)
				}
			}
			entry.Providers = activeProviders
			filtered[i] = entry
		}
		cat.Consoles = filtered
	}
	if s.logoResolver != nil {
		s.logoResolver.ResolveCatalog(ctx, cat.Consoles)
	}
	return cat, nil
}
