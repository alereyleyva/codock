package docker

import (
	"context"
	"encoding/json"
	"errors"
	"net"
	"os"
	"os/exec"
	"regexp"
	"sort"
	"strconv"
	"strings"

	"github.com/containerd/errdefs"
	"github.com/moby/moby/api/types/container"
	"github.com/moby/moby/api/types/volume"
	dockerclient "github.com/moby/moby/client"
)

const (
	MinimumEngineMajor  = 28
	PinnedClientVersion = "0.5.1"

	LabelManaged        = "dev.codock.managed"
	LabelInstallation   = "dev.codock.installation"
	LabelEnvironment    = "dev.codock.environment"
	LabelGeneration     = "dev.codock.generation"
	LabelVolumeToken    = "dev.codock.volume-token"
	LabelComposeProject = "com.docker.compose.project"
	LabelComposeService = "com.docker.compose.service"
	LabelComposeVolume  = "com.docker.compose.volume"
)

var (
	ErrRemoteContext     = errors.New("remote Docker contexts are not supported")
	ErrUnsupportedEngine = errors.New("Docker Engine 28 or newer is required")
	ErrOwnershipMismatch = errors.New("Docker resource ownership does not match")
	ErrUnsafeBinding     = errors.New("Docker publication is not one loopback binding")
	engineMajorPattern   = regexp.MustCompile(`^v?([0-9]+)(?:\.|$)`)
)

type Context struct {
	Name string
	Host string
}

type Runtime struct {
	ContextName   string
	DaemonHost    string
	ServerVersion string
	APIVersion    string
	OSType        string
	Architecture  string
	Rootless      bool
}

type Client struct {
	engine  *dockerclient.Client
	runtime Runtime
}

type Container struct {
	ID      string
	Name    string
	Labels  map[string]string
	Status  string
	Running bool
	Health  string
	Mounts  []Mount
	Ports   []PortBinding
}

type Mount struct {
	Type        string
	Name        string
	Source      string
	Destination string
	ReadWrite   bool
}

type PortBinding struct {
	TargetPort int
	Protocol   string
	HostIP     string
	HostPort   string
}

type Binding struct {
	HostIP   string
	HostPort int
}

type Volume struct {
	Name   string
	Driver string
	Scope  string
	Labels map[string]string
}

type ContainerOwnership struct {
	InstallationID string
	EnvironmentID  string
	ComposeProject string
	Generation     int64
}

type VolumeOwnership struct {
	InstallationID string
	EnvironmentID  string
	Token          string
	ComposeProject string
	ComposeVolume  string
}

func NewClient(ctx context.Context) (*Client, error) {
	dockerContext, err := ResolveContext(ctx)
	if err != nil {
		return nil, err
	}
	return NewClientForContext(ctx, dockerContext)
}

func NewClientForContext(ctx context.Context, dockerContext Context) (*Client, error) {
	if ctx == nil {
		return nil, operationError("connect to Docker", errors.New("context is required"))
	}
	if err := ValidateContext(dockerContext); err != nil {
		return nil, err
	}

	engine, err := dockerclient.New(
		dockerclient.WithHost(dockerContext.Host),
		dockerclient.WithUserAgent("codock/docker-client-"+PinnedClientVersion),
	)
	if err != nil {
		return nil, operationError("initialize Docker client", err)
	}
	infoResult, err := engine.Info(ctx, dockerclient.InfoOptions{})
	if err != nil {
		_ = engine.Close()
		return nil, operationError("inspect Docker Engine", err)
	}
	info := infoResult.Info
	if err := ValidateEngineVersion(info.ServerVersion); err != nil {
		_ = engine.Close()
		return nil, err
	}

	rootless := false
	for _, option := range info.SecurityOptions {
		if strings.Contains(strings.ToLower(option), "rootless") {
			rootless = true
			break
		}
	}
	return &Client{
		engine: engine,
		runtime: Runtime{
			ContextName: dockerContext.Name, DaemonHost: dockerContext.Host,
			ServerVersion: info.ServerVersion, APIVersion: engine.ClientVersion(),
			OSType: info.OSType, Architecture: info.Architecture, Rootless: rootless,
		},
	}, nil
}

func ResolveContext(ctx context.Context) (Context, error) {
	if ctx == nil {
		return Context{}, operationError("resolve Docker context", errors.New("context is required"))
	}
	if host := os.Getenv(dockerclient.EnvOverrideHost); host != "" {
		return Context{Name: "DOCKER_HOST", Host: host}, nil
	}

	nameOutput, err := exec.CommandContext(ctx, "docker", "context", "show").Output()
	if err != nil {
		return Context{}, operationError("resolve Docker context", err)
	}
	name := strings.TrimSpace(string(nameOutput))
	if name == "" {
		return Context{}, operationError("resolve Docker context", errors.New("Docker returned an empty context name"))
	}
	hostOutput, err := exec.CommandContext(ctx, "docker", "context", "inspect", "--format", "{{json .Endpoints.docker.Host}}", name).Output()
	if err != nil {
		return Context{}, operationError("resolve Docker context", err)
	}
	var host string
	if err := json.Unmarshal([]byte(strings.TrimSpace(string(hostOutput))), &host); err != nil {
		return Context{}, operationError("resolve Docker context", err)
	}
	return Context{Name: name, Host: host}, nil
}

func ValidateContext(dockerContext Context) error {
	host := strings.TrimSpace(dockerContext.Host)
	separator := strings.Index(host, "://")
	if separator < 1 {
		return operationError("validate local Docker context", ErrRemoteContext)
	}
	scheme := strings.ToLower(host[:separator])
	address := host[separator+3:]
	if scheme != "unix" && scheme != "npipe" {
		return operationError("validate local Docker context", ErrRemoteContext)
	}
	if address == "" || strings.Contains(address, "@") {
		return operationError("validate local Docker context", ErrRemoteContext)
	}
	if scheme == "unix" && !strings.HasPrefix(address, "/") {
		return operationError("validate local Docker context", ErrRemoteContext)
	}
	return nil
}

func ValidateEngineVersion(version string) error {
	match := engineMajorPattern.FindStringSubmatch(strings.TrimSpace(version))
	if len(match) != 2 {
		return operationError("validate Docker Engine version", ErrUnsupportedEngine)
	}
	major, err := strconv.Atoi(match[1])
	if err != nil || major < MinimumEngineMajor {
		return operationError("validate Docker Engine version", ErrUnsupportedEngine)
	}
	return nil
}

func (client *Client) Runtime() Runtime {
	if client == nil {
		return Runtime{}
	}
	return client.runtime
}

func (client *Client) Close() error {
	if client == nil || client.engine == nil {
		return nil
	}
	return client.engine.Close()
}

func (client *Client) InspectContainer(ctx context.Context, identifier string) (Container, error) {
	if client == nil || client.engine == nil || ctx == nil {
		return Container{}, operationError("inspect Docker container", errors.New("Docker client and context are required"))
	}
	result, err := client.engine.ContainerInspect(ctx, identifier, dockerclient.ContainerInspectOptions{})
	if err != nil {
		return Container{}, operationError("inspect Docker container", err)
	}
	return containerSnapshot(result.Container), nil
}

func (client *Client) ListManagedContainers(ctx context.Context, labels map[string]string) ([]Container, error) {
	if client == nil || client.engine == nil || ctx == nil {
		return nil, operationError("list Docker containers", errors.New("Docker client and context are required"))
	}
	filter := make(dockerclient.Filters).Add("label", LabelManaged+"=true")
	keys := make([]string, 0, len(labels))
	for key := range labels {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	for _, key := range keys {
		filter.Add("label", key+"="+labels[key])
	}
	result, err := client.engine.ContainerList(ctx, dockerclient.ContainerListOptions{All: true, Filters: filter})
	if err != nil {
		return nil, operationError("list Docker containers", err)
	}
	summaries := result.Items
	containers := make([]Container, 0, len(summaries))
	for _, summary := range summaries {
		observed, err := client.InspectContainer(ctx, summary.ID)
		if err != nil {
			return nil, err
		}
		containers = append(containers, observed)
	}
	sort.Slice(containers, func(left, right int) bool { return containers[left].ID < containers[right].ID })
	return containers, nil
}

func (client *Client) InspectVolume(ctx context.Context, identifier string) (Volume, error) {
	if client == nil || client.engine == nil || ctx == nil {
		return Volume{}, operationError("inspect Docker volume", errors.New("Docker client and context are required"))
	}
	result, err := client.engine.VolumeInspect(ctx, identifier, dockerclient.VolumeInspectOptions{})
	if err != nil {
		return Volume{}, operationError("inspect Docker volume", err)
	}
	return volumeSnapshot(result.Volume), nil
}

func (client *Client) RemoveVolume(ctx context.Context, identifier string) error {
	if client == nil || client.engine == nil || ctx == nil || strings.TrimSpace(identifier) == "" {
		return operationError("remove Docker volume", errors.New("Docker client, context, and volume are required"))
	}
	if _, err := client.engine.VolumeRemove(ctx, identifier, dockerclient.VolumeRemoveOptions{}); err != nil {
		return operationError("remove Docker volume", err)
	}
	return nil
}

func IsNotFound(err error) bool {
	return errdefs.IsNotFound(err)
}

func (client *Client) DiscoverBinding(ctx context.Context, identifier string, targetPort int, protocol string) (Binding, error) {
	inspection, err := client.InspectContainer(ctx, identifier)
	if err != nil {
		return Binding{}, err
	}
	return DiscoverLoopbackBinding(inspection, targetPort, protocol)
}

func DiscoverLoopbackBinding(container Container, targetPort int, protocol string) (Binding, error) {
	if protocol == "" {
		protocol = "tcp"
	}
	if targetPort < 1 || targetPort > 65535 {
		return Binding{}, operationError("discover Docker loopback binding", ErrUnsafeBinding)
	}
	matches := make([]PortBinding, 0, 1)
	for _, binding := range container.Ports {
		if binding.TargetPort == targetPort && binding.Protocol == protocol {
			matches = append(matches, binding)
		}
	}
	if len(matches) != 1 {
		return Binding{}, operationError("discover Docker loopback binding", ErrUnsafeBinding)
	}
	hostIP := net.ParseIP(matches[0].HostIP)
	hostPort, err := strconv.Atoi(matches[0].HostPort)
	if hostIP == nil || hostIP.To4() == nil || !hostIP.IsLoopback() || err != nil || hostPort < 1 || hostPort > 65535 {
		return Binding{}, operationError("discover Docker loopback binding", ErrUnsafeBinding)
	}
	return Binding{HostIP: matches[0].HostIP, HostPort: hostPort}, nil
}

func VerifyContainerOwnership(labels map[string]string, expected ContainerOwnership) error {
	if expected.InstallationID == "" || expected.EnvironmentID == "" || expected.ComposeProject == "" || expected.Generation < 0 {
		return operationError("verify Docker container ownership", ErrOwnershipMismatch)
	}
	wanted := map[string]string{
		LabelManaged:        "true",
		LabelInstallation:   expected.InstallationID,
		LabelEnvironment:    expected.EnvironmentID,
		LabelGeneration:     strconv.FormatInt(expected.Generation, 10),
		LabelComposeProject: expected.ComposeProject,
	}
	if !labelsMatch(labels, wanted) {
		return operationError("verify Docker container ownership", ErrOwnershipMismatch)
	}
	return nil
}

func VerifyVolumeOwnership(labels map[string]string, expected VolumeOwnership) error {
	if expected.InstallationID == "" || expected.EnvironmentID == "" || expected.Token == "" || expected.ComposeProject == "" || expected.ComposeVolume == "" {
		return operationError("verify Docker volume ownership", ErrOwnershipMismatch)
	}
	wanted := map[string]string{
		LabelInstallation:   expected.InstallationID,
		LabelEnvironment:    expected.EnvironmentID,
		LabelVolumeToken:    expected.Token,
		LabelComposeProject: expected.ComposeProject,
		LabelComposeVolume:  expected.ComposeVolume,
	}
	if !labelsMatch(labels, wanted) {
		return operationError("verify Docker volume ownership", ErrOwnershipMismatch)
	}
	return nil
}

func labelsMatch(actual, expected map[string]string) bool {
	for key, value := range expected {
		if actual[key] != value {
			return false
		}
	}
	return true
}

func containerSnapshot(inspection container.InspectResponse) Container {
	snapshot := Container{
		ID: inspection.ID, Name: strings.TrimPrefix(inspection.Name, "/"),
		Mounts: make([]Mount, 0, len(inspection.Mounts)),
	}
	if inspection.State != nil {
		snapshot.Status = string(inspection.State.Status)
		snapshot.Running = inspection.State.Running
		if inspection.State.Health != nil {
			snapshot.Health = string(inspection.State.Health.Status)
		}
	}
	if inspection.Config != nil {
		snapshot.Labels = copyLabels(inspection.Config.Labels)
	}
	for _, mount := range inspection.Mounts {
		snapshot.Mounts = append(snapshot.Mounts, Mount{
			Type: string(mount.Type), Name: mount.Name, Source: mount.Source,
			Destination: mount.Destination, ReadWrite: mount.RW,
		})
	}
	if inspection.NetworkSettings != nil {
		for port, bindings := range inspection.NetworkSettings.Ports {
			targetPort, err := strconv.Atoi(port.Port())
			if err != nil {
				continue
			}
			for _, binding := range bindings {
				snapshot.Ports = append(snapshot.Ports, PortBinding{
					TargetPort: targetPort, Protocol: string(port.Proto()),
					HostIP: binding.HostIP.String(), HostPort: binding.HostPort,
				})
			}
		}
	}
	sort.Slice(snapshot.Ports, func(left, right int) bool {
		if snapshot.Ports[left].TargetPort != snapshot.Ports[right].TargetPort {
			return snapshot.Ports[left].TargetPort < snapshot.Ports[right].TargetPort
		}
		if snapshot.Ports[left].Protocol != snapshot.Ports[right].Protocol {
			return snapshot.Ports[left].Protocol < snapshot.Ports[right].Protocol
		}
		if snapshot.Ports[left].HostIP != snapshot.Ports[right].HostIP {
			return snapshot.Ports[left].HostIP < snapshot.Ports[right].HostIP
		}
		return snapshot.Ports[left].HostPort < snapshot.Ports[right].HostPort
	})
	return snapshot
}

func volumeSnapshot(inspection volume.Volume) Volume {
	return Volume{
		Name: inspection.Name, Driver: inspection.Driver, Scope: inspection.Scope,
		Labels: copyLabels(inspection.Labels),
	}
}

func copyLabels(labels map[string]string) map[string]string {
	if labels == nil {
		return nil
	}
	copy := make(map[string]string, len(labels))
	for key, value := range labels {
		copy[key] = value
	}
	return copy
}

type safeOperationError struct {
	operation string
	cause     error
}

func operationError(operation string, cause error) error {
	return &safeOperationError{operation: operation, cause: cause}
}

func (err *safeOperationError) Error() string {
	return err.operation + " failed"
}

func (err *safeOperationError) Unwrap() error {
	return err.cause
}
