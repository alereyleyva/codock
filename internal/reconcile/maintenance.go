package reconcile

import (
	"context"
	"database/sql"
	"errors"
	"time"

	"github.com/alereyleyva/codock/internal/domain"
	"github.com/alereyleyva/codock/internal/state"
)

type MaintenanceQueue interface {
	NextMaintenanceOperation(context.Context) (domain.Operation, error)
	StartOrResumeMaintenanceOperation(context.Context, domain.ID, time.Time) (domain.Operation, error)
	FinishMaintenanceOperation(context.Context, domain.ID, error, time.Time) error
}

type MaintenanceOptions struct {
	Queue MaintenanceQueue
	Drain func(context.Context) error
	Apply func(context.Context, domain.Operation) error
	Now   func() time.Time
}

type MaintenanceReconciler struct {
	queue MaintenanceQueue
	drain func(context.Context) error
	apply func(context.Context, domain.Operation) error
	now   func() time.Time
}

func NewMaintenanceReconciler(options MaintenanceOptions) (*MaintenanceReconciler, error) {
	if options.Queue == nil || options.Drain == nil || options.Apply == nil {
		return nil, errors.New("maintenance queue, environment drain, and apply function are required")
	}
	if options.Now == nil {
		options.Now = time.Now
	}
	return &MaintenanceReconciler{queue: options.Queue, drain: options.Drain, apply: options.Apply, now: options.Now}, nil
}

func (reconciler *MaintenanceReconciler) ProcessNext(ctx context.Context) (bool, error) {
	if reconciler == nil || ctx == nil {
		return false, errors.New("maintenance reconciler and context are required")
	}
	queued, err := reconciler.queue.NextMaintenanceOperation(ctx)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	var operation domain.Operation
	for queued.Status == domain.OperationStatusQueued {
		if err := reconciler.drain(ctx); err != nil {
			return false, err
		}
		operation, err = reconciler.queue.StartOrResumeMaintenanceOperation(ctx, queued.ID, reconciler.now().UTC())
		if errors.Is(err, state.ErrEnvironmentQueuesActive) {
			continue
		}
		if err != nil {
			return false, err
		}
		break
	}
	if queued.Status == domain.OperationStatusRunning {
		operation, err = reconciler.queue.StartOrResumeMaintenanceOperation(ctx, queued.ID, reconciler.now().UTC())
		if err != nil {
			return false, err
		}
	}
	applyErr := reconciler.apply(ctx, operation)
	if applyErr != nil && (ctx.Err() != nil || errors.Is(applyErr, context.Canceled) || errors.Is(applyErr, context.DeadlineExceeded)) {
		return false, applyErr
	}
	if err := reconciler.queue.FinishMaintenanceOperation(ctx, operation.ID, applyErr, reconciler.now().UTC()); err != nil {
		return false, err
	}
	return true, applyErr
}

func DrainEnvironmentQueues(ctx context.Context, source RecoverableEnvironmentSource, workers *Workers) error {
	if ctx == nil || source == nil || workers == nil {
		return errors.New("environment drain context, source, and workers are required")
	}
	for {
		ids, err := source.RecoverableEnvironmentIDs(ctx)
		if err != nil {
			return err
		}
		if len(ids) == 0 {
			return nil
		}
		for _, id := range ids {
			workers.Wake(id)
		}
		if err := workers.waitIdle(ctx); err != nil {
			return err
		}
	}
}

func (workers *Workers) waitIdle(ctx context.Context) error {
	ticker := time.NewTicker(time.Millisecond)
	defer ticker.Stop()
	for {
		workers.mu.Lock()
		idle := len(workers.active) == 0
		workers.mu.Unlock()
		if idle {
			return nil
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-ticker.C:
		}
	}
}
