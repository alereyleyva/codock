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

type EnvironmentDownOperations interface {
	SubmitDown(context.Context, DownRequest) (OperationAcceptedResponse, error)
}

type SetupOperations interface {
	PreviewSetup(context.Context) (SetupPreviewResponse, error)
	SubmitSetup(context.Context, SetupRequest) (OperationAcceptedResponse, error)
}

type UninstallOperations interface {
	SubmitUninstall(context.Context, UninstallRequest) (OperationAcceptedResponse, error)
}

type UninstallFinalizationOperations interface {
	PrepareUninstallFinalization(context.Context) (func(), error)
}

var environmentNamePattern = regexp.MustCompile(`^[a-z0-9](?:[a-z0-9-]{0,61}[a-z0-9])?$`)

func NewEnvironmentHandler(operations EnvironmentOperations, doctors ...DoctorRunner) http.Handler {
	router := http.NewServeMux()
	registerQueryRoutes(router, operations)
	registerSetupRoutes(router, operations)
	registerUninstallRoutes(router, operations)
	if len(doctors) > 0 {
		router.Handle("POST /v1/doctor", NewDoctorHandler(doctors[0]))
		router.HandleFunc("/v1/doctor", wrongMethodHandler)
	}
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
	router.HandleFunc("POST /v1/environments/down", func(response http.ResponseWriter, request *http.Request) {
		downOperations, ok := operations.(EnvironmentDownOperations)
		if !ok {
			writeProblem(response, http.StatusServiceUnavailable, unavailableOperationsProblem())
			return
		}
		var down DownRequest
		if err := DecodeStrict(request.Body, &down); err != nil || validateDownRequest(down) != nil {
			writeProblem(response, http.StatusBadRequest, invalidDownProblem())
			return
		}
		accepted, err := downOperations.SubmitDown(request.Context(), down)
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

func registerUninstallRoutes(router *http.ServeMux, operations EnvironmentOperations) {
	router.HandleFunc("POST /v1/uninstall", func(response http.ResponseWriter, request *http.Request) {
		uninstall, ok := operations.(UninstallOperations)
		if !ok {
			writeProblem(response, http.StatusServiceUnavailable, unavailableUninstallProblem())
			return
		}
		var uninstallRequest UninstallRequest
		if err := DecodeStrict(request.Body, &uninstallRequest); err != nil || strings.TrimSpace(uninstallRequest.RequestID) == "" {
			writeProblem(response, http.StatusBadRequest, domain.NewProblem(domain.ErrorCodeInvalidArgument, "The uninstall request is invalid.", "request_body", "Retry uninstall with a new request ID.", nil))
			return
		}
		accepted, err := uninstall.SubmitUninstall(request.Context(), uninstallRequest)
		if err != nil {
			writeOperationError(response, err)
			return
		}
		writeJSON(response, http.StatusAccepted, accepted)
	})
	router.HandleFunc("POST /v1/uninstall/finalize", func(response http.ResponseWriter, request *http.Request) {
		finalizer, ok := operations.(UninstallFinalizationOperations)
		if !ok {
			writeProblem(response, http.StatusServiceUnavailable, unavailableUninstallProblem())
			return
		}
		afterResponse, err := finalizer.PrepareUninstallFinalization(request.Context())
		if err != nil {
			writeOperationError(response, err)
			return
		}
		response.WriteHeader(http.StatusNoContent)
		runAfterResponse(request.Context(), afterResponse)
	})
}

func registerSetupRoutes(router *http.ServeMux, operations EnvironmentOperations) {
	router.HandleFunc("GET /v1/setup/preview", func(response http.ResponseWriter, request *http.Request) {
		setup, ok := operations.(SetupOperations)
		if !ok {
			writeProblem(response, http.StatusServiceUnavailable, unavailableSetupProblem())
			return
		}
		preview, err := setup.PreviewSetup(request.Context())
		if err != nil {
			writeOperationError(response, err)
			return
		}
		writeJSON(response, http.StatusOK, preview)
	})
	router.HandleFunc("POST /v1/setup", func(response http.ResponseWriter, request *http.Request) {
		setup, ok := operations.(SetupOperations)
		if !ok {
			writeProblem(response, http.StatusServiceUnavailable, unavailableSetupProblem())
			return
		}
		var setupRequest SetupRequest
		if err := DecodeStrict(request.Body, &setupRequest); err != nil || strings.TrimSpace(setupRequest.RequestID) == "" {
			writeProblem(response, http.StatusBadRequest, domain.NewProblem(domain.ErrorCodeInvalidArgument, "The setup request is invalid.", "request_body", "Retry setup with a new request ID.", nil))
			return
		}
		accepted, err := setup.SubmitSetup(request.Context(), setupRequest)
		if err != nil {
			writeOperationError(response, err)
			return
		}
		writeJSON(response, http.StatusAccepted, accepted)
	})
}

func validateDownRequest(request DownRequest) error {
	if strings.TrimSpace(request.RequestID) == "" || !environmentNamePattern.MatchString(request.Environment) {
		return errors.New("request ID and environment are required")
	}
	if request.ProjectRoot == "" && request.Project == "" {
		return errors.New("project root or project is required")
	}
	if request.ProjectRoot != "" && (!filepath.IsAbs(request.ProjectRoot) || filepath.Clean(request.ProjectRoot) != request.ProjectRoot) {
		return errors.New("project root must be clean and absolute")
	}
	if request.Project != "" && !environmentNamePattern.MatchString(request.Project) {
		return errors.New("project must use slug syntax")
	}
	if request.DeleteVolumes && request.Forget {
		return errors.New("volumes and forget are mutually exclusive")
	}
	return nil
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

func invalidDownProblem() *domain.Problem {
	return domain.NewProblem(domain.ErrorCodeInvalidArgument, "The environment down request is invalid.", "request_body", "Select one discovered root or tracked project and retry.", nil)
}

func unavailableOperationsProblem() *domain.Problem {
	return domain.NewProblem(domain.ErrorCodeCapabilityUnavailable, "Environment operations are unavailable.", "daemon", "Restart the Codock daemon and retry the command.", nil)
}

func unavailableSetupProblem() *domain.Problem {
	return domain.NewProblem(domain.ErrorCodeCapabilityUnavailable, "Setup operations are unavailable.", "daemon", "Restart the Codock daemon with setup support and retry.", nil)
}

func unavailableUninstallProblem() *domain.Problem {
	return domain.NewProblem(domain.ErrorCodeCapabilityUnavailable, "Uninstall operations are unavailable.", "daemon", "Restart the Codock daemon with uninstall support and retry.", nil)
}
