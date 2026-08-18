package daemon

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"time"

	"github.com/alereyleyva/codock/internal/domain"
	"github.com/alereyleyva/codock/internal/manifest"
	"github.com/alereyleyva/codock/internal/reconcile"
	"github.com/alereyleyva/codock/internal/state"
)

type UpRunner interface {
	Up(context.Context, reconcile.Request) (reconcile.Result, error)
}

type OperationServiceOptions struct {
	Context        context.Context
	InstallationID domain.ID
	Store          *state.Store
	Reconciler     UpRunner
	NewID          func() domain.ID
	Now            func() time.Time
	MaxConcurrency int
}

type OperationService struct {
	ctx            context.Context
	installationID domain.ID
	store          *state.Store
	reconciler     UpRunner
	newID          func() domain.ID
	now            func() time.Time
	workers        *reconcile.Workers
}

func NewOperationService(options OperationServiceOptions) (*OperationService, error) {
	if options.Store == nil || options.Reconciler == nil || options.InstallationID == "" {
		return nil, errors.New("operation service store, reconciler, and installation ID are required")
	}
	if options.Context == nil {
		options.Context = context.Background()
	}
	if options.NewID == nil {
		options.NewID = randomOperationID
	}
	if options.Now == nil {
		options.Now = time.Now
	}
	service := &OperationService{
		ctx: options.Context, installationID: options.InstallationID, store: options.Store,
		reconciler: options.Reconciler, newID: options.NewID, now: options.Now,
	}
	maximum := options.MaxConcurrency
	if maximum <= 0 {
		maximum = 4
	}
	workers, err := reconcile.NewWorkers(service.ctx, maximum, service.processNext)
	if err != nil {
		return nil, err
	}
	service.workers = workers
	if err := reconcile.Resume(service.ctx, workers, service.store); err != nil {
		return nil, err
	}
	return service, nil
}

func (service *OperationService) SubmitUp(ctx context.Context, request UpRequest) (OperationAcceptedResponse, error) {
	discovery, loaded, digest, err := loadSubmittedProject(request)
	if err != nil {
		return OperationAcceptedResponse{}, domain.WrapProblem(err, domain.ErrorCodeInvalidArgument, "The project manifest could not be accepted.", request.ManifestPath, "Fix codock.yaml and retry the command.", nil)
	}
	accepted, err := service.store.SubmitUp(ctx, state.UpSubmission{
		InstallationID: service.installationID,
		ProjectID:      service.newID(),
		EnvironmentID:  service.newID(),
		OperationID:    service.newID(),
		RequestID:      domain.ID(request.RequestID),
		ProjectRoot:    discovery.RootPath,
		ManifestPath:   discovery.ManifestPath,
		Project:        loaded.Project,
		Environment:    request.Environment,
		ManifestDigest: digest,
		EndpointNames:  manifestEndpointNames(loaded),
		CreatedAt:      service.now().UTC(),
	})
	if errors.Is(err, state.ErrRequestIDConflict) {
		return OperationAcceptedResponse{}, domain.WrapProblem(err, domain.ErrorCodeRequestIDConflict, "The request ID was already used for another operation.", request.RequestID, "Use a new request ID and retry the command.", nil)
	}
	var identityConflict *state.IdentityConflict
	if errors.As(err, &identityConflict) {
		code := domain.ErrorCodeIdentityConflict
		if errors.Is(err, state.ErrHostnameIdentityConflict) {
			code = domain.ErrorCodeEndpointConflict
		}
		return OperationAcceptedResponse{}, domain.WrapProblem(err, code, "The environment identity conflicts with retained state at another location.", identityConflict.Value, "Use the tracked project root or choose names that do not conflict.", map[string]any{"existing_root": identityConflict.ExistingRoot, "requested_root": identityConflict.RequestedRoot, "conflict_kind": identityConflict.Kind})
	}
	if err != nil {
		return OperationAcceptedResponse{}, err
	}
	service.workers.Wake(accepted.Environment.ID)
	return OperationAcceptedResponse{
		OperationID: string(accepted.Operation.ID), Status: accepted.Operation.Status,
		Project: accepted.Project.Slug, Environment: accepted.Environment.Name, TargetGeneration: *accepted.Operation.TargetGeneration,
	}, nil
}

func (service *OperationService) Operation(ctx context.Context, operationID string) (OperationResponse, error) {
	operation, err := service.store.Operation(ctx, domain.ID(operationID))
	if errors.Is(err, sql.ErrNoRows) {
		return OperationResponse{}, domain.WrapProblem(err, domain.ErrorCodeNotFound, "The operation is not tracked.", operationID, "Use an operation ID returned by Codock.", nil)
	}
	if err != nil {
		return OperationResponse{}, err
	}
	environment, err := service.store.Environment(ctx, operation.EnvironmentID)
	if err != nil {
		return OperationResponse{}, err
	}
	project, err := service.store.Project(ctx, environment.ProjectID)
	if err != nil {
		return OperationResponse{}, err
	}
	response := OperationResponse{
		ID: string(operation.ID), Action: operation.Action, Status: operation.Status, Phase: operation.Phase,
		Project: project.Slug, Environment: environment.Name, ComposeProjectName: environment.ComposeProjectName,
	}
	if operation.TargetGeneration != nil {
		response.TargetGeneration = *operation.TargetGeneration
	}
	if operation.Status != domain.OperationStatusSucceeded && operation.Status != domain.OperationStatusFailed {
		return response, nil
	}
	endpoints, err := service.store.EndpointsByEnvironment(ctx, environment.ID)
	if err != nil {
		return OperationResponse{}, err
	}
	response.Result = &OperationResult{EnvironmentStatus: environment.Status, Endpoints: mapEndpointResponses(endpoints)}
	if operation.Status == domain.OperationStatusFailed {
		response.Problem = domain.NewProblem(operation.LastErrorCode, operation.LastErrorMessage, environment.ProjectSlug+"/"+environment.Name, "Fix the reported blocker and run codock up again.", nil)
		if response.Problem.Code == "" {
			response.Problem.Code = domain.ErrorCodeInternal
		}
		if response.Problem.Message == "" {
			response.Problem.Message = "The environment did not become available."
		}
	}
	return response, nil
}

func (service *OperationService) processNext(ctx context.Context, environmentID domain.ID) (bool, error) {
	queued, err := service.store.NextEnvironmentOperation(ctx, environmentID)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	operation, environment, project, err := service.store.StartOrResumeUpOperation(ctx, queued.ID, service.now().UTC())
	if err != nil {
		return false, err
	}
	request, err := reconcile.EnvironmentRequest(service.installationID, environment.ID, project, environment, *operation.TargetGeneration)
	if err != nil {
		return false, err
	}
	result, reconcileErr := service.reconciler.Up(ctx, request)
	if ctx.Err() != nil {
		return false, ctx.Err()
	}
	finishedAt := service.now().UTC()
	if reconcileErr != nil {
		err = service.store.FinishUpOperation(ctx, operation.ID, domain.EnvironmentStatusFailed, domain.ErrorCodeCapabilityUnavailable, "The environment reconciliation failed.", finishedAt)
		return true, err
	}
	err = service.store.FinishUpOperation(ctx, operation.ID, result.Status, "", "", finishedAt)
	return true, err
}

func loadSubmittedProject(request UpRequest) (manifest.Discovery, manifest.Manifest, []byte, error) {
	canonicalRoot, err := filepath.EvalSymlinks(request.ProjectRoot)
	if err != nil || canonicalRoot != request.ProjectRoot {
		return manifest.Discovery{}, manifest.Manifest{}, nil, errors.New("project root is not canonical")
	}
	info, err := os.Lstat(request.ManifestPath)
	if err != nil || !info.Mode().IsRegular() {
		return manifest.Discovery{}, manifest.Manifest{}, nil, errors.New("manifest is not a regular file")
	}
	loaded, err := manifest.Load(request.ManifestPath)
	if err != nil {
		return manifest.Discovery{}, manifest.Manifest{}, nil, err
	}
	contents, err := os.ReadFile(request.ManifestPath)
	if err != nil {
		return manifest.Discovery{}, manifest.Manifest{}, nil, err
	}
	digest := sha256.Sum256(contents)
	return manifest.Discovery{RootPath: canonicalRoot, ManifestPath: request.ManifestPath}, loaded, digest[:], nil
}

func mapEndpointResponses(endpoints []domain.Endpoint) []EndpointResponse {
	responses := make([]EndpointResponse, 0, len(endpoints))
	for _, endpoint := range endpoints {
		response := EndpointResponse{
			Name: endpoint.LogicalName, Service: endpoint.ServiceName, Kind: endpoint.Kind,
			Status: endpoint.Status, Host: endpoint.Hostname, Port: endpoint.PublicPort, Scheme: endpoint.Scheme,
		}
		if endpoint.Status == domain.EndpointStatusUnavailable {
			response.Problem = domain.NewProblem(endpoint.ReasonCode, endpoint.ReasonMessage, endpoint.Hostname, "Retry codock up after fixing the endpoint blocker.", nil)
		}
		responses = append(responses, response)
	}
	return responses
}

func manifestEndpointNames(loaded manifest.Manifest) []string {
	names := make([]string, 0, len(loaded.Endpoints))
	for name := range loaded.Endpoints {
		names = append(names, name)
	}
	sort.Strings(names)
	return names
}

func randomOperationID() domain.ID {
	value := make([]byte, 16)
	if _, err := rand.Read(value); err != nil {
		panic(fmt.Sprintf("generate operation ID: %v", err))
	}
	return domain.ID("codock-" + hex.EncodeToString(value))
}
