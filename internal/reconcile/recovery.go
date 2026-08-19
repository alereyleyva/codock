package reconcile

import (
	"context"
	"errors"

	"github.com/alereyleyva/codock/internal/domain"
)

type RestorableEnvironmentSource interface {
	RestorableEnvironmentIDs(context.Context) ([]domain.ID, error)
}

type RecoveryEnqueuer func(context.Context, domain.ID) (bool, error)

func RestoreAtStartup(ctx context.Context, source RestorableEnvironmentSource, enqueue RecoveryEnqueuer, wake func(domain.ID)) error {
	if ctx == nil || source == nil || enqueue == nil || wake == nil {
		return errors.New("startup recovery context, source, enqueue, and wake are required")
	}
	ids, err := source.RestorableEnvironmentIDs(ctx)
	if err != nil {
		return err
	}
	for _, environmentID := range ids {
		created, err := enqueue(ctx, environmentID)
		if err != nil {
			return err
		}
		if created {
			wake(environmentID)
		}
	}
	return nil
}
