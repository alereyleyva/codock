package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/alereyleyva/codock/internal/daemon"
	"github.com/alereyleyva/codock/internal/domain"
	"github.com/alereyleyva/codock/internal/manifest"
)

func TestDownDiscoversRootAndRendersPreservedData(t *testing.T) {
	client := &downClientStub{responses: []daemon.OperationResponse{{ID: "operation", Status: domain.OperationStatusRunning, Phase: "compose"}, stoppedOperation()}}
	var stdout, stderr bytes.Buffer
	code := runDown(context.Background(), []string{"--json"}, &stdout, &stderr, downDependencies{
		discover: func(string) (manifest.Discovery, error) {
			return manifest.Discovery{RootPath: "/project", ManifestPath: "/project/codock.yaml"}, nil
		},
		client: client, requestID: func() string { return "request" },
	})
	if code != 0 {
		t.Fatalf("exit code = %d, stderr = %q", code, stderr.String())
	}
	if client.request.ProjectRoot != "/project" || client.request.Project != "" {
		t.Fatalf("request = %#v", client.request)
	}
	var output map[string]any
	if err := json.Unmarshal(stdout.Bytes(), &output); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(stdout.String(), "project_data") || !strings.Contains(stderr.String(), "codock down: compose") {
		t.Fatalf("stdout = %q stderr = %q", stdout.String(), stderr.String())
	}
}

func TestDownUsesExplicitProjectWhenDiscoveryIsUnavailable(t *testing.T) {
	client := &downClientStub{responses: []daemon.OperationResponse{stoppedOperation()}}
	code := runDown(context.Background(), []string{"--project", "project", "--forget"}, &bytes.Buffer{}, &bytes.Buffer{}, downDependencies{
		discover: func(string) (manifest.Discovery, error) { return manifest.Discovery{}, errors.New("missing") },
		client:   client, requestID: func() string { return "request" },
	})
	if code != 0 || client.request.Project != "project" || client.request.ProjectRoot != "" || !client.request.Forget {
		t.Fatalf("exit = %d request = %#v", code, client.request)
	}
}

func TestDownRefusesAmbiguousSelectionAndMapsPartialExit(t *testing.T) {
	var stderr bytes.Buffer
	code := runDown(context.Background(), nil, &bytes.Buffer{}, &stderr, downDependencies{
		discover: func(string) (manifest.Discovery, error) { return manifest.Discovery{}, errors.New("missing") },
		client:   &downClientStub{}, requestID: func() string { return "request" },
	})
	if code != 2 || !strings.Contains(stderr.String(), "--project") {
		t.Fatalf("exit = %d stderr = %q", code, stderr.String())
	}

	partial := stoppedOperation()
	partial.Result.EnvironmentStatus = domain.EnvironmentStatusDegraded
	client := &downClientStub{responses: []daemon.OperationResponse{partial}}
	code = runDown(context.Background(), []string{"--project", "project"}, &bytes.Buffer{}, &bytes.Buffer{}, downDependencies{
		discover: func(string) (manifest.Discovery, error) { return manifest.Discovery{}, errors.New("missing") },
		client:   client, requestID: func() string { return "request" },
	})
	if code != 3 {
		t.Fatalf("partial exit = %d, want 3", code)
	}
}

type downClientStub struct {
	request   daemon.DownRequest
	responses []daemon.OperationResponse
	index     int
}

func (client *downClientStub) SubmitDown(_ context.Context, request daemon.DownRequest) (daemon.OperationAcceptedResponse, error) {
	client.request = request
	return daemon.OperationAcceptedResponse{OperationID: "operation", Status: domain.OperationStatusQueued}, nil
}

func (client *downClientStub) Operation(context.Context, string) (daemon.OperationResponse, error) {
	response := client.responses[client.index]
	if client.index < len(client.responses)-1 {
		client.index++
	}
	return response, nil
}

func stoppedOperation() daemon.OperationResponse {
	return daemon.OperationResponse{
		ID: "operation", Action: domain.OperationActionDown, Status: domain.OperationStatusSucceeded,
		Project: "project", Environment: "main", ComposeProjectName: "project",
		Result: &daemon.OperationResult{EnvironmentStatus: domain.EnvironmentStatusStopped, PreservedVolumes: []string{"project_data"}, AllocationsRetained: true},
	}
}
