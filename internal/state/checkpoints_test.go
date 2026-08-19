package state

import (
	"context"
	"errors"
	"path/filepath"
	"testing"
	"time"
)

func TestExternalCheckpointRequiresObservationBeforeCrashRetry(t *testing.T) {
	path := filepath.Join(t.TempDir(), "state.db")
	store, err := Open(context.Background(), path)
	if err != nil {
		t.Fatal(err)
	}
	if err := seedEveryEntity(context.Background(), store); err != nil {
		t.Fatal(err)
	}
	now := fixtureTime().Add(time.Hour)
	if err := store.BeginExternalPhase(context.Background(), "operation-running", "compose_up", false, now); err != nil {
		t.Fatal(err)
	}
	if err := store.Close(); err != nil {
		t.Fatal(err)
	}

	reopened, err := Open(context.Background(), path)
	if err != nil {
		t.Fatal(err)
	}
	defer reopened.Close()
	checkpoint, err := reopened.ExternalCheckpoint(context.Background(), "operation-running", "compose_up")
	if err != nil {
		t.Fatal(err)
	}
	if checkpoint.State != CheckpointStateApplying || checkpoint.AttemptCount != 1 {
		t.Fatalf("checkpoint after reopen = %#v", checkpoint)
	}
	if err := reopened.BeginExternalPhase(context.Background(), "operation-running", "compose_up", false, now.Add(time.Second)); !errors.Is(err, ErrCheckpointObservationRequired) {
		t.Fatalf("retry without observation error = %v", err)
	}
	if err := reopened.ObserveExternalPhase(context.Background(), "operation-running", "compose_up", []byte("owned-compose-project"), now.Add(2*time.Second)); err != nil {
		t.Fatal(err)
	}
	if err := reopened.BeginExternalPhase(context.Background(), "operation-running", "compose_up", false, now.Add(3*time.Second)); err != nil {
		t.Fatal(err)
	}
	if err := reopened.CompleteExternalPhase(context.Background(), "operation-running", "compose_up", []byte("owned-compose-project"), now.Add(4*time.Second)); err != nil {
		t.Fatal(err)
	}
	checkpoint, err = reopened.ExternalCheckpoint(context.Background(), "operation-running", "compose_up")
	if err != nil {
		t.Fatal(err)
	}
	if checkpoint.State != CheckpointStateApplied || checkpoint.AttemptCount != 2 || string(checkpoint.EvidenceDigest) != "owned-compose-project" {
		t.Fatalf("completed checkpoint = %#v", checkpoint)
	}
}

func TestDestructiveCheckpointRequiresFreshOwnershipVerification(t *testing.T) {
	store := openSeededStore(t)
	now := fixtureTime().Add(time.Hour)
	if err := store.BeginExternalPhase(context.Background(), "operation-running", "remove_containers", false, now); !errors.Is(err, ErrOwnershipVerificationRequired) {
		t.Fatalf("destructive phase without ownership error = %v", err)
	}
	if err := store.BeginExternalPhase(context.Background(), "operation-running", "remove_containers", true, now); err != nil {
		t.Fatal(err)
	}
}
