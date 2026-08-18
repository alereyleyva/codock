package manifest

import (
	"errors"
	"fmt"
	"regexp"
	"sort"
	"strings"
)

var (
	slugPattern   = regexp.MustCompile(`^[a-z0-9](?:[a-z0-9-]{0,61}[a-z0-9])?$`)
	schemePattern = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9+.-]*$`)
)

func Validate(loaded Manifest) error {
	if loaded.Version != 1 {
		return fmt.Errorf("version must be 1, got %d", loaded.Version)
	}
	if !slugPattern.MatchString(loaded.Project) {
		return fmt.Errorf("project %q must be a 1-63 character lowercase slug", loaded.Project)
	}
	if err := validateCompose(loaded.Compose); err != nil {
		return err
	}
	if len(loaded.Endpoints) == 0 {
		return errors.New("endpoints must contain at least one endpoint")
	}

	names := make([]string, 0, len(loaded.Endpoints))
	for name := range loaded.Endpoints {
		names = append(names, name)
	}
	sort.Strings(names)
	for _, name := range names {
		if !slugPattern.MatchString(name) {
			return fmt.Errorf("endpoint name %q must be a 1-63 character lowercase slug", name)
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
				return fmt.Errorf("endpoint %q public_port is valid only for kind tcp", name)
			}
			if endpoint.Scheme != nil {
				return fmt.Errorf("endpoint %q scheme is valid only for kind tcp", name)
			}
		} else if endpoint.Scheme != nil && *endpoint.Scheme == "" {
			return fmt.Errorf("endpoint %q scheme must not be empty when specified", name)
		}
	}
	return nil
}

func validateCompose(compose *Compose) error {
	if compose == nil {
		return nil
	}
	if len(compose.Files) == 0 {
		return errors.New("compose.files must contain at least one path")
	}
	seen := make(map[string]struct{}, len(compose.Files))
	for index, path := range compose.Files {
		if !validComposePath(path) {
			return fmt.Errorf("compose.files[%d] %q must be a non-empty project-relative path without parent traversal", index, path)
		}
		if _, exists := seen[path]; exists {
			return fmt.Errorf("compose.files contains duplicate path %q", path)
		}
		seen[path] = struct{}{}
	}
	return nil
}

func validateEndpoint(name string, endpoint Endpoint) error {
	if endpoint.Service == "" {
		return fmt.Errorf("endpoint %q service must not be empty", name)
	}
	if !validPort(endpoint.TargetPort) {
		return fmt.Errorf("endpoint %q target_port must be between 1 and 65535", name)
	}
	if !validPort(endpoint.PublicPort) {
		return fmt.Errorf("endpoint %q public_port must be between 1 and 65535", name)
	}
	switch endpoint.Kind {
	case EndpointKindHTTP:
		if endpoint.PublicPort != 80 || endpoint.Scheme != "http" {
			return fmt.Errorf("endpoint %q kind http must use public port 80 and scheme http", name)
		}
	case EndpointKindTCP:
		if endpoint.Scheme != "" && !schemePattern.MatchString(endpoint.Scheme) {
			return fmt.Errorf("endpoint %q scheme %q is not a valid URI scheme", name, endpoint.Scheme)
		}
	default:
		return fmt.Errorf("endpoint %q kind %q must be http or tcp", name, endpoint.Kind)
	}
	return nil
}

func validComposePath(path string) bool {
	if path == "" || strings.HasPrefix(path, "/") || strings.IndexByte(path, 0) >= 0 {
		return false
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
