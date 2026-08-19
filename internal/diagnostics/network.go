package diagnostics

import "context"

func networkChecks(boundaries Boundaries) []Check {
	specs := []probeSpec{
		{"http_port", "127.0.0.1:80", "HTTP endpoints cannot be advertised", "Port 80 cannot be acquired for Codock", "Stop the conflicting listener or repair host-helper enrollment, then run codock doctor again", "HTTP port is available", boundaries.HTTPPort},
		{"resolver", "dev.test", "Stable endpoint names do not resolve locally", "Codock resolver state is unavailable or stale", "Repair the managed resolver state, then run codock doctor again", "Resolver state is available", boundaries.Resolver},
		{"gateway", "HTTP gateway", "HTTP endpoints cannot route to project services", "The HTTP gateway or route table is unavailable", "Restart the Codock daemon and reconcile the affected environment", "HTTP gateway routes are available", boundaries.Gateway},
		{"tcp_forwarding", "TCP listeners", "Database and other TCP endpoints cannot reach project services", "TCP forwarding is unavailable", "Repair the affected listener and run codock up again", "TCP forwarding is available", boundaries.TCP},
		{"endpoint_reachability", "tracked endpoints", "One or more advertised endpoints cannot be used", "An advertised endpoint failed local reachability", "Fix the named endpoint blocker and run codock up again", "Tracked endpoints are reachable", boundaries.Endpoints},
	}
	checks := make([]Check, 0, len(specs)+1)
	for _, spec := range specs {
		spec := spec
		checks = append(checks, probeCheck(spec))
	}
	checks = append(checks, CheckFunc("vpn_conflict", func(ctx context.Context) Result {
		if boundaries.VPN == nil {
			return Warning("vpn_conflict", "host routes", "VPN overlap could not be checked", "Inspect active VPN routes for overlap with 127.80.0.0/16", ConfidenceUnknown)
		}
		detected, err := boundaries.VPN(ctx)
		if err != nil {
			return Warning("vpn_conflict", "host routes", "VPN overlap could not be confirmed", "Inspect active VPN routes for overlap with 127.80.0.0/16", ConfidenceUnknown)
		}
		if detected {
			return Warning("vpn_conflict", "127.80.0.0/16", "A VPN route may overlap the Codock loopback range", "Disconnect the VPN and run codock doctor again to verify the cause", ConfidenceSuspected)
		}
		return OK("vpn_conflict", "host routes", "No likely VPN overlap was detected")
	}))
	return checks
}
