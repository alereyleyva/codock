package endpoint

import (
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"strings"

	"github.com/alereyleyva/codock/internal/domain"
)

var (
	hostLabelPattern = regexp.MustCompile(`^[a-z0-9](?:[a-z0-9-]{0,61}[a-z0-9])?$`)
	schemePattern    = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9+.-]*$`)
)

func Address(endpoint domain.Endpoint) (string, error) {
	if err := validateStableEndpoint(endpoint); err != nil {
		return "", err
	}
	return fmt.Sprintf("%s:%d", endpoint.Hostname, endpoint.PublicPort), nil
}

func URL(endpoint domain.Endpoint) (string, error) {
	if err := validateStableEndpoint(endpoint); err != nil {
		return "", err
	}
	if endpoint.Scheme == "" {
		return "", errors.New("URL output requires a scheme; use address output or add a scheme")
	}
	if endpoint.Kind == domain.EndpointKindHTTP {
		return endpoint.Scheme + "://" + endpoint.Hostname, nil
	}
	return fmt.Sprintf("%s://%s:%d", endpoint.Scheme, endpoint.Hostname, endpoint.PublicPort), nil
}

func JSON(endpoint domain.Endpoint) (string, error) {
	if err := validateStableEndpoint(endpoint); err != nil {
		return "", err
	}

	value := struct {
		Name    string                `json:"name"`
		Service string                `json:"service"`
		Kind    domain.EndpointKind   `json:"kind"`
		Status  domain.EndpointStatus `json:"status"`
		Host    string                `json:"host"`
		Port    int                   `json:"port"`
		Scheme  string                `json:"scheme,omitempty"`
	}{
		Name:    endpoint.LogicalName,
		Service: endpoint.ServiceName,
		Kind:    endpoint.Kind,
		Status:  endpoint.Status,
		Host:    endpoint.Hostname,
		Port:    endpoint.PublicPort,
		Scheme:  endpoint.Scheme,
	}

	encoded, err := json.Marshal(value)
	if err != nil {
		return "", fmt.Errorf("encode endpoint JSON: %w", err)
	}
	return string(encoded), nil
}

func Env(endpoint domain.Endpoint) (string, error) {
	if err := validateStableEndpoint(endpoint); err != nil {
		return "", err
	}

	prefix := "CODOCK_" + strings.ToUpper(strings.ReplaceAll(endpoint.LogicalName, "-", "_"))
	values := []string{
		prefix + "_HOST=" + endpoint.Hostname,
		fmt.Sprintf("%s_PORT=%d", prefix, endpoint.PublicPort),
	}
	if endpoint.Scheme != "" {
		url, err := URL(endpoint)
		if err != nil {
			return "", err
		}
		values = append(values, prefix+"_URL="+url)
	}
	return strings.Join(values, "\n"), nil
}

func validateStableEndpoint(endpoint domain.Endpoint) error {
	if !slugPattern.MatchString(endpoint.LogicalName) {
		return errors.New("endpoint name must use slug syntax")
	}
	if strings.TrimSpace(endpoint.ServiceName) == "" {
		return errors.New("endpoint service is required")
	}
	if !validHostname(endpoint.Hostname) || !strings.HasSuffix(endpoint.Hostname, ".dev.test") {
		return errors.New("endpoint hostname must be a valid hostname under dev.test")
	}
	if !validPort(endpoint.PublicPort) {
		return errors.New("endpoint public port must be between 1 and 65535")
	}

	switch endpoint.Kind {
	case domain.EndpointKindHTTP:
		if endpoint.PublicPort != 80 || endpoint.Scheme != "http" {
			return errors.New("HTTP endpoint must use http on public port 80")
		}
	case domain.EndpointKindTCP:
		if endpoint.Scheme != "" && !schemePattern.MatchString(endpoint.Scheme) {
			return errors.New("TCP endpoint scheme must be a URI scheme without credentials")
		}
	default:
		return errors.New("endpoint kind is invalid")
	}
	return nil
}

func validHostname(hostname string) bool {
	if len(hostname) == 0 || len(hostname) > 253 {
		return false
	}
	for _, label := range strings.Split(hostname, ".") {
		if !hostLabelPattern.MatchString(label) {
			return false
		}
	}
	return true
}
