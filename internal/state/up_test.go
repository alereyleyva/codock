package state

import (
	"context"
	"database/sql"
	"fmt"
	"reflect"
	"testing"
	"time"

	"github.com/alereyleyva/codock/internal/domain"
)

func TestPersistAcceptedUpPersistsGenerationAtomically(t *testing.T) {
	store := openAcceptedUpStore(t)
	accepted := fixtureAcceptedUp(1)

	if err := store.PersistAcceptedUp(context.Background(), accepted); err != nil {
		t.Fatalf("persist accepted up: %v", err)
	}

	project, projectErr := store.Project(context.Background(), "project-1")
	service, serviceErr := store.Service(context.Background(), "service-1")
	endpoint, endpointErr := store.Endpoint(context.Background(), "endpoint-1")
	allocation, allocationErr := store.IPAllocation(context.Background(), "endpoint-1")
	artifact, artifactErr := store.GeneratedArtifact(context.Background(), "artifact-1")
	resource, resourceErr := store.ManagedResource(context.Background(), "resource-1")
	claim, claimErr := store.VolumeClaim(context.Background(), "volume-1")
	checks := []persistenceCheck{
		persistenceResult("project", accepted.Project, project, projectErr),
		persistenceResult("service", accepted.Services[0], service, serviceErr),
		persistenceResult("endpoint", accepted.Endpoints[0], endpoint, endpointErr),
		persistenceResult("allocation", accepted.Allocations[0], allocation, allocationErr),
		persistenceResult("artifact", accepted.Artifacts[0], artifact, artifactErr),
		persistenceResult("resource", accepted.Resources[0], resource, resourceErr),
		persistenceResult("volume claim", accepted.VolumeClaims[0], claim, claimErr),
	}
	for _, check := range checks {
		if check.err != nil {
			t.Errorf("load %s: %v", check.name, check.err)
			continue
		}
		if !reflect.DeepEqual(check.got, check.want) {
			t.Errorf("%s = %#v, want %#v", check.name, check.got, check.want)
		}
	}
}

func TestPersistAcceptedUpPreservesStableIdentities(t *testing.T) {
	store := openAcceptedUpStore(t)
	first := fixtureAcceptedUp(1)
	if err := store.PersistAcceptedUp(context.Background(), first); err != nil {
		t.Fatalf("persist first generation: %v", err)
	}
	setAcceptedGeneration(t, store, 2)

	second := fixtureAcceptedUp(2)
	second.Project.ID = "replacement-project"
	second.Services[0].ID = "replacement-service"
	second.Endpoints[0].ID = "replacement-endpoint"
	second.Endpoints[0].TargetPort = 6432
	second.Allocations[0].EndpointID = second.Endpoints[0].ID
	second.Artifacts[0].ID = "artifact-2"
	second.Resources[0].ID = "replacement-resource"
	second.Resources[0].Metadata = map[string]any{"name": "db", "generation": float64(2)}
	second.VolumeClaims[0].ID = "replacement-volume"
	second.VolumeClaims[0].DockerVolumeID = "project_data_observed"

	if err := store.PersistAcceptedUp(context.Background(), second); err != nil {
		t.Fatalf("persist second generation: %v", err)
	}
	retry := second
	retry.Artifacts = append([]domain.GeneratedArtifact(nil), second.Artifacts...)
	retry.Artifacts[0].ID = "replacement-artifact"
	if err := store.PersistAcceptedUp(context.Background(), retry); err != nil {
		t.Fatalf("retry second generation: %v", err)
	}

	project, err := store.Project(context.Background(), "project-1")
	if err != nil {
		t.Fatalf("load retained project: %v", err)
	}
	service, err := store.Service(context.Background(), "service-1")
	if err != nil {
		t.Fatalf("load retained service: %v", err)
	}
	endpoint, err := store.Endpoint(context.Background(), "endpoint-1")
	if err != nil {
		t.Fatalf("load retained endpoint: %v", err)
	}
	allocation, err := store.IPAllocation(context.Background(), "endpoint-1")
	if err != nil {
		t.Fatalf("load retained allocation: %v", err)
	}
	resource, err := store.ManagedResource(context.Background(), "resource-1")
	if err != nil {
		t.Fatalf("load retained resource: %v", err)
	}
	claim, err := store.VolumeClaim(context.Background(), "volume-1")
	if err != nil {
		t.Fatalf("load retained volume claim: %v", err)
	}

	if project.ID != first.Project.ID || project.CreatedAt != first.Project.CreatedAt || !reflect.DeepEqual(project.ManifestDigest, second.Project.ManifestDigest) {
		t.Errorf("project identity/update = %#v", project)
	}
	if service.ID != first.Services[0].ID || !reflect.DeepEqual(service.ConfigDigest, second.Services[0].ConfigDigest) {
		t.Errorf("service identity/update = %#v", service)
	}
	if endpoint.ID != first.Endpoints[0].ID || endpoint.CreatedAt != first.Endpoints[0].CreatedAt || endpoint.TargetPort != second.Endpoints[0].TargetPort {
		t.Errorf("endpoint identity/update = %#v", endpoint)
	}
	if !reflect.DeepEqual(allocation, first.Allocations[0]) {
		t.Errorf("allocation = %#v, want retained %#v", allocation, first.Allocations[0])
	}
	if resource.ID != first.Resources[0].ID || resource.CreatedAt != first.Resources[0].CreatedAt || resource.DesiredGeneration != 2 {
		t.Errorf("resource identity/update = %#v", resource)
	}
	if claim.ID != first.VolumeClaims[0].ID || claim.CreatedAt != first.VolumeClaims[0].CreatedAt || claim.DockerVolumeID != second.VolumeClaims[0].DockerVolumeID {
		t.Errorf("volume identity/update = %#v", claim)
	}
	if _, err := store.GeneratedArtifact(context.Background(), "artifact-2"); err != nil {
		t.Fatalf("load generation artifact: %v", err)
	}
	for table, replacementID := range map[string]domain.ID{
		"projects":            "replacement-project",
		"services":            "replacement-service",
		"endpoints":           "replacement-endpoint",
		"generated_artifacts": "replacement-artifact",
		"managed_resources":   "replacement-resource",
		"volume_claims":       "replacement-volume",
	} {
		var count int
		if err := store.queryRow(context.Background(), `SELECT count(*) FROM `+table+` WHERE id = ?`, replacementID).Scan(&count); err != nil {
			t.Fatalf("check replacement identity %s: %v", replacementID, err)
		}
		if count != 0 {
			t.Errorf("replacement identity %s was persisted", replacementID)
		}
	}
}

func TestPersistAcceptedUpMarksOmittedEndpointsRemoved(t *testing.T) {
	ctx := context.Background()
	store := openAcceptedUpStore(t)
	first := fixtureAcceptedUp(1)
	if err := store.PersistAcceptedUp(ctx, first); err != nil {
		t.Fatalf("persist first accepted up: %v", err)
	}
	setAcceptedGeneration(t, store, 2)
	second := fixtureAcceptedUp(2)
	second.Endpoints = nil
	second.Allocations = nil
	second.Artifacts[0].ID = "artifact-2"
	if err := store.PersistAcceptedUp(ctx, second); err != nil {
		t.Fatalf("persist accepted up without endpoint: %v", err)
	}

	endpoint, err := store.Endpoint(ctx, first.Endpoints[0].ID)
	if err != nil {
		t.Fatal(err)
	}
	if endpoint.Status != domain.EndpointStatusRemoved || endpoint.UpstreamHostIP != nil {
		t.Fatalf("omitted endpoint = %+v", endpoint)
	}
	snapshots, err := store.DesiredUpEndpoints(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if got := snapshots[first.EnvironmentID]; len(got) != 0 {
		t.Fatalf("hydrated omitted endpoints = %+v", got)
	}
	if _, err := store.IPAllocation(ctx, first.Endpoints[0].ID); err != nil {
		t.Fatalf("retained omitted endpoint allocation: %v", err)
	}
}

func TestPersistAcceptedUpRejectsGenerationMismatchWithoutWrites(t *testing.T) {
	tests := []struct {
		name    string
		prepare func(*testing.T, *Store)
		mutate  func(*AcceptedUp)
	}{
		{name: "non-positive generation", mutate: func(accepted *AcceptedUp) { accepted.Generation = 0 }},
		{name: "stale environment generation", prepare: func(t *testing.T, store *Store) { setAcceptedGeneration(t, store, 2) }, mutate: func(*AcceptedUp) {}},
		{name: "artifact generation", mutate: func(accepted *AcceptedUp) { accepted.Artifacts[0].Generation = 2 }},
		{name: "resource generation", mutate: func(accepted *AcceptedUp) { accepted.Resources[0].DesiredGeneration = 2 }},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			store := openAcceptedUpStore(t)
			if test.prepare != nil {
				test.prepare(t, store)
			}
			accepted := fixtureAcceptedUp(1)
			test.mutate(&accepted)

			if err := store.PersistAcceptedUp(context.Background(), accepted); err == nil {
				t.Fatal("generation mismatch was accepted")
			}
			assertAcceptedUpTablesEmpty(t, store)
			project, err := store.Project(context.Background(), "project-1")
			if err != nil {
				t.Fatalf("load project: %v", err)
			}
			if !reflect.DeepEqual(project.ManifestDigest, fixtureProject().ManifestDigest) {
				t.Errorf("manifest digest changed to %q", project.ManifestDigest)
			}
		})
	}
}

func TestPersistAcceptedUpRollsBackLateConstraintFailure(t *testing.T) {
	store := openAcceptedUpStore(t)
	ctx := context.Background()
	if err := store.Transaction(ctx, func(tx *Store) error {
		for _, create := range []func() error{
			func() error { return tx.CreateProject(ctx, fixtureOtherProject()) },
			func() error { return tx.CreateEnvironment(ctx, fixtureOtherEnvironment()) },
			func() error { return tx.CreateService(ctx, fixtureOtherService()) },
			func() error { return tx.CreateEndpoint(ctx, fixtureOtherEndpoint()) },
		} {
			if err := create(); err != nil {
				return err
			}
		}
		return nil
	}); err != nil {
		t.Fatalf("seed hostname conflict: %v", err)
	}
	accepted := fixtureAcceptedUp(1)
	accepted.Endpoints[0].Hostname = fixtureOtherEndpoint().Hostname

	if err := store.PersistAcceptedUp(ctx, accepted); err == nil {
		t.Fatal("hostname conflict was accepted")
	}
	assertAcceptedUpTablesEmpty(t, store)
	project, err := store.Project(ctx, "project-1")
	if err != nil {
		t.Fatalf("load project: %v", err)
	}
	if !reflect.DeepEqual(project.ManifestDigest, fixtureProject().ManifestDigest) {
		t.Errorf("manifest digest changed to %q", project.ManifestDigest)
	}
}

func TestPersistAcceptedUpRejectsCredentialBearingFields(t *testing.T) {
	tests := []struct {
		name   string
		mutate func(*AcceptedUp)
	}{
		{
			name: "metadata key",
			mutate: func(accepted *AcceptedUp) {
				accepted.Resources[0].Metadata = map[string]any{"database": map[string]string{"password": "credential-canary"}}
			},
		},
		{
			name: "metadata URL",
			mutate: func(accepted *AcceptedUp) {
				accepted.Resources[0].Metadata = map[string]any{"source": "postgres://alice:credential-canary@localhost/db"}
			},
		},
		{
			name: "endpoint message",
			mutate: func(accepted *AcceptedUp) {
				accepted.Endpoints[0].ReasonMessage = "database password=credential-canary"
			},
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			store := openAcceptedUpStore(t)
			accepted := fixtureAcceptedUp(1)
			test.mutate(&accepted)

			if err := store.PersistAcceptedUp(context.Background(), accepted); err == nil {
				t.Fatal("credential-bearing state was accepted")
			}
			assertAcceptedUpTablesEmpty(t, store)
		})
	}
}

func openAcceptedUpStore(t *testing.T) *Store {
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
		return tx.CreateEnvironment(ctx, fixtureEnvironment())
	}); err != nil {
		t.Fatalf("seed accepted-up store: %v", err)
	}
	return store
}

func fixtureAcceptedUp(generation int64) AcceptedUp {
	now := fixtureTime().Add(time.Duration(generation) * time.Minute)
	project := fixtureProject()
	project.ManifestDigest = []byte(fmt.Sprintf("manifest-%d", generation))
	project.UpdatedAt = now
	service := fixtureService()
	service.ConfigDigest = []byte(fmt.Sprintf("config-%d", generation))
	service.ObservedAt = now
	endpoint := fixtureEndpoint()
	endpoint.UpdatedAt = now
	allocation := fixtureAllocation()
	artifact := fixtureArtifact()
	artifact.Generation = generation
	artifact.ContentDigest = []byte(fmt.Sprintf("override-%d", generation))
	artifact.CreatedAt = now
	resource := fixtureManagedResource()
	resource.DesiredGeneration = generation
	resource.LastObservedAt = now
	claim := fixtureVolumeClaim()
	claim.LastObservedAt = now
	return AcceptedUp{
		EnvironmentID: "environment-1",
		Generation:    generation,
		Project:       project,
		Services:      []domain.Service{service},
		Endpoints:     []domain.Endpoint{endpoint},
		Allocations:   []domain.IPAllocation{allocation},
		Artifacts:     []domain.GeneratedArtifact{artifact},
		Resources:     []domain.ManagedResource{resource},
		VolumeClaims:  []domain.VolumeClaim{claim},
	}
}

func setAcceptedGeneration(t *testing.T, store *Store, generation int64) {
	t.Helper()
	updatedAt := fixtureTime().Add(time.Duration(generation) * time.Minute)
	if err := store.exec(context.Background(), `UPDATE environments SET desired_state = 'up', desired_generation = ?, latest_requested_generation = ?, status = 'starting', updated_at = ? WHERE id = 'environment-1'`, generation, generation, encodeTime(updatedAt)); err != nil {
		t.Fatalf("set accepted generation: %v", err)
	}
}

func assertAcceptedUpTablesEmpty(t *testing.T, store *Store) {
	t.Helper()
	for _, table := range []string{"services", "endpoints", "ip_allocations", "generated_artifacts", "managed_resources", "volume_claims"} {
		var count int
		query := `SELECT count(*) FROM ` + table + ` WHERE environment_id = ?`
		if table == "ip_allocations" {
			query = `SELECT count(*) FROM ip_allocations JOIN endpoints ON endpoints.id = ip_allocations.endpoint_id WHERE endpoints.environment_id = ?`
		}
		if err := store.queryRow(context.Background(), query, "environment-1").Scan(&count); err != nil && err != sql.ErrNoRows {
			t.Fatalf("count %s: %v", table, err)
		}
		if count != 0 {
			t.Errorf("%s rows = %d, want 0", table, count)
		}
	}
}
