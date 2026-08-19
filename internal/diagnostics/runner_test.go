package diagnostics

import (
	"context"
	"testing"
	"time"
)

func TestRunnerPreservesCheckOrderTimingAndAggregateStatus(t *testing.T) {
	checks := []Check{
		CheckFunc("platform", func(context.Context) Result { return OK("platform", "darwin", "Supported release target") }),
		CheckFunc("vpn_conflict", func(context.Context) Result {
			return Warning("vpn_conflict", "utun4", "A VPN may overlap the Codock loopback range", "Disable the VPN and run codock doctor again", ConfidenceSuspected)
		}),
		CheckFunc("http_port", func(context.Context) Result {
			return Failed("http_port", "127.0.0.1:80", "HTTP endpoints cannot be advertised", "The address is already in use", "Stop the conflicting listener, then run codock doctor again")
		}),
	}
	now := time.Unix(100, 0)
	runner := NewRunner(checks...)
	runner.Now = func() time.Time {
		now = now.Add(2 * time.Millisecond)
		return now
	}

	report := runner.Run(context.Background())
	if report.Status != StatusFailed {
		t.Fatalf("status = %q, want failed", report.Status)
	}
	for index, want := range []string{"platform", "vpn_conflict", "http_port"} {
		if report.Checks[index].Name != want {
			t.Fatalf("checks[%d].name = %q, want %q", index, report.Checks[index].Name, want)
		}
		if report.Checks[index].DurationMS != 2 {
			t.Fatalf("checks[%d].duration_ms = %d, want 2", index, report.Checks[index].DurationMS)
		}
	}
	if report.Checks[1].Confidence != ConfidenceSuspected {
		t.Fatalf("warning confidence = %q, want suspected", report.Checks[1].Confidence)
	}
}

func TestRunnerTreatsWarningsAsNonFailing(t *testing.T) {
	runner := NewRunner(CheckFunc("rootless_docker", func(context.Context) Result {
		return Warning("rootless_docker", "docker", "Privileged listeners may require the host helper", "Verify port 80 and canonical TCP listeners", ConfidenceLikely)
	}))
	if got := runner.Run(context.Background()).Status; got != StatusWarning {
		t.Fatalf("status = %q, want warning", got)
	}
}
