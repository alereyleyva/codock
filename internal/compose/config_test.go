package compose

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestCaptureCanonicalModelAndPrepareMemoryOnlyRuntimeInputs(t *testing.T) {
	root := t.TempDir()
	writeTestFile(t, root, "compose.yaml", "services: {}\n")
	writeTestFile(t, root, "runtime/probe.sh", "#!/bin/sh\nprintf '%s' \"$VALUE\"\n")
	writeTestFile(t, root, "runtime/probe.secret", "memory-only-secret")
	graph, err := CaptureControlGraph(root, CaptureOptions{ComposeFiles: []string{"compose.yaml"}})
	if err != nil {
		t.Fatal(err)
	}
	defer graph.Close()

	executor := executorFunc(func(_ context.Context, command Command) (CommandResult, error) {
		if command.Name != "docker" || command.Args[0] != "compose" || !containsSequence(command.Args, "config", "--format", "json") {
			t.Fatalf("unexpected command: %s %v", command.Name, command.Args)
		}
		composePath := argumentAfter(t, command.Args, "--file")
		if content, readErr := os.ReadFile(composePath); readErr != nil || string(content) != "services: {}\n" {
			t.Fatalf("streamed Compose source = %q, %v", content, readErr)
		}
		model := map[string]any{
			"name":     "project",
			"services": map[string]any{"probe": map[string]any{"image": "busybox"}},
			"configs":  map[string]any{"probe-script": map[string]any{"file": filepath.Join(graph.Root, "runtime/probe.sh")}},
			"secrets":  map[string]any{"probe-secret": map[string]any{"file": filepath.Join(graph.Root, "runtime/probe.secret")}},
		}
		output, _ := json.Marshal(model)
		return CommandResult{Stdout: output}, nil
	})

	model, err := CaptureCanonicalModel(context.Background(), ConfigRequest{
		Graph:       graph,
		ProjectName: "project",
		Profiles:    []string{"dev"},
		Executor:    executor,
	})
	if err != nil {
		t.Fatal(err)
	}
	runtime, err := model.PrepareRuntime(graph)
	if err != nil {
		t.Fatal(err)
	}
	defer runtime.Close()

	config := objectAt(t, runtime.Model.Data, "configs", "probe-script")
	if config["content"] != "#!/bin/sh\nprintf '%s' \"$$VALUE\"\n" || config["file"] != nil {
		t.Fatalf("runtime config = %#v", config)
	}
	secret := objectAt(t, runtime.Model.Data, "secrets", "probe-secret")
	variable, ok := secret["environment"].(string)
	if !ok || !strings.HasPrefix(variable, "CODOCK_SECRET_") || runtime.Environment[variable] != "memory-only-secret" || secret["file"] != nil {
		t.Fatalf("runtime secret = %#v; environment keys = %v", secret, runtime.Environment)
	}
	if _, err := os.Stat(filepath.Join(root, "memory-only-secret")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("credential unexpectedly persisted: %v", err)
	}
}

func TestCaptureCanonicalModelUsesCapturedInterpolationEnvironment(t *testing.T) {
	tests := []struct {
		name            string
		environmentFile bool
		imageExpected   bool
	}{
		{name: "captured environment", environmentFile: true, imageExpected: true},
		{name: "no captured environment"},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			root := t.TempDir()
			writeTestFile(t, root, "compose.yaml", "services: {}\n")
			if test.environmentFile {
				writeTestFile(t, root, ".env", "CODOCK_CAPTURED_BASE=busybox\nCODOCK_CAPTURED_IMAGE=${CODOCK_CAPTURED_BASE}:1.37\n")
			}
			graph, err := CaptureControlGraph(root, CaptureOptions{ComposeFiles: []string{"compose.yaml"}})
			if err != nil {
				t.Fatal(err)
			}
			defer graph.Close()

			executor := executorFunc(func(_ context.Context, command Command) (CommandResult, error) {
				if !containsSequence(command.Env, "COMPOSE_DISABLE_ENV_FILE=1") {
					t.Fatal("Compose implicit environment files are enabled")
				}
				if containsSequence(command.Args, "--env-file") {
					t.Fatalf("Compose command still uses an interpolation environment stream: %v", command.Args)
				}
				imagePresent := containsSequence(command.Env, "CODOCK_CAPTURED_IMAGE=busybox:1.37")
				if imagePresent != test.imageExpected {
					t.Fatalf("captured image present = %t, want %t", imagePresent, test.imageExpected)
				}
				return CommandResult{Stdout: []byte(`{"services":{}}`)}, nil
			})
			model, err := CaptureCanonicalModel(context.Background(), ConfigRequest{Graph: graph, ProjectName: "project", Executor: executor})
			if err != nil {
				t.Fatal(err)
			}
			model.Close()
		})
	}
}

func TestPrepareRuntimeRejectsSecretsThatCannotUseProcessEnvironment(t *testing.T) {
	root := t.TempDir()
	writeTestFile(t, root, "compose.yaml", "services: {}\n")
	path := filepath.Join(root, "secret.bin")
	if err := os.WriteFile(path, []byte{'a', 0, 'b'}, 0o600); err != nil {
		t.Fatal(err)
	}
	graph, err := CaptureControlGraph(root, CaptureOptions{ComposeFiles: []string{"compose.yaml"}})
	if err != nil {
		t.Fatal(err)
	}
	defer graph.Close()
	model := &Model{Data: map[string]any{
		"services": map[string]any{"api": map[string]any{}},
		"secrets":  map[string]any{"binary": map[string]any{"file": filepath.Join(graph.Root, "secret.bin")}},
	}}
	if _, err := model.PrepareRuntime(graph); !errors.Is(err, ErrUnsupportedSecret) {
		t.Fatalf("error = %v, want ErrUnsupportedSecret", err)
	}
}

func TestCaptureCanonicalModelRechecksSourceDigests(t *testing.T) {
	root := t.TempDir()
	writeTestFile(t, root, "compose.yaml", "services: {}\n")
	graph, err := CaptureControlGraph(root, CaptureOptions{ComposeFiles: []string{"compose.yaml"}})
	if err != nil {
		t.Fatal(err)
	}
	defer graph.Close()

	executor := executorFunc(func(_ context.Context, _ Command) (CommandResult, error) {
		if err := os.WriteFile(filepath.Join(root, "compose.yaml"), []byte("services:\n  changed: {}\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		return CommandResult{Stdout: []byte(`{"services":{}}`)}, nil
	})
	_, err = CaptureCanonicalModel(context.Background(), ConfigRequest{Graph: graph, ProjectName: "project", Executor: executor})
	if !errors.Is(err, ErrSourceChanged) {
		t.Fatalf("error = %v, want ErrSourceChanged", err)
	}
}

func TestCaptureCanonicalModelGolden(t *testing.T) {
	root := t.TempDir()
	writeTestFile(t, root, "compose.yaml", "services: {}\n")
	graph, err := CaptureControlGraph(root, CaptureOptions{ComposeFiles: []string{"compose.yaml"}})
	if err != nil {
		t.Fatal(err)
	}
	defer graph.Close()
	want, err := os.ReadFile(filepath.Join("testdata", "canonical.golden.json"))
	if err != nil {
		t.Fatal(err)
	}
	executor := executorFunc(func(_ context.Context, _ Command) (CommandResult, error) {
		return CommandResult{Stdout: append([]byte(nil), want...)}, nil
	})
	model, err := CaptureCanonicalModel(context.Background(), ConfigRequest{Graph: graph, ProjectName: "project", Executor: executor})
	if err != nil {
		t.Fatal(err)
	}
	defer model.Close()
	got, err := model.JSON()
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != strings.TrimSpace(string(want)) {
		t.Fatalf("canonical model mismatch\n got: %s\nwant: %s", got, want)
	}
}

type executorFunc func(context.Context, Command) (CommandResult, error)

func (function executorFunc) Run(ctx context.Context, command Command) (CommandResult, error) {
	return function(ctx, command)
}

func argumentAfter(t *testing.T, arguments []string, name string) string {
	t.Helper()
	for index := range arguments[:len(arguments)-1] {
		if arguments[index] == name {
			return arguments[index+1]
		}
	}
	t.Fatalf("arguments omitted %s: %v", name, arguments)
	return ""
}

func containsSequence(values []string, sequence ...string) bool {
	for start := 0; start+len(sequence) <= len(values); start++ {
		match := true
		for index := range sequence {
			match = match && values[start+index] == sequence[index]
		}
		if match {
			return true
		}
	}
	return false
}

func objectAt(t *testing.T, root map[string]any, path ...string) map[string]any {
	t.Helper()
	current := root
	for _, name := range path {
		next, ok := current[name].(map[string]any)
		if !ok {
			t.Fatalf("%s is not an object in %#v", name, current)
		}
		current = next
	}
	return current
}
