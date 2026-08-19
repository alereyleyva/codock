//go:build e2e

package e2e_test

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/alereyleyva/codock/internal/compose"
	"github.com/alereyleyva/codock/internal/diagnostics"
	"github.com/alereyleyva/codock/internal/domain"
)

func TestSC008ScriptedFirstUserFailures(t *testing.T) {
	scenarios := []struct {
		name, resource, next string
		result               func() *domain.Problem
	}{
		{"manifest validation", "endpoints.db.service", "database", func() *domain.Problem {
			err := compose.Validate(&compose.Model{Data: map[string]any{"services": map[string]any{"database": map[string]any{}}}}, compose.ValidationOptions{Endpoints: []compose.EndpointRequirement{{Name: "db", Service: "databse", Target: 5432}}})
			var problem *domain.Problem
			errors.As(err, &problem)
			return problem
		}},
		{"Docker availability", "docker_engine", "Start Docker", func() *domain.Problem { return diagnosticScenarioProblem("docker_engine") }},
		{"endpoint conflict", "http_port", "listener", func() *domain.Problem { return diagnosticScenarioProblem("http_port") }},
		{"local name resolution", "resolver", "resolver", func() *domain.Problem { return diagnosticScenarioProblem("resolver") }},
		{"partial startup", "endpoint_reachability", "endpoint", func() *domain.Problem { return diagnosticScenarioProblem("endpoint_reachability") }},
	}
	for _, scenario := range scenarios {
		t.Run(scenario.name, func(t *testing.T) {
			problem := scenario.result()
			if problem == nil || problem.Resource != scenario.resource || problem.Remediation == "" || !strings.Contains(strings.ToLower(problem.Remediation), strings.ToLower(scenario.next)) {
				t.Fatalf("scenario problem = %+v", problem)
			}
		})
	}
}

func diagnosticScenarioProblem(name string) *domain.Problem {
	boundaries := healthyE2EBoundaries()
	failure := func(context.Context) error { return errors.New("injected") }
	switch name {
	case "docker_engine":
		boundaries.Docker = func(context.Context) (diagnostics.DockerState, error) {
			return diagnostics.DockerState{}, errors.New("injected")
		}
	case "http_port":
		boundaries.HTTPPort = failure
	case "resolver":
		boundaries.Resolver = failure
	case "endpoint_reachability":
		boundaries.Endpoints = failure
	}
	report := diagnostics.NewRunner(diagnostics.SystemChecks(boundaries)...).Run(context.Background())
	for _, check := range report.Checks {
		if check.Name == name {
			return domain.NewProblem(domain.ErrorCodeCapabilityUnavailable, check.Message, check.Name, check.Remediation, map[string]any{"impact": check.Impact})
		}
	}
	return nil
}

func healthyE2EBoundaries() diagnostics.Boundaries {
	probe := func(context.Context) error { return nil }
	return diagnostics.Boundaries{
		Platform: func(context.Context) (string, string, error) { return "darwin", "arm64", nil },
		Docker: func(context.Context) (diagnostics.DockerState, error) {
			return diagnostics.DockerState{Version: "28.5.1", Context: "default", Local: true}, nil
		},
		Compose: func(context.Context) (string, error) { return "2.24.4", nil },
		Daemon:  probe, PrivatePermissions: probe, Helper: probe, Loopback: probe, HTTPPort: probe,
		Resolver: probe, Gateway: probe, TCP: probe, RetainedRoots: probe, Endpoints: probe,
		VPN: func(context.Context) (bool, error) { return false, nil },
	}
}
