package domain

import (
	"errors"
	"fmt"
	"regexp"
	"strings"
)

type ErrorCode string

const (
	ErrorCodeInvalidArgument       ErrorCode = "invalid_argument"
	ErrorCodeUnauthorized          ErrorCode = "unauthorized"
	ErrorCodeNotFound              ErrorCode = "not_found"
	ErrorCodeConflict              ErrorCode = "conflict"
	ErrorCodeProtocolConflict      ErrorCode = "protocol_conflict"
	ErrorCodeRequestIDConflict     ErrorCode = "request_id_conflict"
	ErrorCodeIdentityConflict      ErrorCode = "identity_conflict"
	ErrorCodeOwnershipConflict     ErrorCode = "ownership_conflict"
	ErrorCodeEndpointConflict      ErrorCode = "endpoint_conflict"
	ErrorCodeComposeServiceMissing ErrorCode = "compose_service_missing"
	ErrorCodeCapabilityUnavailable ErrorCode = "capability_unavailable"
	ErrorCodeInternal              ErrorCode = "internal"
)

type Problem struct {
	Code        ErrorCode      `json:"code"`
	Message     string         `json:"message"`
	Resource    string         `json:"resource,omitempty"`
	Details     map[string]any `json:"details,omitempty"`
	Remediation string         `json:"remediation"`
	cause       error
}

var errorCodePattern = regexp.MustCompile(`^[a-z][a-z0-9]*(?:_[a-z0-9]+)*$`)

func NewProblem(code ErrorCode, message, resource, remediation string, details map[string]any) *Problem {
	return &Problem{
		Code:        code,
		Message:     message,
		Resource:    resource,
		Details:     details,
		Remediation: remediation,
	}
}

func WrapProblem(cause error, code ErrorCode, message, resource, remediation string, details map[string]any) *Problem {
	problem := NewProblem(code, message, resource, remediation, details)
	problem.cause = cause
	return problem
}

func (problem *Problem) Error() string {
	if problem == nil {
		return ""
	}
	if problem.Resource == "" {
		return problem.Message
	}
	return fmt.Sprintf("%s: %s", problem.Resource, problem.Message)
}

func (problem *Problem) Unwrap() error {
	if problem == nil {
		return nil
	}
	return problem.cause
}

func (problem *Problem) Validate() error {
	if problem == nil {
		return errors.New("problem is required")
	}
	if !errorCodePattern.MatchString(string(problem.Code)) {
		return errors.New("problem.code must use lowercase underscore syntax")
	}
	if strings.TrimSpace(problem.Message) == "" {
		return errors.New("problem.message is required")
	}
	if strings.TrimSpace(problem.Remediation) == "" {
		return errors.New("problem.remediation is required")
	}
	return nil
}
