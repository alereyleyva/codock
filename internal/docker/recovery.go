package docker

import (
	"context"
	"errors"
	"sort"
	"strconv"

	"github.com/containerd/errdefs"
	"github.com/docker/docker/api/types/container"
	"github.com/docker/docker/api/types/filters"
	"github.com/docker/docker/api/types/network"
)

type EnvironmentOwnership struct {
	InstallationID    string
	EnvironmentID     string
	ComposeProject    string
	MaximumGeneration int64
}

type Network struct {
	ID     string
	Name   string
	Labels map[string]string
}

type RecoveryResources struct {
	Containers []Container
	Networks   []Network
}

type CleanupResult struct {
	Removed []string
}

func VerifyRecoveryLabels(labels map[string]string, expected EnvironmentOwnership) error {
	if expected.InstallationID == "" || expected.EnvironmentID == "" || expected.ComposeProject == "" || expected.MaximumGeneration < 0 {
		return operationError("verify Docker recovery ownership", ErrOwnershipMismatch)
	}
	generation, err := strconv.ParseInt(labels[LabelGeneration], 10, 64)
	if err != nil || generation < 0 || generation > expected.MaximumGeneration {
		return operationError("verify Docker recovery ownership", ErrOwnershipMismatch)
	}
	wanted := map[string]string{
		LabelManaged: "true", LabelInstallation: expected.InstallationID, LabelEnvironment: expected.EnvironmentID,
		LabelComposeProject: expected.ComposeProject,
	}
	if !labelsMatch(labels, wanted) {
		return operationError("verify Docker recovery ownership", ErrOwnershipMismatch)
	}
	return nil
}

func (client *Client) RecoveryResources(ctx context.Context, expected EnvironmentOwnership) (RecoveryResources, error) {
	if client == nil || client.engine == nil || ctx == nil {
		return RecoveryResources{}, operationError("inspect Docker recovery resources", errors.New("Docker client and context are required"))
	}
	containerFilter := filters.NewArgs(filters.Arg("label", LabelComposeProject+"="+expected.ComposeProject))
	summaries, err := client.engine.ContainerList(ctx, container.ListOptions{All: true, Filters: containerFilter})
	if err != nil {
		return RecoveryResources{}, operationError("list Docker recovery containers", err)
	}
	resources := RecoveryResources{Containers: make([]Container, 0, len(summaries))}
	for _, summary := range summaries {
		observed, err := client.InspectContainer(ctx, summary.ID)
		if err != nil {
			return RecoveryResources{}, err
		}
		if err := VerifyRecoveryLabels(observed.Labels, expected); err != nil {
			return RecoveryResources{}, err
		}
		resources.Containers = append(resources.Containers, observed)
	}
	networkFilter := filters.NewArgs(filters.Arg("label", LabelComposeProject+"="+expected.ComposeProject))
	networks, err := client.engine.NetworkList(ctx, network.ListOptions{Filters: networkFilter})
	if err != nil {
		return RecoveryResources{}, operationError("list Docker recovery networks", err)
	}
	resources.Networks = make([]Network, 0, len(networks))
	for _, observed := range networks {
		if err := VerifyRecoveryLabels(observed.Labels, expected); err != nil {
			return RecoveryResources{}, err
		}
		resources.Networks = append(resources.Networks, Network{ID: observed.ID, Name: observed.Name, Labels: copyLabels(observed.Labels)})
	}
	sort.Slice(resources.Containers, func(left, right int) bool { return resources.Containers[left].ID < resources.Containers[right].ID })
	sort.Slice(resources.Networks, func(left, right int) bool { return resources.Networks[left].ID < resources.Networks[right].ID })
	return resources, nil
}

func (client *Client) CleanupEnvironment(ctx context.Context, expected EnvironmentOwnership) (CleanupResult, error) {
	resources, err := client.RecoveryResources(ctx, expected)
	if err != nil {
		return CleanupResult{}, err
	}
	result := CleanupResult{Removed: make([]string, 0, len(resources.Containers)+len(resources.Networks))}
	for _, observed := range resources.Containers {
		if err := client.engine.ContainerRemove(ctx, observed.ID, container.RemoveOptions{Force: true, RemoveVolumes: false}); err != nil && !errdefs.IsNotFound(err) {
			return result, operationError("remove owned Docker container", err)
		}
		result.Removed = append(result.Removed, "container:"+observed.ID)
	}
	for _, observed := range resources.Networks {
		if err := client.engine.NetworkRemove(ctx, observed.ID); err != nil && !errdefs.IsNotFound(err) {
			return result, operationError("remove owned Docker network", err)
		}
		result.Removed = append(result.Removed, "network:"+observed.ID)
	}
	sort.Strings(result.Removed)
	return result, nil
}
