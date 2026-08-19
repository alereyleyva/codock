//go:build e2e

package e2e_test

import (
	"context"
	"fmt"
	"net/netip"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strconv"
	"testing"
	"time"

	"github.com/alereyleyva/codock/internal/docker"
	"github.com/alereyleyva/codock/internal/domain"
	"github.com/alereyleyva/codock/internal/reconcile"
	"github.com/alereyleyva/codock/internal/state"
	"github.com/alereyleyva/codock/test/support"
)

func TestOwnedVolumeDeletionSafetyTwentyTrials(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()
	if err := support.RequireDocker(ctx); err != nil {
		t.Fatal(err)
	}
	dockerClient, err := docker.NewClient(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer dockerClient.Close()
	runID := strconv.FormatInt(time.Now().UnixNano(), 36)

	for trial := 1; trial <= 20; trial++ {
		t.Run(fmt.Sprintf("trial-%02d", trial), func(t *testing.T) {
			store := openVolumeSafetyStore(t, ctx)
			reconciler := reconcile.NewVolumeReconciler(store, dockerClient)
			prefix := fmt.Sprintf("codock-t098-%s-%02d", runID, trial)
			keys := map[string]string{
				"owned": prefix + "-owned", "ambiguous": prefix + "-ambiguous",
				"external": prefix + "-external", "replacement": prefix + "-replacement", "bind": prefix + "-bind",
			}
			now := time.Now().UTC()
			claims, err := store.PrecommitVolumeClaims(ctx, "environment-volume-safety", []state.VolumeDeclaration{
				{ComposeKey: keys["owned"], Class: domain.VolumeClassEnvironmentOwned},
				{ComposeKey: keys["ambiguous"], Class: domain.VolumeClassEnvironmentOwned},
				{ComposeKey: keys["external"], Class: domain.VolumeClassExternal},
				{ComposeKey: keys["replacement"], Class: domain.VolumeClassEnvironmentOwned},
				{ComposeKey: keys["bind"], Class: domain.VolumeClassBindMount},
			}, now)
			if err != nil {
				t.Fatal(err)
			}
			byKey := e2eClaimsByKey(claims)
			ownedLabels := e2eVolumeLabels(byKey[keys["owned"]], "installation-volume-safety", "environment-volume-safety", "volume-safety")
			createE2EVolume(t, ctx, keys["owned"], ownedLabels)
			createE2EVolume(t, ctx, keys["ambiguous"], map[string]string{
				docker.LabelInstallation: "installation-volume-safety", docker.LabelEnvironment: "environment-volume-safety",
				docker.LabelComposeProject: "volume-safety", docker.LabelComposeVolume: keys["ambiguous"],
			})
			createE2EVolume(t, ctx, keys["external"], nil)
			createE2EVolume(t, ctx, keys["replacement"], e2eVolumeLabels(byKey[keys["replacement"]], "installation-other", "environment-other", "other-project"))
			for _, name := range []string{keys["owned"], keys["ambiguous"], keys["external"], keys["replacement"]} {
				name := name
				t.Cleanup(func() {
					cleanupCtx, cleanupCancel := context.WithTimeout(context.Background(), 20*time.Second)
					defer cleanupCancel()
					_ = exec.CommandContext(cleanupCtx, "docker", "volume", "rm", "--force", name).Run()
				})
			}
			if _, err := store.ObserveVolumeClaim(ctx, byKey[keys["owned"]].ID, keys["owned"], true, now); err != nil {
				t.Fatal(err)
			}
			if _, err := store.ObserveVolumeClaim(ctx, byKey[keys["ambiguous"]].ID, keys["ambiguous"], false, now); err != nil {
				t.Fatal(err)
			}
			if _, err := store.ObserveVolumeClaim(ctx, byKey[keys["external"]].ID, keys["external"], false, now); err != nil {
				t.Fatal(err)
			}
			if _, err := store.ObserveVolumeClaim(ctx, byKey[keys["replacement"]].ID, keys["replacement"], true, now); err != nil {
				t.Fatal(err)
			}
			bindFile := filepath.Join(t.TempDir(), "data.txt")
			if err := os.WriteFile(bindFile, []byte("preserve-bind-data"), 0o600); err != nil {
				t.Fatal(err)
			}

			result, err := reconciler.DeleteVolumes(ctx, reconcile.VolumeDeletionRequest{
				InstallationID: "installation-volume-safety", EnvironmentID: "environment-volume-safety", ComposeProjectName: "volume-safety",
			})
			if err != nil {
				t.Fatal(err)
			}
			if !equalStrings(result.Deleted, []string{keys["owned"]}) {
				t.Fatalf("deleted = %v", result.Deleted)
			}
			wantPreserved := []string{keys["ambiguous"], keys["bind"], keys["external"], keys["replacement"]}
			sort.Strings(wantPreserved)
			if !equalStrings(result.Preserved, wantPreserved) {
				t.Fatalf("preserved = %v, want %v", result.Preserved, wantPreserved)
			}
			if _, err := dockerClient.InspectVolume(ctx, keys["owned"]); !docker.IsNotFound(err) {
				t.Fatalf("owned volume still exists: %v", err)
			}
			for _, name := range []string{keys["ambiguous"], keys["external"], keys["replacement"]} {
				if _, err := dockerClient.InspectVolume(ctx, name); err != nil {
					t.Fatalf("preserved volume %q: %v", name, err)
				}
				if err := dockerClient.RemoveVolume(ctx, name); err != nil {
					t.Fatal(err)
				}
			}
			contents, err := os.ReadFile(bindFile)
			if err != nil || string(contents) != "preserve-bind-data" {
				t.Fatalf("bind data = %q, %v", contents, err)
			}
		})
	}
}

func openVolumeSafetyStore(t *testing.T, ctx context.Context) *state.Store {
	t.Helper()
	store, err := state.Open(ctx, filepath.Join(t.TempDir(), "volume-safety.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	now := time.Now().UTC()
	installation := domain.Installation{ID: "installation-volume-safety", OwnerUID: os.Getuid(), SchemaVersion: 1, Domain: "dev.test", LoopbackCIDR: netip.MustParsePrefix("127.80.0.0/16"), CreatedAt: now, UpdatedAt: now}
	project := domain.Project{ID: "project-volume-safety", InstallationID: installation.ID, Slug: "volume-safety", RootPath: "/workspace/volume-safety", ManifestPath: "/workspace/volume-safety/codock.yaml", ManifestDigest: []byte("manifest"), CreatedAt: now, UpdatedAt: now}
	environment := domain.Environment{ID: "environment-volume-safety", ProjectID: project.ID, InstallationID: installation.ID, Name: "main", ProjectSlug: project.Slug, ComposeProjectName: project.Slug, DesiredState: domain.DesiredStateUp, DesiredGeneration: 1, LatestRequestedGeneration: 1, ObservedGeneration: 1, Status: domain.EnvironmentStatusReady, CreatedAt: now, UpdatedAt: now}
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

func createE2EVolume(t *testing.T, ctx context.Context, name string, labels map[string]string) {
	t.Helper()
	arguments := []string{"volume", "create"}
	keys := make([]string, 0, len(labels))
	for key := range labels {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	for _, key := range keys {
		arguments = append(arguments, "--label", key+"="+labels[key])
	}
	arguments = append(arguments, name)
	if output, err := exec.CommandContext(ctx, "docker", arguments...).CombinedOutput(); err != nil {
		t.Fatalf("create volume %q: %v: %s", name, err, output)
	}
}

func e2eClaimsByKey(claims []domain.VolumeClaim) map[string]domain.VolumeClaim {
	indexed := make(map[string]domain.VolumeClaim, len(claims))
	for _, claim := range claims {
		indexed[claim.ComposeKey] = claim
	}
	return indexed
}

func e2eVolumeLabels(claim domain.VolumeClaim, installationID, environmentID, project string) map[string]string {
	return map[string]string{
		docker.LabelInstallation: installationID, docker.LabelEnvironment: environmentID, docker.LabelVolumeToken: claim.OwnershipToken,
		docker.LabelComposeProject: project, docker.LabelComposeVolume: claim.ComposeKey,
	}
}

func equalStrings(left, right []string) bool {
	if len(left) != len(right) {
		return false
	}
	for index := range left {
		if left[index] != right[index] {
			return false
		}
	}
	return true
}
