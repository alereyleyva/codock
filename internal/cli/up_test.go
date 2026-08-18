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

func TestUpJSONWritesOneResultAndProgressSeparately(t *testing.T) {
	client := &upClientStub{responses: []daemon.OperationResponse{{ID: "operation", Status: domain.OperationStatusRunning, Phase: "compose"}, readyOperation()}}
	var stdout, stderr bytes.Buffer
	code := runUp(context.Background(), []string{"--json"}, &stdout, &stderr, upDependencies{
		discover: func(string) (manifest.Discovery, error) {
			return manifest.Discovery{RootPath: "/project", ManifestPath: "/project/codock.yaml"}, nil
		},
		client:    client,
		requestID: func() string { return "request" },
	})
	if code != 0 {
		t.Fatalf("exit code = %d, stderr = %q", code, stderr.String())
	}
	var value map[string]any
	decoder := json.NewDecoder(bytes.NewReader(stdout.Bytes()))
	if err := decoder.Decode(&value); err != nil {
		t.Fatalf("decode stdout: %v", err)
	}
	if decoder.Decode(&value) == nil {
		t.Fatal("stdout contains more than one JSON value")
	}
	if strings.Contains(stdout.String(), "codock up: compose") || !strings.Contains(stderr.String(), "codock up: compose") {
		t.Fatalf("stdout = %q, stderr = %q", stdout.String(), stderr.String())
	}
	if strings.Contains(stdout.String(), "49152") {
		t.Fatalf("stdout exposed an internal port: %q", stdout.String())
	}
}

func TestUpExitCodesFollowEnvironmentStatus(t *testing.T) {
	for _, test := range []struct {
		status domain.EnvironmentStatus
		code   int
	}{{domain.EnvironmentStatusReady, 0}, {domain.EnvironmentStatusDegraded, 3}, {domain.EnvironmentStatusFailed, 1}} {
		t.Run(string(test.status), func(t *testing.T) {
			operation := readyOperation()
			operation.Result.EnvironmentStatus = test.status
			client := &upClientStub{responses: []daemon.OperationResponse{operation}}
			code := runUp(context.Background(), nil, &bytes.Buffer{}, &bytes.Buffer{}, upDependencies{
				discover: func(string) (manifest.Discovery, error) {
					return manifest.Discovery{RootPath: "/project", ManifestPath: "/project/codock.yaml"}, nil
				},
				client: client, requestID: func() string { return "request" },
			})
			if code != test.code {
				t.Fatalf("exit code = %d, want %d", code, test.code)
			}
		})
	}
}

func TestUpDiscoveryFailureIsUsageFailure(t *testing.T) {
	var stderr bytes.Buffer
	code := runUp(context.Background(), nil, &bytes.Buffer{}, &stderr, upDependencies{
		discover: func(string) (manifest.Discovery, error) { return manifest.Discovery{}, errors.New("not found") },
		client:   &upClientStub{}, requestID: func() string { return "request" },
	})
	if code != 2 || !strings.Contains(stderr.String(), "codock.yaml") {
		t.Fatalf("exit code = %d, stderr = %q", code, stderr.String())
	}
}

type upClientStub struct {
	responses []daemon.OperationResponse
	index     int
}

func (client *upClientStub) SubmitUp(context.Context, daemon.UpRequest) (daemon.OperationAcceptedResponse, error) {
	return daemon.OperationAcceptedResponse{OperationID: "operation", Status: domain.OperationStatusQueued, Project: "project", Environment: "main", TargetGeneration: 1}, nil
}

func (client *upClientStub) Operation(context.Context, string) (daemon.OperationResponse, error) {
	response := client.responses[client.index]
	if client.index < len(client.responses)-1 {
		client.index++
	}
	return response, nil
}

func readyOperation() daemon.OperationResponse {
	return daemon.OperationResponse{
		ID: "operation", Status: domain.OperationStatusSucceeded, Project: "project", Environment: "main", ComposeProjectName: "project",
		Result: &daemon.OperationResult{EnvironmentStatus: domain.EnvironmentStatusReady, Endpoints: []daemon.EndpointResponse{{Name: "db", Service: "postgres", Kind: domain.EndpointKindTCP, Status: domain.EndpointStatusAvailable, Host: "db.project.dev.test", Port: 5432, Scheme: "postgresql"}}},
	}
}
