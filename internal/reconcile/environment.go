package reconcile

import (
	"errors"

	"github.com/alereyleyva/codock/internal/domain"
)

func EnvironmentRequest(installationID, environmentID domain.ID, project domain.Project, environment domain.Environment, generation int64) (Request, error) {
	if installationID == "" || environmentID == "" || generation <= 0 {
		return Request{}, errors.New("environment request ownership and generation are required")
	}
	if environment.ID != environmentID || environment.ProjectID != project.ID || environment.InstallationID != installationID || environment.ProjectSlug != project.Slug {
		return Request{}, errors.New("environment request identity is inconsistent")
	}
	return Request{
		InstallationID: installationID, EnvironmentID: environmentID, ProjectID: project.ID,
		ProjectRoot: project.RootPath, ManifestPath: project.ManifestPath, Project: project.Slug,
		Environment: environment.Name, ComposeProjectName: environment.ComposeProjectName, Generation: generation,
	}, nil
}
