package contract_test

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/alereyleyva/codock/internal/cli"
	"github.com/alereyleyva/codock/internal/daemon"
	"github.com/alereyleyva/codock/internal/domain"
	"github.com/alereyleyva/codock/internal/reconcile"
	"github.com/alereyleyva/codock/internal/state"
)

func TestSetupDaemonContractPreviewsAndAttachesIdempotentSubmission(t *testing.T) {
	operations := &setupContractOperations{}
	handler := daemon.NewEnvironmentHandler(operations)

	preview := httptest.NewRecorder()
	handler.ServeHTTP(preview, httptest.NewRequest(http.MethodGet, "/v1/setup/preview", nil))
	if preview.Code != http.StatusOK || !strings.Contains(preview.Body.String(), `"privileged":true`) {
		t.Fatalf("preview status=%d body=%s", preview.Code, preview.Body.String())
	}

	body := `{"request_id":"setup-request"}`
	var ids []string
	for range 2 {
		response := httptest.NewRecorder()
		handler.ServeHTTP(response, httptest.NewRequest(http.MethodPost, "/v1/setup", strings.NewReader(body)))
		if response.Code != http.StatusAccepted {
			t.Fatalf("submit status=%d body=%s", response.Code, response.Body.String())
		}
		var accepted daemon.OperationAcceptedResponse
		if err := json.Unmarshal(response.Body.Bytes(), &accepted); err != nil {
			t.Fatal(err)
		}
		ids = append(ids, accepted.OperationID)
	}
	if ids[0] != ids[1] || operations.created != 1 {
		t.Fatalf("operation IDs=%v created=%d", ids, operations.created)
	}
}

func TestSetupDaemonContractReportsClosedIntake(t *testing.T) {
	operations := &setupContractOperations{closed: true}
	response := httptest.NewRecorder()
	daemon.NewEnvironmentHandler(operations).ServeHTTP(response, httptest.NewRequest(http.MethodPost, "/v1/setup", strings.NewReader(`{"request_id":"late"}`)))
	if response.Code != http.StatusConflict || !strings.Contains(response.Body.String(), `"code":"conflict"`) {
		t.Fatalf("status=%d body=%s", response.Code, response.Body.String())
	}
}

func TestSetupDaemonContractProcessesAcceptedMaintenanceInOrder(t *testing.T) {
	ctx := context.Background()
	store, err := state.Open(ctx, filepath.Join(t.TempDir(), "codock.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	now := time.Date(2026, 8, 20, 12, 0, 0, 0, time.UTC)
	if err := store.CreateInstallation(ctx, domain.Installation{
		ID: "installation", OwnerUID: 501, SchemaVersion: 1, Domain: "dev.test",
		LoopbackCIDR: netip.MustParsePrefix("127.80.0.0/16"), CreatedAt: now, UpdatedAt: now,
	}); err != nil {
		t.Fatal(err)
	}
	runner := &orderedSetupRunner{}
	index := 0
	service, err := daemon.NewMaintenanceService(daemon.MaintenanceServiceOptions{
		Context: ctx, Store: store, Setup: runner, Drain: func(context.Context) error { return nil },
		NewID: func() domain.ID {
			index++
			return domain.ID("setup-" + string(rune('0'+index)))
		},
		Now: func() time.Time { return now },
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(service.Close)
	first, err := service.SubmitSetup(ctx, daemon.SetupRequest{RequestID: "first"})
	if err != nil {
		t.Fatal(err)
	}
	second, err := service.SubmitSetup(ctx, daemon.SetupRequest{RequestID: "second"})
	if err != nil {
		t.Fatal(err)
	}
	waitForSetupContractOperation(t, service, first.OperationID)
	waitForSetupContractOperation(t, service, second.OperationID)
	if got := runner.applied(); strings.Join(got, ",") != first.OperationID+","+second.OperationID {
		t.Fatalf("maintenance order = %v", got)
	}
}

func TestSetupCLIContractKeepsJSONResultAndProgressOnSeparateStreams(t *testing.T) {
	client := &setupContractClient{}
	var stdout, stderr bytes.Buffer
	exit := cli.RunWithClient(context.Background(), []string{"setup", "--json"}, &stdout, &stderr, client)
	if exit != 0 || strings.Count(stdout.String(), "\n") != 1 || strings.Contains(stdout.String(), "preview") || !strings.Contains(stderr.String(), "Setup preview:") {
		t.Fatalf("exit=%d stdout=%q stderr=%q", exit, stdout.String(), stderr.String())
	}
	var result daemon.SetupResponse
	if err := json.Unmarshal(stdout.Bytes(), &result); err != nil || result.Status != reconcile.SetupStatusReady {
		t.Fatalf("result=%#v error=%v", result, err)
	}
}

func TestUninstallDaemonAndCLIContractAttachAndReportResidualJSON(t *testing.T) {
	operations := &setupUninstallContractOperations{}
	handler := daemon.NewEnvironmentHandler(operations)
	body := `{"request_id":"uninstall-request"}`
	var operationIDs []string
	for range 2 {
		response := httptest.NewRecorder()
		handler.ServeHTTP(response, httptest.NewRequest(http.MethodPost, "/v1/uninstall", strings.NewReader(body)))
		if response.Code != http.StatusAccepted {
			t.Fatalf("submit status=%d body=%s", response.Code, response.Body.String())
		}
		var accepted daemon.OperationAcceptedResponse
		if err := json.Unmarshal(response.Body.Bytes(), &accepted); err != nil {
			t.Fatal(err)
		}
		operationIDs = append(operationIDs, accepted.OperationID)
	}
	if operationIDs[0] != operationIDs[1] || operations.uninstallCreated != 1 {
		t.Fatalf("operation IDs=%v created=%d", operationIDs, operations.uninstallCreated)
	}

	client := &setupUninstallContractClient{}
	var stdout, stderr bytes.Buffer
	exit := cli.RunWithClient(context.Background(), []string{"uninstall", "--json"}, &stdout, &stderr, client)
	var result daemon.UninstallResponse
	if err := json.Unmarshal(stdout.Bytes(), &result); err != nil || exit != 1 || result.Status != reconcile.UninstallStatusResidual || len(result.ResidualActions) != 1 {
		t.Fatalf("exit=%d result=%#v error=%v stdout=%q stderr=%q", exit, result, err, stdout.String(), stderr.String())
	}
}

func TestUninstallDaemonContractRunsAfterAcceptedSetup(t *testing.T) {
	ctx := context.Background()
	store, err := state.Open(ctx, filepath.Join(t.TempDir(), "codock.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	now := time.Date(2026, 8, 20, 12, 0, 0, 0, time.UTC)
	if err := store.CreateInstallation(ctx, domain.Installation{ID: "installation", OwnerUID: 501, SchemaVersion: 1, Domain: "dev.test", LoopbackCIDR: netip.MustParsePrefix("127.80.0.0/16"), CreatedAt: now, UpdatedAt: now}); err != nil {
		t.Fatal(err)
	}
	order := &maintenanceContractOrder{}
	index := 0
	service, err := daemon.NewMaintenanceService(daemon.MaintenanceServiceOptions{
		Context: ctx, Store: store, Setup: order, Uninstall: order, Drain: func(context.Context) error { return nil },
		NewID: func() domain.ID { index++; return domain.ID(fmt.Sprintf("maintenance-%d", index)) }, Now: func() time.Time { return now },
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(service.Close)
	setup, err := service.SubmitSetup(ctx, daemon.SetupRequest{RequestID: "setup"})
	if err != nil {
		t.Fatal(err)
	}
	uninstall, err := service.SubmitUninstall(ctx, daemon.UninstallRequest{RequestID: "uninstall"})
	if err != nil {
		t.Fatal(err)
	}
	waitForSetupContractOperation(t, service, setup.OperationID)
	waitForSetupContractOperation(t, service, uninstall.OperationID)
	if got := order.snapshot(); strings.Join(got, ",") != "setup:"+setup.OperationID+",uninstall:"+uninstall.OperationID {
		t.Fatalf("maintenance order = %v", got)
	}
	if _, err := service.SubmitSetup(ctx, daemon.SetupRequest{RequestID: "late"}); err == nil {
		t.Fatal("setup intake remained open after uninstall acceptance")
	}
}

type maintenanceContractOrder struct {
	mu    sync.Mutex
	calls []string
}

func (*maintenanceContractOrder) Preview(context.Context) (reconcile.SetupResult, error) {
	return reconcile.SetupResult{Status: reconcile.SetupStatusPreview, Checks: []reconcile.SetupCheck{}, Changes: []reconcile.SetupChange{}}, nil
}
func (order *maintenanceContractOrder) Setup(_ context.Context, ids ...domain.ID) (reconcile.SetupResult, error) {
	order.mu.Lock()
	for _, id := range ids {
		order.calls = append(order.calls, "setup:"+string(id))
	}
	order.mu.Unlock()
	return reconcile.SetupResult{Status: reconcile.SetupStatusReady, Checks: []reconcile.SetupCheck{}, Changes: []reconcile.SetupChange{}}, nil
}
func (order *maintenanceContractOrder) Uninstall(_ context.Context, ids ...domain.ID) (reconcile.UninstallResult, error) {
	order.mu.Lock()
	for _, id := range ids {
		order.calls = append(order.calls, "uninstall:"+string(id))
	}
	order.mu.Unlock()
	return reconcile.UninstallResult{Status: reconcile.UninstallStatusRemoved, Removed: []string{}, ResidualActions: []reconcile.ResidualAction{}, PreservedProjectData: []string{"project data"}}, nil
}
func (order *maintenanceContractOrder) snapshot() []string {
	order.mu.Lock()
	defer order.mu.Unlock()
	return append([]string(nil), order.calls...)
}

type setupUninstallContractOperations struct {
	setupContractOperations
	uninstallCreated int
}

func (operations *setupUninstallContractOperations) SubmitUninstall(context.Context, daemon.UninstallRequest) (daemon.OperationAcceptedResponse, error) {
	if operations.uninstallCreated == 0 {
		operations.uninstallCreated++
	}
	return daemon.OperationAcceptedResponse{OperationID: "uninstall-operation", Status: domain.OperationStatusQueued}, nil
}

type setupUninstallContractClient struct{ setupContractClient }

func (*setupUninstallContractClient) SubmitUninstall(context.Context, daemon.UninstallRequest) (daemon.OperationAcceptedResponse, error) {
	return daemon.OperationAcceptedResponse{OperationID: "uninstall-operation", Status: domain.OperationStatusQueued}, nil
}
func (*setupUninstallContractClient) Operation(context.Context, string) (daemon.OperationResponse, error) {
	return daemon.OperationResponse{ID: "uninstall-operation", Action: domain.OperationActionUninstall, Status: domain.OperationStatusSucceeded, Phase: "complete", Result: &daemon.OperationResult{Uninstall: &daemon.UninstallResponse{Status: reconcile.UninstallStatusResidual, ResidualActions: []reconcile.ResidualAction{{Resource: "/tmp/hosts", Message: "modified", Remediation: "remove manually"}}, PreservedProjectData: []string{"project data"}}}}, nil
}

type setupContractOperations struct {
	created int
	closed  bool
}

func (*setupContractOperations) SubmitUp(context.Context, daemon.UpRequest) (daemon.OperationAcceptedResponse, error) {
	return daemon.OperationAcceptedResponse{}, nil
}

func (*setupContractOperations) Operation(context.Context, string) (daemon.OperationResponse, error) {
	return daemon.OperationResponse{}, nil
}

func (*setupContractOperations) PreviewSetup(context.Context) (daemon.SetupPreviewResponse, error) {
	return daemon.SetupPreviewResponse{
		Checks:  []reconcile.SetupCheck{{Name: "docker_engine", Status: reconcile.SetupCheckOK, Message: "Docker is available"}},
		Changes: []daemon.SetupPreviewChange{{Name: "host_helper", Description: "Enroll helper", Privileged: true, Status: reconcile.SetupChangePending, Elevation: &reconcile.ElevationRequest{Executable: "/trusted/helper", Arguments: []string{"enroll"}}}},
	}, nil
}

func (operations *setupContractOperations) SubmitSetup(context.Context, daemon.SetupRequest) (daemon.OperationAcceptedResponse, error) {
	if operations.closed {
		return daemon.OperationAcceptedResponse{}, domain.NewProblem(domain.ErrorCodeConflict, "Setup intake is closed because uninstall was accepted.", "setup", "Complete uninstall before installing Codock again.", nil)
	}
	if operations.created == 0 {
		operations.created++
	}
	return daemon.OperationAcceptedResponse{OperationID: "setup-operation", Status: domain.OperationStatusQueued}, nil
}

type setupContractClient struct{}

func (setupContractClient) SubmitUp(context.Context, daemon.UpRequest) (daemon.OperationAcceptedResponse, error) {
	return daemon.OperationAcceptedResponse{}, nil
}
func (setupContractClient) Operation(context.Context, string) (daemon.OperationResponse, error) {
	return daemon.OperationResponse{ID: "setup-operation", Action: domain.OperationActionSetup, Status: domain.OperationStatusSucceeded, Phase: "complete", Result: &daemon.OperationResult{Setup: &daemon.SetupResponse{
		Status:  reconcile.SetupStatusReady,
		Checks:  []reconcile.SetupCheck{{Name: "docker_engine", Status: reconcile.SetupCheckOK, Message: "Docker is available"}},
		Changes: []reconcile.SetupChange{{Name: "private_paths", Description: "Initialize private paths", Status: reconcile.SetupChangeApplied}},
	}}}, nil
}
func (setupContractClient) ListEnvironments(context.Context, string, string) (daemon.EnvironmentListResponse, error) {
	return daemon.EnvironmentListResponse{}, nil
}
func (setupContractClient) Endpoint(context.Context, string, string) (daemon.EndpointResponse, error) {
	return daemon.EndpointResponse{}, nil
}
func (setupContractClient) PreviewSetup(context.Context) (daemon.SetupPreviewResponse, error) {
	return daemon.SetupPreviewResponse{
		Checks:  []reconcile.SetupCheck{},
		Changes: []daemon.SetupPreviewChange{{Name: "private_paths", Description: "Initialize private paths", Status: reconcile.SetupChangePending}},
	}, nil
}

type orderedSetupRunner struct {
	mu         sync.Mutex
	operations []string
}

func (runner *orderedSetupRunner) Preview(context.Context) (reconcile.SetupResult, error) {
	return reconcile.SetupResult{Status: reconcile.SetupStatusPreview, Checks: []reconcile.SetupCheck{}, Changes: []reconcile.SetupChange{}}, nil
}

func (runner *orderedSetupRunner) Setup(_ context.Context, operationIDs ...domain.ID) (reconcile.SetupResult, error) {
	runner.mu.Lock()
	for _, operationID := range operationIDs {
		runner.operations = append(runner.operations, string(operationID))
	}
	runner.mu.Unlock()
	return reconcile.SetupResult{Status: reconcile.SetupStatusReady, Checks: []reconcile.SetupCheck{}, Changes: []reconcile.SetupChange{}}, nil
}

func (runner *orderedSetupRunner) applied() []string {
	runner.mu.Lock()
	defer runner.mu.Unlock()
	return append([]string(nil), runner.operations...)
}

func waitForSetupContractOperation(t *testing.T, service *daemon.MaintenanceService, operationID string) {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		operation, err := service.Operation(context.Background(), operationID)
		if err != nil {
			t.Fatal(err)
		}
		if operation.Status == domain.OperationStatusSucceeded || operation.Status == domain.OperationStatusFailed {
			return
		}
		time.Sleep(time.Millisecond)
	}
	t.Fatalf("setup operation %q did not finish", operationID)
}
func (setupContractClient) SubmitSetup(context.Context, daemon.SetupRequest) (daemon.OperationAcceptedResponse, error) {
	return daemon.OperationAcceptedResponse{OperationID: "setup-operation", Status: domain.OperationStatusQueued}, nil
}
