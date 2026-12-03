package application

import (
	"context"

	"retromancy/api/internal/domain"
	"retromancy/api/internal/ports"
)

// ConsoleService exposes the definitive validated console catalog, optionally filtered to live providers.
type ConsoleService struct {
	repo     ports.ConsoleCatalogRepository
	registry ports.ProviderRegistry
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

// ListConsoles loads and returns the console catalog filtered by live registered providers when present.
func (s *ConsoleService) ListConsoles(_ context.Context) (domain.ConsoleCatalog, error) {
	cat, err := s.repo.Load()
	if err != nil {
		return domain.ConsoleCatalog{}, err
	}
	if s.registry == nil {
		return cat, nil
	}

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
	return cat, nil
}
