//go:build e2e

package e2e_test

import (
	"context"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/alereyleyva/codock/internal/domain"
	"github.com/alereyleyva/codock/test/support"
)

func TestMainAndFeatureEnvironmentIsolationAndConcurrency(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Minute)
	defer cancel()
	if err := support.RequireDocker(ctx); err != nil {
		t.Fatal(err)
	}
	harness := newInjectedHostHarness(t, ctx)
	mainRoot := multiEnvironmentFixtureRoot(t, "main")
	featureRoot := multiEnvironmentFixtureRoot(t, "feature-auth")
	type outcome struct {
		name   string
		result e2eResult
		err    error
	}
	outcomes := make(chan outcome, 2)
	go func() {
		result, err := harness.UpEnvironment(ctx, mainRoot, "main")
		outcomes <- outcome{name: "main", result: result, err: err}
	}()
	go func() {
		result, err := harness.UpEnvironment(ctx, featureRoot, "feature-auth")
		outcomes <- outcome{name: "feature-auth", result: result, err: err}
	}()

	results := make(map[string]e2eResult)
	var failures []string
	for range 2 {
		outcome := <-outcomes
		if outcome.err != nil {
			failures = append(failures, outcome.name+": "+outcome.err.Error())
			continue
		}
		if outcome.result.Status != domain.EnvironmentStatusReady || len(outcome.result.Endpoints) != 3 {
			failures = append(failures, outcome.name+": invalid terminal result")
			continue
		}
		results[outcome.name] = outcome.result
		assertStandardDockerInspection(t, ctx, outcome.result.ComposeProjectName, 3)
	}
	if len(failures) != 0 {
		t.Fatalf("environment startup failed: %s", strings.Join(failures, "; "))
	}
	if results["main"].ComposeProjectName != "payments" || results["feature-auth"].ComposeProjectName == "payments" {
		t.Fatalf("Compose projects main=%q feature=%q", results["main"].ComposeProjectName, results["feature-auth"].ComposeProjectName)
	}
	assertEnvironmentHostnames(t, results)
	assertEnvironmentDataIsolation(t, ctx, harness, results)
	assertComposeIsolationResources(t, ctx, results)
}

func multiEnvironmentFixtureRoot(t *testing.T, environment string) string {
	t.Helper()
	root, err := filepath.Abs(filepath.Join("..", "fixtures", "multi-environment", environment))
	if err != nil {
		t.Fatal(err)
	}
	return root
}

func assertEnvironmentHostnames(t *testing.T, results map[string]e2eResult) {
	t.Helper()
	want := map[string]map[string]string{
		"main":         {"web": "payments.dev.test", "db": "db.payments.dev.test", "redis": "redis.payments.dev.test"},
		"feature-auth": {"web": "feature-auth.payments.dev.test", "db": "db.feature-auth.payments.dev.test", "redis": "redis.feature-auth.payments.dev.test"},
	}
	for environment, result := range results {
		for _, endpoint := range result.Endpoints {
			if endpoint.Host != want[environment][endpoint.Name] {
				t.Errorf("%s/%s hostname = %q, want %q", environment, endpoint.Name, endpoint.Host, want[environment][endpoint.Name])
			}
		}
	}
}

func assertEnvironmentDataIsolation(t *testing.T, ctx context.Context, harness *injectedHostHarness, results map[string]e2eResult) {
	t.Helper()
	for environment, result := range results {
		for _, endpoint := range result.Endpoints {
			address := harness.host.addressForHostname(endpoint.Host)
			switch endpoint.Name {
			case "db":
				assertPostgresIdentity(t, ctx, address, environment)
			case "redis":
				assertRedisIdentity(t, address, environment)
			}
		}
	}
	for environment, result := range results {
		for _, endpoint := range result.Endpoints {
			address := harness.host.addressForHostname(endpoint.Host)
			switch endpoint.Name {
			case "db":
				assertPostgresIdentityValue(t, ctx, address, environment)
			case "redis":
				if got, err := redisCommand(address, "GET", "codock:e2e"); err != nil || got != environment {
					t.Fatalf("%s Redis value = %q, %v", environment, got, err)
				}
			}
		}
	}
}

func assertComposeIsolationResources(t *testing.T, ctx context.Context, results map[string]e2eResult) {
	t.Helper()
	for environment, result := range results {
		for _, resource := range []string{"network", "volume"} {
			output := dockerOutput(t, ctx, resource, result.ComposeProjectName)
			if strings.TrimSpace(output) == "" {
				t.Errorf("%s has no Compose %s for %q", environment, resource, result.ComposeProjectName)
			}
		}
	}
}
