package reconcile

import (
	"context"
	"errors"
	"os"
	"sort"

	"github.com/alereyleyva/codock/internal/compose"
	"github.com/alereyleyva/codock/internal/docker"
	"github.com/alereyleyva/codock/internal/domain"
	"github.com/alereyleyva/codock/internal/manifest"
)

type endpointWithdrawer interface {
	WithdrawEnvironment(context.Context, Request, []domain.Endpoint) error
}

type productionDownPlan struct {
	graph     *compose.ControlGraph
	runtime   *compose.RuntimeModel
	lifecycle compose.LifecycleRequest
	resources docker.RecoveryResources
}

func (adapter *ProductionAdapter) VerifyDownOwnership(ctx context.Context, request Request) error {
	_, err := adapter.docker.RecoveryResources(ctx, docker.EnvironmentOwnership{
		InstallationID: string(request.InstallationID), EnvironmentID: string(request.EnvironmentID),
		ComposeProject: request.ComposeProjectName, MaximumGeneration: request.Generation - 1,
	})
	return err
}

func (adapter *ProductionAdapter) PrepareDown(ctx context.Context, request Request) (DownPlan, error) {
	endpoints, err := adapter.store.EndpointsByEnvironment(ctx, request.EnvironmentID)
	if err != nil {
		return DownPlan{}, err
	}
	claims, err := adapter.store.VolumeClaims(ctx, request.EnvironmentID)
	if err != nil {
		return DownPlan{}, err
	}
	preserved := make([]string, 0, len(claims))
	for _, claim := range claims {
		if claim.DockerVolumeID != "" {
			preserved = append(preserved, claim.DockerVolumeID)
		} else {
			preserved = append(preserved, claim.ComposeKey)
		}
	}
	sort.Strings(preserved)
	resources, err := adapter.docker.RecoveryResources(ctx, docker.EnvironmentOwnership{
		InstallationID: string(request.InstallationID), EnvironmentID: string(request.EnvironmentID),
		ComposeProject: request.ComposeProjectName, MaximumGeneration: request.Generation - 1,
	})
	if err != nil {
		return DownPlan{}, err
	}
	prepared := &productionDownPlan{resources: resources}
	if _, err := os.Stat(request.ManifestPath); err == nil {
		loaded, err := manifest.Load(request.ManifestPath)
		if err != nil {
			return DownPlan{}, err
		}
		files, err := projectComposeFiles(request.ProjectRoot, loaded)
		if err != nil {
			return DownPlan{}, err
		}
		graph, err := compose.CaptureControlGraph(request.ProjectRoot, compose.CaptureOptions{ComposeFiles: files})
		if err != nil {
			return DownPlan{}, err
		}
		model, err := compose.CaptureCanonicalModel(ctx, compose.ConfigRequest{Graph: graph, ProjectName: request.ComposeProjectName, DockerContext: dockerContextName(adapter.docker.Runtime())})
		if err != nil {
			graph.Close()
			return DownPlan{}, err
		}
		runtime, err := model.PrepareRuntime(graph)
		model.Close()
		if err != nil {
			graph.Close()
			return DownPlan{}, err
		}
		prepared.graph = graph
		prepared.runtime = runtime
		prepared.lifecycle = compose.LifecycleRequest{
			Runtime: runtime, ProjectDirectory: request.ProjectRoot, ProjectName: request.ComposeProjectName,
			DockerContext: dockerContextName(adapter.docker.Runtime()),
		}
	}
	return DownPlan{Endpoints: endpoints, PreservedVolumes: preserved, Value: prepared}, nil
}

func (adapter *ProductionAdapter) WithdrawEndpoints(ctx context.Context, request Request, plan DownPlan) error {
	withdrawer, ok := adapter.host.(endpointWithdrawer)
	if !ok {
		return errors.New("host runtime cannot withdraw environment endpoints")
	}
	return withdrawer.WithdrawEnvironment(ctx, request, plan.Endpoints)
}

func (adapter *ProductionAdapter) ComposeDown(ctx context.Context, _ Request, plan DownPlan) ([]string, error) {
	prepared, err := productionDownPlanValue(plan)
	if err != nil {
		return nil, err
	}
	defer prepared.close()
	if prepared.runtime == nil {
		return nil, errors.New("Compose source is unavailable")
	}
	result, err := compose.Down(ctx, prepared.lifecycle, false)
	clear(result.Stdout)
	clear(result.Stderr)
	if err != nil {
		return nil, err
	}
	return recoveryResourceNames(prepared.resources), nil
}

func (adapter *ProductionAdapter) SourceLessDown(ctx context.Context, request Request, plan DownPlan) ([]string, error) {
	prepared, err := productionDownPlanValue(plan)
	if err != nil {
		return nil, err
	}
	defer prepared.close()
	result, err := adapter.docker.CleanupEnvironment(ctx, docker.EnvironmentOwnership{
		InstallationID: string(request.InstallationID), EnvironmentID: string(request.EnvironmentID),
		ComposeProject: request.ComposeProjectName, MaximumGeneration: request.Generation - 1,
	})
	return result.Removed, err
}

func (adapter *ProductionAdapter) PersistDown(context.Context, Request, DownResult) error {
	return nil
}

func (adapter *ProductionAdapter) DeleteOwnedVolumes(ctx context.Context, request Request) (VolumeDeletionResult, error) {
	return NewVolumeReconciler(adapter.store, adapter.docker).DeleteVolumes(ctx, VolumeDeletionRequest{
		InstallationID: request.InstallationID, EnvironmentID: request.EnvironmentID, ComposeProjectName: request.ComposeProjectName,
	})
}

func (plan *productionDownPlan) close() {
	if plan == nil {
		return
	}
	if plan.runtime != nil {
		plan.runtime.Close()
		plan.runtime = nil
	}
	if plan.graph != nil {
		plan.graph.Close()
		plan.graph = nil
	}
}

func productionDownPlanValue(plan DownPlan) (*productionDownPlan, error) {
	prepared, ok := plan.Value.(*productionDownPlan)
	if !ok || prepared == nil {
		return nil, errors.New("production down plan is invalid")
	}
	return prepared, nil
}

func recoveryResourceNames(resources docker.RecoveryResources) []string {
	names := make([]string, 0, len(resources.Containers)+len(resources.Networks))
	for _, container := range resources.Containers {
		names = append(names, "container:"+container.ID)
	}
	for _, network := range resources.Networks {
		names = append(names, "network:"+network.ID)
	}
	sort.Strings(names)
	return names
}
