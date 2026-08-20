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

func TestMaintenanceQueueIsDurableFIFOAndUninstallRetriesAttach(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "maintenance.db")
	store, err := Open(ctx, path)
	if err != nil {
		t.Fatal(err)
	}
	if err := store.CreateInstallation(ctx, fixtureInstallation()); err != nil {
		t.Fatal(err)
	}
	now := fixtureTime()
	first, err := store.SubmitSetup(ctx, MaintenanceSubmission{OperationID: "setup-z", RequestID: "setup-request-z", CreatedAt: now})
	if err != nil {
		t.Fatal(err)
	}
	second, err := store.SubmitSetup(ctx, MaintenanceSubmission{OperationID: "setup-a", RequestID: "setup-request-a", CreatedAt: now})
	if err != nil {
		t.Fatal(err)
	}
	uninstall, err := store.SubmitUninstall(ctx, MaintenanceSubmission{OperationID: "uninstall", RequestID: "uninstall-request", CreatedAt: now})
	if err != nil {
		t.Fatal(err)
	}
	retry, err := store.SubmitUninstall(ctx, MaintenanceSubmission{OperationID: "unused", RequestID: "retry-request", CreatedAt: now.Add(time.Minute)})
	if err != nil {
		t.Fatal(err)
	}
	if retry.Created || retry.Operation.ID != uninstall.Operation.ID {
		t.Fatalf("uninstall retry = %#v", retry)
	}
	if err := store.Close(); err != nil {
		t.Fatal(err)
	}

	store, err = Open(ctx, path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	for index, expected := range []domain.ID{first.Operation.ID, second.Operation.ID, uninstall.Operation.ID} {
		next, err := store.NextMaintenanceOperation(ctx)
		if err != nil {
			t.Fatalf("next maintenance operation %d: %v", index, err)
		}
		if next.ID != expected {
			t.Fatalf("next maintenance operation %d = %q, want %q", index, next.ID, expected)
		}
		started, err := store.StartOrResumeMaintenanceOperation(ctx, next.ID, now.Add(time.Duration(index+1)*time.Minute))
		if err != nil {
			t.Fatalf("start maintenance operation %d: %v", index, err)
		}
		if started.Status != domain.OperationStatusRunning {
			t.Fatalf("started maintenance operation = %#v", started)
		}
		if err := store.FinishMaintenanceOperation(ctx, next.ID, nil, now.Add(time.Duration(index+2)*time.Minute)); err != nil {
			t.Fatalf("finish maintenance operation %d: %v", index, err)
		}
	}
	if _, err := store.NextMaintenanceOperation(ctx); !errors.Is(err, sql.ErrNoRows) {
		t.Fatalf("empty maintenance queue error = %v", err)
	}
}

func TestUninstallAcceptanceAtomicallyClosesMutationIntake(t *testing.T) {
	ctx := context.Background()
	store := openUpOperationStore(t)
	now := fixtureTime().Add(time.Hour)
	existing, err := store.SubmitUp(ctx, fixtureUpSubmission("accepted-request", "accepted-operation"))
	if err != nil {
		t.Fatal(err)
	}
	setup, err := store.SubmitSetup(ctx, MaintenanceSubmission{OperationID: "setup", RequestID: "setup-request", CreatedAt: now})
	if err != nil {
		t.Fatal(err)
	}
	uninstall, err := store.SubmitUninstall(ctx, MaintenanceSubmission{OperationID: "uninstall", RequestID: "uninstall-request", CreatedAt: now.Add(time.Minute)})
	if err != nil {
		t.Fatal(err)
	}

	maintenance, err := store.MaintenanceState(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if maintenance.EnvironmentIntakeOpen || maintenance.SetupIntakeOpen || maintenance.UninstallOperationID != uninstall.Operation.ID {
		t.Fatalf("maintenance state = %#v", maintenance)
	}
	if _, err := store.SubmitUp(ctx, fixtureUpSubmission("rejected-up", "rejected-up-operation")); !errors.Is(err, ErrEnvironmentMutationIntakeClosed) {
		t.Fatalf("new up error = %v", err)
	}
	if _, err := store.SubmitDown(ctx, DownSubmission{OperationID: "rejected-down", RequestID: "rejected-down-request", ProjectRoot: "/workspace/project", Project: "project", Environment: "main", CreatedAt: now.Add(2 * time.Minute)}); !errors.Is(err, ErrEnvironmentMutationIntakeClosed) {
		t.Fatalf("new down error = %v", err)
	}
	if _, err := store.QueueRecovery(ctx, RecoverySubmission{OperationID: "rejected-recovery", RequestID: "rejected-recovery-request", EnvironmentID: existing.Environment.ID, CreatedAt: now.Add(2 * time.Minute)}); !errors.Is(err, ErrEnvironmentMutationIntakeClosed) {
		t.Fatalf("new recovery error = %v", err)
	}
	if _, err := store.SubmitSetup(ctx, MaintenanceSubmission{OperationID: "rejected-setup", RequestID: "rejected-setup-request", CreatedAt: now.Add(2 * time.Minute)}); !errors.Is(err, ErrSetupIntakeClosed) {
		t.Fatalf("new setup error = %v", err)
	}
	retriedUp, err := store.SubmitUp(ctx, fixtureUpSubmission("accepted-request", "unused"))
	if err != nil || retriedUp.Created || retriedUp.Operation.ID != existing.Operation.ID {
		t.Fatalf("accepted up retry = %#v, %v", retriedUp, err)
	}
	retriedSetup, err := store.SubmitSetup(ctx, MaintenanceSubmission{OperationID: "unused", RequestID: "setup-request", CreatedAt: now})
	if err != nil || retriedSetup.Created || retriedSetup.Operation.ID != setup.Operation.ID {
		t.Fatalf("accepted setup retry = %#v, %v", retriedSetup, err)
	}
}

func TestMaintenanceWaitsForEveryEnvironmentQueueAndUsesOneLock(t *testing.T) {
	ctx := context.Background()
	store := openMaintenanceStoreWithTwoEnvironments(t)
	now := fixtureTime().Add(time.Hour)
	for index, environmentID := range []domain.ID{"environment-1", "environment-2"} {
		operation := domain.Operation{
			ID: domain.ID("recovery-" + string(rune('1'+index))), RequestID: domain.ID("recovery-request-" + string(rune('1'+index))),
			EnvironmentID: environmentID, Action: domain.OperationActionReconcile, RequestFingerprint: []byte("recovery"),
			Status: domain.OperationStatusQueued, Phase: "queued", CreatedAt: now,
		}
		if err := store.CreateOperation(ctx, operation); err != nil {
			t.Fatal(err)
		}
	}
	setup, err := store.SubmitSetup(ctx, MaintenanceSubmission{OperationID: "setup", RequestID: "setup-request", CreatedAt: now})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.StartOrResumeMaintenanceOperation(ctx, setup.Operation.ID, now.Add(time.Minute)); !errors.Is(err, ErrEnvironmentQueuesActive) {
		t.Fatalf("maintenance start with active queues error = %v", err)
	}
	for _, operationID := range []domain.ID{"recovery-1", "recovery-2"} {
		operation, _, _, err := store.StartOrResumeRecoveryOperation(ctx, operationID, now.Add(time.Minute))
		if err != nil {
			t.Fatal(err)
		}
		if err := store.FinishRecoveryOperation(ctx, operation.ID, domain.EnvironmentStatusReady, now.Add(2*time.Minute)); err != nil {
			t.Fatal(err)
		}
	}
	started, err := store.StartOrResumeMaintenanceOperation(ctx, setup.Operation.ID, now.Add(3*time.Minute))
	if err != nil {
		t.Fatal(err)
	}
	resumed, err := store.StartOrResumeMaintenanceOperation(ctx, setup.Operation.ID, now.Add(4*time.Minute))
	if err != nil {
		t.Fatal(err)
	}
	if resumed.AttemptCount != 2 || resumed.StartedAt == nil || !resumed.StartedAt.Equal(*started.StartedAt) {
		t.Fatalf("resumed maintenance operation = %#v", resumed)
	}
	state, err := store.MaintenanceState(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if state.LockOperationID != setup.Operation.ID {
		t.Fatalf("maintenance lock = %q", state.LockOperationID)
	}
	if _, err := store.SubmitUp(ctx, fixtureUpSubmission("locked-up", "locked-up-operation")); !errors.Is(err, ErrMaintenanceLocked) {
		t.Fatalf("up during maintenance error = %v", err)
	}
}

func TestRemovalStartRejectsResourceCreatingState(t *testing.T) {
	ctx := context.Background()
	store := openMaintenanceStoreWithTwoEnvironments(t)
	now := fixtureTime().Add(time.Hour)
	uninstall, err := store.SubmitUninstall(ctx, MaintenanceSubmission{OperationID: "uninstall", RequestID: "uninstall-request", CreatedAt: now})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.StartOrResumeMaintenanceOperation(ctx, uninstall.Operation.ID, now.Add(time.Minute)); err != nil {
		t.Fatal(err)
	}
	resource := fixtureManagedResource()
	resource.ID = "late-resource"
	resource.ExternalID = "late-container"
	resource.CreatedAt = now.Add(time.Minute)
	resource.LastObservedAt = resource.CreatedAt
	if err := store.CreateManagedResource(ctx, resource); !errors.Is(err, ErrRemovalStarted) {
		t.Fatalf("late resource error = %v", err)
	}
	artifact := fixtureArtifact()
	artifact.ID = "late-artifact"
	artifact.Path = "/state/environment-1/late.yaml"
	artifact.CreatedAt = now.Add(time.Minute)
	if err := store.CreateGeneratedArtifact(ctx, artifact); !errors.Is(err, ErrRemovalStarted) {
		t.Fatalf("late artifact error = %v", err)
	}
}

func TestRunningMaintenanceDoesNotQueueStartupRecovery(t *testing.T) {
	ctx := context.Background()
	store := openAcceptedUpStore(t)
	setAcceptedGeneration(t, store, 1)
	now := fixtureTime().Add(time.Hour)
	setup, err := store.SubmitSetup(ctx, MaintenanceSubmission{OperationID: "setup", RequestID: "setup-request", CreatedAt: now})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.StartOrResumeMaintenanceOperation(ctx, setup.Operation.ID, now.Add(time.Minute)); err != nil {
		t.Fatal(err)
	}
	ids, err := store.RestorableEnvironmentIDs(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(ids) != 0 {
		t.Fatalf("restorable environments during maintenance = %v", ids)
	}
}

func TestTerminalResidualUninstallRequeuesForNewRequest(t *testing.T) {
	ctx := context.Background()
	store := openDaemonlessMaintenanceStore(t)
	now := fixtureTime().Add(time.Hour)
	uninstall := finishUninstallForRetryTest(t, store, "first-request", maintenanceUninstallResult{Status: "residual"}, nil, now)
	var sequence int64
	if err := store.queryRow(ctx, `SELECT sequence FROM maintenance_queue WHERE operation_id = ?`, uninstall.ID).Scan(&sequence); err != nil {
		t.Fatal(err)
	}

	retried, err := store.SubmitUninstall(ctx, MaintenanceSubmission{OperationID: "unused", RequestID: "retry-request", CreatedAt: now.Add(3 * time.Minute)})
	if err != nil {
		t.Fatal(err)
	}
	if retried.Created || retried.Operation.ID != uninstall.ID || retried.Operation.Status != domain.OperationStatusQueued || retried.Operation.Phase != "queued" {
		t.Fatalf("retried uninstall = %#v", retried)
	}
	if retried.Operation.StartedAt != nil || retried.Operation.FinishedAt != nil || retried.Operation.NextAttemptAt != nil || retried.Operation.LastErrorCode != "" || retried.Operation.LastErrorMessage != "" {
		t.Fatalf("retry retained terminal state = %#v", retried.Operation)
	}
	var retainedSequence int64
	if err := store.queryRow(ctx, `SELECT sequence FROM maintenance_queue WHERE operation_id = ?`, uninstall.ID).Scan(&retainedSequence); err != nil {
		t.Fatal(err)
	}
	if retainedSequence != sequence {
		t.Fatalf("queue sequence = %d, want %d", retainedSequence, sequence)
	}
	var result maintenanceUninstallResult
	if err := store.MaintenanceResult(ctx, uninstall.ID, &result); !errors.Is(err, sql.ErrNoRows) {
		t.Fatalf("cleared maintenance result error = %v", err)
	}
	maintenance, err := store.MaintenanceState(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if maintenance.EnvironmentIntakeOpen || maintenance.SetupIntakeOpen || maintenance.UninstallOperationID != uninstall.ID {
		t.Fatalf("maintenance state = %#v", maintenance)
	}
}

func TestFailedUninstallRequeuesForNewRequest(t *testing.T) {
	ctx := context.Background()
	store := openDaemonlessMaintenanceStore(t)
	now := fixtureTime().Add(time.Hour)
	uninstall := finishUninstallForRetryTest(t, store, "first-request", nil, errors.New("uninstall failed"), now)
	retried, err := store.SubmitUninstall(ctx, MaintenanceSubmission{OperationID: "unused", RequestID: "retry-request", CreatedAt: now.Add(3 * time.Minute)})
	if err != nil {
		t.Fatal(err)
	}
	if retried.Operation.ID != uninstall.ID || retried.Operation.Status != domain.OperationStatusQueued || retried.Operation.LastErrorCode != "" || retried.Operation.LastErrorMessage != "" || retried.Operation.StartedAt != nil || retried.Operation.FinishedAt != nil {
		t.Fatalf("retried failed uninstall = %#v", retried.Operation)
	}
}

func TestSameUninstallRequestDoesNotRequeueTerminalOperation(t *testing.T) {
	ctx := context.Background()
	store := openDaemonlessMaintenanceStore(t)
	now := fixtureTime().Add(time.Hour)
	uninstall := finishUninstallForRetryTest(t, store, "first-request", maintenanceUninstallResult{Status: "residual"}, nil, now)
	firstRetry, err := store.SubmitUninstall(ctx, MaintenanceSubmission{OperationID: "unused", RequestID: "retry-request", CreatedAt: now.Add(3 * time.Minute)})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.StartOrResumeMaintenanceOperation(ctx, uninstall.ID, now.Add(4*time.Minute)); err != nil {
		t.Fatal(err)
	}
	if err := store.SaveMaintenanceResult(ctx, uninstall.ID, maintenanceUninstallResult{Status: "residual"}); err != nil {
		t.Fatal(err)
	}
	if err := store.FinishMaintenanceOperation(ctx, uninstall.ID, nil, now.Add(5*time.Minute)); err != nil {
		t.Fatal(err)
	}

	sameRetry, err := store.SubmitUninstall(ctx, MaintenanceSubmission{OperationID: "unused-again", RequestID: "retry-request", CreatedAt: now.Add(6 * time.Minute)})
	if err != nil {
		t.Fatal(err)
	}
	if sameRetry.Operation.ID != firstRetry.Operation.ID || sameRetry.Operation.Status != domain.OperationStatusSucceeded {
		t.Fatalf("same request submission = %#v", sameRetry)
	}
}

func TestRemovedUninstallDoesNotRequeueForNewRequest(t *testing.T) {
	ctx := context.Background()
	store := openDaemonlessMaintenanceStore(t)
	now := fixtureTime().Add(time.Hour)
	uninstall := finishUninstallForRetryTest(t, store, "first-request", maintenanceUninstallResult{Status: "removed"}, nil, now)
	attached, err := store.SubmitUninstall(ctx, MaintenanceSubmission{OperationID: "unused", RequestID: "new-request", CreatedAt: now.Add(3 * time.Minute)})
	if err != nil {
		t.Fatal(err)
	}
	if attached.Operation.ID != uninstall.ID || attached.Operation.Status != domain.OperationStatusSucceeded || attached.Operation.FinishedAt == nil {
		t.Fatalf("removed uninstall attachment = %#v", attached)
	}
}

func TestSucceededUninstallWithoutResultKeepsCompletedFallback(t *testing.T) {
	ctx := context.Background()
	store := openDaemonlessMaintenanceStore(t)
	now := fixtureTime().Add(time.Hour)
	uninstall := finishUninstallForRetryTest(t, store, "first-request", nil, nil, now)
	attached, err := store.SubmitUninstall(ctx, MaintenanceSubmission{OperationID: "unused", RequestID: "new-request", CreatedAt: now.Add(3 * time.Minute)})
	if err != nil {
		t.Fatal(err)
	}
	if attached.Operation.ID != uninstall.ID || attached.Operation.Status != domain.OperationStatusSucceeded || attached.Operation.FinishedAt == nil {
		t.Fatalf("completed uninstall attachment = %#v", attached)
	}
}

func openDaemonlessMaintenanceStore(t *testing.T) *Store {
	t.Helper()
	store := openTestStore(t)
	if err := store.CreateInstallation(context.Background(), fixtureInstallation()); err != nil {
		t.Fatal(err)
	}
	return store
}

type maintenanceUninstallResult struct {
	Status string `json:"status"`
}

func finishUninstallForRetryTest(t *testing.T, store *Store, requestID domain.ID, result any, failure error, now time.Time) domain.Operation {
	t.Helper()
	ctx := context.Background()
	submitted, err := store.SubmitUninstall(ctx, MaintenanceSubmission{OperationID: "uninstall", RequestID: requestID, CreatedAt: now})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.StartOrResumeMaintenanceOperation(ctx, submitted.Operation.ID, now.Add(time.Minute)); err != nil {
		t.Fatal(err)
	}
	if result != nil {
		if err := store.SaveMaintenanceResult(ctx, submitted.Operation.ID, result); err != nil {
			t.Fatal(err)
		}
	}
	if err := store.FinishMaintenanceOperation(ctx, submitted.Operation.ID, failure, now.Add(2*time.Minute)); err != nil {
		t.Fatal(err)
	}
	operation, err := store.Operation(ctx, submitted.Operation.ID)
	if err != nil {
		t.Fatal(err)
	}
	return operation
}

func openMaintenanceStoreWithTwoEnvironments(t *testing.T) *Store {
	t.Helper()
	store := openAcceptedUpStore(t)
	ctx := context.Background()
	if err := store.Transaction(ctx, func(tx *Store) error {
		if err := tx.CreateProject(ctx, fixtureOtherProject()); err != nil {
			return err
		}
		return tx.CreateEnvironment(ctx, fixtureOtherEnvironment())
	}); err != nil {
		t.Fatalf("seed second environment: %v", err)
	}
	return store
}
