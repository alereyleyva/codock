//go:build integration

package integration_test

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/alereyleyva/codock/internal/compose"
	"github.com/alereyleyva/codock/test/support"
)

func TestComposeCapturedGraphCanonicalRuntime(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Minute)
	defer cancel()
	if err := support.RequireDocker(ctx); err != nil {
		t.Fatal(err)
	}

	root := t.TempDir()
	secret := []byte(randomHex(t, 32))
	secretDigest := sha256.Sum256(secret)
	files := map[string]string{
		".env": "ROOT_IMAGE=alpine:3.21\n",
		"compose.yaml": `include:
  - path: included/compose.yaml
    project_directory: included
services:
  root-marker:
    image: ${ROOT_IMAGE:?root environment missing}
    profiles: [control-only]
    command: ["sleep", "300"]
`,
		"included/.env": "INCLUDED_VALUE=from-included-environment\n",
		"included/compose.yaml": `services:
  probe:
    extends:
      file: base.yaml
      service: base
    environment:
      INCLUDED_VALUE: ${INCLUDED_VALUE:?included environment missing}
    ports:
      - "18082:8080"
configs:
  probe-script:
    file: runtime/probe.sh
secrets:
  probe-secret:
    file: runtime/probe.secret
`,
		"included/base.yaml": `services:
  base:
    image: alpine:3.21
    env_file:
      - runtime/service.env
    command: ["/bin/sh", "/run/configs/probe-script"]
    configs:
      - source: probe-script
        target: /run/configs/probe-script
    secrets:
      - source: probe-secret
        target: probe-secret
    healthcheck:
      test: ["CMD", "test", "-f", "/tmp/codock-ready"]
      interval: 1s
      timeout: 1s
      retries: 20
`,
		"included/runtime/service.env": "SERVICE_VALUE=from-service-environment\n",
		"included/runtime/probe.sh": fmt.Sprintf(`set -eu
test "$INCLUDED_VALUE" = "from-included-environment"
test "$SERVICE_VALUE" = "from-service-environment"
test "$(sha256sum /run/secrets/probe-secret | cut -d ' ' -f 1)" = "%s"
touch /tmp/codock-ready
exec sleep 300
`, hex.EncodeToString(secretDigest[:])),
	}
	for path, content := range files {
		writeIntegrationFile(t, root, path, []byte(content))
	}
	writeIntegrationFile(t, root, "included/runtime/probe.secret", secret)

	graph, err := compose.CaptureControlGraph(root, compose.CaptureOptions{ComposeFiles: []string{"compose.yaml"}})
	if err != nil {
		t.Fatal(err)
	}
	defer graph.Close()
	projectName := fmt.Sprintf("codock-compose-runtime-%d", time.Now().UnixNano())
	request := compose.ConfigRequest{Graph: graph, ProjectName: projectName, Profiles: []string{"control-only"}}
	sourceModel, err := compose.CaptureCanonicalModel(ctx, request)
	if err != nil {
		failComposeConfig(t, err, secret)
	}
	defer sourceModel.Close()
	managedPorts := []compose.ManagedPort{{Service: "probe", Target: 8080, Protocol: "tcp"}}
	if err := compose.Validate(sourceModel, compose.ValidationOptions{
		Endpoints:    []compose.EndpointRequirement{{Name: "probe", Service: "probe", Target: 8080}},
		ManagedPorts: managedPorts,
	}); err != nil {
		t.Fatal(err)
	}
	override, err := compose.GenerateOverride(sourceModel, compose.OverrideOptions{
		InstallationID: "integration-installation", EnvironmentID: "integration-environment", Generation: 1, ManagedPorts: managedPorts,
	})
	if err != nil {
		t.Fatal(err)
	}
	request.Overrides = []compose.GeneratedOverride{override}
	finalModel, err := compose.CaptureCanonicalModel(ctx, request)
	if err != nil {
		failComposeConfig(t, err, secret)
	}
	defer finalModel.Close()
	if err := compose.Validate(finalModel, compose.ValidationOptions{
		Endpoints: []compose.EndpointRequirement{{Name: "probe", Service: "probe", Target: 8080}},
	}); err != nil {
		t.Fatal(err)
	}
	runtime, err := finalModel.PrepareRuntime(graph)
	if err != nil {
		t.Fatal(err)
	}
	defer runtime.Close()

	lifecycle := compose.LifecycleRequest{
		Runtime: runtime, ProjectDirectory: graph.Root, ProjectName: projectName, Profiles: []string{"control-only"}, Wait: true,
	}
	started := false
	t.Cleanup(func() {
		if !started {
			cleanupCtx, cleanupCancel := context.WithTimeout(context.Background(), 30*time.Second)
			defer cleanupCancel()
			cleanupDockerProject(t, cleanupCtx, projectName)
		}
	})
	if result, err := compose.Up(ctx, lifecycle); err != nil {
		t.Fatalf("Compose up failed: %v: %s", err, redact(string(result.Stderr), string(secret)))
	}
	started = true
	if result, err := compose.Down(ctx, lifecycle, false); err != nil {
		t.Fatalf("Compose down failed: %v: %s", err, redact(string(result.Stderr), string(secret)))
	}
	assertDockerProjectAbsent(t, ctx, projectName)
}

func failComposeConfig(t *testing.T, err error, secrets ...[]byte) {
	t.Helper()
	var failure *compose.ConfigError
	if !errors.As(err, &failure) {
		t.Fatal(err)
	}
	values := make([]string, 0, len(secrets))
	for _, secret := range secrets {
		values = append(values, string(secret))
	}
	message := redact(string(failure.Stderr), values...)
	failure.Close()
	t.Fatalf("%v: %s", err, message)
}

func writeIntegrationFile(t *testing.T, root, relativePath string, content []byte) {
	t.Helper()
	path := filepath.Join(root, relativePath)
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, content, 0o600); err != nil {
		t.Fatal(err)
	}
}
