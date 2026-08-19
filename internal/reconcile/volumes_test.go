package reconcile

import (
	"context"
	"errors"
	"net/netip"
	"path/filepath"
	"testing"
	"time"

	"github.com/alereyleyva/codock/internal/compose"
	"github.com/alereyleyva/codock/internal/docker"
	"github.com/alereyleyva/codock/internal/domain"
	"github.com/alereyleyva/codock/internal/state"
)

func TestDeleteVolumesRequiresDurableClaimAndCurrentExactOwnership(t *testing.T) {
	store := openVolumeReconcileStore(t)
	ctx := context.Background()
	now := time.Now().UTC().Add(-time.Hour)
	claims, err := store.PrecommitVolumeClaims(ctx, "environment-1", []state.VolumeDeclaration{
		{ComposeKey: "owned", Class: domain.VolumeClassEnvironmentOwned},
		{ComposeKey: "replacement", Class: domain.VolumeClassEnvironmentOwned},
		{ComposeKey: "ambiguous", Class: domain.VolumeClassAmbiguous},
		{ComposeKey: "external", Class: domain.VolumeClassExternal},
		{ComposeKey: "bind", Class: domain.VolumeClassBindMount},
	}, now)
	if err != nil {
		t.Fatal(err)
	}
	byKey := reconcileClaimsByKey(claims)
	for key, name := range map[string]string{"owned": "payments_owned", "replacement": "payments_replacement"} {
		if _, err := store.ObserveVolumeClaim(ctx, byKey[key].ID, name, true, now.Add(time.Minute)); err != nil {
			t.Fatal(err)
		}
	}
	runtime := &recordingVolumeRuntime{volumes: map[string]docker.Volume{
		"payments_owned":       {Name: "payments_owned", Labels: volumeLabels(byKey["owned"], "installation-1", "environment-1", "payments")},
		"payments_replacement": {Name: "payments_replacement", Labels: volumeLabels(byKey["replacement"], "installation-other", "environment-other", "payments-other")},
	}}

	result, err := NewVolumeReconciler(store, runtime).DeleteVolumes(ctx, VolumeDeletionRequest{
		InstallationID: "installation-1", EnvironmentID: "environment-1", ComposeProjectName: "payments",
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(runtime.removed) != 1 || runtime.removed[0] != "payments_owned" {
		t.Fatalf("removed = %v", runtime.removed)
	}
	if len(result.Deleted) != 1 || result.Deleted[0] != "owned" {
		t.Fatalf("deleted = %v", result.Deleted)
	}
	if len(result.Preserved) != 4 {
		t.Fatalf("preserved = %v", result.Preserved)
	}
	replacement, err := store.VolumeClaim(ctx, byKey["replacement"].ID)
	if err != nil {
		t.Fatal(err)
	}
	if replacement.Class != domain.VolumeClassAmbiguous || replacement.OwnershipToken != "" {
		t.Fatalf("replacement claim = %#v", replacement)
	}
}

func TestComposeVolumeDeclarationsClassifiesNamedAndExternalVolumes(t *testing.T) {
	model := &compose.Model{Data: map[string]any{"volumes": map[string]any{
		"database": map[string]any{"name": "payments_database"},
		"shared":   map[string]any{"external": true, "name": "payments_shared"},
		"cache":    map[string]any{},
	}}}

	declarations, names, err := composeVolumeDeclarations(model, "payments")
	if err != nil {
		t.Fatal(err)
	}
	classes := make(map[string]domain.VolumeClass, len(declarations))
	for _, declaration := range declarations {
		classes[declaration.ComposeKey] = declaration.Class
	}
	if classes["database"] != domain.VolumeClassEnvironmentOwned || classes["cache"] != domain.VolumeClassEnvironmentOwned || classes["shared"] != domain.VolumeClassExternal {
		t.Fatalf("classes = %v", classes)
	}
	if names["database"] != "payments_database" || names["shared"] != "payments_shared" || names["cache"] != "payments_cache" {
		t.Fatalf("names = %v", names)
	}
}

func TestDeleteVolumesPreservesDataWhenCurrentDockerStateCannotBeVerified(t *testing.T) {
	store := openVolumeReconcileStore(t)
	ctx := context.Background()
	now := time.Now().UTC().Add(-time.Hour)
	claims, err := store.PrecommitVolumeClaims(ctx, "environment-1", []state.VolumeDeclaration{{ComposeKey: "database", Class: domain.VolumeClassEnvironmentOwned}}, now)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.ObserveVolumeClaim(ctx, claims[0].ID, "payments_database", true, now); err != nil {
		t.Fatal(err)
	}
	runtime := &recordingVolumeRuntime{inspectErrors: map[string]error{"payments_database": errors.New("Docker unavailable")}}

	result, err := NewVolumeReconciler(store, runtime).DeleteVolumes(ctx, VolumeDeletionRequest{
		InstallationID: "installation-1", EnvironmentID: "environment-1", ComposeProjectName: "payments",
	})
	if err == nil {
		t.Fatal("DeleteVolumes() error = nil")
	}
	if len(runtime.removed) != 0 || len(result.Deleted) != 0 || len(result.Preserved) != 1 || result.Preserved[0] != "database" {
		t.Fatalf("result = %#v, removed = %v", result, runtime.removed)
	}
}

type recordingVolumeRuntime struct {
	volumes       map[string]docker.Volume
	inspectErrors map[string]error
	removed       []string
}

func (runtime *recordingVolumeRuntime) InspectVolume(_ context.Context, name string) (docker.Volume, error) {
	if err := runtime.inspectErrors[name]; err != nil {
		return docker.Volume{}, err
	}
	return runtime.volumes[name], nil
}

func (runtime *recordingVolumeRuntime) RemoveVolume(_ context.Context, name string) error {
	runtime.removed = append(runtime.removed, name)
	delete(runtime.volumes, name)
	return nil
}

func volumeLabels(claim domain.VolumeClaim, installationID, environmentID, project string) map[string]string {
	return map[string]string{
		docker.LabelInstallation:   installationID,
		docker.LabelEnvironment:    environmentID,
		docker.LabelVolumeToken:    claim.OwnershipToken,
		docker.LabelComposeProject: project,
		docker.LabelComposeVolume:  claim.ComposeKey,
	}
}

func reconcileClaimsByKey(claims []domain.VolumeClaim) map[string]domain.VolumeClaim {
	indexed := make(map[string]domain.VolumeClaim, len(claims))
	for _, claim := range claims {
		indexed[claim.ComposeKey] = claim
	}
	return indexed
}

func openVolumeReconcileStore(t *testing.T) *state.Store {
	t.Helper()
	ctx := context.Background()
	store, err := state.Open(ctx, filepath.Join(t.TempDir(), "state.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	now := time.Date(2026, 8, 19, 12, 0, 0, 0, time.UTC)
	installation := domain.Installation{ID: "installation-1", OwnerUID: 501, SchemaVersion: 1, Domain: "dev.test", LoopbackCIDR: netip.MustParsePrefix("127.80.0.0/16"), CreatedAt: now, UpdatedAt: now}
	project := domain.Project{ID: "project-1", InstallationID: installation.ID, Slug: "payments", RootPath: "/workspace/payments", ManifestPath: "/workspace/payments/codock.yaml", ManifestDigest: []byte("manifest"), CreatedAt: now, UpdatedAt: now}
	environment := domain.Environment{ID: "environment-1", ProjectID: project.ID, InstallationID: installation.ID, Name: "main", ProjectSlug: project.Slug, ComposeProjectName: "payments", DesiredState: domain.DesiredStateUp, DesiredGeneration: 1, LatestRequestedGeneration: 1, ObservedGeneration: 1, Status: domain.EnvironmentStatusReady, CreatedAt: now, UpdatedAt: now}
	if err := store.CreateInstallation(ctx, installation); err != nil {
		t.Fatal(err)
	}
	if err := store.CreateProject(ctx, project); err != nil {
		t.Fatal(err)
	}
	if err := store.CreateEnvironment(ctx, environment); err != nil {
		t.Fatal(err)
	}
	return store
}
