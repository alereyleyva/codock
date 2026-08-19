package reconcile

import (
	"context"
	"errors"
	"fmt"

	"github.com/alereyleyva/codock/internal/domain"
)

type Subsystem string

const (
	SubsystemCompose  Subsystem = "compose"
	SubsystemDocker   Subsystem = "docker"
	SubsystemResolver Subsystem = "resolver"
	SubsystemHTTP     Subsystem = "http"
	SubsystemTCP      Subsystem = "tcp"
)

type Request struct {
	OperationID        domain.ID
	InstallationID     domain.ID
	EnvironmentID      domain.ID
	ProjectID          domain.ID
	ProjectRoot        string
	ManifestPath       string
	Project            string
	Environment        string
	ComposeProjectName string
	Generation         int64
}

type Plan struct {
	Endpoints []domain.Endpoint
	Value     any
}

type Result struct {
	Status             domain.EnvironmentStatus
	Endpoints          []domain.Endpoint
	ComposeProjectName string
	Value              any
}

type UpAdapter interface {
	Observe(context.Context, Subsystem, Request) error
	Prepare(context.Context, Request) (Plan, error)
	PersistPending(context.Context, Request, Plan) error
	ComposeUp(context.Context, Request, Plan) error
	ObserveApplied(context.Context, Request, Plan) (Plan, error)
	ReconcileResolver(context.Context, Request, Plan) error
	ReconcileHTTP(context.Context, Request, Plan) error
	ReconcileTCP(context.Context, Request, Plan) error
	Reachability(context.Context, Request, Plan) map[domain.ID]error
	PersistFinal(context.Context, Request, Result) error
}

type UpReconciler struct {
	adapter UpAdapter
}

func NewUpReconciler(adapter UpAdapter) *UpReconciler {
	return &UpReconciler{adapter: adapter}
}

func (reconciler *UpReconciler) Up(ctx context.Context, request Request) (Result, error) {
	if reconciler == nil || reconciler.adapter == nil {
		return Result{}, errors.New("up reconciliation adapter is required")
	}
	if ctx == nil || request.InstallationID == "" || request.EnvironmentID == "" || request.Generation <= 0 {
		return Result{}, errors.New("up reconciliation context, ownership, and generation are required")
	}
	for _, subsystem := range []Subsystem{SubsystemCompose, SubsystemDocker, SubsystemResolver, SubsystemHTTP, SubsystemTCP} {
		if err := reconciler.adapter.Observe(ctx, subsystem, request); err != nil {
			return Result{}, fmt.Errorf("observe %s before reconciliation: %w", subsystem, err)
		}
	}
	if err := observeOperationCheckpoints(ctx, reconciler.adapter, request); err != nil {
		return Result{}, fmt.Errorf("record external phase observation: %w", err)
	}

	plan, err := reconciler.adapter.Prepare(ctx, request)
	if err != nil {
		return Result{}, fmt.Errorf("prepare up reconciliation: %w", err)
	}
	if err := beginExternalPhase(ctx, reconciler.adapter, request, "pending_state", false); err != nil {
		return Result{}, fmt.Errorf("begin pending state phase: %w", err)
	}
	if err := reconciler.adapter.PersistPending(ctx, request, plan); err != nil {
		return Result{}, fmt.Errorf("persist pending up state: %w", err)
	}
	if err := completeExternalPhase(ctx, reconciler.adapter, request, "pending_state"); err != nil {
		return Result{}, fmt.Errorf("complete pending state phase: %w", err)
	}
	if err := beginExternalPhase(ctx, reconciler.adapter, request, "compose_up", false); err != nil {
		return Result{}, fmt.Errorf("begin Compose phase: %w", err)
	}
	if err := reconciler.adapter.ComposeUp(ctx, request, plan); err != nil {
		return Result{}, fmt.Errorf("reconcile Compose: %w", err)
	}
	if err := completeExternalPhase(ctx, reconciler.adapter, request, "compose_up"); err != nil {
		return Result{}, fmt.Errorf("complete Compose phase: %w", err)
	}
	if err := beginExternalPhase(ctx, reconciler.adapter, request, "docker_observation", false); err != nil {
		return Result{}, fmt.Errorf("begin Docker observation phase: %w", err)
	}
	applied, err := reconciler.adapter.ObserveApplied(ctx, request, plan)
	if err != nil {
		return Result{}, fmt.Errorf("observe applied Docker state: %w", err)
	}
	if err := completeExternalPhase(ctx, reconciler.adapter, request, "docker_observation"); err != nil {
		return Result{}, fmt.Errorf("complete Docker observation phase: %w", err)
	}
	if err := beginExternalPhase(ctx, reconciler.adapter, request, "resolver", false); err != nil {
		return Result{}, fmt.Errorf("begin resolver phase: %w", err)
	}
	if err := reconciler.adapter.ReconcileResolver(ctx, request, applied); err != nil {
		return Result{}, fmt.Errorf("reconcile resolver: %w", err)
	}
	if err := completeExternalPhase(ctx, reconciler.adapter, request, "resolver"); err != nil {
		return Result{}, fmt.Errorf("complete resolver phase: %w", err)
	}
	if err := beginExternalPhase(ctx, reconciler.adapter, request, "http_routes", false); err != nil {
		return Result{}, fmt.Errorf("begin HTTP route phase: %w", err)
	}
	if err := reconciler.adapter.ReconcileHTTP(ctx, request, applied); err != nil {
		return Result{}, fmt.Errorf("reconcile HTTP routes: %w", err)
	}
	if err := completeExternalPhase(ctx, reconciler.adapter, request, "http_routes"); err != nil {
		return Result{}, fmt.Errorf("complete HTTP route phase: %w", err)
	}
	if err := beginExternalPhase(ctx, reconciler.adapter, request, "tcp_listeners", false); err != nil {
		return Result{}, fmt.Errorf("begin TCP listener phase: %w", err)
	}
	if err := reconciler.adapter.ReconcileTCP(ctx, request, applied); err != nil {
		return Result{}, fmt.Errorf("reconcile TCP listeners: %w", err)
	}
	if err := completeExternalPhase(ctx, reconciler.adapter, request, "tcp_listeners"); err != nil {
		return Result{}, fmt.Errorf("complete TCP listener phase: %w", err)
	}

	endpointErrors := reconciler.adapter.Reachability(ctx, request, applied)
	result := Result{
		Endpoints:          append([]domain.Endpoint(nil), applied.Endpoints...),
		ComposeProjectName: request.ComposeProjectName,
		Value:              applied.Value,
	}
	available := 0
	for index := range result.Endpoints {
		failure := endpointErrors[result.Endpoints[index].ID]
		if failure == nil {
			result.Endpoints[index].Status = domain.EndpointStatusAvailable
			result.Endpoints[index].ReasonCode = ""
			result.Endpoints[index].ReasonMessage = ""
			available++
			continue
		}
		result.Endpoints[index].Status = domain.EndpointStatusUnavailable
		result.Endpoints[index].ReasonCode = domain.ErrorCodeCapabilityUnavailable
		result.Endpoints[index].ReasonMessage = "The endpoint did not pass its local reachability check."
	}
	switch {
	case available == len(result.Endpoints) && available > 0:
		result.Status = domain.EnvironmentStatusReady
	case available > 0:
		result.Status = domain.EnvironmentStatusDegraded
	default:
		result.Status = domain.EnvironmentStatusFailed
	}
	if err := beginExternalPhase(ctx, reconciler.adapter, request, "final_state", false); err != nil {
		return Result{}, fmt.Errorf("begin final state phase: %w", err)
	}
	if err := reconciler.adapter.PersistFinal(ctx, request, result); err != nil {
		return Result{}, fmt.Errorf("persist final up state: %w", err)
	}
	if err := completeExternalPhase(ctx, reconciler.adapter, request, "final_state"); err != nil {
		return Result{}, fmt.Errorf("complete final state phase: %w", err)
	}
	return result, nil
}
