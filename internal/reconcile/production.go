package reconcile

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/netip"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"time"

	"github.com/alereyleyva/codock/internal/allocator"
	"github.com/alereyleyva/codock/internal/compose"
	"github.com/alereyleyva/codock/internal/docker"
	"github.com/alereyleyva/codock/internal/domain"
	"github.com/alereyleyva/codock/internal/endpoint"
	"github.com/alereyleyva/codock/internal/manifest"
	"github.com/alereyleyva/codock/internal/platform"
	"github.com/alereyleyva/codock/internal/state"
)

type HostRuntime interface {
	Observe(context.Context, Subsystem, Request) error
	ReconcileResolver(context.Context, Request, []domain.Endpoint) error
	ReconcileHTTP(context.Context, Request, []domain.Endpoint) error
	ReconcileTCP(context.Context, Request, []domain.Endpoint) error
	Reachability(context.Context, Request, []domain.Endpoint) map[domain.ID]error
}

type ProductionOptions struct {
	Store            *state.Store
	Paths            platform.Paths
	Docker           *docker.Client
	Host             HostRuntime
	ConflictDetector allocator.ConflictDetector
	Now              func() time.Time
}

type ProductionAdapter struct {
	store     *state.Store
	paths     platform.Paths
	docker    *docker.Client
	host      HostRuntime
	allocator *allocator.Allocator
	now       func() time.Time
}

type productionPlan struct {
	graph    *compose.ControlGraph
	runtime  *compose.RuntimeModel
	override compose.GeneratedOverride
	accepted state.AcceptedUp
	artifact domain.GeneratedArtifact
	request  compose.LifecycleRequest
	claims   []domain.VolumeClaim
	volumes  map[string]string
}

func NewProductionAdapter(options ProductionOptions) (*ProductionAdapter, error) {
	if options.Store == nil || options.Docker == nil || options.Host == nil {
		return nil, errors.New("production reconciliation store, Docker client, and host runtime are required")
	}
	if options.Now == nil {
		options.Now = time.Now
	}
	allocation, err := allocator.New(netip.MustParsePrefix("127.80.0.0/16"), options.Store, options.ConflictDetector, allocator.WithClock(options.Now))
	if err != nil {
		return nil, err
	}
	return &ProductionAdapter{store: options.Store, paths: options.Paths, docker: options.Docker, host: options.Host, allocator: allocation, now: options.Now}, nil
}

func (adapter *ProductionAdapter) Observe(ctx context.Context, subsystem Subsystem, request Request) error {
	if subsystem != SubsystemCompose && subsystem != SubsystemDocker {
		return classifyRecoveryError(adapter.host.Observe(ctx, subsystem, request))
	}
	containers, err := adapter.docker.ListManagedContainers(ctx, map[string]string{
		docker.LabelInstallation: string(request.InstallationID), docker.LabelEnvironment: string(request.EnvironmentID),
	})
	if err != nil {
		return err
	}
	for _, container := range containers {
		generation, err := strconv.ParseInt(container.Labels[docker.LabelGeneration], 10, 64)
		if err != nil || generation > request.Generation {
			return docker.ErrOwnershipMismatch
		}
		if err := docker.VerifyContainerOwnership(container.Labels, docker.ContainerOwnership{
			InstallationID: string(request.InstallationID), EnvironmentID: string(request.EnvironmentID),
			ComposeProject: request.ComposeProjectName, Generation: generation,
		}); err != nil {
			return err
		}
	}
	return nil
}

func (adapter *ProductionAdapter) ObserveOperationCheckpoints(ctx context.Context, request Request) error {
	containers, err := adapter.docker.ListManagedContainers(ctx, map[string]string{
		docker.LabelInstallation: string(request.InstallationID), docker.LabelEnvironment: string(request.EnvironmentID),
	})
	if err != nil {
		return err
	}
	evidence := sha256.New()
	_, _ = evidence.Write([]byte(string(request.InstallationID) + "\x00" + string(request.EnvironmentID) + "\x00" + strconv.FormatInt(request.Generation, 10)))
	for _, container := range containers {
		_, _ = evidence.Write([]byte("\x00" + container.ID + "\x00" + container.Labels[docker.LabelComposeProject] + "\x00" + container.Labels[docker.LabelGeneration]))
	}
	return adapter.store.ObserveOperationExternalPhases(ctx, request.OperationID, evidence.Sum(nil), adapter.now().UTC())
}

func (adapter *ProductionAdapter) BeginExternalPhase(ctx context.Context, request Request, phase string, ownershipVerified bool) error {
	return adapter.store.BeginExternalPhase(ctx, request.OperationID, phase, ownershipVerified, adapter.now().UTC())
}

func (adapter *ProductionAdapter) CompleteExternalPhase(ctx context.Context, request Request, phase string) error {
	evidence := sha256.Sum256([]byte(string(request.OperationID) + "\x00" + phase + "\x00" + strconv.FormatInt(request.Generation, 10)))
	return adapter.store.CompleteExternalPhase(ctx, request.OperationID, phase, evidence[:], adapter.now().UTC())
}

func (adapter *ProductionAdapter) Prepare(ctx context.Context, request Request) (Plan, error) {
	manifestContents, err := os.ReadFile(request.ManifestPath)
	if err != nil {
		return Plan{}, err
	}
	manifestDigest := sha256.Sum256(manifestContents)
	loaded, err := manifest.Load(request.ManifestPath)
	if err != nil {
		return Plan{}, err
	}
	if loaded.Project != request.Project {
		return Plan{}, state.ErrProjectIdentityConflict
	}
	composeFiles, err := projectComposeFiles(request.ProjectRoot, loaded)
	if err != nil {
		return Plan{}, err
	}
	graph, err := compose.CaptureControlGraph(request.ProjectRoot, compose.CaptureOptions{ComposeFiles: composeFiles})
	if err != nil {
		return Plan{}, err
	}
	closeGraph := true
	defer func() {
		if closeGraph {
			graph.Close()
		}
	}()

	configRequest := compose.ConfigRequest{Graph: graph, ProjectName: request.ComposeProjectName, DockerContext: dockerContextName(adapter.docker.Runtime())}
	sourceModel, err := compose.CaptureCanonicalModel(ctx, configRequest)
	if err != nil {
		return Plan{}, err
	}
	defer sourceModel.Close()
	managedPorts, requirements := composeRequirements(loaded)
	if err := compose.Validate(sourceModel, compose.ValidationOptions{
		Endpoints: requirements, DockerEndpoint: adapter.docker.Runtime().DaemonHost, ManagedPorts: managedPorts,
	}); err != nil {
		return Plan{}, err
	}
	now := adapter.now().UTC()
	volumeDeclarations, volumeNames, err := composeVolumeDeclarations(sourceModel, request.ComposeProjectName)
	if err != nil {
		return Plan{}, err
	}
	volumeClaims, err := adapter.store.PrecommitVolumeClaims(ctx, request.EnvironmentID, volumeDeclarations, now)
	if err != nil {
		return Plan{}, err
	}
	volumeClaims, err = adapter.observeVolumes(ctx, request, volumeClaims, volumeNames, now)
	if err != nil {
		return Plan{}, err
	}
	volumeTokens := make(map[string]string)
	for _, claim := range volumeClaims {
		if claim.Class == domain.VolumeClassEnvironmentOwned {
			volumeTokens[claim.ComposeKey] = claim.OwnershipToken
		}
	}
	generated, err := compose.GenerateOverride(sourceModel, compose.OverrideOptions{
		InstallationID: string(request.InstallationID), EnvironmentID: string(request.EnvironmentID), Generation: request.Generation, ManagedPorts: managedPorts, VolumeTokens: volumeTokens,
	})
	if err != nil {
		return Plan{}, err
	}
	configRequest.Overrides = []compose.GeneratedOverride{generated}
	finalModel, err := compose.CaptureCanonicalModel(ctx, configRequest)
	if err != nil {
		return Plan{}, err
	}
	defer finalModel.Close()
	if err := compose.Validate(finalModel, compose.ValidationOptions{Endpoints: requirements, DockerEndpoint: adapter.docker.Runtime().DaemonHost}); err != nil {
		return Plan{}, err
	}
	runtimeModel, err := finalModel.PrepareRuntime(graph)
	if err != nil {
		return Plan{}, err
	}
	accepted, err := adapter.acceptedModel(ctx, request, loaded, finalModel, manifestDigest)
	if err != nil {
		runtimeModel.Close()
		return Plan{}, err
	}
	artifactPath, err := adapter.paths.ComposeOverridePath(string(request.EnvironmentID))
	if err != nil {
		runtimeModel.Close()
		return Plan{}, err
	}
	artifact := domain.GeneratedArtifact{
		ID: stableID(request.EnvironmentID, "artifact", strconv.FormatInt(request.Generation, 10)), EnvironmentID: request.EnvironmentID,
		Kind: domain.GeneratedArtifactKindComposeOverride, Path: artifactPath, ContentDigest: generated.Digest[:], Generation: request.Generation, CreatedAt: now,
	}
	accepted.Artifacts = []domain.GeneratedArtifact{artifact}
	accepted.Resources = append(accepted.Resources, domain.ManagedResource{
		ID: stableID(request.EnvironmentID, "resource", "override", strconv.FormatInt(request.Generation, 10)), InstallationID: request.InstallationID,
		EnvironmentID: request.EnvironmentID, Kind: domain.ManagedResourceKindGeneratedFile, Provider: domain.ResourceProviderFilesystem,
		ExternalID: artifactPath, OwnershipToken: hex.EncodeToString(generated.Digest[:]), DesiredGeneration: request.Generation,
		Metadata: map[string]any{"kind": "compose_override"}, CreatedAt: now, LastObservedAt: now,
	})
	currentManifest, err := os.ReadFile(request.ManifestPath)
	if err != nil || sha256.Sum256(currentManifest) != manifestDigest {
		runtimeModel.Close()
		return Plan{}, compose.ErrSourceChanged
	}
	value := &productionPlan{
		graph: graph, runtime: runtimeModel, override: generated, accepted: accepted, artifact: artifact, claims: volumeClaims, volumes: volumeNames,
		request: compose.LifecycleRequest{
			Runtime: runtimeModel, ProjectDirectory: request.ProjectRoot, ProjectName: request.ComposeProjectName,
			DockerContext: dockerContextName(adapter.docker.Runtime()), Wait: true,
		},
	}
	closeGraph = false
	return Plan{Services: append([]domain.Service(nil), accepted.Services...), Endpoints: append([]domain.Endpoint(nil), accepted.Endpoints...), Value: value}, nil
}

func (adapter *ProductionAdapter) PersistPending(ctx context.Context, request Request, plan Plan) error {
	prepared, err := productionPlanValue(plan)
	if err != nil {
		return err
	}
	artifact, err := compose.WriteOverride(ctx, prepared.override, compose.ArtifactOptions{
		ID: prepared.artifact.ID, EnvironmentID: request.EnvironmentID, Path: prepared.artifact.Path,
		Generation: request.Generation, CreatedAt: prepared.artifact.CreatedAt,
	}, idempotentArtifactRecorder{store: adapter.store, expected: prepared.artifact})
	if err != nil {
		return err
	}
	prepared.accepted.Artifacts = []domain.GeneratedArtifact{artifact}
	return adapter.store.PersistAcceptedUp(ctx, prepared.accepted)
}

func (adapter *ProductionAdapter) ComposeUp(ctx context.Context, _ Request, plan Plan) error {
	prepared, err := productionPlanValue(plan)
	if err != nil {
		return err
	}
	result, err := compose.Up(ctx, prepared.request)
	clear(result.Stdout)
	clear(result.Stderr)
	if err != nil {
		prepared.close()
	}
	return err
}

func (adapter *ProductionAdapter) ObserveApplied(ctx context.Context, request Request, plan Plan) (Plan, error) {
	prepared, err := productionPlanValue(plan)
	if err != nil {
		return Plan{}, err
	}
	prepared.claims, err = adapter.observeVolumes(ctx, request, prepared.claims, prepared.volumes, adapter.now().UTC())
	if err != nil {
		return Plan{}, err
	}
	containers, err := adapter.docker.ListManagedContainers(ctx, map[string]string{
		docker.LabelInstallation: string(request.InstallationID), docker.LabelEnvironment: string(request.EnvironmentID),
		docker.LabelGeneration: strconv.FormatInt(request.Generation, 10), docker.LabelComposeProject: request.ComposeProjectName,
	})
	if err != nil {
		return Plan{}, err
	}
	byService := make(map[string][]docker.Container)
	for _, container := range containers {
		if err := docker.VerifyContainerOwnership(container.Labels, docker.ContainerOwnership{
			InstallationID: string(request.InstallationID), EnvironmentID: string(request.EnvironmentID),
			ComposeProject: request.ComposeProjectName, Generation: request.Generation,
		}); err != nil {
			return Plan{}, err
		}
		service := container.Labels[docker.LabelComposeService]
		if service == "" {
			return Plan{}, docker.ErrOwnershipMismatch
		}
		byService[service] = append(byService[service], container)
	}
	now := adapter.now().UTC()
	for index := range prepared.accepted.Services {
		observed := byService[prepared.accepted.Services[index].Name]
		for _, container := range observed {
			prepared.accepted.Services[index].ContainerIDs = append(prepared.accepted.Services[index].ContainerIDs, container.ID)
		}
		prepared.accepted.Services[index].Status = domain.ServiceStatusRunning
		for _, container := range observed {
			if !container.Running || (container.Health != "" && container.Health != "healthy") {
				prepared.accepted.Services[index].Status = domain.ServiceStatusFailed
			}
		}
		if len(observed) == 0 {
			prepared.accepted.Services[index].Status = domain.ServiceStatusMissing
		}
		prepared.accepted.Services[index].ObservedAt = now
	}
	for index := range prepared.accepted.Endpoints {
		endpointModel := &prepared.accepted.Endpoints[index]
		observed := byService[endpointModel.ServiceName]
		if len(observed) != 1 {
			return Plan{}, fmt.Errorf("service %q has %d managed containers", endpointModel.ServiceName, len(observed))
		}
		binding, err := docker.DiscoverLoopbackBinding(observed[0], endpointModel.TargetPort, "tcp")
		if err != nil {
			return Plan{}, err
		}
		upstreamIP, err := netip.ParseAddr(binding.HostIP)
		if err != nil {
			return Plan{}, err
		}
		endpointModel.UpstreamHostIP = &upstreamIP
		endpointModel.UpstreamHostPort = binding.HostPort
		endpointModel.UpdatedAt = now
	}
	for _, container := range containers {
		prepared.accepted.Resources = append(prepared.accepted.Resources, domain.ManagedResource{
			ID: stableID(request.EnvironmentID, "container", container.ID), InstallationID: request.InstallationID,
			EnvironmentID: request.EnvironmentID, Kind: domain.ManagedResourceKindContainer, Provider: domain.ResourceProviderDocker,
			ExternalID: container.ID, OwnershipToken: request.ComposeProjectName, DesiredGeneration: request.Generation,
			Metadata: map[string]any{"service": container.Labels[docker.LabelComposeService]}, CreatedAt: now, LastObservedAt: now,
		})
	}
	return Plan{Services: append([]domain.Service(nil), prepared.accepted.Services...), Endpoints: append([]domain.Endpoint(nil), prepared.accepted.Endpoints...), Value: prepared}, nil
}

func (adapter *ProductionAdapter) observeVolumes(ctx context.Context, request Request, claims []domain.VolumeClaim, names map[string]string, observedAt time.Time) ([]domain.VolumeClaim, error) {
	observedClaims := append([]domain.VolumeClaim(nil), claims...)
	for index, claim := range observedClaims {
		if claim.Class != domain.VolumeClassEnvironmentOwned && claim.Class != domain.VolumeClassExternal {
			continue
		}
		name := names[claim.ComposeKey]
		if name == "" {
			return nil, fmt.Errorf("volume %q has no Docker identity", claim.ComposeKey)
		}
		volume, err := adapter.docker.InspectVolume(ctx, name)
		if docker.IsNotFound(err) {
			continue
		}
		if err != nil {
			return nil, err
		}
		verified := false
		if claim.Class == domain.VolumeClassEnvironmentOwned && volume.Name == name {
			verified = docker.VerifyVolumeOwnership(volume.Labels, docker.VolumeOwnership{
				InstallationID: string(request.InstallationID), EnvironmentID: string(request.EnvironmentID), Token: claim.OwnershipToken,
				ComposeProject: request.ComposeProjectName, ComposeVolume: claim.ComposeKey,
			}) == nil
		}
		observedClaims[index], err = adapter.store.ObserveVolumeClaim(ctx, claim.ID, name, verified, observedAt)
		if err != nil {
			return nil, err
		}
	}
	return observedClaims, nil
}

func composeVolumeDeclarations(model *compose.Model, composeProjectName string) ([]state.VolumeDeclaration, map[string]string, error) {
	volumes, _ := model.Data["volumes"].(map[string]any)
	keys := make([]string, 0, len(volumes))
	for key := range volumes {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	declarations := make([]state.VolumeDeclaration, 0, len(keys))
	names := make(map[string]string, len(keys))
	for _, key := range keys {
		definition, ok := volumes[key].(map[string]any)
		if !ok {
			return nil, nil, fmt.Errorf("volume %q is not canonical", key)
		}
		class := domain.VolumeClassEnvironmentOwned
		if external, _ := definition["external"].(bool); external {
			class = domain.VolumeClassExternal
		}
		name, _ := definition["name"].(string)
		if name == "" {
			name = composeProjectName + "_" + key
		}
		declarations = append(declarations, state.VolumeDeclaration{ComposeKey: key, Class: class})
		names[key] = name
	}
	return declarations, names, nil
}

func (adapter *ProductionAdapter) ReconcileResolver(ctx context.Context, request Request, plan Plan) error {
	return classifyRecoveryError(adapter.host.ReconcileResolver(ctx, request, plan.Endpoints))
}

func (adapter *ProductionAdapter) ReconcileHTTP(ctx context.Context, request Request, plan Plan) error {
	return classifyRecoveryError(adapter.host.ReconcileHTTP(ctx, request, plan.Endpoints))
}

func (adapter *ProductionAdapter) ReconcileTCP(ctx context.Context, request Request, plan Plan) error {
	return classifyRecoveryError(adapter.host.ReconcileTCP(ctx, request, plan.Endpoints))
}

func (adapter *ProductionAdapter) Reachability(ctx context.Context, request Request, plan Plan) map[domain.ID]error {
	return adapter.host.Reachability(ctx, request, plan.Endpoints)
}

func (adapter *ProductionAdapter) PersistFinal(ctx context.Context, _ Request, result Result) error {
	prepared, ok := result.Value.(*productionPlan)
	if !ok || prepared == nil {
		return errors.New("final production reconciliation plan is invalid")
	}
	defer prepared.close()
	byID := make(map[domain.ID]domain.Endpoint, len(result.Endpoints))
	for _, endpoint := range result.Endpoints {
		byID[endpoint.ID] = endpoint
	}
	for index := range prepared.accepted.Endpoints {
		final, exists := byID[prepared.accepted.Endpoints[index].ID]
		if !exists {
			return errors.New("final up result omitted a planned endpoint")
		}
		prepared.accepted.Endpoints[index] = final
	}
	return adapter.store.PersistAcceptedUp(ctx, prepared.accepted)
}

func (adapter *ProductionAdapter) acceptedModel(ctx context.Context, request Request, loaded manifest.Manifest, model *compose.Model, manifestDigest [sha256.Size]byte) (state.AcceptedUp, error) {
	now := adapter.now().UTC()
	project, err := adapter.store.Project(ctx, request.ProjectID)
	if err != nil {
		return state.AcceptedUp{}, err
	}
	project.ManifestDigest = manifestDigest[:]
	project.UpdatedAt = now
	servicesRaw, _ := model.Data["services"].(map[string]any)
	serviceNames := make([]string, 0, len(servicesRaw))
	for name := range servicesRaw {
		serviceNames = append(serviceNames, name)
	}
	sort.Strings(serviceNames)
	services := make([]domain.Service, 0, len(serviceNames))
	for _, name := range serviceNames {
		encoded, err := json.Marshal(servicesRaw[name])
		if err != nil {
			return state.AcceptedUp{}, err
		}
		digest := sha256.Sum256(encoded)
		services = append(services, domain.Service{
			ID: stableID(request.EnvironmentID, "service", name), EnvironmentID: request.EnvironmentID, Name: name,
			ConfigDigest: digest[:], Requested: true, ContainerIDs: []string{}, Status: domain.ServiceStatusStarting, ObservedAt: now,
		})
	}
	endpointNames := make([]string, 0, len(loaded.Endpoints))
	for name := range loaded.Endpoints {
		endpointNames = append(endpointNames, name)
	}
	sort.Strings(endpointNames)
	endpoints := make([]domain.Endpoint, 0, len(endpointNames))
	allocations := make([]domain.IPAllocation, 0)
	for _, name := range endpointNames {
		declared := loaded.Endpoints[name]
		kind := domain.EndpointKind(declared.Kind)
		hostname, err := endpoint.Hostname(request.Project, request.Environment, name)
		if err != nil {
			return state.AcceptedUp{}, err
		}
		publicPort, err := endpoint.CanonicalPort(kind, declared.TargetPort, declared.PublicPort)
		if err != nil {
			return state.AcceptedUp{}, err
		}
		endpointID := stableID(request.EnvironmentID, "endpoint", name)
		publicIP := netip.MustParseAddr("127.0.0.1")
		if kind == domain.EndpointKindTCP {
			allocation, err := adapter.allocator.Select(ctx, endpointID)
			if err != nil {
				return state.AcceptedUp{}, err
			}
			publicIP = allocation.Address
			allocations = append(allocations, allocation)
		}
		endpoints = append(endpoints, domain.Endpoint{
			ID: endpointID, EnvironmentID: request.EnvironmentID, LogicalName: name, ServiceName: declared.Service,
			Kind: kind, Hostname: hostname, PublicIP: publicIP, PublicPort: publicPort, TargetPort: declared.TargetPort,
			Scheme: declared.Scheme, Status: domain.EndpointStatusPending, CreatedAt: now, UpdatedAt: now,
		})
	}
	return state.AcceptedUp{
		EnvironmentID: request.EnvironmentID, Generation: request.Generation, Project: project,
		Services: services, Endpoints: endpoints, Allocations: allocations,
	}, nil
}

func projectComposeFiles(root string, loaded manifest.Manifest) ([]string, error) {
	if loaded.Compose != nil {
		return append([]string(nil), loaded.Compose.Files...), nil
	}
	for _, name := range []string{"compose.yaml", "compose.yml", "docker-compose.yaml", "docker-compose.yml"} {
		info, err := os.Lstat(filepath.Join(root, name))
		if err == nil && info.Mode().IsRegular() {
			return []string{name}, nil
		}
	}
	return nil, errors.New("no conventional Compose file was found")
}

func composeRequirements(loaded manifest.Manifest) ([]compose.ManagedPort, []compose.EndpointRequirement) {
	names := make([]string, 0, len(loaded.Endpoints))
	for name := range loaded.Endpoints {
		names = append(names, name)
	}
	sort.Strings(names)
	ports := make([]compose.ManagedPort, 0, len(names))
	requirements := make([]compose.EndpointRequirement, 0, len(names))
	for _, name := range names {
		declared := loaded.Endpoints[name]
		ports = append(ports, compose.ManagedPort{Service: declared.Service, Target: declared.TargetPort, Protocol: "tcp"})
		requirements = append(requirements, compose.EndpointRequirement{Name: name, Service: declared.Service, Target: declared.TargetPort})
	}
	return ports, requirements
}

func dockerContextName(runtime docker.Runtime) string {
	if runtime.ContextName == "DOCKER_HOST" {
		return ""
	}
	return runtime.ContextName
}

func stableID(environmentID domain.ID, parts ...string) domain.ID {
	value := string(environmentID)
	for _, part := range parts {
		value += "-" + part
	}
	return domain.ID(value)
}

func productionPlanValue(plan Plan) (*productionPlan, error) {
	prepared, ok := plan.Value.(*productionPlan)
	if !ok || prepared == nil {
		return nil, errors.New("production reconciliation plan is invalid")
	}
	return prepared, nil
}

type idempotentArtifactRecorder struct {
	store    *state.Store
	expected domain.GeneratedArtifact
}

func (plan *productionPlan) close() {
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

func (recorder idempotentArtifactRecorder) CreateGeneratedArtifact(ctx context.Context, artifact domain.GeneratedArtifact) error {
	err := recorder.store.CreateGeneratedArtifact(ctx, artifact)
	if err == nil {
		return nil
	}
	existing, loadErr := recorder.store.GeneratedArtifact(ctx, recorder.expected.ID)
	if loadErr != nil || existing.Path != artifact.Path || string(existing.ContentDigest) != string(artifact.ContentDigest) || existing.Generation != artifact.Generation {
		return err
	}
	return nil
}
