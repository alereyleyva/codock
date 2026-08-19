package reconcile

import (
	"errors"
	"strings"
	"time"

	"github.com/alereyleyva/codock/internal/domain"
)

type RetryPolicy struct {
	InitialDelay    time.Duration
	MaximumDelay    time.Duration
	MaximumAttempts int
	RecoveryWindow  time.Duration
}

type RetryDecision struct {
	Retry       bool
	Blocked     bool
	Delay       time.Duration
	Code        domain.ErrorCode
	Message     string
	Remediation string
}

type Blocker struct {
	code        domain.ErrorCode
	message     string
	remediation string
	verified    bool
}

func DefaultRetryPolicy() RetryPolicy {
	return RetryPolicy{InitialDelay: 250 * time.Millisecond, MaximumDelay: 5 * time.Second, MaximumAttempts: 8, RecoveryWindow: 30 * time.Second}
}

func NewBlocker(code domain.ErrorCode, message, remediation string, independentlyVerified bool) error {
	return &Blocker{code: code, message: message, remediation: remediation, verified: independentlyVerified}
}

func classifyRecoveryError(failure error) error {
	if failure == nil {
		return nil
	}
	var problem *domain.Problem
	if !errors.As(failure, &problem) {
		return failure
	}
	switch problem.Code {
	case domain.ErrorCodeConflict, domain.ErrorCodeEndpointConflict, domain.ErrorCodeOwnershipConflict:
		return NewBlocker(problem.Code, problem.Message, problem.Remediation, true)
	default:
		return failure
	}
}

func (blocker *Blocker) Error() string {
	if blocker == nil {
		return ""
	}
	return blocker.message
}

func (policy RetryPolicy) Decide(startedAt, now time.Time, attempt int, failure error) RetryDecision {
	policy = policy.normalized()
	var problem *domain.Problem
	if errors.As(failure, &problem) && (problem.Code == domain.ErrorCodeInvalidArgument || problem.Code == domain.ErrorCodeComposeServiceMissing) {
		return RetryDecision{Blocked: true, Code: problem.Code, Message: problem.Message, Remediation: problem.Remediation}
	}
	var blocker *Blocker
	if errors.As(failure, &blocker) && blocker.verified {
		return RetryDecision{Blocked: true, Code: blocker.code, Message: blocker.message, Remediation: blocker.remediation}
	}
	message := "The recovery attempt did not complete."
	if errors.As(failure, &blocker) && strings.TrimSpace(blocker.message) != "" {
		message = blocker.message
	}
	if attempt >= policy.MaximumAttempts || !now.Before(startedAt.Add(policy.RecoveryWindow)) {
		return RetryDecision{Code: domain.ErrorCodeCapabilityUnavailable, Message: message}
	}
	delay := policy.InitialDelay
	for current := 1; current < attempt; current++ {
		if delay >= policy.MaximumDelay/2 {
			delay = policy.MaximumDelay
			break
		}
		delay *= 2
	}
	remaining := startedAt.Add(policy.RecoveryWindow).Sub(now)
	if delay > remaining {
		delay = remaining
	}
	if delay <= 0 {
		return RetryDecision{Code: domain.ErrorCodeCapabilityUnavailable, Message: message}
	}
	return RetryDecision{Retry: true, Delay: delay, Code: domain.ErrorCodeCapabilityUnavailable, Message: message}
}

func (policy RetryPolicy) normalized() RetryPolicy {
	defaults := DefaultRetryPolicy()
	if policy.InitialDelay <= 0 {
		policy.InitialDelay = defaults.InitialDelay
	}
	if policy.MaximumDelay < policy.InitialDelay {
		policy.MaximumDelay = defaults.MaximumDelay
	}
	if policy.MaximumAttempts <= 0 {
		policy.MaximumAttempts = defaults.MaximumAttempts
	}
	if policy.RecoveryWindow <= 0 {
		policy.RecoveryWindow = defaults.RecoveryWindow
	}
	return policy
}
