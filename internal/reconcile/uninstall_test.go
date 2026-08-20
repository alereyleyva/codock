package reconcile

import (
	"context"
	"crypto/sha256"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"testing"
	"time"

	"github.com/alereyleyva/codock/internal/domain"
)

func TestUninstallPreservesProjectDataAndContinuesAfterGeneratedConflict(t *testing.T) {
	root := t.TempDir()
	runtimeRoot := filepath.Join(root, "runtime")
	generatedRoot := filepath.Join(root, "state", "generated")
	if err := os.MkdirAll(runtimeRoot, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(generatedRoot, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(runtimeRoot, "daemon.sock"), []byte("runtime"), 0o600); err != nil {
		t.Fatal(err)
	}
	ownedPath := filepath.Join(generatedRoot, "owned.yaml")
	modifiedPath := filepath.Join(generatedRoot, "modified.yaml")
	owned := []byte("owned")
	if err := os.WriteFile(ownedPath, owned, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(modifiedPath, []byte("modified"), 0o600); err != nil {
		t.Fatal(err)
	}
	ownedDigest := sha256.Sum256(owned)
	expectedDigest := sha256.Sum256([]byte("expected"))
	artifacts := []domain.GeneratedArtifact{
		{ID: "owned", EnvironmentID: "environment", Kind: domain.GeneratedArtifactKindComposeOverride, Path: ownedPath, ContentDigest: ownedDigest[:], Generation: 1, CreatedAt: time.Now()},
		{ID: "modified", EnvironmentID: "environment", Kind: domain.GeneratedArtifactKindComposeOverride, Path: modifiedPath, ContentDigest: expectedDigest[:], Generation: 1, CreatedAt: time.Now()},
	}
	var calls []string
	reconciler, err := NewUninstallReconciler(UninstallOptions{
		Runtime: uninstallRuntimeStub{uninstall: func(context.Context) (HelperUninstallResult, error) {
			calls = append(calls, "runtime")
			if _, err := os.Stat(runtimeRoot); err != nil {
				t.Fatalf("runtime was removed in daemon: %v", err)
			}
			return HelperUninstallResult{Removed: []string{"hosts block"}}, nil
		}},
		GeneratedRoot: generatedRoot,
		Artifacts:     uninstallArtifactSourceStub{artifacts: artifacts},
		ProjectData:   uninstallProjectDataStub{preserved: []string{"project source", "project_data volume"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	result, err := reconciler.Uninstall(context.Background(), "operation")
	if err != nil {
		t.Fatal(err)
	}
	if result.Status != UninstallStatusResidual || len(result.ResidualActions) != 1 || !reflect.DeepEqual(result.PreservedProjectData, []string{"project source", "project_data volume"}) {
		t.Fatalf("result = %#v", result)
	}
	if !reflect.DeepEqual(calls, []string{"runtime"}) {
		t.Fatalf("calls = %v", calls)
	}
	if _, err := os.Stat(ownedPath); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("owned artifact remains: %v", err)
	}
	if contents, err := os.ReadFile(modifiedPath); err != nil || string(contents) != "modified" {
		t.Fatalf("modified artifact = %q, %v", contents, err)
	}
	if _, err := os.Stat(runtimeRoot); err != nil {
		t.Fatalf("runtime root was removed before response: %v", err)
	}
}

func TestUninstallCanResumeAfterInterruption(t *testing.T) {
	root := t.TempDir()
	runtimeRoot := filepath.Join(root, "runtime")
	generatedRoot := filepath.Join(root, "state", "generated")
	if err := os.MkdirAll(runtimeRoot, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(generatedRoot, 0o700); err != nil {
		t.Fatal(err)
	}
	runtimeCalls := 0
	reconciler, err := NewUninstallReconciler(UninstallOptions{
		Runtime: uninstallRuntimeStub{uninstall: func(ctx context.Context) (HelperUninstallResult, error) {
			runtimeCalls++
			if runtimeCalls == 1 {
				return HelperUninstallResult{}, context.Canceled
			}
			return HelperUninstallResult{}, nil
		}},
		GeneratedRoot: generatedRoot, Artifacts: uninstallArtifactSourceStub{},
		ProjectData: uninstallProjectDataStub{preserved: []string{"project data"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := reconciler.Uninstall(context.Background(), "operation"); !errors.Is(err, context.Canceled) {
		t.Fatalf("first uninstall error = %v", err)
	}
	result, err := reconciler.Uninstall(context.Background(), "operation")
	if err != nil || result.Status != UninstallStatusRemoved || runtimeCalls != 2 {
		t.Fatalf("resumed result = %#v, error = %v, calls = %d", result, err, runtimeCalls)
	}
}

func TestUninstallUsesLatestGeneratedArtifactReceiptPerPath(t *testing.T) {
	generatedRoot := t.TempDir()
	artifactPath := filepath.Join(generatedRoot, "compose.yaml")
	latestContents := []byte("latest")
	if err := os.WriteFile(artifactPath, latestContents, 0o600); err != nil {
		t.Fatal(err)
	}
	oldDigest := sha256.Sum256([]byte("old"))
	latestDigest := sha256.Sum256(latestContents)
	result := runArtifactUninstall(t, generatedRoot, []domain.GeneratedArtifact{
		generatedArtifact("old", "environment", artifactPath, oldDigest[:], 1),
		generatedArtifact("latest", "environment", artifactPath, latestDigest[:], 2),
	})
	if result.Status != UninstallStatusRemoved || len(result.ResidualActions) != 0 || !reflect.DeepEqual(result.Removed, []string{artifactPath}) {
		t.Fatalf("result = %#v", result)
	}
	if _, err := os.Lstat(artifactPath); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("latest artifact remains: %v", err)
	}
}

func TestUninstallFailsClosedForConflictingLatestGeneratedArtifactReceipts(t *testing.T) {
	tests := []struct {
		name   string
		second func(string, []byte) domain.GeneratedArtifact
	}{
		{
			name: "digest",
			second: func(path string, _ []byte) domain.GeneratedArtifact {
				digest := sha256.Sum256([]byte("different"))
				return generatedArtifact("second", "environment", path, digest[:], 2)
			},
		},
		{
			name: "ownership identity",
			second: func(path string, digest []byte) domain.GeneratedArtifact {
				return generatedArtifact("second", "other-environment", path, digest, 2)
			},
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			generatedRoot := t.TempDir()
			artifactPath := filepath.Join(generatedRoot, "compose.yaml")
			contents := []byte("latest")
			if err := os.WriteFile(artifactPath, contents, 0o600); err != nil {
				t.Fatal(err)
			}
			digest := sha256.Sum256(contents)
			result := runArtifactUninstall(t, generatedRoot, []domain.GeneratedArtifact{
				generatedArtifact("first", "environment", artifactPath, digest[:], 2),
				test.second(artifactPath, digest[:]),
			})
			if result.Status != UninstallStatusResidual || len(result.ResidualActions) != 1 || result.ResidualActions[0].Resource != artifactPath {
				t.Fatalf("result = %#v", result)
			}
			if contents, err := os.ReadFile(artifactPath); err != nil || string(contents) != "latest" {
				t.Fatalf("ambiguous artifact = %q, %v", contents, err)
			}
		})
	}
}

func TestUninstallReportsAbsentDuplicateGeneratedArtifactPathOnce(t *testing.T) {
	generatedRoot := t.TempDir()
	artifactPath := filepath.Join(generatedRoot, "absent.yaml")
	digest := sha256.Sum256([]byte("contents"))
	result := runArtifactUninstall(t, generatedRoot, []domain.GeneratedArtifact{
		generatedArtifact("old", "environment", artifactPath, digest[:], 1),
		generatedArtifact("latest", "environment", artifactPath, digest[:], 2),
	})
	if result.Status != UninstallStatusRemoved || len(result.ResidualActions) != 0 || !reflect.DeepEqual(result.Removed, []string{artifactPath}) {
		t.Fatalf("result = %#v", result)
	}
}

func TestUninstallPreservesModifiedLatestGeneratedArtifact(t *testing.T) {
	generatedRoot := t.TempDir()
	artifactPath := filepath.Join(generatedRoot, "compose.yaml")
	if err := os.WriteFile(artifactPath, []byte("modified"), 0o600); err != nil {
		t.Fatal(err)
	}
	oldDigest := sha256.Sum256([]byte("old"))
	latestDigest := sha256.Sum256([]byte("latest"))
	result := runArtifactUninstall(t, generatedRoot, []domain.GeneratedArtifact{
		generatedArtifact("old", "environment", artifactPath, oldDigest[:], 1),
		generatedArtifact("latest", "environment", artifactPath, latestDigest[:], 2),
	})
	if result.Status != UninstallStatusResidual || len(result.ResidualActions) != 1 {
		t.Fatalf("result = %#v", result)
	}
	if contents, err := os.ReadFile(artifactPath); err != nil || string(contents) != "modified" {
		t.Fatalf("modified artifact = %q, %v", contents, err)
	}
}

func runArtifactUninstall(t *testing.T, generatedRoot string, artifacts []domain.GeneratedArtifact) UninstallResult {
	t.Helper()
	reconciler, err := NewUninstallReconciler(UninstallOptions{
		Runtime:       uninstallRuntimeStub{uninstall: func(context.Context) (HelperUninstallResult, error) { return HelperUninstallResult{}, nil }},
		GeneratedRoot: generatedRoot,
		Artifacts:     uninstallArtifactSourceStub{artifacts: artifacts},
		ProjectData:   uninstallProjectDataStub{},
	})
	if err != nil {
		t.Fatal(err)
	}
	result, err := reconciler.Uninstall(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	return result
}

func generatedArtifact(id, environmentID, path string, digest []byte, generation int64) domain.GeneratedArtifact {
	return domain.GeneratedArtifact{
		ID: domain.ID(id), EnvironmentID: domain.ID(environmentID), Kind: domain.GeneratedArtifactKindComposeOverride,
		Path: path, ContentDigest: digest, Generation: generation, CreatedAt: time.Now(),
	}
}

type uninstallRuntimeStub struct {
	uninstall func(context.Context) (HelperUninstallResult, error)
}

func (stub uninstallRuntimeStub) QuiesceAndUninstall(ctx context.Context) (HelperUninstallResult, error) {
	return stub.uninstall(ctx)
}

type uninstallArtifactSourceStub struct{ artifacts []domain.GeneratedArtifact }

func (stub uninstallArtifactSourceStub) GeneratedArtifacts(context.Context) ([]domain.GeneratedArtifact, error) {
	return stub.artifacts, nil
}

type uninstallProjectDataStub struct{ preserved []string }

func (stub uninstallProjectDataStub) PreservedProjectData(context.Context) ([]string, error) {
	return stub.preserved, nil
}
