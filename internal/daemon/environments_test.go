package daemon

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/alereyleyva/codock/internal/domain"
)

func TestEnvironmentHandlerSubmitsIdempotentUpAndPollsMappedResult(t *testing.T) {
	operations := &environmentOperationsStub{}
	handler := NewEnvironmentHandler(operations)
	body := `{"request_id":"request-1","project_root":"/project","manifest_path":"/project/codock.yaml","environment":"main"}`

	for range 2 {
		request := httptest.NewRequest(http.MethodPost, "/v1/environments/up", strings.NewReader(body))
		response := httptest.NewRecorder()
		handler.ServeHTTP(response, request)
		if response.Code != http.StatusAccepted {
			t.Fatalf("submit status = %d: %s", response.Code, response.Body.String())
		}
		var accepted OperationAcceptedResponse
		if err := json.NewDecoder(response.Body).Decode(&accepted); err != nil {
			t.Fatal(err)
		}
		if accepted.OperationID != "operation-1" || accepted.TargetGeneration != 1 {
			t.Fatalf("accepted = %#v", accepted)
		}
	}
	if operations.created != 1 {
		t.Fatalf("created operations = %d, want 1", operations.created)
	}

	request := httptest.NewRequest(http.MethodGet, "/v1/operations/operation-1", nil)
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, request)
	if response.Code != http.StatusOK {
		t.Fatalf("poll status = %d: %s", response.Code, response.Body.String())
	}
	var operation OperationResponse
	if err := json.NewDecoder(response.Body).Decode(&operation); err != nil {
		t.Fatal(err)
	}
	if operation.Result == nil || operation.Result.EnvironmentStatus != domain.EnvironmentStatusReady || len(operation.Result.Endpoints) != 1 {
		t.Fatalf("operation result = %#v", operation)
	}
	encoded := response.Body.String()
	if strings.Contains(encoded, "49152") || strings.Contains(encoded, "upstream") || strings.Contains(encoded, "public_ip") {
		t.Fatalf("operation response exposed an internal binding: %s", encoded)
	}
}

func TestEnvironmentHandlerRejectsUnknownFieldsAndRequestIDConflicts(t *testing.T) {
	operations := &environmentOperationsStub{problem: domain.NewProblem(domain.ErrorCodeRequestIDConflict, "The request ID was already used for another operation.", "request-1", "Use a new request ID.", nil)}
	handler := NewEnvironmentHandler(operations)

	for _, test := range []struct {
		body string
		code int
	}{
		{`{"request_id":"request-1","project_root":"/project","manifest_path":"/project/codock.yaml","environment":"main","unknown":true}`, http.StatusBadRequest},
		{`{"request_id":"request-1","project_root":"/project","manifest_path":"/project/codock.yaml","environment":"main"}`, http.StatusConflict},
	} {
		response := httptest.NewRecorder()
		handler.ServeHTTP(response, httptest.NewRequest(http.MethodPost, "/v1/environments/up", bytes.NewBufferString(test.body)))
		if response.Code != test.code {
			t.Fatalf("status = %d, want %d: %s", response.Code, test.code, response.Body.String())
		}
	}
}

func TestEnvironmentHandlerSubmitsDownWithExplicitSafeSelection(t *testing.T) {
	operations := &environmentOperationsStub{}
	handler := NewEnvironmentHandler(operations)
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, httptest.NewRequest(http.MethodPost, "/v1/environments/down", strings.NewReader(`{"request_id":"request-down","project":"project","environment":"main","delete_volumes":false,"forget":true}`)))
	if response.Code != http.StatusAccepted {
		t.Fatalf("status = %d: %s", response.Code, response.Body.String())
	}
	if operations.down.Project != "project" || operations.down.ProjectRoot != "" || !operations.down.Forget {
		t.Fatalf("down request = %#v", operations.down)
	}
}

type environmentOperationsStub struct {
	created int
	problem *domain.Problem
	down    DownRequest
}

func (operations *environmentOperationsStub) SubmitDown(_ context.Context, request DownRequest) (OperationAcceptedResponse, error) {
	operations.down = request
	if operations.problem != nil {
		return OperationAcceptedResponse{}, operations.problem
	}
	return OperationAcceptedResponse{OperationID: "operation-down", Status: domain.OperationStatusQueued, Project: "project", Environment: "main", TargetGeneration: 2}, nil
}

func (operations *environmentOperationsStub) SubmitUp(context.Context, UpRequest) (OperationAcceptedResponse, error) {
	if operations.problem != nil {
		return OperationAcceptedResponse{}, operations.problem
	}
	if operations.created == 0 {
		operations.created++
	}
	return OperationAcceptedResponse{OperationID: "operation-1", Status: domain.OperationStatusQueued, Project: "project", Environment: "main", TargetGeneration: 1}, nil
}

func (operations *environmentOperationsStub) Operation(context.Context, string) (OperationResponse, error) {
	return OperationResponse{
		ID: "operation-1", Action: domain.OperationActionUp, Status: domain.OperationStatusSucceeded, Phase: "complete",
		Project: "project", Environment: "main", ComposeProjectName: "project", TargetGeneration: 1,
		Result: &OperationResult{EnvironmentStatus: domain.EnvironmentStatusReady, Endpoints: []EndpointResponse{{Name: "db", Service: "postgres", Kind: domain.EndpointKindTCP, Status: domain.EndpointStatusAvailable, Host: "db.project.dev.test", Port: 5432, Scheme: "postgresql"}}},
	}, nil
}
