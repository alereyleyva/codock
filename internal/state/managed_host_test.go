package state

import (
	"context"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/alereyleyva/codock/internal/domain"
	"github.com/alereyleyva/codock/internal/hosthelper"
)

func testDatabasePath(t *testing.T) string {
	t.Helper()
	return filepath.Join(t.TempDir(), "state.db")
}

func openStoreAt(t *testing.T, path string) *Store {
	t.Helper()
	store, err := Open(context.Background(), path)
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	t.Cleanup(func() {
		if err := store.Close(); err != nil {
			t.Errorf("close store: %v", err)
		}
	})
	return store
}

func TestManagedHostStatePersistsGenerationAndReceiptsAcrossRestart(t *testing.T) {
	ctx := context.Background()
	path := testDatabasePath(t)
	store := openStoreAt(t, path)
	if err := store.CreateInstallation(ctx, fixtureInstallation()); err != nil {
		t.Fatal(err)
	}
	want := ManagedHostState{
		Generation: 12,
		Loopback:   &ManagedHostReceipt{ReceiptID: "loopback-12", Generation: 12, ContentDigest: "loopback-digest"},
		Hosts:      &ManagedHostReceipt{ReceiptID: "hosts-12", Generation: 12, ContentDigest: "hosts-digest"},
	}
	if err := store.SaveManagedHostState(ctx, fixtureInstallation().ID, want); err != nil {
		t.Fatalf("save managed host state: %v", err)
	}
	if err := store.Close(); err != nil {
		t.Fatal(err)
	}

	reopened := openStoreAt(t, path)
	got, err := reopened.ManagedHostState(ctx, fixtureInstallation().ID)
	if err != nil {
		t.Fatalf("load managed host state: %v", err)
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("managed host state = %+v, want %+v", got, want)
	}
}

func TestSaveManagedHostStateRejectsGenerationRegression(t *testing.T) {
	ctx := context.Background()
	store := openSeededStore(t)
	if err := store.SaveManagedHostState(ctx, fixtureInstallation().ID, ManagedHostState{Generation: 3}); err != nil {
		t.Fatal(err)
	}
	if err := store.SaveManagedHostState(ctx, fixtureInstallation().ID, ManagedHostState{Generation: 2}); err == nil {
		t.Fatal("managed host generation regression succeeded")
	}
}

func TestDesiredUpEndpointsReturnsEveryUpEnvironmentSnapshot(t *testing.T) {
	ctx := context.Background()
	store := openSeededStore(t)
	if _, err := store.db.ExecContext(ctx, `UPDATE environments SET desired_state = 'down' WHERE id = 'environment-2'`); err != nil {
		t.Fatal(err)
	}
	snapshots, err := store.DesiredUpEndpoints(ctx)
	if err != nil {
		t.Fatalf("query desired-up endpoints: %v", err)
	}
	if len(snapshots) != 1 {
		t.Fatalf("desired-up snapshots = %v", snapshots)
	}
	endpoints, exists := snapshots[domain.ID("environment-1")]
	if !exists {
		t.Fatal("desired-up environment with endpoints was omitted")
	}
	if len(endpoints) != 2 {
		t.Fatalf("desired-up endpoints = %d, want 2", len(endpoints))
	}
	if _, exists := snapshots[domain.ID("environment-2")]; exists {
		t.Fatal("down environment was hydrated")
	}
}

func TestManagedHostReceiptConversion(t *testing.T) {
	response := hosthelper.ReconcileResponse{ReceiptID: "receipt", Generation: 4, ContentDigest: "digest"}
	if got := ManagedHostReceiptFromResponse(response); got == nil || got.ReceiptID != response.ReceiptID || got.Generation != response.Generation || got.ContentDigest != response.ContentDigest {
		t.Fatalf("managed host receipt = %+v", got)
	}
}
