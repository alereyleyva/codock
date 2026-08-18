package state

import (
	"context"
	"errors"
	"path/filepath"
	"testing"
	"time"

	"github.com/alereyleyva/codock/internal/domain"
)

func TestSubmitUpIsIdempotentAndReservesOrderedGenerations(t *testing.T) {
	store := openUpOperationStore(t)
	first := fixtureUpSubmission("request-1", "operation-1")

	accepted, err := store.SubmitUp(context.Background(), first)
	if err != nil {
		t.Fatal(err)
	}
	if !accepted.Created || accepted.Operation.ID != "operation-1" || *accepted.Operation.TargetGeneration != 1 {
		t.Fatalf("first submission = %#v", accepted)
	}

	retry := first
	retry.OperationID = "unused-operation"
	retried, err := store.SubmitUp(context.Background(), retry)
	if err != nil {
		t.Fatal(err)
	}
	if retried.Created || retried.Operation.ID != accepted.Operation.ID {
		t.Fatalf("idempotent retry = %#v", retried)
	}

	second := fixtureUpSubmission("request-2", "operation-2")
	queued, err := store.SubmitUp(context.Background(), second)
	if err != nil {
		t.Fatal(err)
	}
	if *queued.Operation.TargetGeneration != 2 {
		t.Fatalf("second generation = %d, want 2", *queued.Operation.TargetGeneration)
	}
	environment, err := store.Environment(context.Background(), accepted.Environment.ID)
	if err != nil {
		t.Fatal(err)
	}
	if environment.DesiredGeneration != 0 || environment.LatestRequestedGeneration != 2 {
		t.Fatalf("environment generations before start = %d/%d", environment.DesiredGeneration, environment.LatestRequestedGeneration)
	}
}

func TestSubmitUpRejectsRequestIDAndProjectIdentityConflicts(t *testing.T) {
	store := openUpOperationStore(t)
	first := fixtureUpSubmission("request-1", "operation-1")
	if _, err := store.SubmitUp(context.Background(), first); err != nil {
		t.Fatal(err)
	}

	changed := first
	changed.Environment = "feature"
	if _, err := store.SubmitUp(context.Background(), changed); !errors.Is(err, ErrRequestIDConflict) {
		t.Fatalf("request ID conflict error = %v", err)
	}

	otherRoot := fixtureUpSubmission("request-2", "operation-2")
	otherRoot.ProjectRoot = filepath.Join(t.TempDir(), "other")
	otherRoot.ManifestPath = filepath.Join(otherRoot.ProjectRoot, "codock.yaml")
	if _, err := store.SubmitUp(context.Background(), otherRoot); !errors.Is(err, ErrProjectIdentityConflict) {
		t.Fatalf("project identity conflict error = %v", err)
	}
}

func TestStartAndFinishUpOperationPreserveFIFOAndTerminalResult(t *testing.T) {
	store := openUpOperationStore(t)
	first, err := store.SubmitUp(context.Background(), fixtureUpSubmission("request-1", "operation-1"))
	if err != nil {
		t.Fatal(err)
	}
	second, err := store.SubmitUp(context.Background(), fixtureUpSubmission("request-2", "operation-2"))
	if err != nil {
		t.Fatal(err)
	}

	startedAt := fixtureTime().Add(time.Minute)
	started, environment, project, err := store.StartUpOperation(context.Background(), first.Operation.ID, startedAt)
	if err != nil {
		t.Fatal(err)
	}
	if started.Status != domain.OperationStatusRunning || environment.DesiredGeneration != 1 || environment.Status != domain.EnvironmentStatusStarting || project.Slug != "project" {
		t.Fatalf("started operation = %#v, environment = %#v, project = %#v", started, environment, project)
	}
	if _, _, _, err := store.StartUpOperation(context.Background(), second.Operation.ID, startedAt); !errors.Is(err, ErrOperationNotNext) {
		t.Fatalf("out-of-order start error = %v", err)
	}

	finishedAt := startedAt.Add(time.Minute)
	if err := store.FinishUpOperation(context.Background(), first.Operation.ID, domain.EnvironmentStatusReady, "", "", finishedAt); err != nil {
		t.Fatal(err)
	}
	finished, err := store.Operation(context.Background(), first.Operation.ID)
	if err != nil {
		t.Fatal(err)
	}
	if finished.Status != domain.OperationStatusSucceeded || finished.Phase != "complete" || finished.FinishedAt == nil {
		t.Fatalf("finished operation = %#v", finished)
	}
	current, err := store.Environment(context.Background(), environment.ID)
	if err != nil {
		t.Fatal(err)
	}
	if current.ObservedGeneration != 1 || current.Status != domain.EnvironmentStatusReady {
		t.Fatalf("finished environment = %#v", current)
	}
	if _, _, _, err := store.StartUpOperation(context.Background(), second.Operation.ID, finishedAt.Add(time.Second)); err != nil {
		t.Fatalf("start next operation: %v", err)
	}
}

func openUpOperationStore(t *testing.T) *Store {
	t.Helper()
	store := openTestStore(t)
	if err := store.CreateInstallation(context.Background(), fixtureInstallation()); err != nil {
		t.Fatal(err)
	}
	return store
}

func fixtureUpSubmission(requestID, operationID domain.ID) UpSubmission {
	root := filepath.Join("/tmp", "codock-up-project")
	return UpSubmission{
		InstallationID: "installation-1",
		ProjectID:      "project-1",
		EnvironmentID:  "environment-1",
		OperationID:    operationID,
		RequestID:      requestID,
		ProjectRoot:    root,
		ManifestPath:   filepath.Join(root, "codock.yaml"),
		Project:        "project",
		Environment:    "main",
		ManifestDigest: []byte("manifest"),
		CreatedAt:      fixtureTime(),
	}
}
