package ports

import (
	"context"

	"retrorb/api/internal/domain"
)

// LocalDescriptionGenerator is the only application dependency on the optional local engine.
type LocalDescriptionGenerator interface {
	Generate(ctx context.Context, input domain.DescriptionInput, options domain.LocalAIOptions) (domain.DescribeResponse, error)
	Version() string
}

// LocalAIController manages optional, user-installed resources without exposing process details.
type LocalAIController interface {
	Status() domain.LocalAIStatus
	Install() error
	Stop() error
	Uninstall() error
	Configure(domain.LocalAIOptions) error
}
