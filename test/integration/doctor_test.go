//go:build integration

package integration_test

import (
	"context"
	"errors"
	"testing"

	"github.com/alereyleyva/codock/internal/diagnostics"
)

func TestDoctorInjectedCapabilityBoundaries(t *testing.T) {
	tests := []struct {
		name       string
		mutate     func(*diagnostics.Boundaries)
		check      string
		wantStatus diagnostics.Status
	}{
		{"Docker unavailable", func(b *diagnostics.Boundaries) {
			b.Docker = func(context.Context) (diagnostics.DockerState, error) {
				return diagnostics.DockerState{}, errors.New("daemon unavailable")
			}
		}, "docker_engine", diagnostics.StatusFailed},
		{"Compose unavailable", func(b *diagnostics.Boundaries) {
			b.Compose = func(context.Context) (string, error) { return "", errors.New("missing") }
		}, "docker_compose", diagnostics.StatusFailed},
		{"daemon protocol mismatch", func(b *diagnostics.Boundaries) { b.Daemon = failingProbe }, "daemon_protocol", diagnostics.StatusFailed},
		{"helper missing", func(b *diagnostics.Boundaries) { b.Helper = failingProbe }, "host_helper", diagnostics.StatusFailed},
		{"resolver stale", func(b *diagnostics.Boundaries) { b.Resolver = failingProbe }, "resolver", diagnostics.StatusFailed},
		{"port conflict", func(b *diagnostics.Boundaries) { b.HTTPPort = failingProbe }, "http_port", diagnostics.StatusFailed},
		{"route missing", func(b *diagnostics.Boundaries) { b.Gateway = failingProbe }, "gateway", diagnostics.StatusFailed},
		{"endpoint partial", func(b *diagnostics.Boundaries) { b.Endpoints = failingProbe }, "endpoint_reachability", diagnostics.StatusFailed},
		{"retained root missing", func(b *diagnostics.Boundaries) { b.RetainedRoots = failingProbe }, "retained_roots", diagnostics.StatusFailed},
		{"VPN unconfirmed", func(b *diagnostics.Boundaries) { b.VPN = func(context.Context) (bool, error) { return true, nil } }, "vpn_conflict", diagnostics.StatusWarning},
		{"rootless unconfirmed", func(b *diagnostics.Boundaries) {
			b.Docker = func(context.Context) (diagnostics.DockerState, error) {
				return diagnostics.DockerState{Version: "28.5.1", Context: "default", Local: true, Rootless: true}, nil
			}
		}, "rootless_docker", diagnostics.StatusWarning},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			boundaries := healthyDiagnosticBoundaries()
			test.mutate(&boundaries)
			report := diagnostics.NewRunner(diagnostics.SystemChecks(boundaries)...).Run(context.Background())
			for _, check := range report.Checks {
				if check.Name == test.check {
					if check.Status != test.wantStatus {
						t.Fatalf("%s status = %q, want %q", test.check, check.Status, test.wantStatus)
					}
					if check.Status == diagnostics.StatusFailed && (check.Impact == "" || check.Remediation == "") {
						t.Fatalf("failed check is not actionable: %+v", check)
					}
					if check.Status == diagnostics.StatusWarning && check.Confidence == "" {
						t.Fatalf("warning has no confidence: %+v", check)
					}
					return
				}
			}
			t.Fatalf("check %q was not run", test.check)
		})
	}
}

func healthyDiagnosticBoundaries() diagnostics.Boundaries {
	return diagnostics.Boundaries{
		Platform: func(context.Context) (string, string, error) { return "darwin", "arm64", nil },
		Docker: func(context.Context) (diagnostics.DockerState, error) {
			return diagnostics.DockerState{Version: "28.5.1", Context: "default", Local: true}, nil
		},
		Compose: func(context.Context) (string, error) { return "2.24.4", nil },
		Daemon:  healthyProbe, PrivatePermissions: healthyProbe, Helper: healthyProbe, Loopback: healthyProbe,
		HTTPPort: healthyProbe, Resolver: healthyProbe, Gateway: healthyProbe, TCP: healthyProbe,
		RetainedRoots: healthyProbe, Endpoints: healthyProbe,
		VPN: func(context.Context) (bool, error) { return false, nil },
	}
}

func healthyProbe(context.Context) error { return nil }
func failingProbe(context.Context) error { return errors.New("injected failure") }
