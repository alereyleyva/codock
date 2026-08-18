package compose

import (
	"context"
	"os"
	"reflect"
	"testing"
)

func TestLifecycleUpUsesCanonicalStreamExplicitIdentityAndNoShell(t *testing.T) {
	model := &Model{Data: map[string]any{"services": map[string]any{"api": map[string]any{"image": "busybox"}}}}
	executor := executorFunc(func(_ context.Context, command Command) (CommandResult, error) {
		if command.Name != "docker" {
			t.Fatalf("executable = %q, want docker", command.Name)
		}
		wantPrefix := []string{"compose", "--project-directory", "/project", "--project-name", "safe-name", "--profile", "dev", "--file"}
		if !reflect.DeepEqual(command.Args[:len(wantPrefix)], wantPrefix) {
			t.Fatalf("arguments = %v", command.Args)
		}
		if content, err := os.ReadFile(command.Args[len(wantPrefix)]); err != nil || len(content) == 0 {
			t.Fatalf("canonical stream = %q, %v", content, err)
		}
		if !containsSequence(command.Args, "up", "--detach", "--wait") {
			t.Fatalf("up arguments = %v", command.Args)
		}
		return CommandResult{Stdout: []byte("started"), Stderr: []byte("progress")}, nil
	})

	result, err := Up(context.Background(), LifecycleRequest{
		Runtime:          &RuntimeModel{Model: model, Environment: map[string]string{"CODOCK_SECRET_X": "secret"}},
		ProjectDirectory: "/project",
		ProjectName:      "safe-name",
		Profiles:         []string{"dev"},
		Executor:         executor,
		Wait:             true,
	})
	if err != nil {
		t.Fatal(err)
	}
	if string(result.Stdout) != "started" || string(result.Stderr) != "progress" {
		t.Fatalf("result = %+v", result)
	}
}
