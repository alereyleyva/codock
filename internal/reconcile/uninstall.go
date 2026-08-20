package reconcile

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"github.com/alereyleyva/codock/internal/domain"
)

type UninstallStatus string

const (
	UninstallStatusRemoved  UninstallStatus = "removed"
	UninstallStatusResidual UninstallStatus = "residual"
)

type ResidualAction struct {
	Resource    string `json:"resource"`
	Message     string `json:"message"`
	Remediation string `json:"remediation"`
}

type UninstallResult struct {
	Status               UninstallStatus  `json:"status"`
	Removed              []string         `json:"removed"`
	ResidualActions      []ResidualAction `json:"residual_actions"`
	PreservedProjectData []string         `json:"preserved_project_data"`
}

type UserServiceUninstaller interface {
	Remove(context.Context) error
}

type GeneratedArtifactSource interface {
	GeneratedArtifacts(context.Context) ([]domain.GeneratedArtifact, error)
}

type HelperUninstallResult struct {
	Removed         []string
	ResidualActions []ResidualAction
}

type HelperUninstaller interface {
	Uninstall(context.Context) (HelperUninstallResult, error)
}

type ProjectDataSource interface {
	PreservedProjectData(context.Context) ([]string, error)
}

type UninstallOptions struct {
	Service       UserServiceUninstaller
	RuntimeRoot   string
	GeneratedRoot string
	Artifacts     GeneratedArtifactSource
	Helper        HelperUninstaller
	ProjectData   ProjectDataSource
}

type UninstallReconciler struct {
	service       UserServiceUninstaller
	runtimeRoot   string
	generatedRoot string
	artifacts     GeneratedArtifactSource
	helper        HelperUninstaller
	projectData   ProjectDataSource
}

func NewUninstallReconciler(options UninstallOptions) (*UninstallReconciler, error) {
	if options.Service == nil || options.Artifacts == nil || options.Helper == nil || options.ProjectData == nil {
		return nil, errors.New("uninstall service, artifact source, helper, and project-data source are required")
	}
	for name, path := range map[string]string{"runtime root": options.RuntimeRoot, "generated root": options.GeneratedRoot} {
		if !filepath.IsAbs(path) || filepath.Clean(path) != path {
			return nil, fmt.Errorf("uninstall %s must be clean and absolute", name)
		}
	}
	return &UninstallReconciler{
		service: options.Service, runtimeRoot: options.RuntimeRoot, generatedRoot: options.GeneratedRoot,
		artifacts: options.Artifacts, helper: options.Helper, projectData: options.ProjectData,
	}, nil
}

func (reconciler *UninstallReconciler) Uninstall(ctx context.Context, _ ...domain.ID) (UninstallResult, error) {
	result := UninstallResult{Status: UninstallStatusRemoved, Removed: []string{}, ResidualActions: []ResidualAction{}, PreservedProjectData: []string{}}
	if reconciler == nil || ctx == nil {
		return result, errors.New("uninstall reconciler and context are required")
	}
	if err := reconciler.service.Remove(ctx); err != nil {
		return result, fmt.Errorf("remove Codock user service: %w", err)
	}
	result.Removed = append(result.Removed, "user service")
	if err := removePrivateRoot(reconciler.runtimeRoot); err != nil {
		return result, fmt.Errorf("remove private runtime: %w", err)
	}
	result.Removed = append(result.Removed, "private runtime")

	artifacts, err := reconciler.artifacts.GeneratedArtifacts(ctx)
	if err != nil {
		return result, fmt.Errorf("list generated artifacts: %w", err)
	}
	for _, artifact := range artifacts {
		if ctx.Err() != nil {
			return result, ctx.Err()
		}
		if _, err := os.Lstat(artifact.Path); errors.Is(err, os.ErrNotExist) {
			result.Removed = append(result.Removed, artifact.Path)
			continue
		} else if err != nil {
			return result, err
		}
		if err := CleanupGeneratedArtifacts(reconciler.generatedRoot, []domain.GeneratedArtifact{artifact}); err != nil {
			result.ResidualActions = append(result.ResidualActions, ResidualAction{
				Resource: artifact.Path, Message: "The generated artifact was modified or its ownership is ambiguous.",
				Remediation: "Review the artifact and remove it manually if it still belongs to Codock.",
			})
			continue
		}
		result.Removed = append(result.Removed, artifact.Path)
	}
	if err := removeEmptyGeneratedRoot(reconciler.generatedRoot); err != nil {
		return result, err
	}

	helperResult, err := reconciler.helper.Uninstall(ctx)
	if err != nil {
		return result, err
	}
	result.Removed = append(result.Removed, helperResult.Removed...)
	result.ResidualActions = append(result.ResidualActions, helperResult.ResidualActions...)
	preserved, err := reconciler.projectData.PreservedProjectData(ctx)
	if err != nil {
		return result, fmt.Errorf("report preserved project data: %w", err)
	}
	result.PreservedProjectData = append(result.PreservedProjectData, preserved...)
	if len(result.ResidualActions) != 0 {
		result.Status = UninstallStatusResidual
	}
	return result, nil
}

func removePrivateRoot(path string) error {
	info, err := os.Lstat(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	if !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
		return errors.New("private runtime root is not an owned directory")
	}
	return os.RemoveAll(path)
}

func removeEmptyGeneratedRoot(path string) error {
	info, err := os.Lstat(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	if !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
		return errors.New("generated root is not an owned directory")
	}
	if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) && !errors.Is(err, os.ErrInvalid) {
		if entries, readErr := os.ReadDir(path); readErr == nil && len(entries) != 0 {
			return nil
		}
		return err
	}
	return nil
}
