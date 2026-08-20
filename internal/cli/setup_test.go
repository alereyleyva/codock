package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/alereyleyva/codock/internal/app"
	"github.com/alereyleyva/codock/internal/daemon"
	"github.com/alereyleyva/codock/internal/domain"
	"github.com/alereyleyva/codock/internal/hosthelper"
	"github.com/alereyleyva/codock/internal/reconcile"
)

func TestSetupShowsPreviewBeforeNarrowElevationAndHumanResult(t *testing.T) {
	client := &setupClientStub{preview: daemon.SetupPreviewResponse{
		Checks: []reconcile.SetupCheck{{Name: "docker_engine", Status: reconcile.SetupCheckOK, Message: "Docker is available"}},
		Changes: []daemon.SetupPreviewChange{
			{Name: "private_paths", Description: "Initialize private paths", Status: reconcile.SetupChangePending},
			{Name: "host_helper", Description: "Enroll the trusted host helper", Privileged: true, Status: reconcile.SetupChangePending, Elevation: &reconcile.ElevationRequest{Executable: "/trusted/codock-host-helper", Arguments: []string{"enroll"}}},
		},
	}}
	var events []string
	client.events = &events
	var stdout, stderr bytes.Buffer
	exit := runSetup(context.Background(), nil, &stdout, &stderr, setupDependencies{
		client: client, requestID: func() string { return "request-1" }, wait: func(context.Context) error { return nil },
		elevate: func(_ context.Context, request reconcile.ElevationRequest) error {
			events = append(events, "elevate:"+request.Executable)
			return nil
		},
	})
	if exit != 0 || stderr.Len() != 0 {
		t.Fatalf("exit=%d stdout=%q stderr=%q", exit, stdout.String(), stderr.String())
	}
	if !strings.Contains(stdout.String(), "Setup preview:") || !strings.Contains(stdout.String(), "Enroll the trusted host helper") || !strings.HasSuffix(stdout.String(), "Codock setup is ready.\nDaily commands run as the current user.\n") {
		t.Fatalf("stdout = %q", stdout.String())
	}
	wantEvents := []string{"preview", "elevate:/trusted/codock-host-helper", "submit", "poll"}
	if strings.Join(events, "|") != strings.Join(wantEvents, "|") {
		t.Fatalf("events = %v, want %v", events, wantEvents)
	}
}

func TestSetupJSONWritesExactlyOneResultToStdoutAndNoPreviewText(t *testing.T) {
	client := &setupClientStub{preview: daemon.SetupPreviewResponse{
		Checks:  []reconcile.SetupCheck{{Name: "docker_engine", Status: reconcile.SetupCheckOK, Message: "Docker is available"}},
		Changes: []daemon.SetupPreviewChange{{Name: "private_paths", Description: "Initialize private paths", Status: reconcile.SetupChangePending}},
	}}
	var stdout, stderr bytes.Buffer
	exit := runSetup(context.Background(), []string{"--json"}, &stdout, &stderr, setupDependencies{
		client: client, requestID: func() string { return "request-1" }, wait: func(context.Context) error { return nil },
	})
	if exit != 0 || strings.Count(stdout.String(), "\n") != 1 || strings.Contains(stdout.String(), "Setup preview") || !strings.Contains(stderr.String(), "Setup preview:") {
		t.Fatalf("exit=%d stdout=%q stderr=%q", exit, stdout.String(), stderr.String())
	}
	var result daemon.SetupResponse
	if err := json.Unmarshal(stdout.Bytes(), &result); err != nil {
		t.Fatal(err)
	}
	if result.Status != reconcile.SetupStatusReady || len(result.Checks) != 1 || len(result.Changes) != 1 {
		t.Fatalf("result = %#v", result)
	}
}

func TestSetupRendersFailedOperationProblem(t *testing.T) {
	problem := domain.NewProblem(domain.ErrorCodeCapabilityUnavailable, "The host helper socket was not ready.", "host_helper", "Retry setup after the helper starts.", nil)
	client := &setupClientStub{operation: &daemon.OperationResponse{
		ID: "setup-operation", Action: domain.OperationActionSetup, Status: domain.OperationStatusFailed,
		Result:  &daemon.OperationResult{Setup: &daemon.SetupResponse{Status: reconcile.SetupStatusFailed}},
		Problem: problem,
	}}
	var stdout, stderr bytes.Buffer
	exit := runSetup(context.Background(), nil, &stdout, &stderr, setupDependencies{
		client: client, requestID: func() string { return "request-1" }, wait: func(context.Context) error { return nil },
	})
	if exit != 1 || !strings.Contains(stdout.String(), "Codock setup failed.") || !strings.Contains(stderr.String(), problem.Message) || !strings.Contains(stderr.String(), problem.Remediation) {
		t.Fatalf("exit=%d stdout=%q stderr=%q", exit, stdout.String(), stderr.String())
	}
}

func TestSetupElevationAcceptsOnlyFixedHelperEnrollment(t *testing.T) {
	_, paths, err := hosthelper.DefaultRuntimeProfile(app.CurrentInstallMode())
	if err != nil {
		t.Fatal(err)
	}
	helper := paths.HelperPath
	valid := reconcile.ElevationRequest{Executable: helper, Arguments: []string{
		"enroll", "--installation", "installation-1", "--uid", "501", "--loopback-cidr", "127.80.0.0/16",
	}}
	if err := validateElevationRequest(valid); err != nil {
		t.Fatalf("valid elevation request: %v", err)
	}
	for _, invalid := range []reconcile.ElevationRequest{
		{Executable: "/tmp/codock-host-helper", Arguments: valid.Arguments},
		{Executable: helper, Arguments: []string{"daemon", "run"}},
		{Executable: helper, Arguments: []string{"enroll", "--installation", "installation-1", "--uid", "501", "--path", "/etc/passwd"}},
	} {
		if err := validateElevationRequest(invalid); err == nil {
			t.Fatalf("unsafe elevation request accepted: %#v", invalid)
		}
	}
}

type setupClientStub struct {
	preview   daemon.SetupPreviewResponse
	events    *[]string
	operation *daemon.OperationResponse
}

func (client *setupClientStub) PreviewSetup(context.Context) (daemon.SetupPreviewResponse, error) {
	client.record("preview")
	return client.preview, nil
}

func (client *setupClientStub) SubmitSetup(context.Context, daemon.SetupRequest) (daemon.OperationAcceptedResponse, error) {
	client.record("submit")
	return daemon.OperationAcceptedResponse{OperationID: "setup-operation", Status: domain.OperationStatusQueued}, nil
}

func (client *setupClientStub) Operation(context.Context, string) (daemon.OperationResponse, error) {
	client.record("poll")
	if client.operation != nil {
		return *client.operation, nil
	}
	changes := make([]reconcile.SetupChange, len(client.preview.Changes))
	for index, change := range client.preview.Changes {
		changes[index] = reconcile.SetupChange{Name: change.Name, Description: change.Description, Privileged: change.Privileged, Status: reconcile.SetupChangeApplied}
	}
	return daemon.OperationResponse{
		ID: "setup-operation", Action: domain.OperationActionSetup, Status: domain.OperationStatusSucceeded, Phase: "complete",
		Result: &daemon.OperationResult{Setup: &daemon.SetupResponse{Status: reconcile.SetupStatusReady, Checks: client.preview.Checks, Changes: changes}},
	}, nil
}

func (client *setupClientStub) record(event string) {
	if client.events != nil {
		*client.events = append(*client.events, event)
	}
}
