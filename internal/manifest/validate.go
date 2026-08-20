package manifest

import (
	"fmt"
	"regexp"
	"sort"
	"strings"
	"unicode"
)

var (
	slugPattern   = regexp.MustCompile(`^[a-z0-9](?:[a-z0-9-]{0,61}[a-z0-9])?$`)
	schemePattern = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9+.-]*$`)
)

func Validate(loaded Manifest) error {
	if loaded.Version != 1 {
		return validationProblem(fmt.Sprintf("Manifest version %d is unsupported.", loaded.Version), "version", "Set version: 1.")
	}
	if !slugPattern.MatchString(loaded.Project) {
		return validationProblem(fmt.Sprintf("Project slug %q is invalid.", loaded.Project), "project", "Use a 1-63 character lowercase slug containing letters, digits, and hyphens.")
	}
	if err := validateCompose(loaded.Compose); err != nil {
		return err
	}
	if len(loaded.Endpoints) == 0 {
		return validationProblem("The manifest has no endpoints.", "endpoints", "Define at least one http or tcp endpoint.")
	}

	names := make([]string, 0, len(loaded.Endpoints))
	for name := range loaded.Endpoints {
		names = append(names, name)
	}
	sort.Strings(names)
	for _, name := range names {
		if !slugPattern.MatchString(name) {
			return validationProblem(fmt.Sprintf("Endpoint name %q is invalid.", name), "endpoints."+name, "Use a 1-63 character lowercase slug containing letters, digits, and hyphens.")
		}
		if err := validateEndpoint(name, loaded.Endpoints[name]); err != nil {
			return err
		}
	}
	return nil
}

func validateRaw(decoded rawManifest) error {
	for name, endpoint := range decoded.Endpoints {
		if EndpointKind(endpoint.Kind) == EndpointKindHTTP {
			if endpoint.PublicPort != nil {
				return validationProblem(fmt.Sprintf("Endpoint %q sets public_port for kind http.", name), endpointField(name, "public_port"), "Remove public_port; HTTP endpoints use port 80.")
			}
			if endpoint.Scheme != nil {
				return validationProblem(fmt.Sprintf("Endpoint %q sets scheme for kind http.", name), endpointField(name, "scheme"), "Remove scheme; HTTP endpoints use http.")
			}
		} else if endpoint.Scheme != nil && *endpoint.Scheme == "" {
			return validationProblem(fmt.Sprintf("Endpoint %q has an empty scheme.", name), endpointField(name, "scheme"), "Remove scheme or set a valid URI scheme such as postgresql or redis.")
		}
	}
	return nil
}

func validateCompose(compose *Compose) error {
	if compose == nil {
		return nil
	}
	if len(compose.Files) == 0 {
		return validationProblem("compose.files is empty.", "compose.files", "List at least one project-relative Compose file or remove compose to use discovery.")
	}
	seen := make(map[string]struct{}, len(compose.Files))
	for index, path := range compose.Files {
		if !validComposePath(path) {
			return validationProblem(fmt.Sprintf("Compose file path %q is invalid.", path), fmt.Sprintf("compose.files[%d]", index), "Use a non-empty project-relative path without parent traversal.")
		}
		if _, exists := seen[path]; exists {
			return validationProblem(fmt.Sprintf("Compose file path %q is duplicated.", path), "compose.files", "Keep each Compose file path once, in the required merge order.")
		}
		seen[path] = struct{}{}
	}
	return nil
}

func validateEndpoint(name string, endpoint Endpoint) error {
	if endpoint.Service == "" {
		return validationProblem(fmt.Sprintf("Endpoint %q has no service.", name), endpointField(name, "service"), "Set service to a Compose service name.")
	}
	if !validPort(endpoint.TargetPort) {
		return validationProblem(fmt.Sprintf("Endpoint %q target_port %d is invalid.", name, endpoint.TargetPort), endpointField(name, "target_port"), "Set target_port between 1 and 65535.")
	}
	if !validPort(endpoint.PublicPort) {
		return validationProblem(fmt.Sprintf("Endpoint %q public_port %d is invalid.", name, endpoint.PublicPort), endpointField(name, "public_port"), "Set public_port between 1 and 65535.")
	}
	switch endpoint.Kind {
	case EndpointKindHTTP:
		if endpoint.PublicPort != 80 || endpoint.Scheme != "http" {
			return validationProblem(fmt.Sprintf("Endpoint %q has invalid HTTP defaults.", name), "endpoints."+name, "Remove public_port and scheme so HTTP uses port 80 and scheme http.")
		}
	case EndpointKindTCP:
		if endpoint.Scheme != "" && !schemePattern.MatchString(endpoint.Scheme) {
			return validationProblem(fmt.Sprintf("Endpoint %q scheme %q is invalid.", name, endpoint.Scheme), endpointField(name, "scheme"), "Use a URI scheme beginning with a letter, or remove scheme.")
		}
	default:
		return validationProblem(fmt.Sprintf("Endpoint %q kind %q is unsupported.", name, endpoint.Kind), endpointField(name, "kind"), "Set kind to http or tcp.")
	}
	return nil
}

func validComposePath(path string) bool {
	if path == "" || strings.HasPrefix(path, "/") || strings.Contains(path, "$") {
		return false
	}
	for _, character := range path {
		if unicode.IsControl(character) {
			return false
		}
	}
	for _, segment := range strings.Split(path, "/") {
		if segment == ".." {
			return false
		}
	}
	return true
}

func validPort(port int) bool {
	return port >= 1 && port <= 65535
}
