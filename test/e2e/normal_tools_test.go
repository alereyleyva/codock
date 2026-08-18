//go:build e2e

package e2e_test

import (
	"bytes"
	"context"
	"encoding/json"
	"net"
	"os/exec"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/alereyleyva/codock/internal/cli"
	"github.com/alereyleyva/codock/internal/daemon"
	"github.com/alereyleyva/codock/internal/domain"
	"github.com/alereyleyva/codock/test/support"
)

func TestEndpointDiscoveryWorksWithCurlPsqlAndRedisCLI(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Minute)
	defer cancel()
	if err := support.RequireDocker(ctx); err != nil {
		t.Fatal(err)
	}
	for _, command := range []string{"curl", "psql"} {
		if _, err := exec.LookPath(command); err != nil {
			t.Fatalf("%s is required for the standard-client E2E: %v", command, err)
		}
	}

	harness := newInjectedHostHarness(t, ctx)
	root := fixtureRoot(t, "project-a")
	result, err := harness.Up(ctx, root)
	if err != nil {
		t.Fatal(err)
	}
	t.Chdir(root)

	var psOutput, diagnostics bytes.Buffer
	if code := cli.RunWithClient(ctx, []string{"ps", "--project", "project-a", "--env", "main", "--json"}, &psOutput, &diagnostics, harness.service); code != 0 {
		t.Fatalf("codock ps exit = %d, stderr = %q", code, diagnostics.String())
	}
	var listed daemon.EnvironmentListResponse
	if err := json.Unmarshal(psOutput.Bytes(), &listed); err != nil || len(listed.Environments) != 1 {
		t.Fatalf("codock ps = %q, %v", psOutput.String(), err)
	}

	for _, name := range []string{"web", "db", "redis"} {
		endpoint := discoveredEndpoint(t, ctx, harness.service, name)
		adapterAddress := harness.host.addressForHostname(endpoint.Host)
		if adapterAddress == "" {
			t.Fatalf("no injected-host address for %s", endpoint.Host)
		}
		switch name {
		case "web":
			runCurl(t, ctx, endpoint, adapterAddress)
		case "db":
			runPsql(t, ctx, endpoint, adapterAddress)
		case "redis":
			runRedisCLI(t, ctx, result.ComposeProjectName, endpoint, adapterAddress)
		}
	}
}

func discoveredEndpoint(t *testing.T, ctx context.Context, client cli.DaemonClient, name string) daemon.EndpointResponse {
	t.Helper()
	var stdout, stderr bytes.Buffer
	if code := cli.RunWithClient(ctx, []string{"endpoint", name, "--format", "json"}, &stdout, &stderr, client); code != 0 {
		t.Fatalf("codock endpoint %s exit = %d, stderr = %q", name, code, stderr.String())
	}
	var endpoint daemon.EndpointResponse
	if err := json.Unmarshal(stdout.Bytes(), &endpoint); err != nil {
		t.Fatalf("decode endpoint %s: %v: %s", name, err, stdout.String())
	}
	if endpoint.Status != domain.EndpointStatusAvailable || endpoint.Host == "" || endpoint.Port == 0 {
		t.Fatalf("endpoint %s = %#v", name, endpoint)
	}
	return endpoint
}

func runCurl(t *testing.T, ctx context.Context, endpoint daemon.EndpointResponse, adapterAddress string) {
	t.Helper()
	host, port, err := net.SplitHostPort(adapterAddress)
	if err != nil {
		t.Fatal(err)
	}
	connectTo := endpoint.Host + ":80:" + host + ":" + port
	output, err := exec.CommandContext(ctx, "curl", "--silent", "--show-error", "--fail", "--connect-to", connectTo, "http://"+endpoint.Host+"/").CombinedOutput()
	if err != nil || string(output) != "project-a-web\n" {
		t.Fatalf("curl through %s = %q, %v", endpoint.Host, output, err)
	}
}

func runPsql(t *testing.T, ctx context.Context, endpoint daemon.EndpointResponse, adapterAddress string) {
	t.Helper()
	host, port, err := net.SplitHostPort(adapterAddress)
	if err != nil {
		t.Fatal(err)
	}
	output, err := exec.CommandContext(ctx, "psql", "-h", host, "-p", port, "-U", "postgres", "-d", "codock", "-Atc", "SELECT 1").CombinedOutput()
	if err != nil || strings.TrimSpace(string(output)) != "1" {
		t.Fatalf("psql for %s:%d = %q, %v", endpoint.Host, endpoint.Port, output, err)
	}
}

func runRedisCLI(t *testing.T, ctx context.Context, composeProject string, endpoint daemon.EndpointResponse, adapterAddress string) {
	t.Helper()
	host, port, err := net.SplitHostPort(adapterAddress)
	if err != nil {
		t.Fatal(err)
	}
	var command *exec.Cmd
	if path, lookupErr := exec.LookPath("redis-cli"); lookupErr == nil {
		command = exec.CommandContext(ctx, path, "-h", host, "-p", port, "PING")
	} else {
		containerOutput, containerErr := exec.CommandContext(ctx, "docker", "ps", "--filter", "label=com.docker.compose.project="+composeProject, "--filter", "label=com.docker.compose.service=redis", "--format", "{{.ID}}").CombinedOutput()
		if containerErr != nil || strings.TrimSpace(string(containerOutput)) == "" {
			t.Fatalf("find Redis client container: %v: %s", containerErr, containerOutput)
		}
		command = exec.CommandContext(ctx, "docker", "exec", strings.TrimSpace(string(containerOutput)), "redis-cli", "-h", "host.docker.internal", "-p", port, "PING")
	}
	output, err := command.CombinedOutput()
	if err != nil || strings.TrimSpace(string(output)) != "PONG" {
		t.Fatalf("redis-cli for %s:%s = %q, %v", endpoint.Host, strconv.Itoa(endpoint.Port), output, err)
	}
}
