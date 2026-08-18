package reconcile

import (
	"context"

	"github.com/alereyleyva/codock/internal/domain"
)

type RecoverableEnvironmentSource interface {
	RecoverableEnvironmentIDs(context.Context) ([]domain.ID, error)
}

func Resume(ctx context.Context, workers *Workers, source RecoverableEnvironmentSource) error {
	ids, err := source.RecoverableEnvironmentIDs(ctx)
	if err != nil {
		return err
	}
	for _, id := range ids {
		workers.Wake(id)
	}
	return nil
}
