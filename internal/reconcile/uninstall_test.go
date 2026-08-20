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
