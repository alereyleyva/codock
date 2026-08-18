//go:build integration

package docker

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"testing"
	"time"
)

func TestLocalDockerClientInspectionEventsAndBinding(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()

	client, err := NewClient(ctx)
	if err != nil {
		t.Fatalf("NewClient() requires a local Docker Engine 28 or newer: %v", err)
	}
	defer client.Close()

	runtime := client.Runtime()
	t.Logf("Docker integration: host=%s context=%q engine=%s api=%s os=%s/%s rootless=%t", runtime.DaemonHost, runtime.ContextName, runtime.ServerVersion, runtime.APIVersion, runtime.OSType, runtime.Architecture, runtime.Rootless)

	suffix := strconv.FormatInt(time.Now().UnixNano(), 36)
	containerName := "codock-t050-" + suffix
	volumeName := containerName + "-data"
	labels := []string{
		LabelManaged + "=true",
		LabelInstallation + "=installation-t050",
		LabelEnvironment + "=environment-t050",
		LabelGeneration + "=1",
		LabelComposeProject + "=codock-t050",
	}
	volumeLabels := []string{
		LabelInstallation + "=installation-t050",
		LabelEnvironment + "=environment-t050",
		LabelVolumeToken + "=token-t050",
		LabelComposeProject + "=codock-t050",
		LabelComposeVolume + "=data",
	}
	t.Cleanup(func() {
		cleanupCtx, cleanupCancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cleanupCancel()
		_ = exec.CommandContext(cleanupCtx, "docker", "rm", "--force", containerName).Run()
		_ = exec.CommandContext(cleanupCtx, "docker", "volume", "rm", "--force", volumeName).Run()
	})

	volumeArguments := []string{"volume", "create"}
	for _, label := range volumeLabels {
		volumeArguments = append(volumeArguments, "--label", label)
	}
	volumeArguments = append(volumeArguments, volumeName)
	runDockerIntegration(t, ctx, volumeArguments...)

	events, eventErrors := client.Subscribe(ctx, map[string]string{
		LabelInstallation: "installation-t050",
		LabelEnvironment:  "environment-t050",
	})

	image := os.Getenv("CODOCK_T050_IMAGE")
	if image == "" {
		image = "alpine:3.21"
	}
	createArguments := []string{"create", "--name", containerName, "--publish", "127.0.0.1::8080/tcp", "--env", "PASSWORD=container-inspection-canary"}
	for _, label := range labels {
		createArguments = append(createArguments, "--label", label)
	}
	createArguments = append(createArguments, image, "sleep", "120")
	runDockerIntegration(t, ctx, createArguments...)
	runDockerIntegration(t, ctx, "start", containerName)

	inspection, err := client.InspectContainer(ctx, containerName)
	if err != nil {
		t.Fatal(err)
	}
	if !inspection.Running || inspection.ID == "" || strings.Contains(fmt.Sprintf("%+v", inspection), "container-inspection-canary") {
		t.Fatalf("InspectContainer() returned unsafe or incomplete data: %+v", inspection)
	}
	if err := VerifyContainerOwnership(inspection.Labels, ContainerOwnership{
		InstallationID: "installation-t050", EnvironmentID: "environment-t050", ComposeProject: "codock-t050", Generation: 1,
	}); err != nil {
		t.Fatal(err)
	}
	observed, err := client.ListManagedContainers(ctx, map[string]string{
		LabelInstallation: "installation-t050", LabelEnvironment: "environment-t050",
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(observed) != 1 || observed[0].ID != inspection.ID {
		t.Fatalf("ListManagedContainers() = %#v", observed)
	}
	binding, err := client.DiscoverBinding(ctx, containerName, 8080, "tcp")
	if err != nil {
		t.Fatal(err)
	}
	if binding.HostIP != "127.0.0.1" || binding.HostPort < 1 {
		t.Fatalf("DiscoverBinding() = %+v", binding)
	}

	volume, err := client.InspectVolume(ctx, volumeName)
	if err != nil {
		t.Fatal(err)
	}
	if err := VerifyVolumeOwnership(volume.Labels, VolumeOwnership{
		InstallationID: "installation-t050", EnvironmentID: "environment-t050", Token: "token-t050", ComposeProject: "codock-t050", ComposeVolume: "data",
	}); err != nil {
		t.Fatal(err)
	}

	select {
	case event := <-events:
		if event.ResourceID == "" || event.ResourceType != "container" {
			t.Fatalf("Subscribe() event = %+v", event)
		}
	case err := <-eventErrors:
		t.Fatalf("Subscribe() error = %v", err)
	case <-time.After(10 * time.Second):
		t.Fatal("Subscribe() did not observe the labeled container lifecycle")
	}
}

func runDockerIntegration(t *testing.T, ctx context.Context, arguments ...string) string {
	t.Helper()
	output, err := exec.CommandContext(ctx, "docker", arguments...).CombinedOutput()
	if err != nil {
		t.Fatalf("docker command failed: %v: %s", err, strings.TrimSpace(string(output)))
	}
	return strings.TrimSpace(string(output))
}
