//go:build integration

package integration_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"os/exec"
	"strings"
	"testing"

	"github.com/alereyleyva/codock/internal/cli"
	"github.com/alereyleyva/codock/internal/daemon"
	"github.com/alereyleyva/codock/internal/domain"
)

func TestMachineOutputProcessContainsOneJSONValueAndNoDiagnostics(t *testing.T) {
	command := exec.Command(os.Args[0], "-test.run=^TestMachineOutputProcessHelper$")
	command.Env = append(os.Environ(), "CODOCK_MACHINE_OUTPUT_HELPER=ps")
	var stdout, stderr bytes.Buffer
	command.Stdout = &stdout
	command.Stderr = &stderr
	if err := command.Run(); err != nil {
		t.Fatalf("machine-output process: %v; stderr = %q", err, stderr.String())
	}
	if stderr.Len() != 0 {
		t.Fatalf("machine output wrote diagnostics to stderr: %q", stderr.String())
	}
	var value any
	decoder := json.NewDecoder(bytes.NewReader(stdout.Bytes()))
	if err := decoder.Decode(&value); err != nil {
		t.Fatalf("decode stdout: %v; stdout = %q", err, stdout.String())
	}
	if err := decoder.Decode(&value); !errors.Is(err, io.EOF) {
		t.Fatalf("stdout contains more than one JSON value: %v; stdout = %q", err, stdout.String())
	}
	if strings.Contains(stdout.String(), "progress") {
		t.Fatalf("stdout contains progress text: %q", stdout.String())
	}
}

func TestMachineOutputProcessWritesErrorsOnlyToStandardError(t *testing.T) {
	command := exec.Command(os.Args[0], "-test.run=^TestMachineOutputProcessHelper$")
	command.Env = append(os.Environ(), "CODOCK_MACHINE_OUTPUT_HELPER=error")
	var stdout, stderr bytes.Buffer
	command.Stdout = &stdout
	command.Stderr = &stderr
	err := command.Run()
	var exitError *exec.ExitError
	if !errors.As(err, &exitError) || exitError.ExitCode() != 2 {
		t.Fatalf("error process = %v, want exit 2", err)
	}
	if stdout.Len() != 0 || !strings.Contains(stderr.String(), "Usage: codock ps") {
		t.Fatalf("stdout = %q, stderr = %q", stdout.String(), stderr.String())
	}
}

func TestMachineOutputProcessHelper(t *testing.T) {
	mode := os.Getenv("CODOCK_MACHINE_OUTPUT_HELPER")
	if mode == "" {
		return
	}
	client := machineClientStub{}
	args := []string{"ps", "--json"}
	if mode == "error" {
		args = []string{"ps", "--project", "Payments", "--json"}
	}
	os.Exit(cli.RunWithClient(context.Background(), args, os.Stdout, os.Stderr, client))
}

type machineClientStub struct{}

func (machineClientStub) SubmitUp(context.Context, daemon.UpRequest) (daemon.OperationAcceptedResponse, error) {
	return daemon.OperationAcceptedResponse{}, errors.New("unexpected up")
}

func (machineClientStub) SubmitDown(context.Context, daemon.DownRequest) (daemon.OperationAcceptedResponse, error) {
	return daemon.OperationAcceptedResponse{}, errors.New("unexpected down")
}

func (machineClientStub) Operation(context.Context, string) (daemon.OperationResponse, error) {
	return daemon.OperationResponse{}, errors.New("unexpected operation")
}

func (machineClientStub) ListEnvironments(context.Context, string, string) (daemon.EnvironmentListResponse, error) {
	return daemon.EnvironmentListResponse{Environments: []daemon.EnvironmentResponse{{ID: "environment", Project: "payments", Environment: "main", ComposeProjectName: "payments", Status: domain.EnvironmentStatusReady, Services: []daemon.ServiceResponse{}}}}, nil
}

func (machineClientStub) Endpoint(context.Context, string, string) (daemon.EndpointResponse, error) {
	return daemon.EndpointResponse{}, errors.New("unexpected endpoint")
}
