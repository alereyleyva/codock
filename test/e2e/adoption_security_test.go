//go:build e2e

package e2e_test

import (
	"context"
	"encoding/json"
	"net"
	"net/http"
	"os/exec"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/alereyleyva/codock/internal/daemon"
	"github.com/alereyleyva/codock/internal/domain"
	"github.com/alereyleyva/codock/test/support"
)

func TestAdoptionSecurityUsesOrdinaryDockerWithoutSocketInjectionOrTelemetry(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
	defer cancel()
	if err := support.RequireDocker(ctx); err != nil {
		t.Fatal(err)
	}
	for _, image := range []string{"busybox:1.37", "postgres:16-alpine", "redis:7-alpine"} {
		if output, err := exec.CommandContext(ctx, "docker", "image", "inspect", image).CombinedOutput(); err != nil {
			t.Fatalf("offline E2E requires preinstalled image %s: %v: %s", image, err, output)
		}
	}

	var proxyRequests atomic.Int64
	proxyListener, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	proxy := &http.Server{Handler: http.HandlerFunc(func(response http.ResponseWriter, _ *http.Request) {
		proxyRequests.Add(1)
		http.Error(response, "external network disabled", http.StatusServiceUnavailable)
	})}
	defer proxy.Close()
	go func() { _ = proxy.Serve(proxyListener) }()
	proxyURL := "http://" + proxyListener.Addr().String()
	t.Setenv("HTTP_PROXY", proxyURL)
	t.Setenv("HTTPS_PROXY", proxyURL)
	t.Setenv("ALL_PROXY", proxyURL)
	t.Setenv("NO_PROXY", "127.0.0.1,localhost")

	harness := newInjectedHostHarness(t, ctx)
	root := fixtureRoot(t, "project-a")
	result, err := harness.Up(ctx, root)
	if err != nil {
		t.Fatal(err)
	}
	if result.Status != domain.EnvironmentStatusReady {
		t.Fatalf("offline up status = %q", result.Status)
	}
	assertStandardDockerInspection(t, ctx, result.ComposeProjectName, 4)
	assertNoDockerControlInjection(t, ctx, result.ComposeProjectName)

	listed, err := harness.service.ListEnvironments(ctx, "project-a", "main")
	if err != nil || len(listed.Environments) != 1 {
		t.Fatalf("offline ps = %#v, %v", listed, err)
	}
	endpoint, err := harness.service.Endpoint(ctx, listed.Environments[0].ID, "web")
	if err != nil || endpoint.Status != domain.EndpointStatusAvailable {
		t.Fatalf("offline endpoint = %#v, %v", endpoint, err)
	}
	harness.AssertEndpointLocalReachable(t, ctx, endpoint, harness.host.addressForHostname(endpoint.Host))

	if _, err := harness.Down(ctx, daemon.DownRequest{RequestID: "offline-down", ProjectRoot: root, Environment: "main"}); err != nil {
		t.Fatal(err)
	}
	recovered, err := harness.Up(ctx, root)
	if err != nil || recovered.Status != domain.EnvironmentStatusReady {
		t.Fatalf("offline recovery = %#v, %v", recovered, err)
	}
	if proxyRequests.Load() != 0 {
		t.Fatalf("core operation attempted %d external proxy requests", proxyRequests.Load())
	}
}

func assertNoDockerControlInjection(t *testing.T, ctx context.Context, project string) {
	t.Helper()
	output, err := exec.CommandContext(ctx, "docker", "ps", "--filter", "label=com.docker.compose.project="+project, "--format", "{{.ID}}").CombinedOutput()
	if err != nil {
		t.Fatalf("standard docker ps: %v: %s", err, output)
	}
	ids := strings.Fields(string(output))
	if len(ids) == 0 {
		t.Fatal("standard Docker inspection found no managed containers")
	}
	for _, id := range ids {
		mountOutput, err := exec.CommandContext(ctx, "docker", "inspect", "--format", "{{json .Mounts}}", id).CombinedOutput()
		if err != nil {
			t.Fatalf("standard docker inspect mounts %s: %v: %s", id, err, mountOutput)
		}
		var mounts []struct {
			Source      string
			Destination string
		}
		if err := json.Unmarshal(mountOutput, &mounts); err != nil {
			t.Fatalf("decode mounts for %s: %v: %s", id, err, mountOutput)
		}
		for _, mount := range mounts {
			value := strings.ToLower(mount.Source + "\x00" + mount.Destination)
			if strings.Contains(value, "docker.sock") || strings.Contains(value, "/run/docker") {
				t.Fatalf("container %s received Docker control mount %#v", id, mount)
			}
		}

		environmentOutput, err := exec.CommandContext(ctx, "docker", "inspect", "--format", "{{json .Config.Env}}", id).CombinedOutput()
		if err != nil {
			t.Fatalf("standard docker inspect environment %s: %v: %s", id, err, environmentOutput)
		}
		var environment []string
		if err := json.Unmarshal(environmentOutput, &environment); err != nil {
			t.Fatalf("decode environment for %s: %v: %s", id, err, environmentOutput)
		}
		for _, value := range environment {
			if strings.HasPrefix(strings.ToUpper(value), "DOCKER_HOST=") {
				t.Fatalf("container %s received Docker control environment %q", id, value)
			}
		}
		if logs, err := exec.CommandContext(ctx, "docker", "logs", id).CombinedOutput(); err != nil {
			t.Fatalf("standard docker logs %s: %v: %s", id, err, logs)
		}
	}
}
