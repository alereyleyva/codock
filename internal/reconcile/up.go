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

	plan, err := reconciler.adapter.Prepare(ctx, request)
	if err != nil {
		return Result{}, fmt.Errorf("prepare up reconciliation: %w", err)
	}
	if err := reconciler.adapter.PersistPending(ctx, request, plan); err != nil {
		return Result{}, fmt.Errorf("persist pending up state: %w", err)
	}
	if err := reconciler.adapter.ComposeUp(ctx, request, plan); err != nil {
		return Result{}, fmt.Errorf("reconcile Compose: %w", err)
	}
	applied, err := reconciler.adapter.ObserveApplied(ctx, request, plan)
	if err != nil {
		return Result{}, fmt.Errorf("observe applied Docker state: %w", err)
	}
	if err := reconciler.adapter.ReconcileResolver(ctx, request, applied); err != nil {
		return Result{}, fmt.Errorf("reconcile resolver: %w", err)
	}
	if err := reconciler.adapter.ReconcileHTTP(ctx, request, applied); err != nil {
		return Result{}, fmt.Errorf("reconcile HTTP routes: %w", err)
	}
	if err := reconciler.adapter.ReconcileTCP(ctx, request, applied); err != nil {
		return Result{}, fmt.Errorf("reconcile TCP listeners: %w", err)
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
	if err := reconciler.adapter.PersistFinal(ctx, request, result); err != nil {
		return Result{}, fmt.Errorf("persist final up state: %w", err)
	}
	return result, nil
}
