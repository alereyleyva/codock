package daemon

import (
	"github.com/alereyleyva/codock/internal/domain"
	"github.com/alereyleyva/codock/internal/logging"
)

func endpointProblem(code domain.ErrorCode, message, resource string) *domain.Problem {
	if code == "" {
		code = domain.ErrorCodeCapabilityUnavailable
	}
	message = logging.Redact(message)
	if message == "" {
		message = "The endpoint is unavailable."
	}
	remediation := "Fix the endpoint blocker and run codock up again."
	switch code {
	case domain.ErrorCodeEndpointConflict:
		remediation = "Stop the conflicting listener, then run codock up again."
	case domain.ErrorCodeComposeServiceMissing:
		remediation = "Correct the endpoint service in codock.yaml, then run codock up again."
	case domain.ErrorCodeOwnershipConflict:
		remediation = "Inspect the conflicting resource ownership with codock doctor before retrying."
	}
	return domain.NewProblem(code, message, resource, remediation, nil)
}

func operationProblem(code domain.ErrorCode, message, resource string) *domain.Problem {
	if code == "" {
		code = domain.ErrorCodeInternal
	}
	message = logging.Redact(message)
	if message == "" {
		message = "The environment did not become available."
	}
	return domain.NewProblem(code, message, resource, "Fix the reported blocker, run codock doctor if needed, then retry the command.", nil)
}
