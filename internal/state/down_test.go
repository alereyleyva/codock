package state

import (
	"context"
	"database/sql"
	"errors"
	"net/netip"
	"testing"
	"time"

	"github.com/alereyleyva/codock/internal/domain"
)

func TestDownRetainsEndpointsAndAllocationsUntilForget(t *testing.T) {
	store := downFixtureStore(t)
	ctx := context.Background()
	now := fixtureTime().Add(time.Hour)
	accepted, err := store.SubmitDown(ctx, DownSubmission{
		OperationID: "operation-down", RequestID: "request-down", ProjectRoot: "/workspace/project",
		Environment: "main", CreatedAt: now,
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, _, _, err := store.StartOrResumeDownOperation(ctx, accepted.Operation.ID, now); err != nil {
		t.Fatal(err)
	}
	if err := store.FinishDownOperation(ctx, accepted.Operation.ID, now); err != nil {
		t.Fatal(err)
	}

	environment, err := store.Environment(ctx, "environment-1")
	if err != nil || environment.Status != domain.EnvironmentStatusStopped || environment.DesiredState != domain.DesiredStateDown {
		t.Fatalf("environment = %#v, %v", environment, err)
	}
	endpoint, err := store.Endpoint(ctx, "endpoint-1")
	if err != nil || endpoint.Status != domain.EndpointStatusRemoved || endpoint.UpstreamHostIP != nil {
		t.Fatalf("endpoint = %#v, %v", endpoint, err)
	}
	allocation, err := store.IPAllocation(ctx, endpoint.ID)
	if err != nil || allocation.ReleasedAt != nil {
		t.Fatalf("allocation = %#v, %v", allocation, err)
	}
}

func TestForgetReleasesIdentityCreatesTombstoneAndIsIdempotent(t *testing.T) {
	store := downFixtureStore(t)
	ctx := context.Background()
	now := fixtureTime().Add(time.Hour)
	accepted, err := store.SubmitDown(ctx, DownSubmission{
		OperationID: "operation-forget-new", RequestID: "request-forget-new", Project: "project",
		Environment: "main", Forget: true, CreatedAt: now,
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, _, _, err := store.StartOrResumeDownOperation(ctx, accepted.Operation.ID, now); err != nil {
		t.Fatal(err)
	}
	tombstone, err := store.FinishForgetOperation(ctx, ForgetCompletion{
		OperationID: accepted.Operation.ID, TombstoneID: "tombstone-new", OwnershipDigest: []byte("verified"),
		FinishedAt: now, RetainUntil: now.Add(30 * 24 * time.Hour),
	})
	if err != nil {
		t.Fatal(err)
	}
	if tombstone.ProjectSlug != "project" || tombstone.EnvironmentName != "main" {
		t.Fatalf("tombstone = %#v", tombstone)
	}
	if _, err := store.Environment(ctx, "environment-1"); !errors.Is(err, sql.ErrNoRows) {
		t.Fatalf("forgotten environment error = %v", err)
	}
	if _, err := store.IPAllocation(ctx, "endpoint-1"); !errors.Is(err, sql.ErrNoRows) {
		t.Fatalf("released allocation error = %v", err)
	}

	repeated, err := store.SubmitDown(ctx, DownSubmission{
		OperationID: "unused-operation", RequestID: "request-repeat", Project: "project", Environment: "main", Forget: true, CreatedAt: now.Add(time.Minute),
	})
	if err != nil {
		t.Fatal(err)
	}
	if repeated.Created || repeated.Operation.ID != accepted.Operation.ID {
		t.Fatalf("repeated submission = %#v", repeated)
	}
	_, err = store.SubmitDown(ctx, DownSubmission{
		OperationID: "expired-operation", RequestID: "request-expired", Project: "project", Environment: "main", Forget: true, CreatedAt: now.Add(31 * 24 * time.Hour),
	})
	if !errors.Is(err, ErrEnvironmentNotTracked) {
		t.Fatalf("expired tombstone submission error = %v", err)
	}
	if _, err := store.EnvironmentTombstone(ctx, tombstone.ID); !errors.Is(err, sql.ErrNoRows) {
		t.Fatalf("expired tombstone error = %v", err)
	}
}

func downFixtureStore(t *testing.T) *Store {
	t.Helper()
	store := openTestStore(t)
	ctx := context.Background()
	if err := store.Transaction(ctx, func(tx *Store) error {
		if err := tx.CreateInstallation(ctx, fixtureInstallation()); err != nil {
			return err
		}
		if err := tx.CreateProject(ctx, fixtureProject()); err != nil {
			return err
		}
		if err := tx.CreateEnvironment(ctx, fixtureEnvironment()); err != nil {
			return err
		}
		if err := tx.CreateService(ctx, fixtureService()); err != nil {
			return err
		}
		endpoint := fixtureEndpoint()
		upstream := netip.MustParseAddr("127.0.0.1")
		endpoint.UpstreamHostIP = &upstream
		endpoint.UpstreamHostPort = 49152
		if err := tx.CreateEndpoint(ctx, endpoint); err != nil {
			return err
		}
		return tx.CreateIPAllocation(ctx, fixtureAllocation())
	}); err != nil {
		t.Fatal(err)
	}
	return store
}
