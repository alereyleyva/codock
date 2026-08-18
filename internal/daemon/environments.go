package daemon

import (
	"context"
	"errors"
	"net/http"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/alereyleyva/codock/internal/domain"
)

type EnvironmentOperations interface {
	SubmitUp(context.Context, UpRequest) (OperationAcceptedResponse, error)
	Operation(context.Context, string) (OperationResponse, error)
}

var environmentNamePattern = regexp.MustCompile(`^[a-z0-9](?:[a-z0-9-]{0,61}[a-z0-9])?$`)

func NewEnvironmentHandler(operations EnvironmentOperations) http.Handler {
	router := http.NewServeMux()
	registerQueryRoutes(router, operations)
	router.HandleFunc("POST /v1/environments/up", func(response http.ResponseWriter, request *http.Request) {
		if operations == nil {
			writeProblem(response, http.StatusServiceUnavailable, unavailableOperationsProblem())
			return
		}
		var up UpRequest
		if err := DecodeStrict(request.Body, &up); err != nil {
			writeProblem(response, http.StatusBadRequest, invalidUpProblem())
			return
		}
		if err := validateUpRequest(up); err != nil {
			writeProblem(response, http.StatusBadRequest, invalidUpProblem())
			return
		}
		accepted, err := operations.SubmitUp(request.Context(), up)
		if err != nil {
			writeOperationError(response, err)
			return
		}
		writeJSON(response, http.StatusAccepted, accepted)
	})
	router.HandleFunc("GET /v1/operations/{operation_id}", func(response http.ResponseWriter, request *http.Request) {
		if operations == nil {
			writeProblem(response, http.StatusServiceUnavailable, unavailableOperationsProblem())
			return
		}
		operationID := request.PathValue("operation_id")
		if strings.TrimSpace(operationID) == "" || strings.Contains(operationID, "/") {
			writeProblem(response, http.StatusBadRequest, domain.NewProblem(domain.ErrorCodeInvalidArgument, "The operation ID is invalid.", "operation_id", "Poll the operation ID returned by the submission request.", nil))
			return
		}
		operation, err := operations.Operation(request.Context(), operationID)
		if err != nil {
			writeOperationError(response, err)
			return
		}
		writeJSON(response, http.StatusOK, operation)
	})
	return router
}

func validateUpRequest(request UpRequest) error {
	if strings.TrimSpace(request.RequestID) == "" || !environmentNamePattern.MatchString(request.Environment) {
		return errors.New("request ID and environment are required")
	}
	if !filepath.IsAbs(request.ProjectRoot) || filepath.Clean(request.ProjectRoot) != request.ProjectRoot {
		return errors.New("project root must be clean and absolute")
	}
	if request.ManifestPath != filepath.Join(request.ProjectRoot, "codock.yaml") {
		return errors.New("manifest path must be project_root/codock.yaml")
	}
	return nil
}

func writeOperationError(response http.ResponseWriter, err error) {
	var problem *domain.Problem
	if !errors.As(err, &problem) {
		problem = domain.NewProblem(domain.ErrorCodeInternal, "Codock could not complete the environment request.", "daemon", "Retry the command. If it fails again, run codock doctor.", nil)
	}
	status := http.StatusInternalServerError
	switch problem.Code {
	case domain.ErrorCodeInvalidArgument:
		status = http.StatusBadRequest
	case domain.ErrorCodeUnauthorized:
		status = http.StatusUnauthorized
	case domain.ErrorCodeNotFound:
		status = http.StatusNotFound
	case domain.ErrorCodeConflict, domain.ErrorCodeProtocolConflict, domain.ErrorCodeRequestIDConflict, domain.ErrorCodeIdentityConflict, domain.ErrorCodeOwnershipConflict, domain.ErrorCodeEndpointConflict:
		status = http.StatusConflict
	case domain.ErrorCodeComposeServiceMissing:
		status = http.StatusUnprocessableEntity
	case domain.ErrorCodeCapabilityUnavailable:
		status = http.StatusServiceUnavailable
	}
	writeProblem(response, status, problem)
}

func invalidUpProblem() *domain.Problem {
	return domain.NewProblem(domain.ErrorCodeInvalidArgument, "The environment up request is invalid.", "request_body", "Discover a valid codock.yaml and retry the command.", nil)
}

func unavailableOperationsProblem() *domain.Problem {
	return domain.NewProblem(domain.ErrorCodeCapabilityUnavailable, "Environment operations are unavailable.", "daemon", "Restart the Codock daemon and retry the command.", nil)
}
