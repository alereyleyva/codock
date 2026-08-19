package reconcile

import (
	"errors"
	"testing"

	"github.com/alereyleyva/codock/internal/domain"
)

func TestAggregateStatusPreservesEveryPartialEndpointResult(t *testing.T) {
	services := []domain.Service{{ID: "service-api", Requested: true, Status: domain.ServiceStatusRunning}}
	endpoints := []domain.Endpoint{
		{ID: "endpoint-web", Status: domain.EndpointStatusPending},
		{ID: "endpoint-api", Status: domain.EndpointStatusPending},
	}

	status, got := AggregateStatus(services, endpoints, map[domain.ID]error{"endpoint-api": errors.New("route unavailable")})
	if status != domain.EnvironmentStatusDegraded {
		t.Fatalf("status = %q, want degraded", status)
	}
	if got[0].Status != domain.EndpointStatusAvailable || got[0].ReasonCode != "" {
		t.Fatalf("available endpoint = %+v", got[0])
	}
	if got[1].Status != domain.EndpointStatusUnavailable || got[1].ReasonCode != domain.ErrorCodeCapabilityUnavailable || got[1].ReasonMessage == "" {
		t.Fatalf("unavailable endpoint = %+v", got[1])
	}
	if endpoints[0].Status != domain.EndpointStatusPending || endpoints[1].Status != domain.EndpointStatusPending {
		t.Fatal("AggregateStatus mutated its input")
	}
}

func TestAggregateStatusFailsWhenServicesRunButNoEndpointWorks(t *testing.T) {
	services := []domain.Service{{Requested: true, Status: domain.ServiceStatusRunning}}
	endpoints := []domain.Endpoint{{ID: "endpoint-web"}, {ID: "endpoint-api"}}
	failures := map[domain.ID]error{"endpoint-web": errors.New("failed"), "endpoint-api": errors.New("failed")}
	status, _ := AggregateStatus(services, endpoints, failures)
	if status != domain.EnvironmentStatusFailed {
		t.Fatalf("status = %q, want failed", status)
	}
}
