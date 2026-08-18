//go:build e2e

package e2e_test

import (
	"context"
	"testing"
	"time"

	"github.com/alereyleyva/codock/test/support"
)

func TestExternalDockerPeerCannotReachLocalOnlyEndpoints(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()
	if err := support.RequireDocker(ctx); err != nil {
		t.Fatal(err)
	}

	harness := newInjectedHostHarness(t, ctx)
	result, err := harness.Up(ctx, fixtureRoot(t, "project-a"))
	if err != nil {
		t.Fatal(err)
	}
	for _, endpoint := range result.Endpoints {
		if endpoint.Name != "web" && endpoint.Name != "db" && endpoint.Name != "redis" {
			continue
		}
		address := harness.host.addressForHostname(endpoint.Host)
		harness.AssertEndpointLocalReachable(t, ctx, endpoint, address)
		harness.AssertExternalPeerRefused(t, ctx, address)
	}
}
