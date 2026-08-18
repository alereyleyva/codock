package state

import (
	"context"
	"database/sql"
	"errors"
	"path/filepath"
	"testing"
	"time"

	"github.com/alereyleyva/codock/internal/domain"
)

func TestOperationQueueReservationIsDurableIdempotentAndFIFO(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "queue.db")
	store, err := Open(ctx, path)
	if err != nil {
		t.Fatal(err)
	}
	if err := store.CreateInstallation(ctx, fixtureInstallation()); err != nil {
		t.Fatal(err)
	}
	first, err := store.SubmitUp(ctx, fixtureUpSubmission("request-1", "operation-1"))
	if err != nil {
		t.Fatal(err)
	}
	second, err := store.SubmitUp(ctx, fixtureUpSubmission("request-2", "operation-2"))
	if err != nil {
		t.Fatal(err)
	}
	if err := store.Close(); err != nil {
		t.Fatal(err)
	}

	store, err = Open(ctx, path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	retry := fixtureUpSubmission("request-1", "unused-operation")
	retried, err := store.SubmitUp(ctx, retry)
	if err != nil {
		t.Fatal(err)
	}
	if retried.Created || retried.Operation.ID != first.Operation.ID || *retried.Operation.TargetGeneration != 1 {
		t.Fatalf("retry = %#v", retried)
	}
	queued, err := store.NextEnvironmentOperation(ctx, first.Environment.ID)
	if err != nil {
		t.Fatal(err)
	}
	if queued.ID != first.Operation.ID || *queued.TargetGeneration != 1 || *second.Operation.TargetGeneration != 2 {
		t.Fatalf("FIFO queue first=%#v second=%#v", queued, second.Operation)
	}
}

func TestOperationQueueAllowsOnlyOneRunningMutationAndResumesItFirst(t *testing.T) {
	ctx := context.Background()
	store := openUpOperationStore(t)
	first, err := store.SubmitUp(ctx, fixtureUpSubmission("request-1", "operation-1"))
	if err != nil {
		t.Fatal(err)
	}
	second, err := store.SubmitUp(ctx, fixtureUpSubmission("request-2", "operation-2"))
	if err != nil {
		t.Fatal(err)
	}
	startedAt := fixtureTime().Add(time.Minute)
	if _, _, _, err := store.StartOrResumeUpOperation(ctx, first.Operation.ID, startedAt); err != nil {
		t.Fatal(err)
	}
	if _, _, _, err := store.StartOrResumeUpOperation(ctx, second.Operation.ID, startedAt); !errors.Is(err, ErrOperationNotNext) {
		t.Fatalf("second start error = %v", err)
	}

	next, err := store.NextEnvironmentOperation(ctx, first.Environment.ID)
	if err != nil {
		t.Fatal(err)
	}
	if next.ID != first.Operation.ID || next.Status != domain.OperationStatusRunning {
		t.Fatalf("recoverable operation = %#v", next)
	}
	resumed, _, _, err := store.StartOrResumeUpOperation(ctx, next.ID, startedAt.Add(time.Minute))
	if err != nil {
		t.Fatal(err)
	}
	if resumed.AttemptCount != 2 || resumed.StartedAt == nil || !resumed.StartedAt.Equal(startedAt) {
		t.Fatalf("resumed operation = %#v", resumed)
	}

	ids, err := store.RecoverableEnvironmentIDs(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(ids) != 1 || ids[0] != first.Environment.ID {
		t.Fatalf("recoverable environment IDs = %v", ids)
	}
	if _, err := store.NextEnvironmentOperation(ctx, "missing"); !errors.Is(err, sql.ErrNoRows) {
		t.Fatalf("empty queue error = %v", err)
	}
}
