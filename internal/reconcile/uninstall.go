package reconcile

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"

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

type GeneratedArtifactSource interface {
	GeneratedArtifacts(context.Context) ([]domain.GeneratedArtifact, error)
}

type HelperUninstallResult struct {
	Removed         []string
	ResidualActions []ResidualAction
}

type HostUninstallAdapter interface {
	QuiesceAndUninstall(context.Context) (HelperUninstallResult, error)
}

type ProjectDataSource interface {
	PreservedProjectData(context.Context) ([]string, error)
}

type UninstallOptions struct {
	Runtime       HostUninstallAdapter
	GeneratedRoot string
	Artifacts     GeneratedArtifactSource
	ProjectData   ProjectDataSource
}

type UninstallReconciler struct {
	runtime       HostUninstallAdapter
	generatedRoot string
	artifacts     GeneratedArtifactSource
	projectData   ProjectDataSource
}

func NewUninstallReconciler(options UninstallOptions) (*UninstallReconciler, error) {
	if options.Runtime == nil || options.Artifacts == nil || options.ProjectData == nil {
		return nil, errors.New("uninstall runtime, artifact source, and project-data source are required")
	}
	if !filepath.IsAbs(options.GeneratedRoot) || filepath.Clean(options.GeneratedRoot) != options.GeneratedRoot {
		return nil, errors.New("uninstall generated root must be clean and absolute")
	}
	return &UninstallReconciler{
		runtime: options.Runtime, generatedRoot: options.GeneratedRoot,
		artifacts: options.Artifacts, projectData: options.ProjectData,
	}, nil
}

func (reconciler *UninstallReconciler) Uninstall(ctx context.Context, _ ...domain.ID) (UninstallResult, error) {
	result := UninstallResult{Status: UninstallStatusRemoved, Removed: []string{}, ResidualActions: []ResidualAction{}, PreservedProjectData: []string{}}
	if reconciler == nil || ctx == nil {
		return result, errors.New("uninstall reconciler and context are required")
	}
	helperResult, err := reconciler.runtime.QuiesceAndUninstall(ctx)
	if err != nil {
		return result, err
	}
	result.Removed = append(result.Removed, helperResult.Removed...)
	result.ResidualActions = append(result.ResidualActions, helperResult.ResidualActions...)

	artifacts, err := reconciler.artifacts.GeneratedArtifacts(ctx)
	if err != nil {
		return result, fmt.Errorf("list generated artifacts: %w", err)
	}
	selectedArtifacts, ambiguousPaths := selectLatestGeneratedArtifacts(artifacts)
	for _, path := range ambiguousPaths {
		result.ResidualActions = append(result.ResidualActions, generatedArtifactResidual(path))
	}
	for _, artifact := range selectedArtifacts {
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
			result.ResidualActions = append(result.ResidualActions, generatedArtifactResidual(artifact.Path))
			continue
		}
		result.Removed = append(result.Removed, artifact.Path)
	}
	if err := removeEmptyGeneratedRoot(reconciler.generatedRoot); err != nil {
		return result, err
	}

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

func selectLatestGeneratedArtifacts(artifacts []domain.GeneratedArtifact) ([]domain.GeneratedArtifact, []string) {
	selected := make(map[string]domain.GeneratedArtifact)
	ambiguous := make(map[string]bool)
	for _, artifact := range artifacts {
		if !filepath.IsAbs(artifact.Path) || filepath.Clean(artifact.Path) != artifact.Path {
			ambiguous[artifact.Path] = true
			continue
		}
		current, exists := selected[artifact.Path]
		if !exists || artifact.Generation > current.Generation {
			selected[artifact.Path] = artifact
			ambiguous[artifact.Path] = artifact.Validate() != nil
			continue
		}
		if artifact.Generation == current.Generation && (artifact.Validate() != nil || current.Validate() != nil || artifact.EnvironmentID != current.EnvironmentID || artifact.Kind != current.Kind || !equalDigest(artifact.ContentDigest, current.ContentDigest)) {
			ambiguous[artifact.Path] = true
		}
	}
	paths := make([]string, 0, len(selected))
	for path := range selected {
		paths = append(paths, path)
	}
	sort.Strings(paths)
	latest := make([]domain.GeneratedArtifact, 0, len(paths))
	conflicts := make([]string, 0)
	for _, path := range paths {
		if ambiguous[path] {
			conflicts = append(conflicts, path)
			continue
		}
		latest = append(latest, selected[path])
	}
	for path, isAmbiguous := range ambiguous {
		if isAmbiguous {
			if _, exists := selected[path]; !exists {
				conflicts = append(conflicts, path)
			}
		}
	}
	sort.Strings(conflicts)
	return latest, conflicts
}

func generatedArtifactResidual(path string) ResidualAction {
	return ResidualAction{
		Resource: path, Message: "The generated artifact was modified or its ownership is ambiguous.",
		Remediation: "Review the artifact and remove it manually if it still belongs to Codock.",
	}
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
