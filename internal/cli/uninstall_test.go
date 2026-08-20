package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/alereyleyva/codock/internal/daemon"
	"github.com/alereyleyva/codock/internal/domain"
	"github.com/alereyleyva/codock/internal/hosthelper"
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
	finalizedAfterOutput := false
	exit := runUninstall(context.Background(), []string{"--json"}, &stdout, &stderr, uninstallDependencies{client: client, requestID: func() string { return "request" }, finalize: func(context.Context) error {
		finalizedAfterOutput = stdout.Len() != 0
		return nil
	}})
	var decoded daemon.UninstallResponse
	if err := json.Unmarshal(stdout.Bytes(), &decoded); err != nil || exit != 0 || strings.Count(stdout.String(), "\n") != 1 || decoded.Status != reconcile.UninstallStatusRemoved {
		t.Fatalf("exit=%d result=%#v error=%v stdout=%q stderr=%q", exit, decoded, err, stdout.String(), stderr.String())
	}
	if !finalizedAfterOutput {
		t.Fatal("post-result finalizer did not run after rendering")
	}
}

func TestRunUninstallPreservesResidualStateWithoutFinalizing(t *testing.T) {
	result := daemon.UninstallResponse{Status: reconcile.UninstallStatusResidual, ResidualActions: []reconcile.ResidualAction{{Resource: "/etc/hosts"}}}
	client := &uninstallClientStub{operations: []daemon.OperationResponse{{Status: domain.OperationStatusSucceeded, Result: &daemon.OperationResult{Uninstall: &result}}}}
	finalized := false
	exit := runUninstall(context.Background(), nil, &bytes.Buffer{}, &bytes.Buffer{}, uninstallDependencies{
		client: client, requestID: func() string { return "request" }, finalize: func(context.Context) error { finalized = true; return nil },
	})
	if exit != 1 || finalized {
		t.Fatalf("exit = %d, finalized = %t", exit, finalized)
	}
}

func TestUninstallExecutablePathUsesCurrentExecutableForSourceDevelopment(t *testing.T) {
	called := false
	path, err := uninstallExecutablePath(hosthelper.InstallModeSourceDevelopment, "darwin", func() (string, error) {
		called = true
		return "/tmp/codock-dev", nil
	})
	if err != nil || path != "/tmp/codock-dev" || !called {
		t.Fatalf("path = %q, called = %t, error = %v", path, called, err)
	}
	path, err = uninstallExecutablePath(hosthelper.InstallModeRelease, "linux", func() (string, error) {
		t.Fatal("release profile used current executable")
		return "", nil
	})
	if err != nil || path != "/usr/bin/codock" {
		t.Fatalf("release path = %q, error = %v", path, err)
	}
}

func TestPostResultUninstallFinalizerOrdersShutdownWaitServiceAndCleanup(t *testing.T) {
	var calls []string
	finalizer := postResultUninstallFinalizer{
		removeService: func(context.Context) error { calls = append(calls, "service"); return nil },
		shutdown:      func(context.Context) error { calls = append(calls, "shutdown"); return nil },
		wait:          func(context.Context) error { calls = append(calls, "wait"); return nil },
		cleanup:       func() error { calls = append(calls, "runtime"); return nil },
	}
	if err := finalizer.Finalize(context.Background()); err != nil {
		t.Fatal(err)
	}
	if strings.Join(calls, ",") != "shutdown,wait,service,runtime" {
		t.Fatalf("finalizer calls = %v", calls)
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
