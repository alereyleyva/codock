package daemon

import (
	"context"
	"errors"
	"net/netip"
	"path/filepath"
	"reflect"
	"sync"
	"testing"
	"time"

	"github.com/alereyleyva/codock/internal/domain"
	"github.com/alereyleyva/codock/internal/reconcile"
	"github.com/alereyleyva/codock/internal/state"
)

func TestMaintenanceServiceSubmitsPollsAndAttachesIdempotentSetup(t *testing.T) {
	store := openDaemonMaintenanceStore(t)
	runner := &setupRunnerStub{}
	service, err := NewMaintenanceService(MaintenanceServiceOptions{
		Context: context.Background(), Store: store, Setup: runner,
		Drain: func(context.Context) error { return nil }, NewID: sequentialMaintenanceID(),
		Now: func() time.Time { return time.Date(2026, 8, 20, 12, 0, 0, 0, time.UTC) },
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(service.Close)

	first, err := service.SubmitSetup(context.Background(), SetupRequest{RequestID: "request-1"})
	if err != nil {
		t.Fatal(err)
	}
	retry, err := service.SubmitSetup(context.Background(), SetupRequest{RequestID: "request-1"})
	if err != nil {
		t.Fatal(err)
	}
	if first.OperationID != retry.OperationID {
		t.Fatalf("retry operation = %q, want %q", retry.OperationID, first.OperationID)
	}

	operation := waitForMaintenanceOperation(t, service, first.OperationID)
	if operation.Status != domain.OperationStatusSucceeded || operation.Result == nil || operation.Result.Setup == nil || operation.Result.Setup.Status != reconcile.SetupStatusReady {
		t.Fatalf("operation = %#v", operation)
	}
	setupCalls, _ := runner.snapshot()
	if setupCalls != 1 {
		t.Fatalf("setup calls = %d, want 1", setupCalls)
	}
}

func TestMaintenanceServiceRunsAcceptedSetupInFIFOOrder(t *testing.T) {
	store := openDaemonMaintenanceStore(t)
	runner := &setupRunnerStub{}
	service, err := NewMaintenanceService(MaintenanceServiceOptions{
		Context: context.Background(), Store: store, Setup: runner,
		Drain: func(context.Context) error { return nil }, NewID: sequentialMaintenanceID(),
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(service.Close)
	first, err := service.SubmitSetup(context.Background(), SetupRequest{RequestID: "first"})
	if err != nil {
		t.Fatal(err)
	}
	second, err := service.SubmitSetup(context.Background(), SetupRequest{RequestID: "second"})
	if err != nil {
		t.Fatal(err)
	}
	waitForMaintenanceOperation(t, service, first.OperationID)
	waitForMaintenanceOperation(t, service, second.OperationID)
	_, operations := runner.snapshot()
	if !reflect.DeepEqual(operations, []domain.ID{domain.ID(first.OperationID), domain.ID(second.OperationID)}) {
		t.Fatalf("setup order = %v", operations)
	}
}

func TestMaintenanceServiceReturnsClosedIntakeProblemAndAllowsAcceptedRetry(t *testing.T) {
	store := openDaemonMaintenanceStore(t)
	now := time.Date(2026, 8, 20, 12, 0, 0, 0, time.UTC)
	accepted, err := store.SubmitSetup(context.Background(), state.MaintenanceSubmission{OperationID: "accepted", RequestID: "accepted-request", CreatedAt: now})
	if err != nil {
		t.Fatal(err)
	}
	uninstall, err := store.SubmitUninstall(context.Background(), state.MaintenanceSubmission{OperationID: "uninstall", RequestID: "uninstall-request", CreatedAt: now.Add(time.Second)})
	if err != nil {
		t.Fatal(err)
	}
	service, err := NewMaintenanceService(MaintenanceServiceOptions{
		Context: context.Background(), Store: store, Setup: &setupRunnerStub{}, Drain: func(context.Context) error { return nil }, NewID: sequentialMaintenanceID(),
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(service.Close)
	retry, err := service.SubmitSetup(context.Background(), SetupRequest{RequestID: "accepted-request"})
	if err != nil || retry.OperationID != string(accepted.Operation.ID) {
		t.Fatalf("accepted retry = %#v, %v", retry, err)
	}
	_, err = service.SubmitSetup(context.Background(), SetupRequest{RequestID: "late-request"})
	var problem *domain.Problem
	if !errors.As(err, &problem) || problem.Code != domain.ErrorCodeConflict {
		t.Fatalf("closed intake error = %v", err)
	}
	_, err = service.PreviewSetup(context.Background())
	if !errors.As(err, &problem) || problem.Code != domain.ErrorCodeConflict {
		t.Fatalf("closed intake preview error = %v", err)
	}
	operation, err := store.Operation(context.Background(), uninstall.Operation.ID)
	if err != nil || operation.Status != domain.OperationStatusQueued {
		t.Fatalf("unimplemented uninstall operation = %#v, %v", operation, err)
	}
}

func TestMaintenanceServiceSubmitsPollsAndAttachesOneUninstall(t *testing.T) {
	store := openDaemonMaintenanceStore(t)
	runner := &uninstallRunnerStub{result: reconcile.UninstallResult{Status: reconcile.UninstallStatusResidual, PreservedProjectData: []string{"project_data volume"}, ResidualActions: []reconcile.ResidualAction{{Resource: "/tmp/hosts", Message: "modified Codock block", Remediation: "remove it manually"}}}}
	service, err := NewMaintenanceService(MaintenanceServiceOptions{Context: context.Background(), Store: store, Setup: &setupRunnerStub{}, Uninstall: runner, Drain: func(context.Context) error { return nil }, NewID: sequentialMaintenanceID()})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(service.Close)
	first, err := service.SubmitUninstall(context.Background(), UninstallRequest{RequestID: "first"})
	if err != nil {
		t.Fatal(err)
	}
	retry, err := service.SubmitUninstall(context.Background(), UninstallRequest{RequestID: "first"})
	if err != nil {
		t.Fatal(err)
	}
	if first.OperationID != retry.OperationID {
		t.Fatalf("retry operation = %q, want %q", retry.OperationID, first.OperationID)
	}
	operation := waitForMaintenanceOperation(t, service, first.OperationID)
	if operation.Status != domain.OperationStatusSucceeded || operation.Result == nil || operation.Result.Uninstall == nil || operation.Result.Uninstall.Status != reconcile.UninstallStatusResidual {
		t.Fatalf("operation = %#v", operation)
	}
	if runner.calls != 1 {
		t.Fatalf("uninstall calls = %d", runner.calls)
	}
	if _, err := service.SubmitSetup(context.Background(), SetupRequest{RequestID: "late"}); err == nil {
		t.Fatal("setup after uninstall was accepted")
	}
}

func TestMaintenanceServicePollsTerminalUninstallResultAfterRestart(t *testing.T) {
	store := openDaemonMaintenanceStore(t)
	firstRunner := &uninstallRunnerStub{result: reconcile.UninstallResult{Status: reconcile.UninstallStatusResidual, PreservedProjectData: []string{"project data"}, ResidualActions: []reconcile.ResidualAction{{Resource: "/tmp/hosts", Message: "modified", Remediation: "remove manually"}}}}
	first, err := NewMaintenanceService(MaintenanceServiceOptions{Context: context.Background(), Store: store, Setup: &setupRunnerStub{}, Uninstall: firstRunner, Drain: func(context.Context) error { return nil }, NewID: sequentialMaintenanceID()})
	if err != nil {
		t.Fatal(err)
	}
	accepted, err := first.SubmitUninstall(context.Background(), UninstallRequest{RequestID: "uninstall"})
	if err != nil {
		t.Fatal(err)
	}
	waitForMaintenanceOperation(t, first, accepted.OperationID)
	first.Close()

	secondRunner := &uninstallRunnerStub{}
	second, err := NewMaintenanceService(MaintenanceServiceOptions{Context: context.Background(), Store: store, Setup: &setupRunnerStub{}, Uninstall: secondRunner, Drain: func(context.Context) error { return nil }})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(second.Close)
	operation, err := second.Operation(context.Background(), accepted.OperationID)
	if err != nil {
		t.Fatal(err)
	}
	if operation.Result == nil || operation.Result.Uninstall == nil || operation.Result.Uninstall.Status != reconcile.UninstallStatusResidual || len(operation.Result.Uninstall.ResidualActions) != 1 || len(operation.Result.Uninstall.PreservedProjectData) != 1 {
		t.Fatalf("restarted operation = %#v", operation)
	}
	if secondRunner.calls != 0 {
		t.Fatalf("terminal uninstall reran %d times", secondRunner.calls)
	}
}

func TestMaintenanceServiceRetriesTerminalResidualUninstallWithSameOperation(t *testing.T) {
	store := openDaemonMaintenanceStore(t)
	runner := &sequencedUninstallRunner{results: []reconcile.UninstallResult{
		{Status: reconcile.UninstallStatusResidual, ResidualActions: []reconcile.ResidualAction{{Resource: "/tmp/generated", Message: "modified", Remediation: "remove manually"}}},
		{Status: reconcile.UninstallStatusRemoved, Removed: []string{"/tmp/generated"}},
	}}
	service, err := NewMaintenanceService(MaintenanceServiceOptions{Context: context.Background(), Store: store, Setup: &setupRunnerStub{}, Uninstall: runner, Drain: func(context.Context) error { return nil }, NewID: sequentialMaintenanceID()})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(service.Close)
	first, err := service.SubmitUninstall(context.Background(), UninstallRequest{RequestID: "first"})
	if err != nil {
		t.Fatal(err)
	}
	firstResult := waitForMaintenanceOperation(t, service, first.OperationID)
	if firstResult.Result == nil || firstResult.Result.Uninstall == nil || firstResult.Result.Uninstall.Status != reconcile.UninstallStatusResidual {
		t.Fatalf("first uninstall = %#v", firstResult)
	}
	retry, err := service.SubmitUninstall(context.Background(), UninstallRequest{RequestID: "retry"})
	if err != nil {
		t.Fatal(err)
	}
	if retry.OperationID != first.OperationID || retry.Status != domain.OperationStatusQueued {
		t.Fatalf("retry accepted = %#v", retry)
	}
	removed := waitForMaintenanceOperation(t, service, retry.OperationID)
	if removed.Result == nil || removed.Result.Uninstall == nil || removed.Result.Uninstall.Status != reconcile.UninstallStatusRemoved || runner.callCount() != 2 {
		t.Fatalf("retried uninstall = %#v, calls = %d", removed, runner.callCount())
	}
}

func TestMaintenanceServiceRetriesFailedUninstallOnlyForNewRequest(t *testing.T) {
	store := openDaemonMaintenanceStore(t)
	runner := &sequencedUninstallRunner{
		results: []reconcile.UninstallResult{{}, {Status: reconcile.UninstallStatusRemoved}},
		errors:  []error{errors.New("failed"), nil},
	}
	service, err := NewMaintenanceService(MaintenanceServiceOptions{Context: context.Background(), Store: store, Setup: &setupRunnerStub{}, Uninstall: runner, Drain: func(context.Context) error { return nil }, NewID: sequentialMaintenanceID()})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(service.Close)
	first, err := service.SubmitUninstall(context.Background(), UninstallRequest{RequestID: "first"})
	if err != nil {
		t.Fatal(err)
	}
	if failed := waitForMaintenanceOperation(t, service, first.OperationID); failed.Status != domain.OperationStatusFailed {
		t.Fatalf("failed uninstall = %#v", failed)
	}
	same, err := service.SubmitUninstall(context.Background(), UninstallRequest{RequestID: "first"})
	if err != nil {
		t.Fatal(err)
	}
	time.Sleep(10 * time.Millisecond)
	if same.Status != domain.OperationStatusFailed || runner.callCount() != 1 {
		t.Fatalf("same request = %#v, calls = %d", same, runner.callCount())
	}
	retry, err := service.SubmitUninstall(context.Background(), UninstallRequest{RequestID: "retry"})
	if err != nil {
		t.Fatal(err)
	}
	removed := waitForMaintenanceOperation(t, service, retry.OperationID)
	if retry.OperationID != first.OperationID || removed.Result == nil || removed.Result.Uninstall == nil || removed.Result.Uninstall.Status != reconcile.UninstallStatusRemoved || runner.callCount() != 2 {
		t.Fatalf("failed retry = %#v, operation = %#v, calls = %d", retry, removed, runner.callCount())
	}
}

func TestMaintenanceServiceDoesNotRetryRemovedUninstallForNewRequest(t *testing.T) {
	store := openDaemonMaintenanceStore(t)
	runner := &sequencedUninstallRunner{results: []reconcile.UninstallResult{{Status: reconcile.UninstallStatusRemoved}}}
	service, err := NewMaintenanceService(MaintenanceServiceOptions{Context: context.Background(), Store: store, Setup: &setupRunnerStub{}, Uninstall: runner, Drain: func(context.Context) error { return nil }, NewID: sequentialMaintenanceID()})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(service.Close)
	first, err := service.SubmitUninstall(context.Background(), UninstallRequest{RequestID: "first"})
	if err != nil {
		t.Fatal(err)
	}
	want := waitForMaintenanceOperation(t, service, first.OperationID)
	attached, err := service.SubmitUninstall(context.Background(), UninstallRequest{RequestID: "new"})
	if err != nil {
		t.Fatal(err)
	}
	time.Sleep(10 * time.Millisecond)
	if attached.OperationID != first.OperationID || attached.Status != domain.OperationStatusSucceeded || runner.callCount() != 1 {
		t.Fatalf("removed attachment = %#v, first = %#v, calls = %d", attached, want, runner.callCount())
	}
}

func TestMaintenanceServiceRetriesPersistedResidualAfterRestart(t *testing.T) {
	store := openDaemonMaintenanceStore(t)
	firstRunner := &sequencedUninstallRunner{results: []reconcile.UninstallResult{{Status: reconcile.UninstallStatusResidual}}}
	firstService, err := NewMaintenanceService(MaintenanceServiceOptions{Context: context.Background(), Store: store, Setup: &setupRunnerStub{}, Uninstall: firstRunner, Drain: func(context.Context) error { return nil }, NewID: sequentialMaintenanceID()})
	if err != nil {
		t.Fatal(err)
	}
	accepted, err := firstService.SubmitUninstall(context.Background(), UninstallRequest{RequestID: "first"})
	if err != nil {
		t.Fatal(err)
	}
	waitForMaintenanceOperation(t, firstService, accepted.OperationID)
	firstService.Close()

	secondRunner := &sequencedUninstallRunner{results: []reconcile.UninstallResult{{Status: reconcile.UninstallStatusRemoved}}}
	secondService, err := NewMaintenanceService(MaintenanceServiceOptions{Context: context.Background(), Store: store, Setup: &setupRunnerStub{}, Uninstall: secondRunner, Drain: func(context.Context) error { return nil }, NewID: sequentialMaintenanceID()})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(secondService.Close)
	retry, err := secondService.SubmitUninstall(context.Background(), UninstallRequest{RequestID: "after-restart"})
	if err != nil {
		t.Fatal(err)
	}
	removed := waitForMaintenanceOperation(t, secondService, retry.OperationID)
	if retry.OperationID != accepted.OperationID || removed.Result == nil || removed.Result.Uninstall == nil || removed.Result.Uninstall.Status != reconcile.UninstallStatusRemoved || secondRunner.callCount() != 1 {
		t.Fatalf("restart retry = %#v, operation = %#v, calls = %d", retry, removed, secondRunner.callCount())
	}
}

func TestMaintenanceServiceResumesInterruptedUninstallAfterRestart(t *testing.T) {
	store := openDaemonMaintenanceStore(t)
	started := make(chan struct{})
	interrupted := &interruptingUninstallRunner{started: started}
	first, err := NewMaintenanceService(MaintenanceServiceOptions{Context: context.Background(), Store: store, Setup: &setupRunnerStub{}, Uninstall: interrupted, Drain: func(context.Context) error { return nil }, NewID: sequentialMaintenanceID()})
	if err != nil {
		t.Fatal(err)
	}
	accepted, err := first.SubmitUninstall(context.Background(), UninstallRequest{RequestID: "uninstall"})
	if err != nil {
		t.Fatal(err)
	}
	select {
	case <-started:
	case <-time.After(2 * time.Second):
		t.Fatal("uninstall did not start")
	}
	first.Close()
	operation, err := store.Operation(context.Background(), domain.ID(accepted.OperationID))
	if err != nil || operation.Status != domain.OperationStatusRunning {
		t.Fatalf("interrupted operation = %#v, %v", operation, err)
	}

	resumedRunner := &uninstallRunnerStub{result: reconcile.UninstallResult{Status: reconcile.UninstallStatusRemoved, Removed: []string{"runtime"}, PreservedProjectData: []string{"project data"}}}
	second, err := NewMaintenanceService(MaintenanceServiceOptions{Context: context.Background(), Store: store, Setup: &setupRunnerStub{}, Uninstall: resumedRunner, Drain: func(context.Context) error { return nil }})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(second.Close)
	resumed := waitForMaintenanceOperation(t, second, accepted.OperationID)
	if resumed.Status != domain.OperationStatusSucceeded || resumed.Result == nil || resumed.Result.Uninstall == nil || resumed.Result.Uninstall.Status != reconcile.UninstallStatusRemoved || resumedRunner.calls != 1 {
		t.Fatalf("resumed operation = %#v, calls = %d", resumed, resumedRunner.calls)
	}
}

func TestMaintenanceServiceFinalizesOnlyPersistedRemovedUninstall(t *testing.T) {
	store := openDaemonMaintenanceStore(t)
	finalized := false
	service, err := NewMaintenanceService(MaintenanceServiceOptions{
		Context: context.Background(), Store: store, Setup: &setupRunnerStub{},
		Uninstall: &uninstallRunnerStub{result: reconcile.UninstallResult{Status: reconcile.UninstallStatusRemoved}},
		Drain:     func(context.Context) error { return nil }, NewID: sequentialMaintenanceID(), Finalize: func() { finalized = true },
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(service.Close)
	accepted, err := service.SubmitUninstall(context.Background(), UninstallRequest{RequestID: "uninstall"})
	if err != nil {
		t.Fatal(err)
	}
	waitForMaintenanceOperation(t, service, accepted.OperationID)
	callback, err := service.PrepareUninstallFinalization(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if finalized {
		t.Fatal("finalizer ran before the response callback")
	}
	callback()
	if !finalized {
		t.Fatal("finalizer callback did not run")
	}
}

func TestMaintenanceServiceRejectsResidualUninstallFinalization(t *testing.T) {
	store := openDaemonMaintenanceStore(t)
	service, err := NewMaintenanceService(MaintenanceServiceOptions{
		Context: context.Background(), Store: store, Setup: &setupRunnerStub{},
		Uninstall: &uninstallRunnerStub{result: reconcile.UninstallResult{Status: reconcile.UninstallStatusResidual, ResidualActions: []reconcile.ResidualAction{{Resource: "/tmp/generated"}}}},
		Drain:     func(context.Context) error { return nil }, NewID: sequentialMaintenanceID(), Finalize: func() {},
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(service.Close)
	accepted, err := service.SubmitUninstall(context.Background(), UninstallRequest{RequestID: "uninstall"})
	if err != nil {
		t.Fatal(err)
	}
	waitForMaintenanceOperation(t, service, accepted.OperationID)
	if _, err := service.PrepareUninstallFinalization(context.Background()); err == nil {
		t.Fatal("residual uninstall was allowed to finalize")
	}
}

func openDaemonMaintenanceStore(t *testing.T) *state.Store {
	t.Helper()
	store, err := state.Open(context.Background(), filepath.Join(t.TempDir(), "codock.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	now := time.Date(2026, 8, 20, 11, 0, 0, 0, time.UTC)
	if err := store.CreateInstallation(context.Background(), domain.Installation{
		ID: "installation", OwnerUID: 501, SchemaVersion: 1, Domain: "dev.test",
		LoopbackCIDR: netip.MustParsePrefix("127.80.0.0/16"), CreatedAt: now, UpdatedAt: now,
	}); err != nil {
		t.Fatal(err)
	}
	return store
}

func sequentialMaintenanceID() func() domain.ID {
	index := 0
	return func() domain.ID {
		index++
		return domain.ID("maintenance-" + string(rune('0'+index)))
	}
}

func waitForMaintenanceOperation(t *testing.T, service *MaintenanceService, id string) OperationResponse {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		operation, err := service.Operation(context.Background(), id)
		if err != nil {
			t.Fatal(err)
		}
		if operation.Status == domain.OperationStatusSucceeded || operation.Status == domain.OperationStatusFailed {
			return operation
		}
		time.Sleep(time.Millisecond)
	}
	t.Fatalf("operation %q did not finish", id)
	return OperationResponse{}
}

type setupRunnerStub struct {
	mu         sync.Mutex
	setupCalls int
	operations []domain.ID
}

type uninstallRunnerStub struct {
	calls  int
	result reconcile.UninstallResult
}

type interruptingUninstallRunner struct {
	started chan struct{}
}

type sequencedUninstallRunner struct {
	mu      sync.Mutex
	results []reconcile.UninstallResult
	errors  []error
	calls   int
}

func (runner *sequencedUninstallRunner) Uninstall(context.Context, ...domain.ID) (reconcile.UninstallResult, error) {
	runner.mu.Lock()
	defer runner.mu.Unlock()
	index := runner.calls
	runner.calls++
	var result reconcile.UninstallResult
	if index < len(runner.results) {
		result = runner.results[index]
	}
	var err error
	if index < len(runner.errors) {
		err = runner.errors[index]
	}
	return result, err
}

func (runner *sequencedUninstallRunner) callCount() int {
	runner.mu.Lock()
	defer runner.mu.Unlock()
	return runner.calls
}

func (runner *interruptingUninstallRunner) Uninstall(ctx context.Context, _ ...domain.ID) (reconcile.UninstallResult, error) {
	close(runner.started)
	<-ctx.Done()
	return reconcile.UninstallResult{}, ctx.Err()
}

func (runner *uninstallRunnerStub) Uninstall(context.Context, ...domain.ID) (reconcile.UninstallResult, error) {
	runner.calls++
	return runner.result, nil
}

func (runner *setupRunnerStub) Preview(context.Context) (reconcile.SetupResult, error) {
	return reconcile.SetupResult{
		Status:  reconcile.SetupStatusPreview,
		Checks:  []reconcile.SetupCheck{{Name: "docker_engine", Status: reconcile.SetupCheckOK, Message: "Docker is available"}},
		Changes: []reconcile.SetupChange{{Name: "private_paths", Description: "Initialize private paths", Status: reconcile.SetupChangePending}},
	}, nil
}

func (runner *setupRunnerStub) Setup(_ context.Context, operationIDs ...domain.ID) (reconcile.SetupResult, error) {
	runner.mu.Lock()
	defer runner.mu.Unlock()
	runner.setupCalls++
	runner.operations = append(runner.operations, operationIDs...)
	return reconcile.SetupResult{
		Status:  reconcile.SetupStatusReady,
		Checks:  []reconcile.SetupCheck{{Name: "docker_engine", Status: reconcile.SetupCheckOK, Message: "Docker is available"}},
		Changes: []reconcile.SetupChange{{Name: "private_paths", Description: "Initialize private paths", Status: reconcile.SetupChangeApplied}},
	}, nil
}

func (runner *setupRunnerStub) snapshot() (int, []domain.ID) {
	runner.mu.Lock()
	defer runner.mu.Unlock()
	return runner.setupCalls, append([]domain.ID(nil), runner.operations...)
}
