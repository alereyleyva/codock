package contract_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/alereyleyva/codock/internal/daemon"
	"github.com/alereyleyva/codock/internal/domain"
)

func TestDaemonEnvironmentContractPreservesExplicitTargetAndGenerationEnvelope(t *testing.T) {
	operations := &contractEnvironmentOperations{byRequest: make(map[string]daemon.OperationAcceptedResponse)}
	handler := daemon.NewEnvironmentHandler(operations)
	body := `{"request_id":"request-1","project_root":"/project","manifest_path":"/project/codock.yaml","environment":"feature-auth"}`
	for range 2 {
		response := httptest.NewRecorder()
		handler.ServeHTTP(response, httptest.NewRequest(http.MethodPost, "/v1/environments/up", strings.NewReader(body)))
		if response.Code != http.StatusAccepted {
			t.Fatalf("status = %d: %s", response.Code, response.Body.String())
		}
		var accepted daemon.OperationAcceptedResponse
		if err := json.NewDecoder(response.Body).Decode(&accepted); err != nil {
			t.Fatal(err)
		}
		if accepted.OperationID != "operation-feature-auth" || accepted.Environment != "feature-auth" || accepted.TargetGeneration != 7 {
			t.Fatalf("accepted = %#v", accepted)
		}
	}
	if len(operations.requests) != 2 || operations.requests[0].Environment != "feature-auth" || operations.created != 1 {
		t.Fatalf("requests = %#v, created = %d", operations.requests, operations.created)
	}
}

func TestDaemonEnvironmentContractRejectsDuplicateRequestIDDivergenceAndInvalidTargets(t *testing.T) {
	operations := &contractEnvironmentOperations{byRequest: make(map[string]daemon.OperationAcceptedResponse)}
	handler := daemon.NewEnvironmentHandler(operations)
	first := `{"request_id":"request-1","project_root":"/project","manifest_path":"/project/codock.yaml","environment":"main"}`
	changed := `{"request_id":"request-1","project_root":"/project","manifest_path":"/project/codock.yaml","environment":"feature-auth"}`
	for _, test := range []struct {
		body string
		want int
	}{{first, http.StatusAccepted}, {changed, http.StatusConflict}, {strings.Replace(first, `"main"`, `"Feature/Auth"`, 1), http.StatusBadRequest}} {
		response := httptest.NewRecorder()
		handler.ServeHTTP(response, httptest.NewRequest(http.MethodPost, "/v1/environments/up", strings.NewReader(test.body)))
		if response.Code != test.want {
			t.Fatalf("status = %d, want %d: %s", response.Code, test.want, response.Body.String())
		}
	}
}

type contractEnvironmentOperations struct {
	mu        sync.Mutex
	requests  []daemon.UpRequest
	byRequest map[string]daemon.OperationAcceptedResponse
	created   int
}

func (operations *contractEnvironmentOperations) SubmitUp(_ context.Context, request daemon.UpRequest) (daemon.OperationAcceptedResponse, error) {
	operations.mu.Lock()
	defer operations.mu.Unlock()
	operations.requests = append(operations.requests, request)
	if accepted, exists := operations.byRequest[request.RequestID]; exists {
		if accepted.Environment != request.Environment {
			return daemon.OperationAcceptedResponse{}, domain.NewProblem(domain.ErrorCodeRequestIDConflict, "The request ID has different semantics.", request.RequestID, "Use a new request ID.", nil)
		}
		return accepted, nil
	}
	operations.created++
	accepted := daemon.OperationAcceptedResponse{OperationID: "operation-" + request.Environment, Status: domain.OperationStatusQueued, Project: "payments", Environment: request.Environment, TargetGeneration: 7}
	operations.byRequest[request.RequestID] = accepted
	return accepted, nil
}

func (*contractEnvironmentOperations) SubmitDown(context.Context, daemon.DownRequest) (daemon.OperationAcceptedResponse, error) {
	return daemon.OperationAcceptedResponse{}, nil
}

func (*contractEnvironmentOperations) Operation(context.Context, string) (daemon.OperationResponse, error) {
	return daemon.OperationResponse{}, nil
}
