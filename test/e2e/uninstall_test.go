//go:build e2e

package e2e_test

import (
	"context"
	"crypto/sha256"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/alereyleyva/codock/internal/daemon"
	"github.com/alereyleyva/codock/internal/domain"
	"github.com/alereyleyva/codock/internal/reconcile"
	"github.com/alereyleyva/codock/test/support"
)

func TestRepeatedSetupConvergesThroughInjectedHostOperations(t *testing.T) {
	root := t.TempDir()
	steps := []*filesystemSetupStep{
		{name: "private_paths", path: filepath.Join(root, "state")},
		{name: "host_helper", path: filepath.Join(root, "helper.receipt"), privileged: true},
		{name: "user_service", path: filepath.Join(root, "service.plist")},
		{name: "shared_resources", path: filepath.Join(root, "shared.receipt")},
	}
	reconciler, err := reconcile.NewSetupReconciler(reconcile.SetupOptions{
		Capabilities: e2eSetupCapabilities{}, Paths: steps[0], Helper: steps[1], Service: steps[2], Shared: steps[3],
	})
	if err != nil {
		t.Fatal(err)
	}
	first, err := reconciler.Setup(context.Background())
	if err != nil || first.Status != reconcile.SetupStatusReady {
		t.Fatalf("first setup = %#v, %v", first, err)
	}
	second, err := reconciler.Setup(context.Background())
	if err != nil || second.Status != reconcile.SetupStatusReady {
		t.Fatalf("repeated setup = %#v, %v", second, err)
	}
	for index, change := range second.Changes {
		if change.Status != reconcile.SetupChangeUnchanged || steps[index].applyCalls != 2 {
			t.Fatalf("repeated change %d = %#v, calls = %d", index, change, steps[index].applyCalls)
		}
	}
}

func TestInterruptedUninstallPreservesModifiedArtifactsAndProjectData(t *testing.T) {
	root := t.TempDir()
	runtimeRoot := filepath.Join(root, "runtime")
	generatedRoot := filepath.Join(root, "state", "generated")
	if err := os.MkdirAll(runtimeRoot, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(generatedRoot, 0o700); err != nil {
		t.Fatal(err)
	}
	ownedPath := filepath.Join(generatedRoot, "owned.yaml")
	modifiedPath := filepath.Join(generatedRoot, "modified.yaml")
	modifiedHostPath := filepath.Join(root, "host", "helper.service")
	projectDataPath := filepath.Join(root, "project-data", "value")
	if err := os.MkdirAll(filepath.Dir(projectDataPath), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Dir(modifiedHostPath), 0o700); err != nil {
		t.Fatal(err)
	}
	ownedContents := []byte("owned artifact")
	if err := os.WriteFile(ownedPath, ownedContents, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(modifiedPath, []byte("user modification"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(modifiedHostPath, []byte("modified host service"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(projectDataPath, []byte("preserved project data"), 0o600); err != nil {
		t.Fatal(err)
	}
	ownedDigest := sha256.Sum256(ownedContents)
	expectedModifiedDigest := sha256.Sum256([]byte("original generated artifact"))
	artifacts := []domain.GeneratedArtifact{
		{ID: "owned", EnvironmentID: "environment", Kind: domain.GeneratedArtifactKindComposeOverride, Path: ownedPath, ContentDigest: ownedDigest[:], Generation: 1, CreatedAt: time.Now()},
		{ID: "modified", EnvironmentID: "environment", Kind: domain.GeneratedArtifactKindComposeOverride, Path: modifiedPath, ContentDigest: expectedModifiedDigest[:], Generation: 1, CreatedAt: time.Now()},
	}
	helperCalls := 0
	reconciler, err := reconcile.NewUninstallReconciler(reconcile.UninstallOptions{
		Service: e2eServiceUninstaller{}, RuntimeRoot: runtimeRoot, GeneratedRoot: generatedRoot,
		Artifacts: e2eArtifactSource{artifacts: artifacts},
		Helper: e2eHelperUninstaller{uninstall: func(context.Context) (reconcile.HelperUninstallResult, error) {
			helperCalls++
			if helperCalls == 1 {
				return reconcile.HelperUninstallResult{}, context.Canceled
			}
			return reconcile.HelperUninstallResult{
				Removed: []string{"verified host changes"},
				ResidualActions: []reconcile.ResidualAction{{
					Resource: modifiedHostPath, Message: "The receipt-verified host artifact was modified.",
					Remediation: "Review the artifact and remove it manually if it still belongs to Codock.",
				}},
			}, nil
		}},
		ProjectData: e2eProjectDataSource{paths: []string{projectDataPath}},
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := reconciler.Uninstall(context.Background()); !errors.Is(err, context.Canceled) {
		t.Fatalf("interrupted uninstall error = %v", err)
	}
	result, err := reconciler.Uninstall(context.Background())
	if err != nil || result.Status != reconcile.UninstallStatusResidual || len(result.ResidualActions) != 2 {
		t.Fatalf("resumed uninstall = %#v, %v", result, err)
	}
	if _, err := os.Stat(ownedPath); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("verified generated artifact remains: %v", err)
	}
	if contents, err := os.ReadFile(modifiedPath); err != nil || string(contents) != "user modification" {
		t.Fatalf("modified artifact = %q, %v", contents, err)
	}
	if contents, err := os.ReadFile(modifiedHostPath); err != nil || string(contents) != "modified host service" {
		t.Fatalf("modified host artifact = %q, %v", contents, err)
	}
	if contents, err := os.ReadFile(projectDataPath); err != nil || string(contents) != "preserved project data" {
		t.Fatalf("project data = %q, %v", contents, err)
	}
	if len(result.PreservedProjectData) != 1 || result.PreservedProjectData[0] != projectDataPath {
		t.Fatalf("preserved project data report = %v", result.PreservedProjectData)
	}
}

func TestOrdinaryComposeWithRecordedProjectNamePreservesCodockData(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Minute)
	defer cancel()
	if err := support.RequireDocker(ctx); err != nil {
		t.Fatal(err)
	}
	if output, err := exec.CommandContext(ctx, "docker", "image", "inspect", "busybox:1.37").CombinedOutput(); err != nil {
		t.Fatalf("ordinary Compose E2E requires preinstalled busybox:1.37: %v: %s", err, output)
	}

	root := support.Project(t, map[string]string{
		"compose.yaml": `services:
  web:
    image: busybox:1.37
    command: ["sh", "-c", "test -f /data/marker || echo preserved-by-codock > /data/marker; echo ordinary-compose > /data/index.html; exec httpd -f -p 3000 -h /data"]
    expose:
      - "3000"
    healthcheck:
      test: ["CMD", "wget", "-q", "-O", "-", "http://127.0.0.1:3000"]
      interval: 1s
      timeout: 2s
      retries: 30
    volumes:
      - data:/data
volumes:
  data: {}
`,
		"codock.yaml": `version: 1
project: escape-hatch
compose:
  files:
    - compose.yaml
endpoints:
  web:
    service: web
    kind: http
    target_port: 3000
`,
	})
	root = canonicalTestPath(t, root)
	checksums := sourceChecksums(t, []string{root})
	harness := newInjectedHostHarness(t, ctx)
	result, err := harness.Up(ctx, root)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := harness.Down(ctx, daemon.DownRequest{RequestID: "escape-hatch-down", ProjectRoot: root, Environment: "main"}); err != nil {
		t.Fatal(err)
	}

	arguments := []string{"compose", "-p", result.ComposeProjectName, "-f", filepath.Join(root, "compose.yaml"), "up", "-d", "--wait"}
	if output, err := exec.CommandContext(ctx, "docker", arguments...).CombinedOutput(); err != nil {
		t.Fatalf("ordinary docker compose -p up: %v: %s", err, output)
	}
	t.Cleanup(func() {
		cleanupCtx, cleanupCancel := context.WithTimeout(context.Background(), time.Minute)
		defer cleanupCancel()
		_, _ = exec.CommandContext(cleanupCtx, "docker", "compose", "-p", result.ComposeProjectName, "-f", filepath.Join(root, "compose.yaml"), "down", "--volumes", "--remove-orphans").CombinedOutput()
	})
	marker, err := exec.CommandContext(ctx, "docker", "compose", "-p", result.ComposeProjectName, "-f", filepath.Join(root, "compose.yaml"), "exec", "-T", "web", "cat", "/data/marker").CombinedOutput()
	if err != nil || strings.TrimSpace(string(marker)) != "preserved-by-codock" {
		t.Fatalf("ordinary Compose preserved data = %q, %v", marker, err)
	}
	response, err := exec.CommandContext(ctx, "docker", "compose", "-p", result.ComposeProjectName, "-f", filepath.Join(root, "compose.yaml"), "exec", "-T", "web", "wget", "-q", "-O", "-", "http://127.0.0.1:3000").CombinedOutput()
	if err != nil || strings.TrimSpace(string(response)) != "ordinary-compose" {
		t.Fatalf("ordinary Compose service = %q, %v", response, err)
	}
	assertSourceChecksums(t, checksums)
}

type e2eSetupCapabilities struct{}

func (e2eSetupCapabilities) Verify(context.Context) ([]reconcile.SetupCheck, error) {
	return []reconcile.SetupCheck{{Name: "docker_engine", Status: reconcile.SetupCheckOK, Message: "injected capability available"}}, nil
}

type filesystemSetupStep struct {
	name       string
	path       string
	privileged bool
	applyCalls int
}

func (step *filesystemSetupStep) Preview(context.Context) ([]reconcile.SetupChange, error) {
	status := reconcile.SetupChangePending
	if _, err := os.Lstat(step.path); err == nil {
		status = reconcile.SetupChangeUnchanged
	}
	return []reconcile.SetupChange{{Name: step.name, Description: "Configure " + step.name, Privileged: step.privileged, Status: status}}, nil
}

func (step *filesystemSetupStep) Apply(context.Context) ([]reconcile.SetupChange, error) {
	step.applyCalls++
	status := reconcile.SetupChangeApplied
	if _, err := os.Lstat(step.path); err == nil {
		status = reconcile.SetupChangeUnchanged
	} else if strings.HasSuffix(step.path, "state") {
		if err := os.MkdirAll(step.path, 0o700); err != nil {
			return nil, err
		}
	} else if err := os.WriteFile(step.path, []byte(step.name), 0o600); err != nil {
		return nil, err
	}
	return []reconcile.SetupChange{{Name: step.name, Description: "Configure " + step.name, Privileged: step.privileged, Status: status}}, nil
}

type e2eServiceUninstaller struct{}

func (e2eServiceUninstaller) Remove(context.Context) error { return nil }

type e2eArtifactSource struct {
	artifacts []domain.GeneratedArtifact
}

func (source e2eArtifactSource) GeneratedArtifacts(context.Context) ([]domain.GeneratedArtifact, error) {
	return source.artifacts, nil
}

type e2eHelperUninstaller struct {
	uninstall func(context.Context) (reconcile.HelperUninstallResult, error)
}

func (uninstaller e2eHelperUninstaller) Uninstall(ctx context.Context) (reconcile.HelperUninstallResult, error) {
	return uninstaller.uninstall(ctx)
}

type e2eProjectDataSource struct {
	paths []string
}

func (source e2eProjectDataSource) PreservedProjectData(context.Context) ([]string, error) {
	return source.paths, nil
}
