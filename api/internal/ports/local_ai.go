package ports

import (
	"context"

	"retrorb/api/internal/domain"
)

type LocalDescriptionGenerator interface {
	Generate(ctx context.Context, input domain.DescriptionInput, options domain.LocalAIOptions) (domain.DescribeResponse, error)
	Version() string
}

type LocalAIController interface {
	Status() domain.LocalAIStatus
	Install() error
	Stop() error
	Uninstall() error
	Configure(domain.LocalAIOptions) error
}
