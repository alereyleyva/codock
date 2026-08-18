//go:build integration

package integration_test

import (
	"context"
	"errors"
	"net/netip"
	"path/filepath"
	"testing"
	"time"

	"github.com/alereyleyva/codock/internal/domain"
	"github.com/alereyleyva/codock/internal/state"
)

func TestEnvironmentReservationsReportIdentityAndHostnameConflictLocations(t *testing.T) {
	ctx := context.Background()
	store, err := state.Open(ctx, filepath.Join(t.TempDir(), "conflicts.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	now := time.Now().UTC()
	if err := store.CreateInstallation(ctx, domain.Installation{ID: "installation", OwnerUID: 1, SchemaVersion: 1, Domain: "dev.test", LoopbackCIDR: netip.MustParsePrefix("127.80.0.0/16"), CreatedAt: now, UpdatedAt: now}); err != nil {
		t.Fatal(err)
	}

	main := conflictSubmission("main", "main-operation", "/workspace/main", "main", []string{"api"}, now)
	if _, err := store.SubmitUp(ctx, main); err != nil {
		t.Fatal(err)
	}
	logical := conflictSubmission("main-again", "logical-operation", "/workspace/other", "main", []string{"web"}, now.Add(time.Second))
	if _, err := store.SubmitUp(ctx, logical); err == nil {
		t.Fatal("retained logical identity conflict was accepted")
	} else {
		assertConflictLocations(t, err, "/workspace/main", "/workspace/other")
	}

	hostname := conflictSubmission("feature", "feature-operation", "/workspace/feature", "api", []string{"web"}, now.Add(2*time.Second))
	if _, err := store.SubmitUp(ctx, hostname); err == nil {
		t.Fatal("hostname conflict was accepted")
	} else {
		assertConflictLocations(t, err, "/workspace/main", "/workspace/feature")
	}
}

func TestEnvironmentReservationReportsComposeProjectConflictLocations(t *testing.T) {
	ctx := context.Background()
	store, err := state.Open(ctx, filepath.Join(t.TempDir(), "compose-conflicts.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	now := time.Now().UTC()
	if err := store.CreateInstallation(ctx, domain.Installation{ID: "installation", OwnerUID: 1, SchemaVersion: 1, Domain: "dev.test", LoopbackCIDR: netip.MustParsePrefix("127.80.0.0/16"), CreatedAt: now, UpdatedAt: now}); err != nil {
		t.Fatal(err)
	}
	first := state.IdentityReservation{InstallationID: "installation", ProjectID: "project-a", EnvironmentID: "environment-a", ProjectSlug: "alpha", EnvironmentName: "main", ProjectRoot: "/workspace/alpha", ManifestPath: "/workspace/alpha/codock.yaml", ManifestDigest: []byte("alpha"), ComposeProjectName: "shared", Hostnames: []string{"alpha.dev.test"}, CreatedAt: now}
	if _, _, err := store.ReserveIdentity(ctx, first); err != nil {
		t.Fatal(err)
	}
	second := state.IdentityReservation{InstallationID: "installation", ProjectID: "project-b", EnvironmentID: "environment-b", ProjectSlug: "beta", EnvironmentName: "main", ProjectRoot: "/workspace/beta", ManifestPath: "/workspace/beta/codock.yaml", ManifestDigest: []byte("beta"), ComposeProjectName: "shared", Hostnames: []string{"beta.dev.test"}, CreatedAt: now}
	if _, _, err := store.ReserveIdentity(ctx, second); err == nil {
		t.Fatal("Compose project conflict was accepted")
	} else {
		assertConflictLocations(t, err, "/workspace/alpha", "/workspace/beta")
	}
}

func conflictSubmission(request, operation, root, environment string, endpoints []string, createdAt time.Time) state.UpSubmission {
	return state.UpSubmission{InstallationID: "installation", ProjectID: domain.ID("project-" + request), EnvironmentID: domain.ID("environment-" + request), OperationID: domain.ID(operation), RequestID: domain.ID(request), ProjectRoot: root, ManifestPath: filepath.Join(root, "codock.yaml"), Project: "payments", Environment: environment, EndpointNames: endpoints, ManifestDigest: []byte(request), CreatedAt: createdAt}
}

func assertConflictLocations(t *testing.T, err error, existing, requested string) {
	t.Helper()
	var conflict *state.IdentityConflict
	if !errors.As(err, &conflict) {
		t.Fatalf("error = %T %v, want IdentityConflict", err, err)
	}
	if conflict.ExistingRoot != existing || conflict.RequestedRoot != requested {
		t.Fatalf("conflict locations = %q and %q", conflict.ExistingRoot, conflict.RequestedRoot)
	}
}
