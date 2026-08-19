//go:build e2e

package e2e_test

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

func TestCrashAfterEveryExternalPhaseObservesBeforeRetry(t *testing.T) {
	phases := []struct {
		name        string
		destructive bool
	}{
		{"up_generated_override", false},
		{"up_compose", false},
		{"up_docker_observation", false},
		{"up_gateway_route", false},
		{"up_tcp_listener", false},
		{"up_hosts_reconciliation", false},
		{"up_final_state", false},
		{"down_endpoint_withdrawal", false},
		{"down_compose_remove", true},
		{"down_docker_observation", false},
		{"down_gateway_route_remove", true},
		{"down_tcp_listener_remove", true},
		{"down_hosts_reconciliation", false},
		{"down_final_state", false},
	}
	for _, phase := range phases {
		t.Run(phase.name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "state.db")
			store := openInterruptedStore(t, path)
			now := time.Now().UTC()
			if err := store.BeginExternalPhase(context.Background(), "operation", phase.name, phase.destructive, now); err != nil {
				t.Fatal(err)
			}
			if err := store.Close(); err != nil {
				t.Fatal(err)
			}
			reopened, err := state.Open(context.Background(), path)
			if err != nil {
				t.Fatal(err)
			}
			defer reopened.Close()
			if err := reopened.BeginExternalPhase(context.Background(), "operation", phase.name, phase.destructive, now.Add(time.Second)); !errors.Is(err, state.ErrCheckpointObservationRequired) {
				t.Fatalf("unobserved retry error = %v", err)
			}
			if phase.destructive {
				if err := reopened.ObserveOperationExternalPhases(context.Background(), "operation", []byte("current-owned-resource"), now.Add(2*time.Second)); err != nil {
					t.Fatal(err)
				}
				if err := reopened.BeginExternalPhase(context.Background(), "operation", phase.name, false, now.Add(3*time.Second)); !errors.Is(err, state.ErrOwnershipVerificationRequired) {
					t.Fatalf("destructive retry without ownership error = %v", err)
				}
			} else if err := reopened.ObserveOperationExternalPhases(context.Background(), "operation", []byte("current-external-state"), now.Add(2*time.Second)); err != nil {
				t.Fatal(err)
			}
			if err := reopened.BeginExternalPhase(context.Background(), "operation", phase.name, phase.destructive, now.Add(4*time.Second)); err != nil {
				t.Fatal(err)
			}
			if err := reopened.CompleteExternalPhase(context.Background(), "operation", phase.name, []byte("converged-external-state"), now.Add(5*time.Second)); err != nil {
				t.Fatal(err)
			}
		})
	}
}

func openInterruptedStore(t *testing.T, path string) *state.Store {
	t.Helper()
	store, err := state.Open(context.Background(), path)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC()
	if err := store.CreateInstallation(context.Background(), domain.Installation{ID: "installation", OwnerUID: 1, SchemaVersion: 1, Domain: "dev.test", LoopbackCIDR: netip.MustParsePrefix("127.80.0.0/16"), CreatedAt: now, UpdatedAt: now}); err != nil {
		t.Fatal(err)
	}
	if err := store.CreateProject(context.Background(), domain.Project{ID: "project", InstallationID: "installation", Slug: "project", RootPath: "/workspace/project", ManifestPath: "/workspace/project/codock.yaml", ManifestDigest: []byte("manifest"), CreatedAt: now, UpdatedAt: now}); err != nil {
		t.Fatal(err)
	}
	if err := store.CreateEnvironment(context.Background(), domain.Environment{ID: "environment", ProjectID: "project", InstallationID: "installation", Name: "main", ProjectSlug: "project", ComposeProjectName: "project", DesiredState: domain.DesiredStateUp, DesiredGeneration: 1, LatestRequestedGeneration: 1, ObservedGeneration: 1, Status: domain.EnvironmentStatusReady, CreatedAt: now, UpdatedAt: now}); err != nil {
		t.Fatal(err)
	}
	if err := store.CreateOperation(context.Background(), domain.Operation{ID: "operation", RequestID: "request", EnvironmentID: "environment", Action: domain.OperationActionReconcile, RequestFingerprint: []byte("recovery"), Status: domain.OperationStatusRunning, Phase: "observing", AttemptCount: 1, CreatedAt: now, StartedAt: &now}); err != nil {
		t.Fatal(err)
	}
	return store
}
