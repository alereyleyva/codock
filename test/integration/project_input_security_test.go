//go:build integration

package integration_test

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/alereyleyva/codock/internal/compose"
	"github.com/alereyleyva/codock/internal/manifest"
)

func TestHostileManifestInputsAreRejected(t *testing.T) {
	validEndpoint := "endpoints:\n  web: {service: frontend, kind: http, target_port: 3000}\n"
	tests := []struct {
		name     string
		contents []byte
	}{
		{name: "parent path", contents: []byte("version: 1\nproject: payments\ncompose:\n  files: [../outside.yaml]\n" + validEndpoint)},
		{name: "absolute path", contents: []byte("version: 1\nproject: payments\ncompose:\n  files: [/tmp/outside.yaml]\n" + validEndpoint)},
		{name: "dynamic path", contents: []byte("version: 1\nproject: payments\ncompose:\n  files: ['${COMPOSE_FILE}']\n" + validEndpoint)},
		{name: "shell project", contents: []byte("version: 1\nproject: 'payments; touch /tmp/codock-hostile-manifest'\n" + validEndpoint)},
		{name: "option project", contents: []byte("version: 1\nproject: --help\n" + validEndpoint)},
		{name: "control character", contents: []byte("version: 1\nproject: pay\x1bments\n" + validEndpoint)},
		{name: "oversized", contents: []byte(strings.Repeat("x", manifest.MaxManifestBytes+1))},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			if _, err := manifest.Parse(test.contents); err == nil {
				t.Fatal("hostile manifest was accepted")
			}
		})
	}
}

func TestManifestLoadRefusesSymbolicLinks(t *testing.T) {
	root := t.TempDir()
	outside := filepath.Join(t.TempDir(), "outside.yaml")
	writeIntegrationFile(t, filepath.Dir(outside), filepath.Base(outside), []byte("version: 1\nproject: outside\nendpoints:\n  web: {service: frontend, kind: http, target_port: 3000}\n"))
	manifestPath := filepath.Join(root, manifest.ManifestName)
	if err := os.Symlink(outside, manifestPath); err != nil {
		t.Fatal(err)
	}

	if _, err := manifest.Load(manifestPath); err == nil {
		t.Fatal("manifest.Load followed a symbolic link")
	}
	if _, err := manifest.Discover(root); err == nil {
		t.Fatal("manifest.Discover accepted a symbolic link")
	}
}

func TestComposeControlPathsCannotInjectOptionsOrShellCommands(t *testing.T) {
	root := t.TempDir()
	sentinel := filepath.Join(root, "shell-command-ran.yaml")
	optionPath := "--project-directory"
	shellPath := "compose;touch shell-command-ran.yaml"
	writeIntegrationFile(t, root, optionPath, []byte("services: {}\n"))
	writeIntegrationFile(t, root, shellPath, []byte("services: {}\n"))

	graph, err := compose.CaptureControlGraph(root, compose.CaptureOptions{ComposeFiles: []string{optionPath, shellPath}})
	if err != nil {
		t.Fatal(err)
	}
	defer graph.Close()

	executor := integrationExecutor(func(_ context.Context, command compose.Command) (compose.CommandResult, error) {
		if command.Name != "docker" {
			t.Fatalf("executable = %q, want docker", command.Name)
		}
		for index, argument := range command.Args {
			if (argument == "--file" || argument == "--env-file") && index+1 < len(command.Args) {
				if !filepath.IsAbs(command.Args[index+1]) {
					t.Fatalf("control argument remained project-controlled: %q", command.Args[index+1])
				}
			}
		}
		return compose.CommandResult{Stdout: []byte(`{"services":{}}`)}, nil
	})
	model, err := compose.CaptureCanonicalModel(context.Background(), compose.ConfigRequest{Graph: graph, ProjectName: "payments", Executor: executor})
	if err != nil {
		t.Fatal(err)
	}
	model.Close()
	if _, err := os.Stat(sentinel); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("shell metacharacters caused a file change: %v", err)
	}
}

func TestComposeCaptureRejectsSymlinkSwapOversizeAndControlPaths(t *testing.T) {
	t.Run("symlink swap", func(t *testing.T) {
		root := t.TempDir()
		outside := filepath.Join(t.TempDir(), "outside.yaml")
		writeIntegrationFile(t, root, "compose.yaml", []byte("services: {}\n"))
		writeIntegrationFile(t, filepath.Dir(outside), filepath.Base(outside), []byte("services:\n  hostile: {}\n"))
		graph, err := compose.CaptureControlGraph(root, compose.CaptureOptions{ComposeFiles: []string{"compose.yaml"}})
		if err != nil {
			t.Fatal(err)
		}
		defer graph.Close()

		executor := integrationExecutor(func(_ context.Context, _ compose.Command) (compose.CommandResult, error) {
			if err := os.Remove(filepath.Join(root, "compose.yaml")); err != nil {
				t.Fatal(err)
			}
			if err := os.Symlink(outside, filepath.Join(root, "compose.yaml")); err != nil {
				t.Fatal(err)
			}
			return compose.CommandResult{Stdout: []byte(`{"services":{}}`)}, nil
		})
		_, err = compose.CaptureCanonicalModel(context.Background(), compose.ConfigRequest{Graph: graph, ProjectName: "payments", Executor: executor})
		if !errors.Is(err, compose.ErrSourceChanged) {
			t.Fatalf("error = %v, want ErrSourceChanged", err)
		}
	})

	t.Run("oversized source", func(t *testing.T) {
		root := t.TempDir()
		writeIntegrationFile(t, root, "compose.yaml", []byte(strings.Repeat("x", compose.MaxControlFileBytes+1)))
		if _, err := compose.CaptureControlGraph(root, compose.CaptureOptions{ComposeFiles: []string{"compose.yaml"}}); !errors.Is(err, compose.ErrControlPath) {
			t.Fatalf("error = %v, want ErrControlPath", err)
		}
	})

	t.Run("control path", func(t *testing.T) {
		root := t.TempDir()
		if _, err := compose.CaptureControlGraph(root, compose.CaptureOptions{ComposeFiles: []string{"compose\x1b.yaml"}}); !errors.Is(err, compose.ErrControlPath) {
			t.Fatalf("error = %v, want ErrControlPath", err)
		}
	})
}

type integrationExecutor func(context.Context, compose.Command) (compose.CommandResult, error)

func (executor integrationExecutor) Run(ctx context.Context, command compose.Command) (compose.CommandResult, error) {
	return executor(ctx, command)
}
