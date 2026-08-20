package daemon

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"sort"
	"sync"
	"time"

	"github.com/alereyleyva/codock/internal/domain"
	"github.com/alereyleyva/codock/internal/manifest"
	"github.com/alereyleyva/codock/internal/reconcile"
	"github.com/alereyleyva/codock/internal/state"
)

type UpRunner interface {
	Up(context.Context, reconcile.Request) (reconcile.Result, error)
}

type DownRunner interface {
	Down(context.Context, reconcile.Request, reconcile.DownOptions) (reconcile.DownResult, error)
}

type OperationServiceOptions struct {
	Context        context.Context
	InstallationID domain.ID
	Store          *state.Store
	Reconciler     UpRunner
	DownReconciler DownRunner
	GeneratedRoot  string
	NewID          func() domain.ID
	Now            func() time.Time
	MaxConcurrency int
	RetryPolicy    reconcile.RetryPolicy
	DockerEvents   reconcile.DockerEventSource
}

type OperationService struct {
	ctx            context.Context
	installationID domain.ID
	store          *state.Store
	reconciler     UpRunner
	downReconciler DownRunner
	generatedRoot  string
	newID          func() domain.ID
	now            func() time.Time
	workers        *reconcile.Workers
	retryPolicy    reconcile.RetryPolicy
	resultMu       sync.Mutex
	downResults    map[domain.ID]reconcile.DownResult
	maintenance    *MaintenanceService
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
		reconciler: options.Reconciler, downReconciler: options.DownReconciler, generatedRoot: options.GeneratedRoot,
		newID: options.NewID, now: options.Now, retryPolicy: options.RetryPolicy, downResults: make(map[domain.ID]reconcile.DownResult),
	}
	if service.downReconciler == nil {
		service.downReconciler, _ = options.Reconciler.(DownRunner)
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
	if err := reconcile.RestoreAtStartup(service.ctx, service.store, service.queueRecovery, workers.Wake); err != nil {
		return nil, err
	}
	if err := reconcile.Resume(service.ctx, workers, service.store); err != nil {
		return nil, err
	}
	if options.DockerEvents != nil {
		go func() {
			_ = reconcile.ObserveDockerEvents(service.ctx, options.DockerEvents, service.installationID, time.Second, func(environmentID domain.ID) {
				created, err := service.queueRecovery(service.ctx, environmentID)
				if err == nil && created {
					service.workers.Wake(environmentID)
				}
			})
		}()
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
	if errors.Is(err, state.ErrEnvironmentMutationIntakeClosed) {
		return OperationAcceptedResponse{}, closedMutationIntakeProblem(err)
	}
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

func (service *OperationService) SubmitDown(ctx context.Context, request DownRequest) (OperationAcceptedResponse, error) {
	accepted, err := service.store.SubmitDown(ctx, state.DownSubmission{
		OperationID: service.newID(), RequestID: domain.ID(request.RequestID), ProjectRoot: request.ProjectRoot,
		Project: request.Project, Environment: request.Environment, DeleteVolumes: request.DeleteVolumes,
		Forget: request.Forget, CreatedAt: service.now().UTC(),
	})
	if errors.Is(err, state.ErrEnvironmentMutationIntakeClosed) {
		return OperationAcceptedResponse{}, closedMutationIntakeProblem(err)
	}
	if errors.Is(err, state.ErrRequestIDConflict) {
		return OperationAcceptedResponse{}, domain.WrapProblem(err, domain.ErrorCodeRequestIDConflict, "The request ID was already used for another operation.", request.RequestID, "Use a new request ID and retry the command.", nil)
	}
	if errors.Is(err, state.ErrEnvironmentNotTracked) {
		return OperationAcceptedResponse{}, domain.WrapProblem(err, domain.ErrorCodeNotFound, "The selected environment is not tracked.", request.Project+"/"+request.Environment, "Discover its root or provide one unique --project value.", nil)
	}
	if errors.Is(err, state.ErrEnvironmentSelectionUnsafe) {
		return OperationAcceptedResponse{}, domain.WrapProblem(err, domain.ErrorCodeConflict, "The environment selection is ambiguous.", request.Project+"/"+request.Environment, "Run codock ps and select one exact project and environment.", nil)
	}
	if err != nil {
		return OperationAcceptedResponse{}, err
	}
	project := accepted.Project.Slug
	environment := accepted.Environment.Name
	if accepted.Tombstone != nil {
		project = accepted.Tombstone.ProjectSlug
		environment = accepted.Tombstone.EnvironmentName
	}
	if accepted.Operation.EnvironmentID != "" {
		service.workers.Wake(accepted.Operation.EnvironmentID)
	}
	target := int64(0)
	if accepted.Operation.TargetGeneration != nil {
		target = *accepted.Operation.TargetGeneration
	}
	return OperationAcceptedResponse{
		OperationID: string(accepted.Operation.ID), Status: accepted.Operation.Status, Project: project,
		Environment: environment, TargetGeneration: target,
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
	if operation.Action == domain.OperationActionSetup || operation.Action == domain.OperationActionUninstall {
		if service.maintenance == nil {
			return OperationResponse{}, domain.NewProblem(domain.ErrorCodeCapabilityUnavailable, "Setup operations are unavailable.", "daemon", "Restart the Codock daemon with setup support and retry.", nil)
		}
		return service.maintenance.Operation(ctx, operationID)
	}
	if operation.EnvironmentID == "" && operation.Action == domain.OperationActionForget {
		tombstone, err := service.store.EnvironmentTombstoneByOperation(ctx, operation.ID)
		if err != nil {
			return OperationResponse{}, err
		}
		return OperationResponse{
			ID: string(operation.ID), Action: operation.Action, Status: operation.Status, Phase: operation.Phase,
			Project: tombstone.ProjectSlug, Environment: tombstone.EnvironmentName, ComposeProjectName: tombstone.ComposeProjectName,
			Result: &OperationResult{EnvironmentStatus: domain.EnvironmentStatusStopped, Endpoints: []EndpointResponse{}, PreservedVolumes: []string{}, DeletedVolumes: []string{}, RemovedResources: []string{}, Forgotten: true},
		}, nil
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
	response.Result = &OperationResult{EnvironmentStatus: environment.Status, Endpoints: mapEndpointResponses(endpoints), PreservedVolumes: []string{}, DeletedVolumes: []string{}, RemovedResources: []string{}}
	if operation.Action == domain.OperationActionDown || operation.Action == domain.OperationActionDownVolumes || operation.Action == domain.OperationActionForget {
		plan, planErr := service.store.PlanVolumeDown(ctx, environment.ID, false)
		if planErr != nil {
			return OperationResponse{}, planErr
		}
		for _, claim := range plan.Preserved {
			name := claim.DockerVolumeID
			if name == "" {
				name = claim.ComposeKey
			}
			response.Result.PreservedVolumes = append(response.Result.PreservedVolumes, name)
		}
		response.Result.AllocationsRetained = operation.Action != domain.OperationActionForget
		service.resultMu.Lock()
		result, exists := service.downResults[operation.ID]
		service.resultMu.Unlock()
		if exists {
			response.Result.PreservedVolumes = append([]string(nil), result.PreservedVolumes...)
			response.Result.DeletedVolumes = append([]string(nil), result.DeletedVolumes...)
			response.Result.RemovedResources = append([]string(nil), result.RemovedResources...)
			response.Result.AllocationsRetained = result.AllocationsRetained
		}
	}
	if operation.Status == domain.OperationStatusFailed {
		response.Problem = operationProblem(operation.LastErrorCode, operation.LastErrorMessage, environment.ProjectSlug+"/"+environment.Name)
	}
	return response, nil
}

func (service *OperationService) AttachMaintenance(maintenance *MaintenanceService) error {
	if service == nil || maintenance == nil {
		return errors.New("operation and maintenance services are required")
	}
	if service.maintenance != nil {
		return errors.New("maintenance service is already attached")
	}
	service.maintenance = maintenance
	return nil
}

func (service *OperationService) PreviewSetup(ctx context.Context) (SetupPreviewResponse, error) {
	if service == nil || service.maintenance == nil || service.maintenance.setup == nil {
		return SetupPreviewResponse{}, domain.NewProblem(domain.ErrorCodeCapabilityUnavailable, "Setup operations are unavailable.", "daemon", "Restart the Codock daemon with setup support and retry.", nil)
	}
	return service.maintenance.PreviewSetup(ctx)
}

func (service *OperationService) SubmitSetup(ctx context.Context, request SetupRequest) (OperationAcceptedResponse, error) {
	if service == nil || service.maintenance == nil || service.maintenance.setup == nil {
		return OperationAcceptedResponse{}, domain.NewProblem(domain.ErrorCodeCapabilityUnavailable, "Setup operations are unavailable.", "daemon", "Restart the Codock daemon with setup support and retry.", nil)
	}
	return service.maintenance.SubmitSetup(ctx, request)
}

func (service *OperationService) SubmitUninstall(ctx context.Context, request UninstallRequest) (OperationAcceptedResponse, error) {
	if service == nil || service.maintenance == nil || service.maintenance.uninstall == nil {
		return OperationAcceptedResponse{}, unavailableUninstallProblem()
	}
	return service.maintenance.SubmitUninstall(ctx, request)
}

func (service *OperationService) PrepareUninstallFinalization(ctx context.Context) (func(), error) {
	if service == nil || service.maintenance == nil {
		return nil, errors.New("uninstall finalization is unavailable")
	}
	return service.maintenance.PrepareUninstallFinalization(ctx)
}

func closedMutationIntakeProblem(err error) *domain.Problem {
	return domain.WrapProblem(err, domain.ErrorCodeConflict, "Environment mutation intake is closed because uninstall was accepted.", "environment", "Complete uninstall before installing Codock again.", nil)
}

func (service *OperationService) DrainEnvironmentQueues(ctx context.Context) error {
	if service == nil || service.workers == nil {
		return errors.New("environment operation workers are unavailable")
	}
	return reconcile.DrainEnvironmentQueues(ctx, service.store, service.workers)
}

func (service *OperationService) processNext(ctx context.Context, environmentID domain.ID) (bool, error) {
	queued, err := service.store.NextEnvironmentOperation(ctx, environmentID)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	now := service.now().UTC()
	if queued.NextAttemptAt != nil && now.Before(*queued.NextAttemptAt) {
		service.wakeAt(environmentID, *queued.NextAttemptAt)
		return false, nil
	}
	if queued.Action == domain.OperationActionDown || queued.Action == domain.OperationActionDownVolumes || queued.Action == domain.OperationActionForget {
		return service.processDown(ctx, queued, now)
	}
	var operation domain.Operation
	var environment domain.Environment
	var project domain.Project
	switch queued.Action {
	case domain.OperationActionUp:
		operation, environment, project, err = service.store.StartOrResumeUpOperation(ctx, queued.ID, now)
	case domain.OperationActionReconcile:
		operation, environment, project, err = service.store.StartOrResumeRecoveryOperation(ctx, queued.ID, now)
	default:
		return false, state.ErrOperationNotNext
	}
	if err != nil {
		return false, err
	}
	generation := environment.DesiredGeneration
	if operation.TargetGeneration != nil {
		generation = *operation.TargetGeneration
	}
	request, err := reconcile.EnvironmentRequest(service.installationID, environment.ID, project, environment, generation)
	if err != nil {
		return false, err
	}
	request.OperationID = operation.ID
	result, reconcileErr := service.reconciler.Up(ctx, request)
	if ctx.Err() != nil {
		return false, ctx.Err()
	}
	finishedAt := service.now().UTC()
	if reconcileErr != nil {
		return service.handleReconcileFailure(ctx, operation, environment.ID, reconcileErr, finishedAt)
	}
	if operation.Action == domain.OperationActionReconcile {
		err = service.store.FinishRecoveryOperation(ctx, operation.ID, result.Status, finishedAt)
	} else {
		err = service.store.FinishUpOperation(ctx, operation.ID, result.Status, "", "", finishedAt)
	}
	return true, err
}

func (service *OperationService) processDown(ctx context.Context, queued domain.Operation, startedAt time.Time) (bool, error) {
	operation, environment, project, err := service.store.StartOrResumeDownOperation(ctx, queued.ID, startedAt)
	if err != nil {
		return false, err
	}
	if service.downReconciler == nil {
		finishedAt := service.now().UTC()
		return true, service.store.FinishDownOperationFailed(ctx, operation.ID, domain.ErrorCodeCapabilityUnavailable, "Down reconciliation is unavailable.", finishedAt)
	}
	request, err := reconcile.EnvironmentRequest(service.installationID, environment.ID, project, environment, *operation.TargetGeneration)
	if err != nil {
		return false, err
	}
	request.OperationID = operation.ID
	result, reconcileErr := service.downReconciler.Down(ctx, request, reconcile.DownOptions{
		SourceAvailable: availableProjectSource(project), Forget: operation.Action == domain.OperationActionForget,
		DeleteVolumes: operation.Action == domain.OperationActionDownVolumes,
	})
	if ctx.Err() != nil {
		return false, ctx.Err()
	}
	finishedAt := service.now().UTC()
	if reconcileErr != nil {
		return true, service.store.FinishDownOperationFailed(ctx, operation.ID, domain.ErrorCodeOwnershipConflict, "The environment was only partially removed.", finishedAt)
	}
	service.resultMu.Lock()
	service.downResults[operation.ID] = result
	service.resultMu.Unlock()
	if operation.Action != domain.OperationActionForget {
		return true, service.store.FinishDownOperation(ctx, operation.ID, finishedAt)
	}
	artifacts, err := service.store.GeneratedArtifactsByEnvironment(ctx, environment.ID)
	if err != nil {
		return true, service.store.FinishDownOperationFailed(ctx, operation.ID, domain.ErrorCodeInternal, "Generated artifact state could not be verified.", finishedAt)
	}
	if err := reconcile.CleanupGeneratedArtifacts(service.generatedRoot, artifacts); err != nil {
		return true, service.store.FinishDownOperationFailed(ctx, operation.ID, domain.ErrorCodeOwnershipConflict, "Generated artifact ownership is ambiguous.", finishedAt)
	}
	_, err = service.store.FinishForgetOperation(ctx, state.ForgetCompletion{
		OperationID: operation.ID, TombstoneID: service.newID(), OwnershipDigest: result.OwnershipDigest,
		FinishedAt: finishedAt, RetainUntil: finishedAt.Add(state.TombstoneRetention),
	})
	return true, err
}

func availableProjectSource(project domain.Project) bool {
	root, err := os.Lstat(project.RootPath)
	if err != nil || !root.IsDir() {
		return false
	}
	manifestFile, err := os.Lstat(project.ManifestPath)
	return err == nil && manifestFile.Mode().IsRegular()
}

func (service *OperationService) handleReconcileFailure(ctx context.Context, operation domain.Operation, environmentID domain.ID, failure error, now time.Time) (bool, error) {
	startedAt := now
	if operation.StartedAt != nil {
		startedAt = *operation.StartedAt
	}
	decision := service.retryPolicy.Decide(startedAt, now, operation.AttemptCount, failure)
	if decision.Retry {
		next := now.Add(decision.Delay)
		if err := service.store.ScheduleOperationRetry(ctx, operation.ID, string(decision.Code), decision.Message, next); err != nil {
			return false, err
		}
		service.wakeAt(environmentID, next)
		return false, nil
	}
	message := "The environment did not recover within 30 seconds."
	if decision.Blocked && decision.Message != "" {
		message = decision.Message
		return true, service.store.BlockRecoveryOperation(ctx, operation.ID, decision.Code, message, now)
	}
	if operation.Action == domain.OperationActionReconcile {
		return true, service.store.FailRecoveryOperation(ctx, operation.ID, decision.Code, message, now)
	}
	return true, service.store.FinishUpOperation(ctx, operation.ID, domain.EnvironmentStatusFailed, decision.Code, message, now)
}

func (service *OperationService) queueRecovery(ctx context.Context, environmentID domain.ID) (bool, error) {
	return service.store.QueueRecovery(ctx, state.RecoverySubmission{
		OperationID: service.newID(), RequestID: service.newID(), EnvironmentID: environmentID, CreatedAt: service.now().UTC(),
	})
}

func (service *OperationService) wakeAt(environmentID domain.ID, next time.Time) {
	delay := time.Until(next)
	if delay < 0 {
		delay = 0
	}
	time.AfterFunc(delay, func() { service.workers.Wake(environmentID) })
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
	loaded, digest, err := manifest.LoadSnapshot(request.ManifestPath)
	if err != nil {
		return manifest.Discovery{}, manifest.Manifest{}, nil, err
	}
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
			response.Problem = endpointProblem(endpoint.ReasonCode, endpoint.ReasonMessage, endpoint.Hostname)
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

func (service *OperationService) DiagnosticRetainedRoots(ctx context.Context) error {
	environments, err := service.store.DiagnosticEnvironments(ctx)
	if err != nil {
		return err
	}
	for _, environment := range environments {
		info, err := os.Lstat(environment.ProjectRoot)
		if err != nil || !info.IsDir() {
			return domain.NewProblem(domain.ErrorCodeNotFound, "The retained project root is unavailable.", environment.ProjectRoot, "Restore the project root or run codock down --project "+environment.Project+" --forget.", nil)
		}
	}
	return nil
}

func (service *OperationService) DiagnosticEndpoints(ctx context.Context) error {
	environments, err := service.store.DiagnosticEnvironments(ctx)
	if err != nil {
		return err
	}
	type trackedEndpoint struct {
		address string
	}
	tracked := make([]trackedEndpoint, 0)
	for _, environment := range environments {
		for _, endpoint := range environment.Endpoints {
			if !shouldCheckDiagnosticEndpoint(endpoint.Status) {
				continue
			}
			address := net.JoinHostPort(endpoint.Host, fmt.Sprint(endpoint.Port))
			if endpoint.Status == domain.EndpointStatusAvailable {
				tracked = append(tracked, trackedEndpoint{address: address})
				continue
			}
			message := endpoint.ReasonMessage
			if message == "" {
				message = "The tracked endpoint is unavailable."
			}
			code := endpoint.ReasonCode
			if code == "" {
				code = domain.ErrorCodeCapabilityUnavailable
			}
			return domain.NewProblem(code, message, address, "Fix the endpoint blocker and run codock up again.", nil)
		}
	}
	failures := make([]bool, len(tracked))
	var wait sync.WaitGroup
	for index, endpoint := range tracked {
		wait.Add(1)
		go func() {
			defer wait.Done()
			connection, err := (&net.Dialer{Timeout: time.Second}).DialContext(ctx, "tcp", endpoint.address)
			if err != nil {
				failures[index] = true
				return
			}
			_ = connection.Close()
		}()
	}
	wait.Wait()
	for index, failed := range failures {
		if failed {
			return domain.NewProblem(domain.ErrorCodeCapabilityUnavailable, "The tracked endpoint did not accept a local connection.", tracked[index].address, "Repair the endpoint route or listener, then run codock up again.", nil)
		}
	}
	return nil
}

func (service *OperationService) DiagnosticResolver(ctx context.Context) error {
	environments, err := service.store.DiagnosticEnvironments(ctx)
	if err != nil {
		return err
	}
	for _, environment := range environments {
		for _, endpoint := range environment.Endpoints {
			if !shouldCheckDiagnosticEndpoint(endpoint.Status) {
				continue
			}
			addresses, err := net.DefaultResolver.LookupHost(ctx, endpoint.Host)
			local := false
			for _, address := range addresses {
				if parsed := net.ParseIP(address); parsed != nil && parsed.IsLoopback() {
					local = true
					break
				}
			}
			if err != nil || !local {
				return domain.NewProblem(domain.ErrorCodeCapabilityUnavailable, "The tracked endpoint name does not resolve to loopback.", endpoint.Host, "Repair the managed resolver entry, then run codock doctor again.", nil)
			}
		}
	}
	return nil
}

func shouldCheckDiagnosticEndpoint(status domain.EndpointStatus) bool {
	return status != domain.EndpointStatusRemoved
}

func randomOperationID() domain.ID {
	value := make([]byte, 16)
	if _, err := rand.Read(value); err != nil {
		panic(fmt.Sprintf("generate operation ID: %v", err))
	}
	return domain.ID("codock-" + hex.EncodeToString(value))
}
