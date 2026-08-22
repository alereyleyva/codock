package daemon

import (
	"context"
	"database/sql"
	"errors"
	"sync"
	"time"

	"github.com/alereyleyva/codock/internal/domain"
	"github.com/alereyleyva/codock/internal/reconcile"
	"github.com/alereyleyva/codock/internal/state"
)

type SetupRunner interface {
	Preview(context.Context) (reconcile.SetupResult, error)
	Setup(context.Context, ...domain.ID) (reconcile.SetupResult, error)
}

type UninstallRunner interface {
	Uninstall(context.Context, ...domain.ID) (reconcile.UninstallResult, error)
}

type MaintenanceServiceOptions struct {
	Context   context.Context
	Store     *state.Store
	Setup     SetupRunner
	Uninstall UninstallRunner
	Drain     func(context.Context) error
	NewID     func() domain.ID
	Now       func() time.Time
	Finalize  func()
}

type MaintenanceService struct {
	ctx              context.Context
	cancel           context.CancelFunc
	store            *state.Store
	setup            SetupRunner
	uninstall        UninstallRunner
	newID            func() domain.ID
	now              func() time.Time
	finalize         func()
	reconciler       *reconcile.MaintenanceReconciler
	wake             chan struct{}
	done             chan struct{}
	closeOnce        sync.Once
	mu               sync.RWMutex
	setupResults     map[domain.ID]reconcile.SetupResult
	uninstallResults map[domain.ID]reconcile.UninstallResult
}

func NewMaintenanceService(options MaintenanceServiceOptions) (*MaintenanceService, error) {
	if options.Store == nil || (options.Setup == nil && options.Uninstall == nil) || options.Drain == nil {
		return nil, errors.New("maintenance store, at least one maintenance reconciler, and environment drain are required")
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
	ctx, cancel := context.WithCancel(options.Context)
	service := &MaintenanceService{
		ctx: ctx, cancel: cancel, store: options.Store, setup: options.Setup, uninstall: options.Uninstall,
		newID: options.NewID, now: options.Now, finalize: options.Finalize, wake: make(chan struct{}, 1), done: make(chan struct{}), setupResults: make(map[domain.ID]reconcile.SetupResult), uninstallResults: make(map[domain.ID]reconcile.UninstallResult),
	}
	maintenance, err := reconcile.NewMaintenanceReconciler(reconcile.MaintenanceOptions{
		Queue: options.Store, Drain: options.Drain, Now: options.Now,
		Apply: func(ctx context.Context, operation domain.Operation) error {
			switch operation.Action {
			case domain.OperationActionSetup:
				if service.setup == nil {
					return errors.New("setup reconciler is unavailable")
				}
				result, err := service.setup.Setup(ctx, operation.ID)
				resultErr := service.store.SaveMaintenanceResult(ctx, operation.ID, result)
				service.mu.Lock()
				service.setupResults[operation.ID] = result
				service.mu.Unlock()
				return errors.Join(err, resultErr)
			case domain.OperationActionUninstall:
				if service.uninstall == nil {
					return errors.New("uninstall reconciler is unavailable")
				}
				result, err := service.uninstall.Uninstall(ctx, operation.ID)
				resultErr := service.store.SaveMaintenanceResult(ctx, operation.ID, result)
				service.mu.Lock()
				service.uninstallResults[operation.ID] = result
				service.mu.Unlock()
				return errors.Join(err, resultErr)
			default:
				return state.ErrOperationNotNext
			}
		},
	})
	if err != nil {
		cancel()
		return nil, err
	}
	service.reconciler = maintenance
	go service.run()
	service.notify()
	return service, nil
}

func (service *MaintenanceService) Close() {
	if service != nil && service.cancel != nil {
		service.closeOnce.Do(func() {
			service.cancel()
			<-service.done
		})
	}
}

func (service *MaintenanceService) PreviewSetup(ctx context.Context) (SetupPreviewResponse, error) {
	if service == nil || service.store == nil || service.setup == nil {
		return SetupPreviewResponse{}, errors.New("setup service is unavailable")
	}
	maintenance, err := service.store.MaintenanceState(ctx)
	if err != nil {
		return SetupPreviewResponse{}, err
	}
	if maintenance.UninstallOperationID != "" {
		return SetupPreviewResponse{}, domain.NewProblem(domain.ErrorCodeConflict, "Setup intake is closed because uninstall was accepted.", "setup", "Complete uninstall before installing Codock again.", nil)
	}
	result, err := service.setup.Preview(ctx)
	if err != nil {
		return SetupPreviewResponse{}, err
	}
	changes := make([]SetupPreviewChange, 0, len(result.Changes))
	for _, change := range result.Changes {
		changes = append(changes, SetupPreviewChange{
			Name: change.Name, Description: change.Description, Privileged: change.Privileged,
			Status: change.Status, Elevation: change.Elevation,
		})
	}
	return SetupPreviewResponse{Checks: result.Checks, Changes: changes}, nil
}

func (service *MaintenanceService) SubmitUninstall(ctx context.Context, request UninstallRequest) (OperationAcceptedResponse, error) {
	if service == nil || service.store == nil || service.uninstall == nil {
		return OperationAcceptedResponse{}, errors.New("uninstall service is unavailable")
	}
	accepted, err := service.store.SubmitUninstall(ctx, state.MaintenanceSubmission{OperationID: service.newID(), RequestID: domain.ID(request.RequestID), CreatedAt: service.now().UTC()})
	if errors.Is(err, state.ErrRequestIDConflict) {
		return OperationAcceptedResponse{}, domain.WrapProblem(err, domain.ErrorCodeRequestIDConflict, "The request ID was already used for another operation.", request.RequestID, "Use a new request ID and retry uninstall.", nil)
	}
	if err != nil {
		return OperationAcceptedResponse{}, err
	}
	service.notify()
	return OperationAcceptedResponse{OperationID: string(accepted.Operation.ID), Status: accepted.Operation.Status}, nil
}

func (service *MaintenanceService) PrepareUninstallFinalization(ctx context.Context) (func(), error) {
	if service == nil || service.store == nil || service.finalize == nil {
		return nil, errors.New("uninstall finalization is unavailable")
	}
	maintenance, err := service.store.MaintenanceState(ctx)
	if err != nil {
		return nil, err
	}
	if maintenance.UninstallOperationID == "" {
		return nil, errors.New("uninstall has not been accepted")
	}
	operation, err := service.store.Operation(ctx, maintenance.UninstallOperationID)
	if err != nil {
		return nil, err
	}
	var result reconcile.UninstallResult
	if operation.Status != domain.OperationStatusSucceeded {
		return nil, errors.New("uninstall has not completed successfully")
	}
	if err := service.store.MaintenanceResult(ctx, operation.ID, &result); err != nil {
		return nil, err
	}
	if result.Status != reconcile.UninstallStatusRemoved {
		return nil, errors.New("uninstall has unresolved residual actions")
	}
	return service.finalize, nil
}

func (service *MaintenanceService) SubmitSetup(ctx context.Context, request SetupRequest) (OperationAcceptedResponse, error) {
	if service == nil || service.store == nil || service.setup == nil {
		return OperationAcceptedResponse{}, errors.New("setup service is unavailable")
	}
	accepted, err := service.store.SubmitSetup(ctx, state.MaintenanceSubmission{
		OperationID: service.newID(), RequestID: domain.ID(request.RequestID), CreatedAt: service.now().UTC(),
	})
	if errors.Is(err, state.ErrRequestIDConflict) {
		return OperationAcceptedResponse{}, domain.WrapProblem(err, domain.ErrorCodeRequestIDConflict, "The request ID was already used for another operation.", request.RequestID, "Use a new request ID and retry setup.", nil)
	}
	if errors.Is(err, state.ErrSetupIntakeClosed) {
		return OperationAcceptedResponse{}, domain.WrapProblem(err, domain.ErrorCodeConflict, "Setup intake is closed because uninstall was accepted.", "setup", "Complete uninstall before installing Codock again.", nil)
	}
	if err != nil {
		return OperationAcceptedResponse{}, err
	}
	service.notify()
	return OperationAcceptedResponse{OperationID: string(accepted.Operation.ID), Status: accepted.Operation.Status}, nil
}

func (service *MaintenanceService) Operation(ctx context.Context, operationID string) (OperationResponse, error) {
	operation, err := service.store.Operation(ctx, domain.ID(operationID))
	if errors.Is(err, sql.ErrNoRows) {
		return OperationResponse{}, domain.WrapProblem(err, domain.ErrorCodeNotFound, "The operation is not tracked.", operationID, "Use an operation ID returned by Codock.", nil)
	}
	if err != nil {
		return OperationResponse{}, err
	}
	if operation.Action != domain.OperationActionSetup && operation.Action != domain.OperationActionUninstall {
		return OperationResponse{}, domain.NewProblem(domain.ErrorCodeNotFound, "The maintenance operation is not tracked.", operationID, "Use a setup or uninstall operation ID returned by Codock.", nil)
	}
	response := OperationResponse{ID: string(operation.ID), Action: operation.Action, Status: operation.Status, Phase: operation.Phase}
	if operation.Status != domain.OperationStatusSucceeded && operation.Status != domain.OperationStatusFailed {
		return response, nil
	}
	service.mu.RLock()
	if operation.Action == domain.OperationActionSetup {
		result, exists := service.setupResults[operation.ID]
		service.mu.RUnlock()
		if !exists {
			if err := service.store.MaintenanceResult(ctx, operation.ID, &result); errors.Is(err, sql.ErrNoRows) {
				result = reconcile.SetupResult{Status: reconcile.SetupStatusReady, Checks: []reconcile.SetupCheck{}, Changes: []reconcile.SetupChange{}}
				if operation.Status == domain.OperationStatusFailed {
					result.Status = reconcile.SetupStatusFailed
				}
			} else if err != nil {
				return OperationResponse{}, err
			}
		}
		response.Result = &OperationResult{Setup: &SetupResponse{Status: result.Status, Checks: result.Checks, Changes: result.Changes}}
	} else {
		result, exists := service.uninstallResults[operation.ID]
		service.mu.RUnlock()
		if !exists {
			if err := service.store.MaintenanceResult(ctx, operation.ID, &result); errors.Is(err, sql.ErrNoRows) {
				result = reconcile.UninstallResult{Status: reconcile.UninstallStatusRemoved, Removed: []string{}, ResidualActions: []reconcile.ResidualAction{}, PreservedProjectData: []string{}}
			} else if err != nil {
				return OperationResponse{}, err
			}
		}
		response.Result = &OperationResult{Uninstall: &UninstallResponse{Status: result.Status, Removed: result.Removed, ResidualActions: result.ResidualActions, PreservedProjectData: result.PreservedProjectData}}
	}
	if operation.Status == domain.OperationStatusFailed {
		response.Problem = operationProblem(operation.LastErrorCode, operation.LastErrorMessage, string(operation.Action))
	}
	return response, nil
}

func (service *MaintenanceService) notify() {
	select {
	case service.wake <- struct{}{}:
	default:
	}
}

func (service *MaintenanceService) run() {
	defer close(service.done)
	for {
		select {
		case <-service.ctx.Done():
			return
		case <-service.wake:
			for {
				processed, _ := service.reconciler.ProcessNext(service.ctx)
				if !processed {
					break
				}
			}
		}
	}
}
