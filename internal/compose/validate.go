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
		return invalidComposeProblem("The effective Compose model is missing.", "compose", "Run docker compose config and fix the reported Compose error.", nil)
	}
	if err := validateLocalDockerEndpoint(options.DockerEndpoint); err != nil {
		return err
	}
	services, ok := model.Data["services"].(map[string]any)
	if !ok || len(services) == 0 {
		return invalidComposeProblem("The effective Compose model has no services.", "services", "Define at least one Compose service.", nil)
	}
	for _, serviceName := range sortedKeys(services) {
		rawService := services[serviceName]
		service, ok := rawService.(map[string]any)
		if !ok {
			return invalidComposeProblem(fmt.Sprintf("Compose service %q is not an object.", serviceName), "services."+serviceName, "Replace it with a valid Compose service definition.", nil)
		}
		if networkMode, _ := service["network_mode"].(string); networkMode == "host" {
			return invalidComposeProblem(fmt.Sprintf("Compose service %q uses unsupported host networking.", serviceName), "services."+serviceName+".network_mode", "Remove network_mode: host and use a project-scoped bridge network.", nil)
		}
		if containerName, _ := service["container_name"].(string); containerName != "" {
			return invalidComposeProblem(fmt.Sprintf("Compose service %q declares global container name %q.", serviceName, containerName), "services."+serviceName+".container_name", "Remove container_name so Compose can isolate each Codock environment.", nil)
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
			return missingServiceProblem(endpoint, services)
		}
		if endpoint.Target < 1 || endpoint.Target > 65535 {
			return invalidComposeProblem(fmt.Sprintf("Endpoint %q target port %d is outside 1-65535.", endpoint.Name, endpoint.Target), "endpoints."+endpoint.Name+".target_port", "Set target_port to the service port between 1 and 65535.", nil)
		}
		if !serviceExposesTarget(service, endpoint.Target) {
			available := exposedTargets(service)
			remediation := fmt.Sprintf("Expose port %d on service %q or change the endpoint target_port.", endpoint.Target, endpoint.Service)
			if len(available) > 0 {
				remediation = "Set target_port to an exposed service port: " + strings.Join(available, ", ") + "."
			}
			return invalidComposeProblem(fmt.Sprintf("Endpoint %q target port %d is not exposed by service %q.", endpoint.Name, endpoint.Target, endpoint.Service), "endpoints."+endpoint.Name+".target_port", remediation, map[string]any{"exposed_ports": available})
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
		return invalidComposeProblem("The selected Docker context is not local.", "docker.context", "Select a local Unix-socket Docker context and retry.", nil)
	}
	return nil
}

func validateServicePorts(serviceName string, raw any, managedPorts []ManagedPort) error {
	ports, _ := raw.([]any)
	for _, rawPort := range ports {
		port, ok := rawPort.(map[string]any)
		if !ok {
			return invalidComposeProblem(fmt.Sprintf("Compose service %q has a non-canonical port publication.", serviceName), "services."+serviceName+".ports", "Run docker compose config and correct the service port declaration.", nil)
		}
		target, ok := integerValue(port["target"])
		if !ok || target < 1 || target > 65535 {
			return invalidComposeProblem(fmt.Sprintf("Compose service %q has an invalid target port.", serviceName), "services."+serviceName+".ports", "Set every target port between 1 and 65535.", nil)
		}
		hostIP, _ := port["host_ip"].(string)
		address, err := netip.ParseAddr(hostIP)
		if (err != nil || !address.IsLoopback()) && !isManagedPort(serviceName, target, port, managedPorts) {
			return invalidComposeProblem(fmt.Sprintf("Compose service %q publishes target %d outside loopback.", serviceName, target), "services."+serviceName+".ports", "Bind the publication to 127.0.0.1 or let Codock manage this endpoint publication.", nil)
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
	for _, key := range sortedKeys(definitions) {
		rawDefinition := definitions[key]
		definition, ok := rawDefinition.(map[string]any)
		if !ok {
			continue
		}
		if name, _ := definition["name"].(string); name != "" && name != projectName+"_"+key {
			resourceKind := kind + "s"
			return invalidComposeProblem(fmt.Sprintf("Compose %s %q declares global name %q.", kind, key, name), resourceKind+"."+key+".name", "Remove the name field so Compose creates a project-scoped "+kind+".", nil)
		}
		if rejectExternal {
			if external, _ := definition["external"].(bool); external {
				resourceKind := kind + "s"
				return invalidComposeProblem(fmt.Sprintf("Compose %s %q is external.", kind, key), resourceKind+"."+key+".external", "Use a project-scoped network instead of an external shared network.", nil)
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
