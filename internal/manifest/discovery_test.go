package manifest

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func TestDiscoverUsesNearestAncestorManifest(t *testing.T) {
	workspace := t.TempDir()
	projectRoot := filepath.Join(workspace, "project")
	nestedRoot := filepath.Join(projectRoot, "packages", "api")
	workingDirectory := filepath.Join(nestedRoot, "internal", "handler")
	for _, directory := range []string{workingDirectory} {
		if err := os.MkdirAll(directory, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	writeManifest(t, filepath.Join(projectRoot, ManifestName))
	writeManifest(t, filepath.Join(nestedRoot, ManifestName))
	canonicalNestedRoot, err := filepath.EvalSymlinks(nestedRoot)
	if err != nil {
		t.Fatal(err)
	}

	discovered, err := Discover(workingDirectory)
	if err != nil {
		t.Fatal(err)
	}
	if discovered.RootPath != canonicalNestedRoot {
		t.Fatalf("root = %q, want nearest ancestor %q", discovered.RootPath, canonicalNestedRoot)
	}
	if discovered.ManifestPath != filepath.Join(canonicalNestedRoot, ManifestName) {
		t.Fatalf("manifest = %q", discovered.ManifestPath)
	}
}

func TestDiscoverReturnsCanonicalProjectIdentity(t *testing.T) {
	realRoot := filepath.Join(t.TempDir(), "project")
	workingDirectory := filepath.Join(realRoot, "src", "api")
	if err := os.MkdirAll(workingDirectory, 0o755); err != nil {
		t.Fatal(err)
	}
	writeManifest(t, filepath.Join(realRoot, ManifestName))
	linkedRoot := filepath.Join(t.TempDir(), "linked-project")
	if err := os.Symlink(realRoot, linkedRoot); err != nil {
		t.Fatal(err)
	}
	canonicalRoot, err := filepath.EvalSymlinks(realRoot)
	if err != nil {
		t.Fatal(err)
	}

	discovered, err := Discover(filepath.Join(linkedRoot, "src", "api"))
	if err != nil {
		t.Fatal(err)
	}
	if discovered.RootPath != canonicalRoot || discovered.ManifestPath != filepath.Join(canonicalRoot, ManifestName) {
		t.Fatalf("discovered = %+v, want canonical root %q", discovered, canonicalRoot)
	}
}

func TestDiscoverReportsMissingManifest(t *testing.T) {
	_, err := Discover(t.TempDir())
	if !errors.Is(err, ErrManifestNotFound) {
		t.Fatalf("error = %v, want ErrManifestNotFound", err)
	}
}

func writeManifest(t *testing.T, path string) {
	t.Helper()
	if err := os.WriteFile(path, []byte("version: 1\nproject: project\nendpoints:\n  web: {service: web, kind: http, target_port: 3000}\n"), 0o600); err != nil {
		t.Fatal(err)
	}
}
