package ports

import "retrorb/api/internal/domain"

type ConsoleCatalogRepository interface {
	Load() (domain.ConsoleCatalog, error)
	ResolveConsole(name string) (domain.ConsoleEntry, error)
}

type CatalogSourceProvider interface{ CatalogSource() string }
