package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/alereyleyva/codock/internal/daemon"
	"github.com/alereyleyva/codock/internal/domain"
	"github.com/alereyleyva/codock/internal/reconcile"
)

func TestRunUninstallRendersResidualActionsAndPreservedData(t *testing.T) {
	client := &uninstallClientStub{operations: []daemon.OperationResponse{
		{ID: "uninstall", Action: domain.OperationActionUninstall, Status: domain.OperationStatusRunning, Phase: "removing generated artifacts"},
		{ID: "uninstall", Action: domain.OperationActionUninstall, Status: domain.OperationStatusSucceeded, Phase: "complete", Result: &daemon.OperationResult{Uninstall: &daemon.UninstallResponse{Status: reconcile.UninstallStatusResidual, ResidualActions: []reconcile.ResidualAction{{Resource: "/tmp/hosts", Message: "contains a modified Codock block", Remediation: "Remove it manually."}}, PreservedProjectData: []string{"project_data volume"}}}},
	}}
	var stdout, stderr bytes.Buffer
	exit := runUninstall(context.Background(), nil, &stdout, &stderr, uninstallDependencies{client: client, requestID: func() string { return "request" }, wait: func(context.Context) error { return nil }})
	if exit != 1 || !strings.Contains(stdout.String(), "manual action required") || !strings.Contains(stdout.String(), "/tmp/hosts contains a modified Codock block") || !strings.Contains(stdout.String(), "project_data volume was preserved") || !strings.Contains(stderr.String(), "removing generated artifacts") {
		t.Fatalf("exit=%d stdout=%q stderr=%q", exit, stdout.String(), stderr.String())
	}
}

func TestRunUninstallJSONIsOneDocumentAndUsesResidualExit(t *testing.T) {
	result := daemon.UninstallResponse{Status: reconcile.UninstallStatusRemoved, Removed: []string{"runtime"}, PreservedProjectData: []string{"project data"}, ResidualActions: []reconcile.ResidualAction{}}
	client := &uninstallClientStub{operations: []daemon.OperationResponse{{ID: "uninstall", Action: domain.OperationActionUninstall, Status: domain.OperationStatusSucceeded, Phase: "complete", Result: &daemon.OperationResult{Uninstall: &result}}}}
	var stdout, stderr bytes.Buffer
	exit := runUninstall(context.Background(), []string{"--json"}, &stdout, &stderr, uninstallDependencies{client: client, requestID: func() string { return "request" }})
	var decoded daemon.UninstallResponse
	if err := json.Unmarshal(stdout.Bytes(), &decoded); err != nil || exit != 0 || strings.Count(stdout.String(), "\n") != 1 || decoded.Status != reconcile.UninstallStatusRemoved {
		t.Fatalf("exit=%d result=%#v error=%v stdout=%q stderr=%q", exit, decoded, err, stdout.String(), stderr.String())
	}
}

type uninstallClientStub struct {
	operations []daemon.OperationResponse
	index      int
}

func (client *uninstallClientStub) SubmitUninstall(context.Context, daemon.UninstallRequest) (daemon.OperationAcceptedResponse, error) {
	return daemon.OperationAcceptedResponse{OperationID: "uninstall", Status: domain.OperationStatusQueued}, nil
}
func (client *uninstallClientStub) Operation(context.Context, string) (daemon.OperationResponse, error) {
	operation := client.operations[client.index]
	if client.index < len(client.operations)-1 {
		client.index++
	}
	return operation, nil
}
