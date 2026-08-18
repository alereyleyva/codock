package cli

import (
	"bytes"
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/alereyleyva/codock/internal/app"
)

func TestRunRejectsInvalidDaemonArguments(t *testing.T) {
	tests := [][]string{
		nil,
		{"daemon"},
		{"daemon", "start"},
		{"daemon", "run", "--detach"},
		{"unknown"},
	}
	for _, args := range tests {
		t.Run(strings.Join(args, " "), func(t *testing.T) {
			var stderr bytes.Buffer
			called := false
			code := run(context.Background(), args, &stderr, func(context.Context, app.DaemonOptions) error {
				called = true
				return nil
			})
			if code != 2 {
				t.Fatalf("exit code = %d, want 2", code)
			}
			if called {
				t.Fatal("daemon runner called for invalid arguments")
			}
			if !strings.Contains(stderr.String(), "Usage: codock daemon run") {
				t.Fatalf("stderr = %q, want daemon usage", stderr.String())
			}
		})
	}
}

func TestRunStartsForegroundDaemon(t *testing.T) {
	ctx := context.Background()
	called := false
	code := run(ctx, []string{"daemon", "run"}, &bytes.Buffer{}, func(got context.Context, options app.DaemonOptions) error {
		called = true
		if got != ctx {
			t.Fatal("daemon runner did not receive command context")
		}
		return nil
	})
	if code != 0 || !called {
		t.Fatalf("exit code = %d, runner called = %t", code, called)
	}
}

func TestRunReportsActionableDaemonStartupFailure(t *testing.T) {
	var stderr bytes.Buffer
	code := run(context.Background(), []string{"daemon", "run"}, &stderr, func(context.Context, app.DaemonOptions) error {
		return errors.New("open state database: permission denied; password=hunter2")
	})
	if code != 1 {
		t.Fatalf("exit code = %d, want 1", code)
	}
	output := stderr.String()
	if !strings.Contains(output, "open state database: permission denied") {
		t.Fatalf("stderr = %q, want startup cause", output)
	}
	if !strings.Contains(output, "Check private path permissions") {
		t.Fatalf("stderr = %q, want remediation", output)
	}
	if strings.Contains(output, "hunter2") {
		t.Fatalf("stderr exposed credential: %q", output)
	}
}
