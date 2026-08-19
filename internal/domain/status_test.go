package domain

import "testing"

func TestAggregateEnvironmentStatusUsesReleaseDefinitions(t *testing.T) {
	tests := []struct {
		name      string
		services  []Service
		endpoints []Endpoint
		want      EnvironmentStatus
	}{
		{
			name:      "ready only when every requested service and endpoint is usable",
			services:  []Service{{Requested: true, Status: ServiceStatusRunning}, {Requested: false, Status: ServiceStatusFailed}},
			endpoints: []Endpoint{{Status: EndpointStatusAvailable}, {Status: EndpointStatusAvailable}},
			want:      EnvironmentStatusReady,
		},
		{
			name:      "one usable endpoint and one failed service is degraded",
			services:  []Service{{Requested: true, Status: ServiceStatusRunning}, {Requested: true, Status: ServiceStatusFailed}},
			endpoints: []Endpoint{{Status: EndpointStatusAvailable}, {Status: EndpointStatusAvailable}},
			want:      EnvironmentStatusDegraded,
		},
		{
			name:      "partial endpoint availability is degraded",
			services:  []Service{{Requested: true, Status: ServiceStatusRunning}},
			endpoints: []Endpoint{{Status: EndpointStatusAvailable}, {Status: EndpointStatusUnavailable}},
			want:      EnvironmentStatusDegraded,
		},
		{
			name:      "no usable requested endpoint is failed",
			services:  []Service{{Requested: true, Status: ServiceStatusRunning}},
			endpoints: []Endpoint{{Status: EndpointStatusUnavailable}},
			want:      EnvironmentStatusFailed,
		},
		{
			name:      "no requested endpoints is failed",
			services:  []Service{{Requested: true, Status: ServiceStatusRunning}},
			endpoints: nil,
			want:      EnvironmentStatusFailed,
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			if got := AggregateEnvironmentStatus(test.services, test.endpoints); got != test.want {
				t.Fatalf("AggregateEnvironmentStatus() = %q, want %q", got, test.want)
			}
		})
	}
}
