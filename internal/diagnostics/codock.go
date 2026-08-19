package diagnostics

import (
	"context"
	"errors"

	"github.com/alereyleyva/codock/internal/domain"
)

type probeSpec struct {
	name        string
	resource    string
	impact      string
	failure     string
	remediation string
	success     string
	probe       func(context.Context) error
}

func codockChecks(boundaries Boundaries) []Check {
	specs := []probeSpec{
		{"daemon_protocol", "daemon", "CLI commands cannot use the local control plane", "The daemon protocol is unavailable or incompatible", "Restart the daemon with the installed Codock version", "Daemon protocol is compatible", boundaries.Daemon},
		{"private_permissions", "Codock private paths", "Another local account may access Codock control data", "Private path ownership or permissions are invalid", "Restore the Codock directories to owner-only access and restart the daemon", "Private paths are owner-only", boundaries.PrivatePermissions},
		{"host_helper", "codock-host-helper", "Resolver and privileged listeners cannot be reconciled", "The enrolled host helper is unavailable", "Install or restart the trusted host helper, then run codock doctor again", "Host helper is available", boundaries.Helper},
		{"loopback_range", "127.80.0.0/16", "Stable TCP endpoints cannot bind their assigned addresses", "The Codock loopback range is unavailable", "Remove the confirmed route or listener conflict, then run codock doctor again", "Loopback range is available", boundaries.Loopback},
		{"retained_roots", "retained environments", "Retained environments cannot be reconciled from their recorded projects", "A retained project root is missing or changed", "Restore the project root or run codock down --project <name> --forget", "Retained project roots are valid", boundaries.RetainedRoots},
	}
	checks := make([]Check, 0, len(specs))
	for _, spec := range specs {
		spec := spec
		checks = append(checks, probeCheck(spec))
	}
	return checks
}

func probeCheck(spec probeSpec) Check {
	return CheckFunc(spec.name, func(ctx context.Context) Result {
		if spec.probe == nil {
			return Failed(spec.name, spec.resource, spec.impact, spec.failure, spec.remediation)
		}
		if err := spec.probe(ctx); err != nil {
			var problem *domain.Problem
			if errors.As(err, &problem) {
				resource := problem.Resource
				if resource == "" {
					resource = spec.resource
				}
				remediation := problem.Remediation
				if remediation == "" {
					remediation = spec.remediation
				}
				return Failed(spec.name, resource, spec.impact, problem.Message, remediation)
			}
			return Failed(spec.name, spec.resource, spec.impact, spec.failure, spec.remediation)
		}
		return OK(spec.name, spec.resource, spec.success)
	})
}
