//go:build integration

package integration_test

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/alereyleyva/codock/internal/docker"
	"github.com/alereyleyva/codock/test/support"
)

func TestComposeDownPreservesNamedVolumeByDefault(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	if err := support.RequireDocker(ctx); err != nil {
		t.Fatal(err)
	}
	suffix := strconv.FormatInt(time.Now().UnixNano(), 36)
	project := "codock-compose-down-" + suffix
	root := t.TempDir()
	composePath := filepath.Join(root, "compose.yaml")
	contents := []byte("services:\n  app:\n    image: alpine:3.21\n    command: [sleep, '120']\n    volumes:\n      - data:/data\nvolumes:\n  data: {}\n")
	if err := os.WriteFile(composePath, contents, 0o600); err != nil {
		t.Fatal(err)
	}
	compose := func(arguments ...string) {
		base := []string{"compose", "--project-name", project, "--file", composePath}
		runDockerDownTest(t, ctx, append(base, arguments...)...)
	}
	t.Cleanup(func() {
		cleanupCtx, cleanupCancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cleanupCancel()
		_ = exec.CommandContext(cleanupCtx, "docker", "compose", "--project-name", project, "--file", composePath, "down", "--volumes", "--remove-orphans").Run()
	})
	compose("up", "--detach")
	runDockerDownTest(t, ctx, "exec", project+"-app-1", "sh", "-c", "printf retained >/data/value")
	compose("down", "--remove-orphans")
	if output, err := exec.CommandContext(ctx, "docker", "volume", "inspect", project+"_data").CombinedOutput(); err != nil {
		t.Fatalf("Compose down removed named data: %v: %s", err, output)
	}
	compose("up", "--detach")
	output, err := exec.CommandContext(ctx, "docker", "exec", project+"-app-1", "cat", "/data/value").CombinedOutput()
	if err != nil || strings.TrimSpace(string(output)) != "retained" {
		t.Fatalf("preserved data = %q, %v", output, err)
	}
}

func TestSourceLessCleanupRequiresExactLabelsAndPreservesVolumes(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	if err := support.RequireDocker(ctx); err != nil {
		t.Fatal(err)
	}
	client, err := docker.NewClient(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()
	suffix := strconv.FormatInt(time.Now().UnixNano(), 36)
	project := "codock-down-" + suffix
	containerName := project + "-container"
	ambiguousName := project + "-ambiguous"
	networkName := project + "-network"
	volumeName := project + "-data"
	t.Cleanup(func() {
		cleanupCtx, cleanupCancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cleanupCancel()
		for _, arguments := range [][]string{{"rm", "--force", containerName, ambiguousName}, {"network", "rm", networkName}, {"volume", "rm", "--force", volumeName}} {
			_ = exec.CommandContext(cleanupCtx, "docker", arguments...).Run()
		}
	})
	runDockerDownTest(t, ctx, "volume", "create", volumeName)
	labels := []string{
		docker.LabelManaged + "=true", docker.LabelInstallation + "=installation", docker.LabelEnvironment + "=environment",
		docker.LabelGeneration + "=1", docker.LabelComposeProject + "=" + project,
	}
	networkArguments := []string{"network", "create"}
	for _, label := range labels {
		networkArguments = append(networkArguments, "--label", label)
	}
	networkArguments = append(networkArguments, networkName)
	runDockerDownTest(t, ctx, networkArguments...)
	containerArguments := []string{"create", "--name", containerName, "--network", networkName, "--volume", volumeName + ":/data"}
	for _, label := range labels {
		containerArguments = append(containerArguments, "--label", label)
	}
	containerArguments = append(containerArguments, "alpine:3.21", "sleep", "120")
	runDockerDownTest(t, ctx, containerArguments...)
	runDockerDownTest(t, ctx, "create", "--name", ambiguousName, "--label", docker.LabelComposeProject+"="+project, "alpine:3.21", "sleep", "120")

	expected := docker.EnvironmentOwnership{InstallationID: "installation", EnvironmentID: "environment", ComposeProject: project, MaximumGeneration: 1}
	if _, err := client.CleanupEnvironment(ctx, expected); !errors.Is(err, docker.ErrOwnershipMismatch) {
		t.Fatalf("ambiguous cleanup error = %v", err)
	}
	if _, err := client.InspectContainer(ctx, containerName); err != nil {
		t.Fatalf("owned container changed before complete preflight: %v", err)
	}
	runDockerDownTest(t, ctx, "rm", "--force", ambiguousName)
	result, err := client.CleanupEnvironment(ctx, expected)
	if err != nil {
		t.Fatal(err)
	}
	if len(result.Removed) != 2 {
		t.Fatalf("removed = %v", result.Removed)
	}
	if output, err := exec.CommandContext(ctx, "docker", "volume", "inspect", volumeName).CombinedOutput(); err != nil {
		t.Fatalf("preserved volume missing: %v: %s", err, output)
	}
}

func runDockerDownTest(t *testing.T, ctx context.Context, arguments ...string) {
	t.Helper()
	output, err := exec.CommandContext(ctx, "docker", arguments...).CombinedOutput()
	if err != nil {
		t.Fatalf("docker %s: %v: %s", strings.Join(arguments, " "), err, output)
	}
}
