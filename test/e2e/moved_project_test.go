//go:build e2e

package e2e_test

import (
	"context"
	"io"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/alereyleyva/codock/internal/daemon"
	"github.com/alereyleyva/codock/internal/domain"
	"github.com/alereyleyva/codock/test/support"
)

func TestMovedProjectSourceLessForgetPreservesDataAndIsIdempotent(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Minute)
	defer cancel()
	if err := support.RequireDocker(ctx); err != nil {
		t.Fatal(err)
	}
	harness := newInjectedHostHarness(t, ctx)
	workspace := t.TempDir()
	original := filepath.Join(workspace, "original")
	copyProjectTree(t, multiEnvironmentFixtureRoot(t, "main"), original)
	original = canonicalTestPath(t, original)
	result, err := harness.UpEnvironment(ctx, original, "main")
	if err != nil {
		t.Fatal(err)
	}
	for _, endpoint := range result.Endpoints {
		if endpoint.Name == "db" {
			assertPostgresIdentity(t, ctx, harness.host.addressForHostname(endpoint.Host), "moved")
		}
	}
	if err := os.RemoveAll(original); err != nil {
		t.Fatal(err)
	}
	failed, err := harness.Down(ctx, daemon.DownRequest{RequestID: "source-less-volumes", Project: "payments", Environment: "main", DeleteVolumes: true})
	if err == nil || failed.Result == nil || failed.Result.EnvironmentStatus != domain.EnvironmentStatusDegraded {
		t.Fatalf("source-less volume deletion = %#v, %v", failed, err)
	}
	if output := dockerOutput(t, ctx, "volume", result.ComposeProjectName); output == "" {
		t.Fatal("source-less volume deletion removed preserved data")
	}
	forgotten, err := harness.Down(ctx, daemon.DownRequest{RequestID: "forget-moved", Project: "payments", Environment: "main", Forget: true})
	if err != nil {
		t.Fatal(err)
	}
	if forgotten.Result == nil || !forgotten.Result.Forgotten || forgotten.ComposeProjectName != result.ComposeProjectName {
		t.Fatalf("forget result = %#v", forgotten)
	}
	repeated, err := harness.Down(ctx, daemon.DownRequest{RequestID: "forget-moved-repeat", Project: "payments", Environment: "main", Forget: true})
	if err != nil || repeated.ID != forgotten.ID || !repeated.Result.Forgotten {
		t.Fatalf("repeated forget = %#v, %v", repeated, err)
	}
	entries, err := os.ReadDir(harness.paths.GeneratedDir)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 0 {
		t.Fatalf("generated artifacts remain: %v", entries)
	}
	moved := filepath.Join(workspace, "moved")
	copyProjectTree(t, multiEnvironmentFixtureRoot(t, "main"), moved)
	moved = canonicalTestPath(t, moved)
	restored, err := harness.UpEnvironment(ctx, moved, "main")
	if err != nil {
		t.Fatal(err)
	}
	for _, endpoint := range restored.Endpoints {
		if endpoint.Name == "db" {
			assertPostgresIdentityValue(t, ctx, harness.host.addressForHostname(endpoint.Host), "moved")
		}
	}
}

func canonicalTestPath(t *testing.T, path string) string {
	t.Helper()
	canonical, err := filepath.EvalSymlinks(path)
	if err != nil {
		t.Fatal(err)
	}
	return canonical
}

func copyProjectTree(t *testing.T, source, destination string) {
	t.Helper()
	if err := os.MkdirAll(destination, 0o700); err != nil {
		t.Fatal(err)
	}
	entries, err := os.ReadDir(source)
	if err != nil {
		t.Fatal(err)
	}
	for _, entry := range entries {
		sourcePath := filepath.Join(source, entry.Name())
		destinationPath := filepath.Join(destination, entry.Name())
		if entry.IsDir() {
			copyProjectTree(t, sourcePath, destinationPath)
			continue
		}
		input, err := os.Open(sourcePath)
		if err != nil {
			t.Fatal(err)
		}
		output, err := os.OpenFile(destinationPath, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
		if err != nil {
			_ = input.Close()
			t.Fatal(err)
		}
		_, copyErr := io.Copy(output, input)
		closeErr := output.Close()
		inputErr := input.Close()
		if copyErr != nil || closeErr != nil || inputErr != nil {
			t.Fatalf("copy %s: %v %v %v", sourcePath, copyErr, closeErr, inputErr)
		}
	}
}
