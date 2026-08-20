package reconcile

import (
	"context"
	"database/sql"
	"errors"
	"reflect"
	"sync"
	"testing"
	"time"

	"github.com/alereyleyva/codock/internal/domain"
	"github.com/alereyleyva/codock/internal/state"
)

func TestMaintenanceReconcilerDrainsBeforeStartingAndApplying(t *testing.T) {
	var calls []string
	operation := maintenanceOperation("setup", domain.OperationActionSetup, domain.OperationStatusQueued)
	queue := &maintenanceQueueStub{next: operation, calls: &calls}
	reconciler, err := NewMaintenanceReconciler(MaintenanceOptions{
		Queue: queue,
		Drain: func(context.Context) error {
			calls = append(calls, "drain")
			return nil
		},
		Apply: func(_ context.Context, operation domain.Operation) error {
			calls = append(calls, "apply:"+string(operation.Action))
			return nil
		},
		Now: func() time.Time { return time.Date(2026, 8, 20, 12, 0, 0, 0, time.UTC) },
	})
	if err != nil {
		t.Fatal(err)
	}
	processed, err := reconciler.ProcessNext(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if !processed {
		t.Fatal("maintenance operation was not processed")
	}
	want := []string{"next", "drain", "start:setup", "apply:setup", "finish:setup"}
	if !reflect.DeepEqual(calls, want) {
		t.Fatalf("calls = %v, want %v", calls, want)
	}
}

func TestMaintenanceReconcilerResumesRunningOperationWithoutRedrain(t *testing.T) {
	var calls []string
	operation := maintenanceOperation("uninstall", domain.OperationActionUninstall, domain.OperationStatusRunning)
	queue := &maintenanceQueueStub{next: operation, calls: &calls}
	reconciler, err := NewMaintenanceReconciler(MaintenanceOptions{
		Queue: queue,
		Drain: func(context.Context) error {
			calls = append(calls, "drain")
			return nil
		},
		Apply: func(context.Context, domain.Operation) error {
			calls = append(calls, "apply:uninstall")
			return nil
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := reconciler.ProcessNext(context.Background()); err != nil {
		t.Fatal(err)
	}
	want := []string{"next", "start:uninstall", "apply:uninstall", "finish:uninstall"}
	if !reflect.DeepEqual(calls, want) {
		t.Fatalf("calls = %v, want %v", calls, want)
	}
}

func TestMaintenanceReconcilerLeavesInterruptedOperationRecoverable(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	operation := maintenanceOperation("uninstall", domain.OperationActionUninstall, domain.OperationStatusQueued)
	queue := &maintenanceQueueStub{next: operation}
	reconciler, err := NewMaintenanceReconciler(MaintenanceOptions{
		Queue: queue,
		Drain: func(context.Context) error { return nil },
		Apply: func(context.Context, domain.Operation) error {
			cancel()
			return ctx.Err()
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := reconciler.ProcessNext(ctx); !errors.Is(err, context.Canceled) {
		t.Fatalf("interrupted reconciliation error = %v", err)
	}
	if queue.finished != 0 {
		t.Fatalf("interrupted operation was finished %d times", queue.finished)
	}
}

func TestMaintenanceReconcilerRetriesDrainWhenAnEnvironmentWinsTheLockRace(t *testing.T) {
	var calls []string
	operation := maintenanceOperation("setup", domain.OperationActionSetup, domain.OperationStatusQueued)
	queue := &maintenanceQueueStub{next: operation, calls: &calls, startErrors: []error{state.ErrEnvironmentQueuesActive}}
	reconciler, err := NewMaintenanceReconciler(MaintenanceOptions{
		Queue: queue,
		Drain: func(context.Context) error {
			calls = append(calls, "drain")
			return nil
		},
		Apply: func(context.Context, domain.Operation) error { return nil },
	})
	if err != nil {
		t.Fatal(err)
	}
	if processed, err := reconciler.ProcessNext(context.Background()); err != nil || !processed {
		t.Fatalf("processed = %t, error = %v", processed, err)
	}
	want := []string{"next", "drain", "start:setup", "drain", "start:setup", "finish:setup"}
	if !reflect.DeepEqual(calls, want) {
		t.Fatalf("calls = %v, want %v", calls, want)
	}
}

func TestMaintenanceReconcilerTreatsAnEmptyQueueAsIdle(t *testing.T) {
	reconciler, err := NewMaintenanceReconciler(MaintenanceOptions{
		Queue: &maintenanceQueueStub{},
		Drain: func(context.Context) error { return nil },
		Apply: func(context.Context, domain.Operation) error { return nil },
	})
	if err != nil {
		t.Fatal(err)
	}
	if processed, err := reconciler.ProcessNext(context.Background()); err != nil || processed {
		t.Fatalf("processed = %t, error = %v", processed, err)
	}
}

func TestDrainEnvironmentQueuesWakesEveryDurableQueue(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	source := &drainingEnvironmentSource{active: map[domain.ID]bool{"environment-1": true, "environment-2": true}}
	workers, err := NewWorkers(ctx, 2, func(_ context.Context, environmentID domain.ID) (bool, error) {
		source.mu.Lock()
		delete(source.active, environmentID)
		source.mu.Unlock()
		return false, nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := DrainEnvironmentQueues(ctx, source, workers); err != nil {
		t.Fatal(err)
	}
	ids, err := source.RecoverableEnvironmentIDs(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(ids) != 0 {
		t.Fatalf("queues still active: %v", ids)
	}
}

type maintenanceQueueStub struct {
	next        domain.Operation
	calls       *[]string
	finished    int
	startErrors []error
}

func (queue *maintenanceQueueStub) NextMaintenanceOperation(context.Context) (domain.Operation, error) {
	if queue.next.ID == "" {
		return domain.Operation{}, sql.ErrNoRows
	}
	queue.record("next")
	return queue.next, nil
}

func (queue *maintenanceQueueStub) StartOrResumeMaintenanceOperation(_ context.Context, id domain.ID, startedAt time.Time) (domain.Operation, error) {
	queue.record("start:" + string(id))
	if len(queue.startErrors) != 0 {
		err := queue.startErrors[0]
		queue.startErrors = queue.startErrors[1:]
		return domain.Operation{}, err
	}
	started := queue.next
	started.Status = domain.OperationStatusRunning
	started.StartedAt = &startedAt
	return started, nil
}

type drainingEnvironmentSource struct {
	mu     sync.Mutex
	active map[domain.ID]bool
}

func (source *drainingEnvironmentSource) RecoverableEnvironmentIDs(context.Context) ([]domain.ID, error) {
	source.mu.Lock()
	defer source.mu.Unlock()
	ids := make([]domain.ID, 0, len(source.active))
	for id := range source.active {
		ids = append(ids, id)
	}
	return ids, nil
}

func (queue *maintenanceQueueStub) FinishMaintenanceOperation(_ context.Context, id domain.ID, failure error, _ time.Time) error {
	queue.finished++
	queue.record("finish:" + string(id))
	return nil
}

func (queue *maintenanceQueueStub) record(value string) {
	if queue.calls != nil {
		*queue.calls = append(*queue.calls, value)
	}
}

func maintenanceOperation(id string, action domain.OperationAction, status domain.OperationStatus) domain.Operation {
	createdAt := time.Date(2026, 8, 20, 11, 0, 0, 0, time.UTC)
	operation := domain.Operation{
		ID: domain.ID(id), RequestID: domain.ID(id + "-request"), Action: action,
		RequestFingerprint: []byte(id), Status: status, Phase: "queued", CreatedAt: createdAt,
	}
	if status == domain.OperationStatusRunning {
		operation.StartedAt = &createdAt
		operation.Phase = "applying"
	}
	return operation
}
