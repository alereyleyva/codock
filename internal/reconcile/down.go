package reconcile

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"sort"

	"github.com/alereyleyva/codock/internal/domain"
)

type DownOptions struct {
	SourceAvailable bool
	Forget          bool
	DeleteVolumes   bool
}

type DownPlan struct {
	Endpoints        []domain.Endpoint
	PreservedVolumes []string
	Value            any
}

type DownResult struct {
	Status              domain.EnvironmentStatus
	Endpoints           []domain.Endpoint
	PreservedVolumes    []string
	DeletedVolumes      []string
	RemovedResources    []string
	AllocationsRetained bool
	OwnershipDigest     []byte
	Value               any
}

type DownAdapter interface {
	VerifyDownOwnership(context.Context, Request) error
	PrepareDown(context.Context, Request) (DownPlan, error)
	WithdrawEndpoints(context.Context, Request, DownPlan) error
	ComposeDown(context.Context, Request, DownPlan) ([]string, error)
	SourceLessDown(context.Context, Request, DownPlan) ([]string, error)
	PersistDown(context.Context, Request, DownResult) error
}

type DownVolumeDeleter interface {
	DeleteOwnedVolumes(context.Context, Request) (VolumeDeletionResult, error)
}

type DownReconciler struct {
	adapter DownAdapter
}

func NewDownReconciler(adapter DownAdapter) *DownReconciler {
	return &DownReconciler{adapter: adapter}
}

func (reconciler *DownReconciler) Down(ctx context.Context, request Request, options DownOptions) (DownResult, error) {
	if reconciler == nil || reconciler.adapter == nil {
		return DownResult{}, errors.New("down reconciliation adapter is required")
	}
	if ctx == nil || request.InstallationID == "" || request.EnvironmentID == "" || request.ComposeProjectName == "" || request.Generation <= 0 {
		return DownResult{}, errors.New("down reconciliation context, ownership, project, and generation are required")
	}
	if options.DeleteVolumes && !options.SourceAvailable {
		return DownResult{}, errors.New("volume deletion requires an available validated Compose source")
	}
	if err := reconciler.adapter.VerifyDownOwnership(ctx, request); err != nil {
		return DownResult{}, fmt.Errorf("verify down ownership: %w", err)
	}
	if err := observeOperationCheckpoints(ctx, reconciler.adapter, request); err != nil {
		return DownResult{}, fmt.Errorf("record down phase observation: %w", err)
	}
	plan, err := reconciler.adapter.PrepareDown(ctx, request)
	if err != nil {
		return DownResult{}, fmt.Errorf("prepare down reconciliation: %w", err)
	}
	if err := beginExternalPhase(ctx, reconciler.adapter, request, "endpoint_withdrawal", false); err != nil {
		return DownResult{}, fmt.Errorf("begin endpoint withdrawal phase: %w", err)
	}
	if err := reconciler.adapter.WithdrawEndpoints(ctx, request, plan); err != nil {
		return DownResult{}, fmt.Errorf("withdraw environment endpoints: %w", err)
	}
	if err := completeExternalPhase(ctx, reconciler.adapter, request, "endpoint_withdrawal"); err != nil {
		return DownResult{}, fmt.Errorf("complete endpoint withdrawal phase: %w", err)
	}
	if err := reconciler.adapter.VerifyDownOwnership(ctx, request); err != nil {
		return DownResult{}, fmt.Errorf("recheck down ownership: %w", err)
	}
	var removed []string
	if options.SourceAvailable {
		if err := beginExternalPhase(ctx, reconciler.adapter, request, "compose_down", true); err != nil {
			return DownResult{}, fmt.Errorf("begin Compose down phase: %w", err)
		}
		removed, err = reconciler.adapter.ComposeDown(ctx, request, plan)
	} else {
		if err := beginExternalPhase(ctx, reconciler.adapter, request, "source_less_down", true); err != nil {
			return DownResult{}, fmt.Errorf("begin source-less down phase: %w", err)
		}
		removed, err = reconciler.adapter.SourceLessDown(ctx, request, plan)
	}
	if err != nil {
		return DownResult{}, fmt.Errorf("remove environment resources: %w", err)
	}
	removalPhase := "source_less_down"
	if options.SourceAvailable {
		removalPhase = "compose_down"
	}
	if err := completeExternalPhase(ctx, reconciler.adapter, request, removalPhase); err != nil {
		return DownResult{}, fmt.Errorf("complete down removal phase: %w", err)
	}
	var deletedVolumes []string
	var preserved []string
	if options.DeleteVolumes {
		if err := reconciler.adapter.VerifyDownOwnership(ctx, request); err != nil {
			return DownResult{}, fmt.Errorf("recheck volume ownership: %w", err)
		}
		if err := beginExternalPhase(ctx, reconciler.adapter, request, "delete_volumes", true); err != nil {
			return DownResult{}, fmt.Errorf("begin volume deletion phase: %w", err)
		}
		deleter, ok := reconciler.adapter.(DownVolumeDeleter)
		if !ok {
			return DownResult{}, errors.New("verified volume deletion is unavailable")
		}
		volumeResult, err := deleter.DeleteOwnedVolumes(ctx, request)
		if err != nil {
			return DownResult{}, fmt.Errorf("delete verified environment volumes: %w", err)
		}
		deletedVolumes = append(deletedVolumes, volumeResult.Deleted...)
		preserved = append([]string(nil), volumeResult.Preserved...)
		if err := completeExternalPhase(ctx, reconciler.adapter, request, "delete_volumes"); err != nil {
			return DownResult{}, fmt.Errorf("complete volume deletion phase: %w", err)
		}
	}
	sort.Strings(removed)
	if preserved == nil {
		preserved = append([]string(nil), plan.PreservedVolumes...)
	}
	sort.Strings(preserved)
	sort.Strings(deletedVolumes)
	digest := sha256.New()
	_, _ = digest.Write([]byte(string(request.InstallationID) + "\x00" + string(request.EnvironmentID) + "\x00" + request.ComposeProjectName))
	for _, resource := range removed {
		_, _ = digest.Write([]byte("\x00removed\x00" + resource))
	}
	for _, volume := range preserved {
		_, _ = digest.Write([]byte("\x00preserved\x00" + volume))
	}
	for _, volume := range deletedVolumes {
		_, _ = digest.Write([]byte("\x00deleted\x00" + volume))
	}
	result := DownResult{
		Status: domain.EnvironmentStatusStopped, Endpoints: append([]domain.Endpoint(nil), plan.Endpoints...),
		PreservedVolumes: preserved, DeletedVolumes: deletedVolumes, RemovedResources: removed, AllocationsRetained: !options.Forget,
		OwnershipDigest: digest.Sum(nil), Value: plan.Value,
	}
	if err := beginExternalPhase(ctx, reconciler.adapter, request, "final_down_state", false); err != nil {
		return DownResult{}, fmt.Errorf("begin final down state phase: %w", err)
	}
	if err := reconciler.adapter.PersistDown(ctx, request, result); err != nil {
		return DownResult{}, fmt.Errorf("persist final down state: %w", err)
	}
	if err := completeExternalPhase(ctx, reconciler.adapter, request, "final_down_state"); err != nil {
		return DownResult{}, fmt.Errorf("complete final down state phase: %w", err)
	}
	return result, nil
}
