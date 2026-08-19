package state

import (
	"context"
	"testing"
	"time"

	"github.com/alereyleyva/codock/internal/domain"
)

func TestRecoveryRetryAndVerifiedBlockerAreDurable(t *testing.T) {
	store := openSeededStore(t)
	next := fixtureTime().Add(10 * time.Second)
	if err := store.ScheduleOperationRetry(context.Background(), "operation-running", "docker_unavailable", "Docker is not ready.", next); err != nil {
		t.Fatal(err)
	}
	operation, err := store.Operation(context.Background(), "operation-running")
	if err != nil {
		t.Fatal(err)
	}
	if operation.Phase != "retry_wait" || operation.NextAttemptAt == nil || !operation.NextAttemptAt.Equal(next) || operation.LastErrorMessage != "Docker is not ready." {
		t.Fatalf("scheduled operation = %#v", operation)
	}

	finishedAt := next.Add(time.Second)
	if err := store.BlockRecoveryOperation(context.Background(), "operation-running", domain.ErrorCodeEndpointConflict, "Port 5432 is owned by another process.", finishedAt); err != nil {
		t.Fatal(err)
	}
	operation, err = store.Operation(context.Background(), "operation-running")
	if err != nil {
		t.Fatal(err)
	}
	if operation.Status != domain.OperationStatusFailed || operation.Phase != "blocked" || operation.FinishedAt == nil {
		t.Fatalf("blocked operation = %#v", operation)
	}
	environment, err := store.Environment(context.Background(), "environment-1")
	if err != nil {
		t.Fatal(err)
	}
	endpoint, err := store.Endpoint(context.Background(), "endpoint-1")
	if err != nil {
		t.Fatal(err)
	}
	if environment.Status != domain.EnvironmentStatusFailed || endpoint.Status != domain.EndpointStatusUnavailable || endpoint.ReasonCode != domain.ErrorCodeEndpointConflict || endpoint.ReasonMessage == "" {
		t.Fatalf("blocked environment = %#v, endpoint = %#v", environment, endpoint)
	}
}

func TestQueueRecoveryCoalescesActiveRequestsAndRestoresDesiredUp(t *testing.T) {
	store := openSeededStore(t)
	if err := store.FinishRecoveryOperation(context.Background(), "operation-running", domain.EnvironmentStatusReady, fixtureTime().Add(time.Hour)); err != nil {
		t.Fatal(err)
	}
	if err := store.exec(context.Background(), `DELETE FROM operations WHERE id = 'operation-queued'`); err != nil {
		t.Fatal(err)
	}
	ids, err := store.RestorableEnvironmentIDs(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, id := range ids {
		found = found || id == "environment-1"
	}
	if !found {
		t.Fatalf("restorable environments = %v", ids)
	}
	created, err := store.QueueRecovery(context.Background(), RecoverySubmission{
		OperationID: "recovery-1", RequestID: "recovery-request-1", EnvironmentID: "environment-1", CreatedAt: fixtureTime().Add(2 * time.Hour),
	})
	if err != nil || !created {
		t.Fatalf("queue recovery = %t, %v", created, err)
	}
	created, err = store.QueueRecovery(context.Background(), RecoverySubmission{
		OperationID: "recovery-2", RequestID: "recovery-request-2", EnvironmentID: "environment-1", CreatedAt: fixtureTime().Add(3 * time.Hour),
	})
	if err != nil || created {
		t.Fatalf("coalesced recovery = %t, %v", created, err)
	}
	operation, environment, project, err := store.StartOrResumeRecoveryOperation(context.Background(), "recovery-1", fixtureTime().Add(4*time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	if operation.Action != domain.OperationActionReconcile || environment.ID != "environment-1" || project.ID != "project-1" {
		t.Fatalf("started recovery = %#v, %#v, %#v", operation, environment, project)
	}
}
