package compose

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func TestCaptureControlGraphCapturesTransitiveFiles(t *testing.T) {
	root := t.TempDir()
	writeTestFile(t, root, "compose.yaml", `include:
  - path: included/compose.yaml
    env_file: included/include.env
services:
  api:
    extends:
      file: shared/base.yaml
      service: base
    env_file: env/service.env
`)
	writeTestFile(t, root, "included/compose.yaml", "services:\n  worker:\n    image: busybox\n")
	writeTestFile(t, root, "included/include.env", "INCLUDED=value\n")
	writeTestFile(t, root, "shared/base.yaml", "services:\n  base:\n    image: busybox\n")
	writeTestFile(t, root, "env/service.env", "SERVICE=value\n")
	writeTestFile(t, root, ".env", "IMAGE=busybox\n")

	graph, err := CaptureControlGraph(root, CaptureOptions{
		ComposeFiles: []string{"compose.yaml"},
		EnvFiles:     []string{".env"},
	})
	if err != nil {
		t.Fatal(err)
	}
	defer graph.Close()

	for _, path := range []string{"compose.yaml", "included/compose.yaml", "included/include.env", "shared/base.yaml", "env/service.env", ".env"} {
		if _, ok := graph.Sources[path]; !ok {
			t.Errorf("control graph omitted %q", path)
		}
	}
}

func TestCaptureControlGraphCapturesConventionalEnvironmentFiles(t *testing.T) {
	root := t.TempDir()
	writeTestFile(t, root, "compose.yaml", "include:\n  - included/compose.yaml\nservices: {}\n")
	writeTestFile(t, root, ".env", "ROOT=value\n")
	writeTestFile(t, root, "included/compose.yaml", "services:\n  worker:\n    image: ${IMAGE}\n")
	writeTestFile(t, root, "included/.env", "IMAGE=busybox\n")

	graph, err := CaptureControlGraph(root, CaptureOptions{ComposeFiles: []string{"compose.yaml"}})
	if err != nil {
		t.Fatal(err)
	}
	defer graph.Close()
	for _, path := range []string{".env", "included/.env"} {
		if _, ok := graph.Sources[path]; !ok {
			t.Errorf("control graph omitted conventional environment file %q", path)
		}
	}
}

func TestCaptureControlGraphRejectsEscapesDynamicPathsAndLinks(t *testing.T) {
	outside := filepath.Join(t.TempDir(), "outside.yaml")
	if err := os.WriteFile(outside, []byte("services: {}\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	tests := map[string]string{
		"parent traversal": "include:\n  - ../outside.yaml\nservices: {}\n",
		"absolute path":    "include:\n  - " + outside + "\nservices: {}\n",
		"dynamic path":     "include:\n  - ${INCLUDE_FILE}\nservices: {}\n",
	}
	for name, document := range tests {
		t.Run(name, func(t *testing.T) {
			root := t.TempDir()
			writeTestFile(t, root, "compose.yaml", document)
			if _, err := CaptureControlGraph(root, CaptureOptions{ComposeFiles: []string{"compose.yaml"}}); !errors.Is(err, ErrControlPath) {
				t.Fatalf("error = %v, want ErrControlPath", err)
			}
		})
	}

	t.Run("symbolic link", func(t *testing.T) {
		root := t.TempDir()
		writeTestFile(t, root, "compose.yaml", "include:\n  - linked.yaml\nservices: {}\n")
		if err := os.Symlink(outside, filepath.Join(root, "linked.yaml")); err != nil {
			t.Fatal(err)
		}
		if _, err := CaptureControlGraph(root, CaptureOptions{ComposeFiles: []string{"compose.yaml"}}); !errors.Is(err, ErrControlPath) {
			t.Fatalf("error = %v, want ErrControlPath", err)
		}
	})
}

func TestControlGraphVerifyDetectsSourceChangesAndCloseClearsMemory(t *testing.T) {
	root := t.TempDir()
	writeTestFile(t, root, "compose.yaml", "services: {}\n")
	graph, err := CaptureControlGraph(root, CaptureOptions{ComposeFiles: []string{"compose.yaml"}})
	if err != nil {
		t.Fatal(err)
	}
	source := graph.Sources["compose.yaml"]
	if err := os.WriteFile(filepath.Join(root, "compose.yaml"), []byte("services:\n  changed: {}\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if !errors.Is(graph.Verify(), ErrSourceChanged) {
		t.Fatalf("verify error = %v, want ErrSourceChanged", graph.Verify())
	}
	graph.Close()
	for index, value := range source.Data {
		if value != 0 {
			t.Fatalf("source byte %d was not cleared", index)
		}
	}
}

func TestControlGraphVerifyDetectsProjectRootReplacement(t *testing.T) {
	workspace := t.TempDir()
	root := filepath.Join(workspace, "project")
	if err := os.Mkdir(root, 0o700); err != nil {
		t.Fatal(err)
	}
	writeTestFile(t, root, "compose.yaml", "services: {}\n")
	graph, err := CaptureControlGraph(root, CaptureOptions{ComposeFiles: []string{"compose.yaml"}})
	if err != nil {
		t.Fatal(err)
	}
	defer graph.Close()
	if err := os.Rename(root, filepath.Join(workspace, "original-project")); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(root, 0o700); err != nil {
		t.Fatal(err)
	}
	writeTestFile(t, root, "compose.yaml", "services: {}\n")
	if err := graph.Verify(); !errors.Is(err, ErrSourceChanged) {
		t.Fatalf("verify error = %v, want ErrSourceChanged", err)
	}
}

func writeTestFile(t *testing.T, root, relativePath, content string) {
	t.Helper()
	path := filepath.Join(root, relativePath)
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
}
