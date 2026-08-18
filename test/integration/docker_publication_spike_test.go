//go:build integration

package integration_test

import (
	"context"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"runtime"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/alereyleyva/codock/test/support"
)

const postgresTarget = "5432/tcp"

type dockerContextDetails struct {
	Name     string `json:"Name"`
	Metadata struct {
		Description string `json:"Description"`
	} `json:"Metadata"`
	Endpoints map[string]struct {
		Host string `json:"Host"`
	} `json:"Endpoints"`
}

type dockerInfo struct {
	Architecture    string   `json:"Architecture"`
	Name            string   `json:"Name"`
	OperatingSystem string   `json:"OperatingSystem"`
	OSType          string   `json:"OSType"`
	SecurityOptions []string `json:"SecurityOptions"`
	ServerVersion   string   `json:"ServerVersion"`
}

type containerInspection struct {
	ID              string `json:"Id"`
	NetworkSettings struct {
		Ports map[string][]struct {
			HostIP   string `json:"HostIp"`
			HostPort string `json:"HostPort"`
		} `json:"Ports"`
	} `json:"NetworkSettings"`
}

type publishedBinding struct {
	HostIP   string
	HostPort int
}

func TestDockerLoopbackEphemeralPublicationRediscoveryAfterRecreation(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()
	if err := support.RequireDocker(ctx); err != nil {
		t.Fatal(err)
	}

	reportDockerRuntime(t, ctx)

	containerName := fmt.Sprintf("codock-t029-%d-%d", os.Getpid(), time.Now().UnixNano())
	volumeName := containerName + "-data"
	image := os.Getenv("CODOCK_T029_POSTGRES_IMAGE")
	if image == "" {
		image = "postgres:18-alpine"
	}
	t.Cleanup(func() {
		cleanupCtx, cleanupCancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cleanupCancel()
		output, err := exec.CommandContext(cleanupCtx, "docker", "rm", "--force", "--volumes", containerName).CombinedOutput()
		if err != nil && !strings.Contains(string(output), "No such container") {
			t.Errorf("clean Docker container %q: %v: %s", containerName, err, strings.TrimSpace(string(output)))
		}
		output, err = exec.CommandContext(cleanupCtx, "docker", "volume", "rm", "--force", volumeName).CombinedOutput()
		if err != nil && !strings.Contains(string(output), "No such volume") {
			t.Errorf("clean Docker volume %q: %v: %s", volumeName, err, strings.TrimSpace(string(output)))
		}
	})
	runDocker(t, ctx, "volume", "create", "--label", "com.codock.test=T029", volumeName)

	firstID := createAndStartPostgres(t, ctx, containerName, volumeName, image)
	firstBinding := discoverPublishedBinding(t, ctx, containerName)
	waitForPostgres(t, firstBinding.address())
	assertUnavailableThroughHostInterfaces(t, firstBinding.HostPort)
	t.Logf("T029 first publication: container=%s binding=%s", firstID[:12], firstBinding.address())

	runDocker(t, ctx, "rm", "--force", "--volumes", containerName)
	waitForEndpointRemoval(t, firstBinding.address())

	secondID := createAndStartPostgres(t, ctx, containerName, volumeName, image)
	if secondID == firstID {
		t.Fatalf("recreated container ID = %s, want a new container", secondID)
	}
	secondBinding := discoverPublishedBinding(t, ctx, containerName)
	waitForPostgres(t, secondBinding.address())
	t.Logf("T029 rediscovered publication: old_container=%s old_binding=%s new_container=%s new_binding=%s changed=%t", firstID[:12], firstBinding.address(), secondID[:12], secondBinding.address(), firstBinding != secondBinding)
}

func reportDockerRuntime(t *testing.T, ctx context.Context) {
	t.Helper()
	contextName := runDocker(t, ctx, "context", "show")

	var contexts []dockerContextDetails
	decodeDockerJSON(t, runDocker(t, ctx, "context", "inspect", contextName), &contexts)
	if len(contexts) != 1 {
		t.Fatalf("docker context inspect returned %d contexts, want 1", len(contexts))
	}

	var info dockerInfo
	decodeDockerJSON(t, runDocker(t, ctx, "info", "--format", "{{json .}}"), &info)
	rootless := false
	for _, option := range info.SecurityOptions {
		if strings.Contains(option, "rootless") {
			rootless = true
			break
		}
	}

	t.Logf("T029 runtime: host=%s/%s context=%q description=%q endpoint=%q engine_distribution=%q engine_name=%q engine_version=%s engine_os=%s/%s rootless=%t", runtime.GOOS, runtime.GOARCH, contextName, contexts[0].Metadata.Description, contexts[0].Endpoints["docker"].Host, info.OperatingSystem, info.Name, info.ServerVersion, info.OSType, info.Architecture, rootless)
}

func createAndStartPostgres(t *testing.T, ctx context.Context, containerName, volumeName, image string) string {
	t.Helper()
	id := runDocker(t, ctx,
		"create",
		"--name", containerName,
		"--label", "com.codock.test=T029",
		"--publish", "127.0.0.1::5432/tcp",
		"--env", "POSTGRES_PASSWORD=codock-spike",
		"--env", "POSTGRES_DB=codock_spike",
		"--volume", volumeName+":/var/lib/postgresql",
		image,
	)
	runDocker(t, ctx, "start", containerName)
	return id
}

func discoverPublishedBinding(t *testing.T, ctx context.Context, containerName string) publishedBinding {
	t.Helper()
	var inspections []containerInspection
	decodeDockerJSON(t, runDocker(t, ctx, "inspect", containerName), &inspections)
	if len(inspections) != 1 {
		t.Fatalf("docker inspect returned %d containers, want 1", len(inspections))
	}

	bindings := inspections[0].NetworkSettings.Ports[postgresTarget]
	if len(bindings) != 1 {
		t.Fatalf("published bindings for %s = %+v, want exactly one", postgresTarget, bindings)
	}
	if bindings[0].HostIP != "127.0.0.1" {
		t.Fatalf("published host IP = %q, want loopback-only 127.0.0.1", bindings[0].HostIP)
	}
	hostPort, err := strconv.Atoi(bindings[0].HostPort)
	if err != nil || hostPort < 1 || hostPort > 65535 {
		t.Fatalf("Docker-assigned host port = %q, want a valid ephemeral port", bindings[0].HostPort)
	}

	return publishedBinding{HostIP: bindings[0].HostIP, HostPort: hostPort}
}

func waitForPostgres(t *testing.T, address string) {
	t.Helper()
	deadline := time.Now().Add(60 * time.Second)
	var lastErr error
	for time.Now().Before(deadline) {
		lastErr = requestPostgresSSLMode(address)
		if lastErr == nil {
			return
		}
		time.Sleep(250 * time.Millisecond)
	}
	t.Fatalf("PostgreSQL did not respond through %s: %v", address, lastErr)
}

func requestPostgresSSLMode(address string) error {
	connection, err := net.DialTimeout("tcp", address, time.Second)
	if err != nil {
		return err
	}
	defer connection.Close()
	if err := connection.SetDeadline(time.Now().Add(time.Second)); err != nil {
		return err
	}

	request := make([]byte, 8)
	binary.BigEndian.PutUint32(request[0:4], 8)
	binary.BigEndian.PutUint32(request[4:8], 80877103)
	if _, err := connection.Write(request); err != nil {
		return err
	}
	response := []byte{0}
	if _, err := io.ReadFull(connection, response); err != nil {
		return err
	}
	if response[0] != 'S' && response[0] != 'N' {
		return fmt.Errorf("unexpected PostgreSQL SSL response %q", response[0])
	}
	return nil
}

func waitForEndpointRemoval(t *testing.T, address string) {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		connection, err := net.DialTimeout("tcp", address, 250*time.Millisecond)
		if err != nil {
			return
		}
		_ = connection.Close()
		time.Sleep(100 * time.Millisecond)
	}
	t.Fatalf("removed container publication %s remained reachable", address)
}

func assertUnavailableThroughHostInterfaces(t *testing.T, hostPort int) {
	t.Helper()
	interfaceAddresses, err := net.InterfaceAddrs()
	if err != nil {
		t.Fatalf("list host interface addresses: %v", err)
	}

	checked := make([]string, 0)
	for _, interfaceAddress := range interfaceAddresses {
		ip, _, err := net.ParseCIDR(interfaceAddress.String())
		if err != nil || ip.To4() == nil || ip.IsLoopback() || ip.IsUnspecified() {
			continue
		}
		address := net.JoinHostPort(ip.String(), strconv.Itoa(hostPort))
		connection, err := net.DialTimeout("tcp", address, 500*time.Millisecond)
		if err == nil {
			_ = connection.Close()
			t.Fatalf("loopback publication was reachable through non-loopback host address %s", address)
		}
		checked = append(checked, address)
	}
	t.Logf("T029 non-loopback isolation: assigned port rejected on %d host interface address(es): %s", len(checked), strings.Join(checked, ", "))
}

func (binding publishedBinding) address() string {
	return net.JoinHostPort(binding.HostIP, strconv.Itoa(binding.HostPort))
}

func runDocker(t *testing.T, ctx context.Context, arguments ...string) string {
	t.Helper()
	output, err := exec.CommandContext(ctx, "docker", arguments...).CombinedOutput()
	if err != nil {
		t.Fatalf("docker %s failed: %v: %s", strings.Join(arguments, " "), err, strings.TrimSpace(string(output)))
	}
	return strings.TrimSpace(string(output))
}

func decodeDockerJSON(t *testing.T, output string, value any) {
	t.Helper()
	if err := json.Unmarshal([]byte(output), value); err != nil {
		t.Fatalf("decode Docker JSON: %v: %s", err, output)
	}
}
