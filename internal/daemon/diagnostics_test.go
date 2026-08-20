package daemon

import (
	"testing"

	"github.com/alereyleyva/codock/internal/domain"
)

func TestDiagnosticEndpointTrackingSkipsRemovedEndpoints(t *testing.T) {
	if shouldCheckDiagnosticEndpoint(domain.EndpointStatusRemoved) {
		t.Fatal("removed endpoint remained in diagnostics")
	}
	for _, status := range []domain.EndpointStatus{domain.EndpointStatusAvailable, domain.EndpointStatusUnavailable} {
		if !shouldCheckDiagnosticEndpoint(status) {
			t.Fatalf("status %q was skipped", status)
		}
	}
}
