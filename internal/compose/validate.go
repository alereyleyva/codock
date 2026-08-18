package compose

import (
	"errors"
	"fmt"
	"net/netip"
	"net/url"
	"strconv"
	"strings"
)

var ErrInvalidModel = errors.New("invalid effective Compose model")

type EndpointRequirement struct {
	Name    string
	Service string
	Target  int
}

type ValidationOptions struct {
	Endpoints      []EndpointRequirement
	DockerEndpoint string
	ManagedPorts   []ManagedPort
}

func Validate(model *Model, options ValidationOptions) error {
	if model == nil || model.Data == nil {
		return fmt.Errorf("%w: model is required", ErrInvalidModel)
	}
	if err := validateLocalDockerEndpoint(options.DockerEndpoint); err != nil {
		return err
	}
	services, ok := model.Data["services"].(map[string]any)
	if !ok || len(services) == 0 {
		return fmt.Errorf("%w: at least one service is required", ErrInvalidModel)
	}
	for serviceName, rawService := range services {
		service, ok := rawService.(map[string]any)
		if !ok {
			return fmt.Errorf("%w: service %q is not an object", ErrInvalidModel, serviceName)
		}
		if networkMode, _ := service["network_mode"].(string); networkMode == "host" {
			return fmt.Errorf("%w: service %q uses unsupported host networking", ErrInvalidModel, serviceName)
		}
		if containerName, _ := service["container_name"].(string); containerName != "" {
			return fmt.Errorf("%w: service %q declares global container_name %q", ErrInvalidModel, serviceName, containerName)
		}
		if err := validateServicePorts(serviceName, service["ports"], options.ManagedPorts); err != nil {
			return err
		}
	}
	projectName, _ := model.Data["name"].(string)
	if err := validateGlobalDefinitions("volume", model.Data["volumes"], false, projectName); err != nil {
		return err
	}
	if err := validateGlobalDefinitions("network", model.Data["networks"], true, projectName); err != nil {
		return err
	}
	for _, endpoint := range options.Endpoints {
		service, ok := services[endpoint.Service].(map[string]any)
		if !ok {
			return fmt.Errorf("%w: endpoint %q references missing service %q", ErrInvalidModel, endpoint.Name, endpoint.Service)
		}
		if endpoint.Target < 1 || endpoint.Target > 65535 {
			return fmt.Errorf("%w: endpoint %q target %d is outside 1-65535", ErrInvalidModel, endpoint.Name, endpoint.Target)
		}
		if !serviceExposesTarget(service, endpoint.Target) {
			return fmt.Errorf("%w: endpoint %q target %d is not exposed by service %q", ErrInvalidModel, endpoint.Name, endpoint.Target, endpoint.Service)
		}
	}
	return nil
}

func validateLocalDockerEndpoint(endpoint string) error {
	if endpoint == "" {
		return nil
	}
	parsed, err := url.Parse(endpoint)
	if err != nil || parsed.Scheme != "unix" || parsed.Path == "" {
		return fmt.Errorf("%w: Docker endpoint %q is not a local Unix socket", ErrInvalidModel, endpoint)
	}
	return nil
}

func validateServicePorts(serviceName string, raw any, managedPorts []ManagedPort) error {
	ports, _ := raw.([]any)
	for _, rawPort := range ports {
		port, ok := rawPort.(map[string]any)
		if !ok {
			return fmt.Errorf("%w: service %q has a non-canonical port", ErrInvalidModel, serviceName)
		}
		target, ok := integerValue(port["target"])
		if !ok || target < 1 || target > 65535 {
			return fmt.Errorf("%w: service %q has an invalid target port", ErrInvalidModel, serviceName)
		}
		hostIP, _ := port["host_ip"].(string)
		address, err := netip.ParseAddr(hostIP)
		if (err != nil || !address.IsLoopback()) && !isManagedPort(serviceName, target, port, managedPorts) {
			return fmt.Errorf("%w: service %q target %d has wildcard or non-loopback publication %q", ErrInvalidModel, serviceName, target, hostIP)
		}
	}
	return nil
}

func isManagedPort(serviceName string, target int, port map[string]any, managedPorts []ManagedPort) bool {
	protocol, _ := port["protocol"].(string)
	if protocol == "" {
		protocol = "tcp"
	}
	for _, managed := range managedPorts {
		managedProtocol := managed.Protocol
		if managedProtocol == "" {
			managedProtocol = "tcp"
		}
		if managed.Service == serviceName && managed.Target == target && managedProtocol == protocol {
			return true
		}
	}
	return false
}

func validateGlobalDefinitions(kind string, raw any, rejectExternal bool, projectName string) error {
	definitions, _ := raw.(map[string]any)
	for key, rawDefinition := range definitions {
		definition, ok := rawDefinition.(map[string]any)
		if !ok {
			continue
		}
		if name, _ := definition["name"].(string); name != "" && name != projectName+"_"+key {
			return fmt.Errorf("%w: %s %q declares global name %q", ErrInvalidModel, kind, key, name)
		}
		if rejectExternal {
			if external, _ := definition["external"].(bool); external {
				return fmt.Errorf("%w: %s %q is external", ErrInvalidModel, kind, key)
			}
		}
	}
	return nil
}

func serviceExposesTarget(service map[string]any, target int) bool {
	ports, _ := service["ports"].([]any)
	for _, rawPort := range ports {
		port, _ := rawPort.(map[string]any)
		if value, ok := integerValue(port["target"]); ok && value == target {
			return true
		}
	}
	exposed, _ := service["expose"].([]any)
	for _, rawPort := range exposed {
		text := fmt.Sprint(rawPort)
		text, _, _ = strings.Cut(text, "/")
		if value, err := strconv.Atoi(text); err == nil && value == target {
			return true
		}
	}
	return false
}

func integerValue(value any) (int, bool) {
	switch typed := value.(type) {
	case float64:
		converted := int(typed)
		return converted, typed == float64(converted)
	case int:
		return typed, true
	case int64:
		return int(typed), int64(int(typed)) == typed
	case string:
		converted, err := strconv.Atoi(typed)
		return converted, err == nil
	default:
		return 0, false
	}
}
