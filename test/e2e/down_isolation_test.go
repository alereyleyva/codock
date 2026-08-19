//go:build e2e

package e2e_test

import (
	"context"
	"testing"
	"time"

	"github.com/alereyleyva/codock/internal/daemon"
	"github.com/alereyleyva/codock/internal/domain"
	"github.com/alereyleyva/codock/test/support"
)

func TestDownIsIsolatedAndRetainsEndpointAllocationAndData(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Minute)
	defer cancel()
	if err := support.RequireDocker(ctx); err != nil {
		t.Fatal(err)
	}
	harness := newInjectedHostHarness(t, ctx)
	mainRoot := multiEnvironmentFixtureRoot(t, "main")
	featureRoot := multiEnvironmentFixtureRoot(t, "feature-auth")
	mainResult, err := harness.UpEnvironment(ctx, mainRoot, "main")
	if err != nil {
		t.Fatal(err)
	}
	featureResult, err := harness.UpEnvironment(ctx, featureRoot, "feature-auth")
	if err != nil {
		t.Fatal(err)
	}
	assertEnvironmentDataIsolation(t, ctx, harness, map[string]e2eResult{"main": mainResult, "feature-auth": featureResult})
	models, err := harness.store.ListEnvironmentReadModels(ctx, "payments", "main")
	if err != nil || len(models) != 1 {
		t.Fatalf("main state = %#v, %v", models, err)
	}
	endpoints, err := harness.store.EndpointsByEnvironment(ctx, models[0].ID)
	if err != nil {
		t.Fatal(err)
	}
	var allocationEndpoint domain.ID
	for _, endpoint := range endpoints {
		if endpoint.LogicalName == "db" {
			allocationEndpoint = endpoint.ID
		}
	}
	before, err := harness.store.IPAllocation(ctx, allocationEndpoint)
	if err != nil {
		t.Fatal(err)
	}
	operation, err := harness.Down(ctx, daemon.DownRequest{RequestID: "down-main", ProjectRoot: mainRoot, Environment: "main"})
	if err != nil {
		t.Fatal(err)
	}
	if operation.Result == nil || operation.Result.EnvironmentStatus != domain.EnvironmentStatusStopped || !operation.Result.AllocationsRetained {
		t.Fatalf("down result = %#v", operation)
	}
	after, err := harness.store.IPAllocation(ctx, allocationEndpoint)
	if err != nil || after.Address != before.Address || after.ReleasedAt != nil {
		t.Fatalf("allocation before=%#v after=%#v err=%v", before, after, err)
	}
	for _, endpoint := range featureResult.Endpoints {
		harness.AssertEndpointLocalReachable(t, ctx, endpoint, harness.host.addressForHostname(endpoint.Host))
	}
	restored, err := harness.UpEnvironment(ctx, mainRoot, "main")
	if err != nil {
		t.Fatal(err)
	}
	for _, endpoint := range restored.Endpoints {
		if endpoint.Name == "db" {
			assertPostgresIdentityValue(t, ctx, harness.host.addressForHostname(endpoint.Host), "main")
		}
	}
}
