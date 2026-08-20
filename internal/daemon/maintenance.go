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

type MaintenanceServiceOptions struct {
	Context context.Context
	Store   *state.Store
	Setup   SetupRunner
	Drain   func(context.Context) error
	NewID   func() domain.ID
	Now     func() time.Time
}

type MaintenanceService struct {
	ctx        context.Context
	cancel     context.CancelFunc
	store      *state.Store
	setup      SetupRunner
	newID      func() domain.ID
	now        func() time.Time
	reconciler *reconcile.MaintenanceReconciler
	wake       chan struct{}
	done       chan struct{}
	closeOnce  sync.Once
	mu         sync.RWMutex
	results    map[domain.ID]reconcile.SetupResult
}

func NewMaintenanceService(options MaintenanceServiceOptions) (*MaintenanceService, error) {
	if options.Store == nil || options.Setup == nil || options.Drain == nil {
		return nil, errors.New("maintenance store, setup reconciler, and environment drain are required")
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
		ctx: ctx, cancel: cancel, store: options.Store, setup: options.Setup,
		newID: options.NewID, now: options.Now, wake: make(chan struct{}, 1), done: make(chan struct{}), results: make(map[domain.ID]reconcile.SetupResult),
	}
	maintenance, err := reconcile.NewMaintenanceReconciler(reconcile.MaintenanceOptions{
		Queue: setupMaintenanceQueue{Store: options.Store}, Drain: options.Drain, Now: options.Now,
		Apply: func(ctx context.Context, operation domain.Operation) error {
			if operation.Action != domain.OperationActionSetup {
				return state.ErrOperationNotNext
			}
			result, err := service.setup.Setup(ctx, operation.ID)
			service.mu.Lock()
			service.results[operation.ID] = result
			service.mu.Unlock()
			return err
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

type setupMaintenanceQueue struct {
	*state.Store
}

func (queue setupMaintenanceQueue) NextMaintenanceOperation(ctx context.Context) (domain.Operation, error) {
	operation, err := queue.Store.NextMaintenanceOperation(ctx)
	if err != nil {
		return domain.Operation{}, err
	}
	if operation.Action != domain.OperationActionSetup {
		return domain.Operation{}, sql.ErrNoRows
	}
	return operation, nil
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
	if service == nil || service.setup == nil {
		return SetupPreviewResponse{}, errors.New("setup service is unavailable")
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

func (service *MaintenanceService) SubmitSetup(ctx context.Context, request SetupRequest) (OperationAcceptedResponse, error) {
	if service == nil || service.store == nil {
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
	if operation.Action != domain.OperationActionSetup {
		return OperationResponse{}, domain.NewProblem(domain.ErrorCodeNotFound, "The setup operation is not tracked.", operationID, "Use a setup operation ID returned by Codock.", nil)
	}
	response := OperationResponse{ID: string(operation.ID), Action: operation.Action, Status: operation.Status, Phase: operation.Phase}
	if operation.Status != domain.OperationStatusSucceeded && operation.Status != domain.OperationStatusFailed {
		return response, nil
	}
	service.mu.RLock()
	result, exists := service.results[operation.ID]
	service.mu.RUnlock()
	if !exists {
		result = reconcile.SetupResult{Status: reconcile.SetupStatusReady, Checks: []reconcile.SetupCheck{}, Changes: []reconcile.SetupChange{}}
		if operation.Status == domain.OperationStatusFailed {
			result.Status = reconcile.SetupStatusFailed
		}
	}
	response.Result = &OperationResult{Setup: &SetupResponse{Status: result.Status, Checks: result.Checks, Changes: result.Changes}}
	if operation.Status == domain.OperationStatusFailed {
		response.Problem = operationProblem(operation.LastErrorCode, operation.LastErrorMessage, "setup")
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
