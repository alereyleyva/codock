package endpoint

import (
	"fmt"
	"regexp"

	"github.com/alereyleyva/codock/internal/domain"
)

var slugPattern = regexp.MustCompile(`^[a-z0-9](?:[a-z0-9-]{0,61}[a-z0-9])?$`)

func Hostname(project, environment, endpoint string) (string, error) {
	for _, slug := range []struct {
		field string
		value string
	}{
		{field: "project", value: project},
		{field: "environment", value: environment},
		{field: "endpoint", value: endpoint},
	} {
		if !slugPattern.MatchString(slug.value) {
			return "", fmt.Errorf("%s must use slug syntax", slug.field)
		}
	}

	if environment == "main" {
		if endpoint == "web" {
			return project + ".dev.test", nil
		}
		return endpoint + "." + project + ".dev.test", nil
	}
	if endpoint == "web" {
		return environment + "." + project + ".dev.test", nil
	}
	return endpoint + "." + environment + "." + project + ".dev.test", nil
}

func CanonicalPort(kind domain.EndpointKind, targetPort, publicPort int) (int, error) {
	if !validPort(targetPort) {
		return 0, fmt.Errorf("target port must be between 1 and 65535")
	}

	switch kind {
	case domain.EndpointKindHTTP:
		if publicPort != 0 && publicPort != 80 {
			return 0, fmt.Errorf("HTTP public port must be 80")
		}
		return 80, nil
	case domain.EndpointKindTCP:
		if publicPort == 0 {
			return targetPort, nil
		}
		if !validPort(publicPort) {
			return 0, fmt.Errorf("public port must be between 1 and 65535")
		}
		return publicPort, nil
	default:
		return 0, fmt.Errorf("endpoint kind %q is not supported", kind)
	}
}

func validPort(port int) bool {
	return port >= 1 && port <= 65535
}
