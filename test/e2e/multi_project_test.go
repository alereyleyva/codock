//go:build e2e

package e2e_test

import (
	"context"
	"crypto/sha256"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/alereyleyva/codock/test/support"
)

func TestTwoConflictingProjectsExposeEightStableEndpointsWithoutSourceMutation(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Minute)
	defer cancel()
	if err := support.RequireDocker(ctx); err != nil {
		t.Fatal(err)
	}

	roots := []string{fixtureRoot(t, "project-a"), fixtureRoot(t, "project-b")}
	checksums := sourceChecksums(t, roots)
	harness := newInjectedHostHarness(t, ctx)
	for _, root := range roots {
		result, err := harness.Up(ctx, root)
		if err != nil {
			t.Fatalf("up %s: %v", filepath.Base(root), err)
		}
		if result.Status != "ready" || len(result.Endpoints) != 4 {
			t.Fatalf("result for %s = %#v", root, result)
		}
		assertStableEndpointSurface(t, result)
		assertStandardDockerInspection(t, ctx, result.ComposeProjectName, 4)
	}
	harness.AssertIsolatedResponses(t, ctx)
	assertSourceChecksums(t, checksums)
}

func fixtureRoot(t *testing.T, project string) string {
	t.Helper()
	root, err := filepath.Abs(filepath.Join("..", "fixtures", "conflicting-ports", project))
	if err != nil {
		t.Fatal(err)
	}
	return root
}

func sourceChecksums(t *testing.T, roots []string) map[string][sha256.Size]byte {
	t.Helper()
	checksums := make(map[string][sha256.Size]byte)
	for _, root := range roots {
		err := filepath.WalkDir(root, func(path string, entry os.DirEntry, err error) error {
			if err != nil || entry.IsDir() {
				return err
			}
			contents, err := os.ReadFile(path)
			if err != nil {
				return err
			}
			checksums[path] = sha256.Sum256(contents)
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	return checksums
}

func assertSourceChecksums(t *testing.T, expected map[string][sha256.Size]byte) {
	t.Helper()
	for path, checksum := range expected {
		contents, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		if sha256.Sum256(contents) != checksum {
			t.Errorf("source checksum changed: %s", path)
		}
	}
}
