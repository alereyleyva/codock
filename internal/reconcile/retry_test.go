package reconcile

import (
	"errors"
	"testing"
	"time"

	"github.com/alereyleyva/codock/internal/domain"
)

func TestRetryPolicyBoundsAttemptsAndRecoveryWindow(t *testing.T) {
	started := time.Date(2026, 8, 19, 12, 0, 0, 0, time.UTC)
	policy := RetryPolicy{InitialDelay: time.Second, MaximumDelay: 8 * time.Second, MaximumAttempts: 5, RecoveryWindow: 30 * time.Second}
	wantDelays := []time.Duration{time.Second, 2 * time.Second, 4 * time.Second, 8 * time.Second}
	for index, want := range wantDelays {
		decision := policy.Decide(started, started.Add(time.Duration(index)*time.Second), index+1, errors.New("not ready"))
		if !decision.Retry || decision.Delay != want {
			t.Fatalf("attempt %d decision = %#v, want delay %s", index+1, decision, want)
		}
	}
	if decision := policy.Decide(started, started.Add(29*time.Second), 5, errors.New("not ready")); decision.Retry {
		t.Fatalf("attempt limit decision = %#v", decision)
	}
	if decision := policy.Decide(started, started.Add(30*time.Second), 1, errors.New("not ready")); decision.Retry {
		t.Fatalf("recovery window decision = %#v", decision)
	}
}

func TestRetryPolicyStopsOnlyForIndependentlyVerifiedBlocker(t *testing.T) {
	policy := DefaultRetryPolicy()
	started := time.Now()
	unverified := NewBlocker(domain.ErrorCodeEndpointConflict, "listener conflict", "free the listener", false)
	if decision := policy.Decide(started, started, 1, unverified); !decision.Retry || decision.Blocked {
		t.Fatalf("unverified blocker decision = %#v", decision)
	}
	verified := NewBlocker(domain.ErrorCodeEndpointConflict, "listener conflict", "free the listener", true)
	decision := policy.Decide(started, started, 1, verified)
	if decision.Retry || !decision.Blocked || decision.Code != domain.ErrorCodeEndpointConflict || decision.Remediation == "" {
		t.Fatalf("verified blocker decision = %#v", decision)
	}
}

func TestClassifyRecoveryErrorAcceptsOnlyStructuredExternalConflict(t *testing.T) {
	plain := errors.New("address already in use")
	if classifyRecoveryError(plain) != plain {
		t.Fatal("plain listener error was treated as independently verified")
	}
	problem := domain.NewProblem(domain.ErrorCodeEndpointConflict, "The listener is owned by another process.", "127.80.0.2:5432", "Stop that process or change its listener.", nil)
	decision := DefaultRetryPolicy().Decide(time.Now(), time.Now(), 1, classifyRecoveryError(problem))
	if !decision.Blocked || decision.Code != domain.ErrorCodeEndpointConflict || decision.Remediation != problem.Remediation {
		t.Fatalf("structured conflict decision = %#v", decision)
	}
}
