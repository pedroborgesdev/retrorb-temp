package ports

import "retrorb/api/internal/domain"

// ConsoleCatalogRepository loads, validates, and resolves canonical consoles from storage.
type ConsoleCatalogRepository interface {
	Load() (domain.ConsoleCatalog, error)
	ResolveConsole(name string) (domain.ConsoleEntry, error)
}

// CatalogSourceProvider reuses a base catalog mapping for a same-host variant.
type CatalogSourceProvider interface{ CatalogSource() string }
