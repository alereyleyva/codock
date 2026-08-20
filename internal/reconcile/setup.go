package reconcile

import (
	"context"
	"errors"
	"fmt"

	"github.com/alereyleyva/codock/internal/domain"
)

var ErrSetupCapabilityUnavailable = errors.New("a required setup capability is unavailable")

type SetupStatus string

const (
	SetupStatusPreview SetupStatus = "preview"
	SetupStatusReady   SetupStatus = "ready"
	SetupStatusFailed  SetupStatus = "failed"
)

type SetupCheckStatus string

const (
	SetupCheckOK      SetupCheckStatus = "ok"
	SetupCheckWarning SetupCheckStatus = "warning"
	SetupCheckFailed  SetupCheckStatus = "failed"
)

type SetupChangeStatus string

const (
	SetupChangePending   SetupChangeStatus = "pending"
	SetupChangeApplied   SetupChangeStatus = "applied"
	SetupChangeUnchanged SetupChangeStatus = "unchanged"
)

type ElevationRequest struct {
	Executable string   `json:"executable"`
	Arguments  []string `json:"arguments"`
}

type SetupCheck struct {
	Name    string           `json:"name"`
	Status  SetupCheckStatus `json:"status"`
	Message string           `json:"message"`
}

type SetupChange struct {
	Name        string            `json:"name"`
	Description string            `json:"description"`
	Privileged  bool              `json:"privileged"`
	Status      SetupChangeStatus `json:"status"`
	Elevation   *ElevationRequest `json:"-"`
}

type SetupResult struct {
	Status  SetupStatus   `json:"status"`
	Checks  []SetupCheck  `json:"checks"`
	Changes []SetupChange `json:"changes"`
}

type SetupCapabilityAdapter interface {
	Verify(context.Context) ([]SetupCheck, error)
}

type SetupStep interface {
	Preview(context.Context) ([]SetupChange, error)
	Apply(context.Context) ([]SetupChange, error)
}

type PrivatePathAdapter interface {
	SetupStep
}

type HelperEnrollmentAdapter interface {
	SetupStep
}

type ServiceRegistrationAdapter interface {
	SetupStep
}

type SharedResourceAdapter interface {
	SetupStep
}

type SetupOptions struct {
	Capabilities SetupCapabilityAdapter
	Paths        PrivatePathAdapter
	Helper       HelperEnrollmentAdapter
	Service      ServiceRegistrationAdapter
	Shared       SharedResourceAdapter
}

type SetupReconciler struct {
	capabilities SetupCapabilityAdapter
	steps        []SetupStep
}

func NewSetupReconciler(options SetupOptions) (*SetupReconciler, error) {
	if options.Capabilities == nil || options.Paths == nil || options.Helper == nil || options.Service == nil || options.Shared == nil {
		return nil, errors.New("setup capability, private path, helper, service, and shared-resource adapters are required")
	}
	return &SetupReconciler{
		capabilities: options.Capabilities,
		steps:        []SetupStep{options.Paths, options.Helper, options.Service, options.Shared},
	}, nil
}

func (reconciler *SetupReconciler) Preview(ctx context.Context) (SetupResult, error) {
	if reconciler == nil || ctx == nil {
		return SetupResult{}, errors.New("setup reconciler and context are required")
	}
	checks, err := reconciler.capabilities.Verify(ctx)
	if err != nil {
		return SetupResult{Status: SetupStatusFailed, Checks: nonNilChecks(checks), Changes: []SetupChange{}}, fmt.Errorf("verify setup capabilities: %w", err)
	}
	changes := make([]SetupChange, 0)
	for _, step := range reconciler.steps {
		previewed, err := step.Preview(ctx)
		if err != nil {
			return SetupResult{Status: SetupStatusFailed, Checks: nonNilChecks(checks), Changes: nonNilChanges(changes)}, fmt.Errorf("preview setup change: %w", err)
		}
		if err := validateSetupChanges(previewed); err != nil {
			return SetupResult{Status: SetupStatusFailed, Checks: nonNilChecks(checks), Changes: nonNilChanges(changes)}, err
		}
		changes = append(changes, previewed...)
	}
	return SetupResult{Status: SetupStatusPreview, Checks: nonNilChecks(checks), Changes: nonNilChanges(changes)}, nil
}

func (reconciler *SetupReconciler) Setup(ctx context.Context, _ ...domain.ID) (SetupResult, error) {
	preview, err := reconciler.Preview(ctx)
	if err != nil {
		preview.Status = SetupStatusFailed
		return preview, err
	}
	for _, check := range preview.Checks {
		if check.Status == SetupCheckFailed {
			preview.Status = SetupStatusFailed
			return preview, ErrSetupCapabilityUnavailable
		}
	}

	applied := make([]SetupChange, 0, len(preview.Changes))
	for _, step := range reconciler.steps {
		changes, err := step.Apply(ctx)
		if err != nil {
			return SetupResult{Status: SetupStatusFailed, Checks: preview.Checks, Changes: mergeSetupChanges(preview.Changes, applied)}, fmt.Errorf("apply setup change: %w", err)
		}
		if err := validateSetupChanges(changes); err != nil {
			return SetupResult{Status: SetupStatusFailed, Checks: preview.Checks, Changes: mergeSetupChanges(preview.Changes, applied)}, err
		}
		applied = append(applied, changes...)
	}
	return SetupResult{Status: SetupStatusReady, Checks: preview.Checks, Changes: mergeSetupChanges(preview.Changes, applied)}, nil
}

func validateSetupChanges(changes []SetupChange) error {
	for _, change := range changes {
		if change.Name == "" || change.Description == "" {
			return errors.New("setup change name and description are required")
		}
		if change.Status != SetupChangePending && change.Status != SetupChangeApplied && change.Status != SetupChangeUnchanged {
			return errors.New("setup change status is invalid")
		}
		if change.Elevation != nil && !change.Privileged {
			return errors.New("setup elevation requires a privileged change")
		}
	}
	return nil
}

func mergeSetupChanges(preview, applied []SetupChange) []SetupChange {
	byName := make(map[string]SetupChange, len(applied))
	for _, change := range applied {
		byName[change.Name] = change
	}
	merged := make([]SetupChange, 0, len(preview))
	for _, change := range preview {
		if result, exists := byName[change.Name]; exists {
			if result.Description == "" {
				result.Description = change.Description
			}
			result.Privileged = change.Privileged
			result.Elevation = nil
			merged = append(merged, result)
			continue
		}
		change.Elevation = nil
		merged = append(merged, change)
	}
	return nonNilChanges(merged)
}

func nonNilChecks(checks []SetupCheck) []SetupCheck {
	if checks == nil {
		return []SetupCheck{}
	}
	return checks
}

func nonNilChanges(changes []SetupChange) []SetupChange {
	if changes == nil {
		return []SetupChange{}
	}
	return changes
}
