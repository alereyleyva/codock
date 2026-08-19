package reconcile

import (
	"context"
	"errors"
	"sort"
	"time"

	"github.com/alereyleyva/codock/internal/docker"
	"github.com/alereyleyva/codock/internal/domain"
	"github.com/alereyleyva/codock/internal/state"
)

type VolumeDeletionRequest struct {
	InstallationID     domain.ID
	EnvironmentID      domain.ID
	ComposeProjectName string
}

type VolumeDeletionResult struct {
	Deleted   []string
	Preserved []string
}

type VolumeState interface {
	PlanVolumeDown(context.Context, domain.ID, bool) (state.VolumeDownPlan, error)
	ObserveVolumeClaim(context.Context, domain.ID, string, bool, time.Time) (domain.VolumeClaim, error)
}

type VolumeRuntime interface {
	InspectVolume(context.Context, string) (docker.Volume, error)
	RemoveVolume(context.Context, string) error
}

type VolumeReconciler struct {
	state   VolumeState
	runtime VolumeRuntime
	now     func() time.Time
}

func NewVolumeReconciler(volumeState VolumeState, runtime VolumeRuntime) *VolumeReconciler {
	return &VolumeReconciler{state: volumeState, runtime: runtime, now: time.Now}
}

func (reconciler *VolumeReconciler) DeleteVolumes(ctx context.Context, request VolumeDeletionRequest) (VolumeDeletionResult, error) {
	result := VolumeDeletionResult{Deleted: make([]string, 0), Preserved: make([]string, 0)}
	if reconciler == nil || reconciler.state == nil || reconciler.runtime == nil || ctx == nil {
		return result, errors.New("volume deletion state, runtime, and context are required")
	}
	if request.InstallationID == "" || request.EnvironmentID == "" || request.ComposeProjectName == "" {
		return result, errors.New("volume deletion ownership is required")
	}
	plan, err := reconciler.state.PlanVolumeDown(ctx, request.EnvironmentID, true)
	if err != nil {
		return result, err
	}
	for _, claim := range plan.Preserved {
		result.Preserved = append(result.Preserved, claim.ComposeKey)
	}
	var failures []error
	for _, claim := range plan.DeleteEligible {
		observed, err := reconciler.runtime.InspectVolume(ctx, claim.DockerVolumeID)
		if docker.IsNotFound(err) {
			result.Deleted = append(result.Deleted, claim.ComposeKey)
			continue
		}
		if err != nil {
			result.Preserved = append(result.Preserved, claim.ComposeKey)
			failures = append(failures, err)
			continue
		}
		expected := docker.VolumeOwnership{
			InstallationID: string(request.InstallationID), EnvironmentID: string(request.EnvironmentID), Token: claim.OwnershipToken,
			ComposeProject: request.ComposeProjectName, ComposeVolume: claim.ComposeKey,
		}
		if observed.Name != claim.DockerVolumeID || docker.VerifyVolumeOwnership(observed.Labels, expected) != nil {
			result.Preserved = append(result.Preserved, claim.ComposeKey)
			if _, err := reconciler.state.ObserveVolumeClaim(ctx, claim.ID, claim.DockerVolumeID, false, reconciler.now().UTC()); err != nil {
				failures = append(failures, err)
			}
			continue
		}
		if err := reconciler.runtime.RemoveVolume(ctx, claim.DockerVolumeID); err != nil && !docker.IsNotFound(err) {
			result.Preserved = append(result.Preserved, claim.ComposeKey)
			failures = append(failures, err)
			continue
		}
		result.Deleted = append(result.Deleted, claim.ComposeKey)
	}
	sort.Strings(result.Deleted)
	sort.Strings(result.Preserved)
	return result, errors.Join(failures...)
}
