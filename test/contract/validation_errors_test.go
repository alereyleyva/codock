package contract_test

import (
	"errors"
	"strings"
	"testing"

	"github.com/alereyleyva/codock/internal/compose"
	"github.com/alereyleyva/codock/internal/domain"
	"github.com/alereyleyva/codock/internal/manifest"
)

func TestComposeValidationProblemsAreResourceSpecificAndCorrective(t *testing.T) {
	tests := []struct {
		name     string
		model    map[string]any
		options  compose.ValidationOptions
		resource string
		text     string
	}{
		{
			name:     "missing service includes sorted alternatives and close match",
			model:    map[string]any{"services": map[string]any{"api": map[string]any{}, "database": map[string]any{}}},
			options:  compose.ValidationOptions{Endpoints: []compose.EndpointRequirement{{Name: "db", Service: "databse", Target: 5432}}},
			resource: "endpoints.db.service", text: "database",
		},
		{
			name:     "target port names endpoint and service",
			model:    map[string]any{"services": map[string]any{"api": map[string]any{"expose": []any{"8080/tcp"}}}},
			options:  compose.ValidationOptions{Endpoints: []compose.EndpointRequirement{{Name: "api", Service: "api", Target: 8081}}},
			resource: "endpoints.api.target_port", text: "8080",
		},
		{
			name: "unsafe publication",
			model: map[string]any{
				"services": map[string]any{
					"api": map[string]any{
						"ports": []any{map[string]any{"target": 8080, "host_ip": "0.0.0.0"}},
					},
				},
			},
			resource: "services.api.ports", text: "loopback",
		},
		{
			name:     "global container name",
			model:    map[string]any{"services": map[string]any{"api": map[string]any{"container_name": "global-api"}}},
			resource: "services.api.container_name", text: "Remove",
		},
		{
			name:     "global volume name",
			model:    map[string]any{"services": map[string]any{"api": map[string]any{}}, "volumes": map[string]any{"data": map[string]any{"name": "shared-data"}}},
			resource: "volumes.data.name", text: "Remove",
		},
		{
			name:     "external network",
			model:    map[string]any{"services": map[string]any{"api": map[string]any{}}, "networks": map[string]any{"shared": map[string]any{"external": true}}},
			resource: "networks.shared.external", text: "project-scoped",
		},
		{
			name:     "host network",
			model:    map[string]any{"services": map[string]any{"api": map[string]any{"network_mode": "host"}}},
			resource: "services.api.network_mode", text: "bridge",
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			err := compose.Validate(&compose.Model{Data: test.model}, test.options)
			var problem *domain.Problem
			if !errors.As(err, &problem) {
				t.Fatalf("error = %v, want domain problem", err)
			}
			if problem.Resource != test.resource {
				t.Fatalf("resource = %q, want %q", problem.Resource, test.resource)
			}
			if problem.Remediation == "" || !strings.Contains(problem.Remediation+problem.Message, test.text) {
				t.Fatalf("problem is not corrective: %+v", problem)
			}
		})
	}
}

func TestManifestValidationProblemsNameTheFieldAndAllowedAlternative(t *testing.T) {
	fixtures := []struct {
		name, yaml, resource, remediation string
	}{
		{"version", "version: 2\nproject: payments\nendpoints:\n  web: {service: web, kind: http, target_port: 80}\n", "version", "version: 1"},
		{"slug", "version: 1\nproject: Payments\nendpoints:\n  web: {service: web, kind: http, target_port: 80}\n", "project", "lowercase"},
		{"port", "version: 1\nproject: payments\nendpoints:\n  web: {service: web, kind: http, target_port: 0}\n", "endpoints.web.target_port", "1 and 65535"},
		{"kind", "version: 1\nproject: payments\nendpoints:\n  web: {service: web, kind: https, target_port: 80}\n", "endpoints.web.kind", "http or tcp"},
		{"unknown field", "version: 1\nproject: payments\nextra: value\nendpoints:\n  web: {service: web, kind: http, target_port: 80}\n", "extra", "Remove"},
		{"duplicate endpoint", "version: 1\nproject: payments\nendpoints:\n  web: {service: web, kind: http, target_port: 80}\n  web: {service: api, kind: http, target_port: 8080}\n", "manifest.endpoints", "unique"},
	}
	for _, fixture := range fixtures {
		t.Run(fixture.name, func(t *testing.T) {
			_, err := manifest.Parse([]byte(fixture.yaml))
			var problem *domain.Problem
			if !errors.As(err, &problem) {
				t.Fatalf("error = %v, want domain problem", err)
			}
			if problem.Resource != fixture.resource || !strings.Contains(problem.Remediation, fixture.remediation) {
				t.Fatalf("problem = %+v", problem)
			}
		})
	}
}
