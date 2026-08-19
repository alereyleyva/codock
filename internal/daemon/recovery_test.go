package daemon

import (
	"context"
	"net/netip"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/alereyleyva/codock/internal/domain"
	"github.com/alereyleyva/codock/internal/reconcile"
	"github.com/alereyleyva/codock/internal/state"
)

func TestOperationServiceRestoresDesiredUpEnvironmentAtStartup(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	store, err := state.Open(ctx, filepath.Join(t.TempDir(), "state.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	now := time.Date(2026, 8, 19, 12, 0, 0, 0, time.UTC)
	seedRecoveryEnvironment(t, store, now)
	runner := &recoveryRunnerStub{called: make(chan reconcile.Request, 1)}
	ids := []domain.ID{"recovery-operation", "recovery-request"}
	var idMu sync.Mutex
	newID := func() domain.ID {
		idMu.Lock()
		defer idMu.Unlock()
		id := ids[0]
		ids = ids[1:]
		return id
	}
	if _, err := NewOperationService(OperationServiceOptions{
		Context: ctx, InstallationID: "installation", Store: store, Reconciler: runner, NewID: newID, Now: func() time.Time { return now.Add(time.Minute) },
	}); err != nil {
		t.Fatal(err)
	}
	select {
	case request := <-runner.called:
		if request.OperationID != "recovery-operation" || request.Generation != 1 || request.EnvironmentID != "environment" {
			t.Fatalf("recovery request = %#v", request)
		}
	case <-time.After(time.Second):
		t.Fatal("startup did not restore the retained environment")
	}
	deadline := time.Now().Add(time.Second)
	for time.Now().Before(deadline) {
		operation, err := store.Operation(ctx, "recovery-operation")
		if err == nil && operation.Status == domain.OperationStatusSucceeded {
			return
		}
		time.Sleep(time.Millisecond)
	}
	t.Fatal("startup recovery did not reach a durable terminal result")
}

func TestOperationServicePersistsRetryThenRecovers(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	store, err := state.Open(ctx, filepath.Join(t.TempDir(), "state.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	now := time.Now().UTC()
	seedRecoveryEnvironment(t, store, now)
	runner := &recoveryRunnerStub{called: make(chan reconcile.Request, 2), failures: 1}
	ids := []domain.ID{"recovery-operation", "recovery-request"}
	var idMu sync.Mutex
	newID := func() domain.ID {
		idMu.Lock()
		defer idMu.Unlock()
		id := ids[0]
		ids = ids[1:]
		return id
	}
	if _, err := NewOperationService(OperationServiceOptions{
		Context: ctx, InstallationID: "installation", Store: store, Reconciler: runner, NewID: newID,
		RetryPolicy: reconcile.RetryPolicy{InitialDelay: 10 * time.Millisecond, MaximumDelay: 10 * time.Millisecond, MaximumAttempts: 3, RecoveryWindow: time.Second},
	}); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		select {
		case <-runner.called:
		case <-time.After(time.Second):
			t.Fatal("bounded retry did not run")
		}
	}
	deadline := time.Now().Add(time.Second)
	for time.Now().Before(deadline) {
		operation, err := store.Operation(ctx, "recovery-operation")
		if err == nil && operation.Status == domain.OperationStatusSucceeded && operation.AttemptCount == 2 {
			return
		}
		time.Sleep(time.Millisecond)
	}
	t.Fatal("retry metadata did not converge to success")
}

type recoveryRunnerStub struct {
	mu       sync.Mutex
	called   chan reconcile.Request
	failures int
}

func (runner *recoveryRunnerStub) Up(_ context.Context, request reconcile.Request) (reconcile.Result, error) {
	runner.called <- request
	runner.mu.Lock()
	defer runner.mu.Unlock()
	if runner.failures > 0 {
		runner.failures--
		return reconcile.Result{}, context.DeadlineExceeded
	}
	return reconcile.Result{Status: domain.EnvironmentStatusReady}, nil
}

func seedRecoveryEnvironment(t *testing.T, store *state.Store, now time.Time) {
	t.Helper()
	ctx := context.Background()
	if err := store.CreateInstallation(ctx, domain.Installation{ID: "installation", OwnerUID: 1, SchemaVersion: 1, Domain: "dev.test", LoopbackCIDR: netip.MustParsePrefix("127.80.0.0/16"), CreatedAt: now, UpdatedAt: now}); err != nil {
		t.Fatal(err)
	}
	if err := store.CreateProject(ctx, domain.Project{ID: "project", InstallationID: "installation", Slug: "project", RootPath: "/workspace/project", ManifestPath: "/workspace/project/codock.yaml", ManifestDigest: []byte("manifest"), CreatedAt: now, UpdatedAt: now}); err != nil {
		t.Fatal(err)
	}
	if err := store.CreateEnvironment(ctx, domain.Environment{
		ID: "environment", ProjectID: "project", InstallationID: "installation", Name: "main", ProjectSlug: "project", ComposeProjectName: "project",
		DesiredState: domain.DesiredStateUp, DesiredGeneration: 1, LatestRequestedGeneration: 1, ObservedGeneration: 1, Status: domain.EnvironmentStatusReady, CreatedAt: now, UpdatedAt: now,
	}); err != nil {
		t.Fatal(err)
	}
}
