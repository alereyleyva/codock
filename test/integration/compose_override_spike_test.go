//go:build integration

package integration_test

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/alereyleyva/codock/test/support"
)

type composeModel struct {
	Services map[string]composeService `json:"services"`
}

type composeService struct {
	Image    string            `json:"image"`
	Profiles []string          `json:"profiles"`
	Labels   map[string]string `json:"labels"`
	Ports    []composePort     `json:"ports"`
}

type composePort struct {
	Target    int    `json:"target"`
	Published string `json:"published"`
	HostIP    string `json:"host_ip"`
	Protocol  string `json:"protocol"`
}

type composeProject struct {
	name     string
	response string
	port     int
}

func TestComposeOverrideSpike(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()

	dockerVersion := commandOutput(t, ctx, "", nil, "docker", "version", "--format", "client={{.Client.Version}} server={{.Server.Version}}")
	composeVersion := commandOutput(t, ctx, "", nil, "docker", "compose", "version")
	dockerContext := commandOutput(t, ctx, "", nil, "docker", "context", "show")
	t.Logf("Docker %s; %s; context=%s", dockerVersion, composeVersion, dockerContext)

	root := support.Project(t, map[string]string{
		"compose.yaml": `services:
  web:
    image: busybox:1.37.0
    profiles:
      - spike
    environment:
      SPIKE_RESPONSE: ${SPIKE_RESPONSE:?set SPIKE_RESPONSE}
    command:
      - sh
      - -c
      - mkdir -p /www && printf '%s\n' "$$SPIKE_RESPONSE" > /www/index.html && exec httpd -f -p 8080 -h /www
`,
		"compose.ports.yaml": `services:
  web:
    labels:
      codock.spike.source: multiple-files
    ports:
      - "18080:8080"
      - "18081:8081"
`,
		"codock.override.yaml": `services:
  web:
    ports: !override
      - target: 8080
        host_ip: 127.0.0.1
        protocol: tcp
`,
	})

	sourceFiles := []string{
		filepath.Join(root, "compose.yaml"),
		filepath.Join(root, "compose.ports.yaml"),
	}
	overrideFile := filepath.Join(root, "codock.override.yaml")
	allFiles := append(append([]string{}, sourceFiles...), overrideFile)
	checksums := fileChecksums(t, allFiles)
	t.Cleanup(func() {
		assertFileChecksums(t, checksums)
	})

	projectPrefix := fmt.Sprintf("codock-t027-%d-%d", os.Getpid(), time.Now().UnixNano())
	modelProject := projectPrefix + "-model"
	sourceModel := composeConfig(t, ctx, root, modelProject, "model", sourceFiles)
	assertFixedSourcePorts(t, sourceModel.Services["web"].Ports)

	effectiveModel := composeConfig(t, ctx, root, modelProject, "model", allFiles)
	assertEffectiveComposeModel(t, effectiveModel)

	projects := []composeProject{
		{name: projectPrefix + "-a", response: "project-a"},
		{name: projectPrefix + "-b", response: "project-b"},
	}
	cleaned := false
	t.Cleanup(func() {
		if cleaned {
			return
		}
		if err := removeComposeProjects(root, allFiles, projects); err != nil {
			t.Errorf("clean Compose resources: %v", err)
		}
	})

	for i := range projects {
		composeOutput(t, ctx, root, projects[i], allFiles, "up", "-d")
	}

	for i := range projects {
		publication := composeOutput(t, ctx, root, projects[i], allFiles, "port", "web", "8080")
		host, portText, err := net.SplitHostPort(publication)
		if err != nil {
			t.Fatalf("parse %s publication %q: %v", projects[i].name, publication, err)
		}
		port, err := strconv.Atoi(portText)
		if err != nil || port == 0 {
			t.Fatalf("parse %s published port %q: %v", projects[i].name, portText, err)
		}
		if host != "127.0.0.1" {
			t.Fatalf("%s host IP = %q, want 127.0.0.1", projects[i].name, host)
		}
		if port == 18080 || port == 18081 {
			t.Fatalf("%s retained fixed source port %d", projects[i].name, port)
		}
		projects[i].port = port
	}
	if projects[0].port == projects[1].port {
		t.Fatalf("simultaneous projects received the same published port %d", projects[0].port)
	}

	for _, project := range projects {
		if err := waitForHTTPResponse(ctx, project.port, project.response); err != nil {
			t.Fatalf("verify %s through 127.0.0.1:%d: %v", project.name, project.port, err)
		}
		t.Logf("%s responded with %q through 127.0.0.1:%d", project.name, project.response, project.port)
	}

	if err := removeComposeProjects(root, allFiles, projects); err != nil {
		t.Fatalf("clean Compose resources: %v", err)
	}
	cleaned = true
	assertNoComposeResources(t, ctx, projects)
	assertFileChecksums(t, checksums)
	for _, path := range allFiles {
		t.Logf("SHA-256 %s %s", filepath.Base(path), checksums[path])
	}
}

func composeConfig(t *testing.T, ctx context.Context, root, project, response string, files []string) composeModel {
	t.Helper()
	output := composeOutput(t, ctx, root, composeProject{name: project, response: response}, files, "config", "--format", "json")
	var model composeModel
	if err := json.Unmarshal([]byte(output), &model); err != nil {
		t.Fatalf("decode Compose model: %v\n%s", err, output)
	}
	return model
}

func assertFixedSourcePorts(t *testing.T, ports []composePort) {
	t.Helper()
	fixed := map[string]int{"18080": 8080, "18081": 8081}
	if len(ports) != len(fixed) {
		t.Fatalf("source ports = %+v, want two fixed publications", ports)
	}
	for _, port := range ports {
		if target, ok := fixed[port.Published]; !ok || target != port.Target {
			t.Fatalf("unexpected source publication %+v", port)
		}
	}
}

func assertEffectiveComposeModel(t *testing.T, model composeModel) {
	t.Helper()
	service, ok := model.Services["web"]
	if !ok {
		t.Fatal("effective Compose model omitted web service")
	}
	if service.Image != "busybox:1.37.0" {
		t.Fatalf("effective image = %q, want busybox:1.37.0", service.Image)
	}
	if len(service.Profiles) != 1 || service.Profiles[0] != "spike" {
		t.Fatalf("effective profiles = %v, want [spike]", service.Profiles)
	}
	if service.Labels["codock.spike.source"] != "multiple-files" {
		t.Fatalf("effective labels = %v, missing second source file label", service.Labels)
	}
	if len(service.Ports) != 1 {
		t.Fatalf("effective ports = %+v, want one !override publication", service.Ports)
	}
	port := service.Ports[0]
	if port.Target != 8080 || port.HostIP != "127.0.0.1" || port.Protocol != "tcp" {
		t.Fatalf("effective publication = %+v, want loopback TCP target 8080", port)
	}
	if port.Published != "" && port.Published != "0" {
		t.Fatalf("effective publication retained fixed host port %+v", port)
	}
}

func composeOutput(t *testing.T, ctx context.Context, root string, project composeProject, files []string, command ...string) string {
	t.Helper()
	args := composeArgs(root, project.name, files, command...)
	return commandOutput(t, ctx, root, composeEnvironment(project.response), "docker", args...)
}

func composeArgs(root, project string, files []string, command ...string) []string {
	args := []string{"compose", "--project-name", project, "--project-directory", root, "--profile", "spike"}
	for _, file := range files {
		args = append(args, "-f", file)
	}
	return append(args, command...)
}

func composeEnvironment(response string) []string {
	environment := make([]string, 0, len(os.Environ())+1)
	for _, variable := range os.Environ() {
		name, _, _ := strings.Cut(variable, "=")
		if strings.HasPrefix(name, "COMPOSE_") || name == "SPIKE_RESPONSE" {
			continue
		}
		environment = append(environment, variable)
	}
	return append(environment, "SPIKE_RESPONSE="+response)
}

func commandOutput(t *testing.T, ctx context.Context, dir string, environment []string, name string, args ...string) string {
	t.Helper()
	if _, err := exec.LookPath(name); err != nil {
		t.Fatalf("required command %s is unavailable: %v", name, err)
	}
	command := exec.CommandContext(ctx, name, args...)
	command.Dir = dir
	if environment != nil {
		command.Env = environment
	}
	output, err := command.CombinedOutput()
	if err != nil {
		t.Fatalf("%s %s failed: %v\n%s", name, strings.Join(args, " "), err, output)
	}
	return strings.TrimSpace(string(output))
}

func removeComposeProjects(root string, files []string, projects []composeProject) error {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	var cleanupErrors []error
	for _, project := range projects {
		args := composeArgs(root, project.name, files, "down", "--volumes", "--remove-orphans", "--timeout", "0")
		command := exec.CommandContext(ctx, "docker", args...)
		command.Dir = root
		command.Env = composeEnvironment(project.response)
		if output, err := command.CombinedOutput(); err != nil {
			cleanupErrors = append(cleanupErrors, fmt.Errorf("%s: %w: %s", project.name, err, strings.TrimSpace(string(output))))
		}
	}
	return errors.Join(cleanupErrors...)
}

func assertNoComposeResources(t *testing.T, ctx context.Context, projects []composeProject) {
	t.Helper()
	for _, project := range projects {
		for _, resource := range []struct {
			name string
			args []string
		}{
			{name: "containers", args: []string{"ps", "-aq", "--filter", "label=com.docker.compose.project=" + project.name}},
			{name: "networks", args: []string{"network", "ls", "-q", "--filter", "label=com.docker.compose.project=" + project.name}},
		} {
			if output := commandOutput(t, ctx, "", nil, "docker", resource.args...); output != "" {
				t.Fatalf("cleanup left %s for %s: %s", resource.name, project.name, output)
			}
		}
	}
}

func waitForHTTPResponse(ctx context.Context, port int, expected string) error {
	deadline := time.Now().Add(45 * time.Second)
	client := &http.Client{
		Transport: &http.Transport{Proxy: nil},
		Timeout:   time.Second,
	}
	defer client.CloseIdleConnections()
	var lastResult string
	for time.Now().Before(deadline) {
		request, err := http.NewRequestWithContext(ctx, http.MethodGet, "http://"+net.JoinHostPort("127.0.0.1", strconv.Itoa(port)), nil)
		if err != nil {
			return err
		}
		response, err := client.Do(request)
		if err == nil {
			body, readErr := io.ReadAll(response.Body)
			_ = response.Body.Close()
			if readErr == nil && response.StatusCode == http.StatusOK && strings.TrimSpace(string(body)) == expected {
				return nil
			}
			lastResult = fmt.Sprintf("status=%s body=%q read_error=%v", response.Status, body, readErr)
		} else {
			lastResult = err.Error()
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(200 * time.Millisecond):
		}
	}
	return fmt.Errorf("timed out waiting for %q; last result: %s", expected, lastResult)
}

func fileChecksums(t *testing.T, paths []string) map[string]string {
	t.Helper()
	checksums := make(map[string]string, len(paths))
	for _, path := range paths {
		content, err := os.ReadFile(path)
		if err != nil {
			t.Fatalf("read %s: %v", path, err)
		}
		digest := sha256.Sum256(content)
		checksums[path] = hex.EncodeToString(digest[:])
	}
	return checksums
}

func assertFileChecksums(t *testing.T, expected map[string]string) {
	t.Helper()
	paths := make([]string, 0, len(expected))
	for path := range expected {
		paths = append(paths, path)
	}
	actual := fileChecksums(t, paths)
	for path, checksum := range expected {
		if actual[path] != checksum {
			t.Errorf("source checksum changed for %s: got %s, want %s", path, actual[path], checksum)
		}
	}
}
