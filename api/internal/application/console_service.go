package application

import (
	"context"

	"retrorb/api/internal/domain"
	"retrorb/api/internal/ports"
)

type ConsoleService struct {
	repo         ports.ConsoleCatalogRepository
	registry     ports.ProviderRegistry
	logoResolver *ConsoleLogoResolver
}

func NewConsoleService(repo ports.ConsoleCatalogRepository) *ConsoleService {
	return &ConsoleService{repo: repo}
}

func NewConsoleServiceWithRegistry(repo ports.ConsoleCatalogRepository, registry ports.ProviderRegistry) *ConsoleService {
	return &ConsoleService{repo: repo, registry: registry}
}

func (s *ConsoleService) WithLogoResolver(resolver *ConsoleLogoResolver) *ConsoleService {
	s.logoResolver = resolver
	return s
}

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
