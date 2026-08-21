//go:build integration

package integration_test

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/alereyleyva/codock/test/support"
)

type composeStream struct {
	path string
	data []byte
}

type composeStreamWriter struct {
	stream composeStream
	stop   chan struct{}
	done   chan error
}

func TestComposePrivateStreamsAndCanonicalLifecycleHandoff(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Minute)
	defer cancel()

	if err := support.RequireDocker(ctx); err != nil {
		t.Fatalf("T028 requires Docker: %v", err)
	}
	composeVersion, err := exec.CommandContext(ctx, "docker", "compose", "version", "--short").Output()
	if err != nil {
		t.Fatalf("T028 requires Docker Compose: %v", err)
	}

	projectRoot := t.TempDir()
	includedRoot := filepath.Join(projectRoot, "included")
	runtimeRoot := filepath.Join(includedRoot, "runtime")
	if err := os.MkdirAll(runtimeRoot, 0o700); err != nil {
		t.Fatalf("create fixture runtime directory: %v", err)
	}

	projectName := "codock-t028-" + randomHex(t, 6)
	envCredential := randomHex(t, 24)
	secretContent := []byte(randomHex(t, 32))
	secretDigest := sha256.Sum256(secretContent)
	bindMarkerPath := filepath.Join(runtimeRoot, "path-marker.txt")
	configSourcePath := filepath.Join(runtimeRoot, "probe.sh")
	secretSourcePath := filepath.Join(runtimeRoot, "probe.secret")
	probeScript := fmt.Sprintf(`set -eu
test "$BASE_EXTENDED" = "from-extends"
test "$INCLUDED_INTERPOLATED" = "from-include-env"
test -n "$ENV_FILE_CREDENTIAL"
test "$(sha256sum /run/secrets/probe-secret | cut -d ' ' -f 1)" = "%s"
test "$(pwd)" = "/runtime-data"
test "$(cat path-marker.txt)" = "runtime-path-ok"
`, hex.EncodeToString(secretDigest[:]))

	writePrivateFile(t, bindMarkerPath, []byte("runtime-path-ok\n"))
	writePrivateFile(t, configSourcePath, []byte(probeScript))
	writePrivateFile(t, secretSourcePath, secretContent)

	controlRoot := filepath.Join(projectRoot, "private-control")
	if err := os.Mkdir(controlRoot, 0o700); err != nil {
		t.Fatalf("create private control directory: %v", err)
	}
	rootComposePath := filepath.Join(controlRoot, "compose.yaml")
	includedComposePath := filepath.Join(controlRoot, "included.yaml")
	extendedComposePath := filepath.Join(controlRoot, "extended.yaml")
	includeEnvPath := filepath.Join(controlRoot, "include.env")
	serviceEnvPath := filepath.Join(controlRoot, "service.env")

	rootCompose := fmt.Sprintf(`include:
  - path:
      - %q
    project_directory: %q
    env_file:
      - %q
services:
  root-marker:
    image: ${SPIKE_IMAGE:?root interpolation env was not streamed}
    profiles: [control-only]
    environment:
      ROOT_INTERPOLATED: ${ROOT_INTERPOLATED:?root interpolation env was not streamed}
`, includedComposePath, includedRoot, includeEnvPath)
	includedCompose := fmt.Sprintf(`services:
  probe:
    extends:
      file: %q
      service: base
    environment:
      INCLUDED_INTERPOLATED: ${INCLUDED_INTERPOLATED:?include interpolation env was not streamed}
configs:
  probe-script:
    file: ./runtime/probe.sh
secrets:
  probe-secret:
    file: ./runtime/probe.secret
`, extendedComposePath)
	extendedCompose := fmt.Sprintf(`services:
  base:
    image: alpine:3.21
    working_dir: /runtime-data
    env_file:
      - %q
    environment:
      BASE_EXTENDED: from-extends
    command: ["/bin/sh", "/run/configs/probe-script"]
    configs:
      - source: probe-script
        target: /run/configs/probe-script
    secrets:
      - source: probe-secret
        target: probe-secret
    volumes:
      - type: bind
        source: ./runtime
        target: /runtime-data
        read_only: true
`, serviceEnvPath)

	controlStreams := []composeStream{
		{path: rootComposePath, data: []byte(rootCompose)},
		{path: includedComposePath, data: []byte(includedCompose)},
		{path: extendedComposePath, data: []byte(extendedCompose)},
		{path: includeEnvPath, data: []byte("INCLUDED_INTERPOLATED=from-include-env\n")},
		{path: serviceEnvPath, data: []byte("ENV_FILE_CREDENTIAL=" + envCredential + "\n")},
	}
	canonicalJSON, configStderr, err := runComposeWithStreamsAndEnvironment(
		ctx,
		controlStreams,
		map[string]string{"SPIKE_IMAGE": "alpine:3.21", "ROOT_INTERPOLATED": "from-root-env"},
		"--project-directory", projectRoot,
		"--project-name", projectName,
		"--profile", "control-only",
		"--file", rootComposePath,
		"config", "--format", "json",
	)
	if err != nil {
		t.Fatalf("capture canonical Compose model through private control streams: %v: %s", err, redact(configStderr, envCredential, string(secretContent)))
	}
	t.Log("captured canonical Compose model through the private include/extends/env control graph")

	model := decodeComposeModel(t, canonicalJSON)
	assertCanonicalEnvironment(t, model, "root-marker", "ROOT_INTERPOLATED", "from-root-env")
	assertCanonicalEnvironment(t, model, "probe", "BASE_EXTENDED", "from-extends")
	assertCanonicalEnvironment(t, model, "probe", "INCLUDED_INTERPOLATED", "from-include-env")
	assertCanonicalEnvironment(t, model, "probe", "ENV_FILE_CREDENTIAL", envCredential)
	assertCanonicalString(t, model, []string{"services", "root-marker", "image"}, "alpine:3.21")
	assertCanonicalString(t, model, []string{"configs", "probe-script", "file"}, configSourcePath)
	assertCanonicalString(t, model, []string{"secrets", "probe-secret", "file"}, secretSourcePath)
	assertCanonicalBindSource(t, model, "probe", filepath.Join(controlRoot, "runtime"))
	setCanonicalBindSource(t, model, "probe", runtimeRoot)

	if err := os.RemoveAll(controlRoot); err != nil {
		t.Fatalf("remove consumed private control graph: %v", err)
	}
	if err := os.Remove(configSourcePath); err != nil {
		t.Fatalf("remove captured config source: %v", err)
	}
	if err := os.Remove(secretSourcePath); err != nil {
		t.Fatalf("remove captured secret source: %v", err)
	}

	cleanupComposeProject := func() {
		cleanupCtx, cleanupCancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cleanupCancel()
		cleanupDockerProject(t, cleanupCtx, projectName)
	}
	defer cleanupComposeProject()

	lifecycleRoot := filepath.Join(projectRoot, "private-lifecycle")
	if err := os.Mkdir(lifecycleRoot, 0o700); err != nil {
		t.Fatalf("create private lifecycle directory: %v", err)
	}
	lifecycleComposePath := filepath.Join(lifecycleRoot, "canonical.json")
	deleteCanonicalValue(t, model, []string{"configs", "probe-script", "file"})
	setCanonicalString(t, model, []string{"configs", "probe-script", "content"}, strings.ReplaceAll(probeScript, "$", "$$"))
	deleteCanonicalValue(t, model, []string{"secrets", "probe-secret", "file"})
	setCanonicalString(t, model, []string{"secrets", "probe-secret", "environment"}, "CODOCK_T028_SECRET")
	lifecycleJSON, err := json.Marshal(model)
	if err != nil {
		t.Fatalf("encode in-memory canonical lifecycle model: %v", err)
	}

	lifecycleStreams := []composeStream{
		{path: lifecycleComposePath, data: lifecycleJSON},
	}
	_, upStderr, err := runComposeWithStreamsAndEnvironment(
		ctx,
		lifecycleStreams,
		map[string]string{"CODOCK_T028_SECRET": string(secretContent)},
		"--project-directory", projectRoot,
		"--project-name", projectName,
		"--file", lifecycleComposePath,
		"up", "--abort-on-container-exit", "--exit-code-from", "probe",
	)
	if err != nil {
		t.Fatalf("run lifecycle from canonical model and runtime streams: %v: %s", err, redact(upStderr, envCredential, string(secretContent)))
	}
	t.Log("canonical lifecycle up completed with config content and an environment-backed secret")

	downRoot := filepath.Join(projectRoot, "private-down")
	if err := os.Mkdir(downRoot, 0o700); err != nil {
		t.Fatalf("create private down directory: %v", err)
	}
	downComposePath := filepath.Join(downRoot, "canonical.json")
	downJSON, err := json.Marshal(model)
	if err != nil {
		t.Fatalf("encode canonical down model: %v", err)
	}
	_, downStderr, err := runComposeWithStreams(
		ctx,
		[]composeStream{
			{path: downComposePath, data: downJSON},
		},
		"--project-directory", projectRoot,
		"--project-name", projectName,
		"--file", downComposePath,
		"down", "--remove-orphans", "--volumes",
	)
	if err != nil {
		t.Fatalf("run down from a fresh canonical stream: %v: %s", err, redact(downStderr, envCredential, string(secretContent)))
	}
	t.Log("canonical lifecycle down completed")
	if err := os.RemoveAll(lifecycleRoot); err != nil {
		t.Fatalf("remove private lifecycle inputs: %v", err)
	}
	if err := os.RemoveAll(downRoot); err != nil {
		t.Fatalf("remove private down stream: %v", err)
	}

	assertDockerProjectAbsent(t, ctx, projectName)
	t.Logf("T028 PASS: Docker Compose %s consumed 5 private control streams, an in-memory interpolation environment, and a canonical lifecycle stream; config content and the environment-backed secret required no Codock credential files", strings.TrimSpace(string(composeVersion)))
}

func runComposeWithStreams(ctx context.Context, streams []composeStream, args ...string) ([]byte, string, error) {
	return runComposeWithStreamsAndEnvironment(ctx, streams, nil, args...)
}

func runComposeWithStreamsAndEnvironment(ctx context.Context, streams []composeStream, environment map[string]string, args ...string) ([]byte, string, error) {
	writers := make([]composeStreamWriter, 0, len(streams))
	for _, stream := range streams {
		if err := syscall.Mkfifo(stream.path, 0o600); err != nil {
			return nil, "", fmt.Errorf("create FIFO %s: %w", filepath.Base(stream.path), err)
		}
		writer := composeStreamWriter{stream: stream, stop: make(chan struct{}), done: make(chan error, 1)}
		writers = append(writers, writer)
		go serveComposeStream(writer)
	}

	command := exec.CommandContext(ctx, "docker", append([]string{"compose"}, args...)...)
	if environment != nil {
		command.Env = append(os.Environ(), environmentEntries(environment)...)
	}
	var stdout bytes.Buffer
	var stderr bytes.Buffer
	command.Stdout = &stdout
	command.Stderr = &stderr
	commandErr := command.Run()
	streamErr := finishComposeStreamWriters(writers)
	if commandErr != nil {
		return stdout.Bytes(), stderr.String(), commandErr
	}
	if streamErr != nil {
		return stdout.Bytes(), stderr.String(), streamErr
	}
	return stdout.Bytes(), stderr.String(), nil
}

func environmentEntries(environment map[string]string) []string {
	entries := make([]string, 0, len(environment))
	for name, value := range environment {
		entries = append(entries, name+"="+value)
	}
	return entries
}

func finishComposeStreamWriters(writers []composeStreamWriter) error {
	for _, writer := range writers {
		close(writer.stop)
	}
	readers := make([]*os.File, 0, len(writers))
	for _, writer := range writers {
		reader, err := os.OpenFile(writer.stream.path, os.O_RDONLY|syscall.O_NONBLOCK, 0o600)
		if err == nil {
			readers = append(readers, reader)
		}
	}
	defer func() {
		for _, reader := range readers {
			_ = reader.Close()
		}
	}()

	for _, writer := range writers {
		select {
		case err := <-writer.done:
			if err != nil {
				return fmt.Errorf("stream %s: %w", filepath.Base(writer.stream.path), err)
			}
		case <-time.After(5 * time.Second):
			return fmt.Errorf("stream %s writer did not finish", filepath.Base(writer.stream.path))
		}
	}
	return nil
}

func serveComposeStream(writer composeStreamWriter) {
	for {
		file, err := os.OpenFile(writer.stream.path, os.O_WRONLY, 0o600)
		if err != nil {
			writer.done <- err
			return
		}
		select {
		case <-writer.stop:
			_ = file.Close()
			writer.done <- nil
			return
		default:
		}
		_, writeErr := file.Write(writer.stream.data)
		closeErr := file.Close()
		if writeErr != nil {
			writer.done <- writeErr
			return
		}
		if closeErr != nil {
			writer.done <- closeErr
			return
		}
		if err := waitForComposeStreamReaderClose(writer); err != nil {
			writer.done <- err
			return
		}
	}
}

func waitForComposeStreamReaderClose(writer composeStreamWriter) error {
	for {
		descriptor, err := syscall.Open(writer.stream.path, syscall.O_WRONLY|syscall.O_NONBLOCK, 0o600)
		if errors.Is(err, syscall.ENXIO) {
			return nil
		}
		if err != nil {
			return err
		}
		_ = syscall.Close(descriptor)
		select {
		case <-writer.stop:
			return nil
		case <-time.After(time.Millisecond):
		}
	}
}

func decodeComposeModel(t *testing.T, data []byte) map[string]any {
	t.Helper()
	var model map[string]any
	if err := json.Unmarshal(data, &model); err != nil {
		t.Fatalf("decode canonical Compose JSON: %v", err)
	}
	return model
}

func assertCanonicalEnvironment(t *testing.T, model map[string]any, service, name, expected string) {
	t.Helper()
	assertCanonicalString(t, model, []string{"services", service, "environment", name}, expected)
}

func assertCanonicalString(t *testing.T, model map[string]any, path []string, expected string) {
	t.Helper()
	value := canonicalValue(t, model, path)
	actual, ok := value.(string)
	if !ok || actual != expected {
		t.Fatalf("canonical field %s did not have the expected value", strings.Join(path, "."))
	}
}

func setCanonicalString(t *testing.T, model map[string]any, path []string, value string) {
	t.Helper()
	parent := canonicalObject(t, model, path[:len(path)-1])
	parent[path[len(path)-1]] = value
}

func deleteCanonicalValue(t *testing.T, model map[string]any, path []string) {
	t.Helper()
	parent := canonicalObject(t, model, path[:len(path)-1])
	delete(parent, path[len(path)-1])
}

func canonicalValue(t *testing.T, model map[string]any, path []string) any {
	t.Helper()
	parent := canonicalObject(t, model, path[:len(path)-1])
	value, exists := parent[path[len(path)-1]]
	if !exists {
		t.Fatalf("canonical model omitted %s", strings.Join(path, "."))
	}
	return value
}

func canonicalObject(t *testing.T, model map[string]any, path []string) map[string]any {
	t.Helper()
	current := model
	for index, name := range path {
		value, exists := current[name]
		if !exists {
			t.Fatalf("canonical model omitted %s", strings.Join(path[:index+1], "."))
		}
		next, ok := value.(map[string]any)
		if !ok {
			t.Fatalf("canonical field %s is not an object", strings.Join(path[:index+1], "."))
		}
		current = next
	}
	return current
}

func assertCanonicalBindSource(t *testing.T, model map[string]any, service, expected string) {
	t.Helper()
	volumesValue := canonicalValue(t, model, []string{"services", service, "volumes"})
	volumes, ok := volumesValue.([]any)
	if !ok {
		t.Fatalf("canonical service %s volumes is not a list", service)
	}
	var actualSources []string
	for _, volumeValue := range volumes {
		volume, ok := volumeValue.(map[string]any)
		if source, ok := volume["source"].(string); ok {
			actualSources = append(actualSources, source)
		}
		if ok && volume["type"] == "bind" && volume["source"] == expected && volume["target"] == "/runtime-data" {
			return
		}
	}
	t.Fatalf("canonical service %s bind sources %v, want %s", service, actualSources, expected)
}

func setCanonicalBindSource(t *testing.T, model map[string]any, service, source string) {
	t.Helper()
	volumesValue := canonicalValue(t, model, []string{"services", service, "volumes"})
	volumes, ok := volumesValue.([]any)
	if !ok {
		t.Fatalf("canonical service %s volumes is not a list", service)
	}
	for _, volumeValue := range volumes {
		volume, ok := volumeValue.(map[string]any)
		if ok && volume["type"] == "bind" && volume["target"] == "/runtime-data" {
			volume["source"] = source
			return
		}
	}
	t.Fatalf("canonical service %s omitted the runtime bind", service)
}

func cleanupDockerProject(t *testing.T, ctx context.Context, projectName string) {
	t.Helper()
	containerIDs, _ := exec.CommandContext(ctx, "docker", "container", "ls", "--all", "--quiet", "--filter", "label=com.docker.compose.project="+projectName).Output()
	if ids := strings.Fields(string(containerIDs)); len(ids) > 0 {
		args := append([]string{"container", "rm", "--force"}, ids...)
		if output, err := exec.CommandContext(ctx, "docker", args...).CombinedOutput(); err != nil {
			t.Errorf("fallback container cleanup failed: %v: %s", err, output)
		}
	}
	networkIDs, _ := exec.CommandContext(ctx, "docker", "network", "ls", "--quiet", "--filter", "label=com.docker.compose.project="+projectName).Output()
	if ids := strings.Fields(string(networkIDs)); len(ids) > 0 {
		args := append([]string{"network", "rm"}, ids...)
		if output, err := exec.CommandContext(ctx, "docker", args...).CombinedOutput(); err != nil {
			t.Errorf("fallback network cleanup failed: %v: %s", err, output)
		}
	}
	volumeIDs, _ := exec.CommandContext(ctx, "docker", "volume", "ls", "--quiet", "--filter", "label=com.docker.compose.project="+projectName).Output()
	if ids := strings.Fields(string(volumeIDs)); len(ids) > 0 {
		args := append([]string{"volume", "rm", "--force"}, ids...)
		if output, err := exec.CommandContext(ctx, "docker", args...).CombinedOutput(); err != nil {
			t.Errorf("fallback volume cleanup failed: %v: %s", err, output)
		}
	}
}

func assertDockerProjectAbsent(t *testing.T, ctx context.Context, projectName string) {
	t.Helper()
	for _, resource := range []string{"container", "network", "volume"} {
		output, err := exec.CommandContext(ctx, "docker", resource, "ls", "--quiet", "--filter", "label=com.docker.compose.project="+projectName).CombinedOutput()
		if err != nil {
			t.Fatalf("inspect Compose %s cleanup: %v: %s", resource, err, output)
		}
		if strings.TrimSpace(string(output)) != "" {
			t.Fatalf("Compose project cleanup left a %s behind", resource)
		}
	}
}

func writePrivateFile(t *testing.T, path string, content []byte) {
	t.Helper()
	if err := os.WriteFile(path, content, 0o600); err != nil {
		t.Fatalf("write private fixture %s: %v", filepath.Base(path), err)
	}
}

func randomHex(t *testing.T, byteCount int) string {
	t.Helper()
	value := make([]byte, byteCount)
	if _, err := rand.Read(value); err != nil {
		t.Fatalf("generate private fixture value: %v", err)
	}
	return hex.EncodeToString(value)
}

func redact(message string, values ...string) string {
	for _, value := range values {
		message = strings.ReplaceAll(message, value, "[REDACTED]")
	}
	return strings.TrimSpace(message)
}
