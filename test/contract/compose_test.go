package contract_test

import (
	"errors"
	"testing"

	"github.com/alereyleyva/codock/internal/compose"
)

func TestComposeSemanticValidationContract(t *testing.T) {
	tests := map[string]map[string]any{
		"host networking": {
			"services": map[string]any{"api": map[string]any{"network_mode": "host"}},
		},
		"global container name": {
			"services": map[string]any{"api": map[string]any{"container_name": "global-api"}},
		},
		"global volume name": {
			"services": map[string]any{"api": map[string]any{}},
			"volumes":  map[string]any{"data": map[string]any{"name": "global-data"}},
		},
		"global network name": {
			"services": map[string]any{"api": map[string]any{}},
			"networks": map[string]any{"shared": map[string]any{"name": "global-network"}},
		},
		"external network": {
			"services": map[string]any{"api": map[string]any{}},
			"networks": map[string]any{"shared": map[string]any{"external": true}},
		},
		"wildcard publication": {
			"services": map[string]any{"api": map[string]any{"ports": []any{map[string]any{"target": float64(8080), "published": "8080", "host_ip": "0.0.0.0"}}}},
		},
	}
	for name, data := range tests {
		t.Run(name, func(t *testing.T) {
			err := compose.Validate(&compose.Model{Data: data}, compose.ValidationOptions{
				Endpoints: []compose.EndpointRequirement{{Name: "api", Service: "api", Target: 8080}},
			})
			if !errors.Is(err, compose.ErrInvalidModel) {
				t.Fatalf("error = %v, want ErrInvalidModel", err)
			}
		})
	}
}

func TestComposeSemanticValidationAcceptsIsolatedModel(t *testing.T) {
	model := &compose.Model{Data: map[string]any{
		"services": map[string]any{"api": map[string]any{
			"ports":    []any{map[string]any{"target": float64(8080), "host_ip": "127.0.0.1"}},
			"networks": map[string]any{"default": map[string]any{}},
		}},
		"networks": map[string]any{"default": map[string]any{}},
		"volumes":  map[string]any{"data": map[string]any{}},
	}}
	if err := compose.Validate(model, compose.ValidationOptions{
		Endpoints:      []compose.EndpointRequirement{{Name: "api", Service: "api", Target: 8080}},
		DockerEndpoint: "unix:///var/run/docker.sock",
	}); err != nil {
		t.Fatal(err)
	}
	if err := compose.Validate(model, compose.ValidationOptions{DockerEndpoint: "ssh://remote"}); !errors.Is(err, compose.ErrInvalidModel) {
		t.Fatalf("remote context error = %v", err)
	}
}
