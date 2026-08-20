package cli

import (
	"bytes"
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/alereyleyva/codock/internal/app"
	darwinplatform "github.com/alereyleyva/codock/internal/platform/darwin"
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
			code := run(context.Background(), args, &bytes.Buffer{}, &stderr, daemonDependencies{
				runDaemon: func(context.Context, app.DaemonOptions) error {
					called = true
					return nil
				},
			})
			if code != 2 {
				t.Fatalf("exit code = %d, want 2", code)
			}
			if called {
				t.Fatal("daemon runner called for invalid arguments")
			}
			if !strings.Contains(stderr.String(), "Usage: codock daemon <install|run>") {
				t.Fatalf("stderr = %q, want daemon usage", stderr.String())
			}
		})
	}
}

func TestRunStartsForegroundDaemon(t *testing.T) {
	ctx := context.Background()
	called := false
	code := run(ctx, []string{"daemon", "run"}, &bytes.Buffer{}, &bytes.Buffer{}, daemonDependencies{
		runDaemon: func(got context.Context, options app.DaemonOptions) error {
			called = true
			if got != ctx {
				t.Fatal("daemon runner did not receive command context")
			}
			return nil
		},
	})
	if code != 0 || !called {
		t.Fatalf("exit code = %d, runner called = %t", code, called)
	}
}

func TestRunReportsActionableDaemonStartupFailure(t *testing.T) {
	var stderr bytes.Buffer
	code := run(context.Background(), []string{"daemon", "run"}, &bytes.Buffer{}, &stderr, daemonDependencies{
		runDaemon: func(context.Context, app.DaemonOptions) error {
			return errors.New("open state database: permission denied; password=hunter2")
		},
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

func TestRunInstallsCurrentExecutableAsDarwinLaunchAgent(t *testing.T) {
	ctx := context.Background()
	service := &daemonServiceStub{mode: darwinplatform.LaunchAgentMode}
	var options darwinplatform.ServiceOptions
	var stdout, stderr bytes.Buffer
	code := run(ctx, []string{"daemon", "install"}, &stdout, &stderr, daemonDependencies{
		goos:        "darwin",
		userHomeDir: func() (string, error) { return "/Users/alice", nil },
		uid:         func() int { return 501 },
		executablePath: func() (string, error) {
			return "/Users/alice/Library/Application Support/Codock Source/bin/codock", nil
		},
		newDarwinService: func(got darwinplatform.ServiceOptions) (daemonService, error) {
			options = got
			return service, nil
		},
	})
	if code != 0 {
		t.Fatalf("exit code = %d, stderr = %q", code, stderr.String())
	}
	if service.installContext != ctx {
		t.Fatal("service did not receive command context")
	}
	if options.HomeDir != "/Users/alice" || options.UID != 501 || options.ExecutablePath != "/Users/alice/Library/Application Support/Codock Source/bin/codock" {
		t.Fatalf("service options = %#v", options)
	}
	if stdout.String() != "Codock daemon installed and started with launchd.\n" {
		t.Fatalf("stdout = %q", stdout.String())
	}
}

func TestRunDaemonInstallRejectsUnsupportedPlatformWithoutSideEffects(t *testing.T) {
	called := false
	var stderr bytes.Buffer
	code := run(context.Background(), []string{"daemon", "install"}, &bytes.Buffer{}, &stderr, daemonDependencies{
		goos: "linux",
		userHomeDir: func() (string, error) {
			called = true
			return "/home/alice", nil
		},
	})
	if code != 1 || called {
		t.Fatalf("exit code = %d, dependency called = %t", code, called)
	}
	if !strings.Contains(stderr.String(), "unsupported on linux") || !strings.Contains(stderr.String(), "macOS") {
		t.Fatalf("stderr = %q", stderr.String())
	}
}

func TestRunDaemonInstallRejectsRootAndUnsafeExecutable(t *testing.T) {
	tests := []struct {
		name       string
		uid        int
		executable string
		want       string
	}{
		{name: "root", uid: 0, executable: "/usr/local/bin/codock", want: "must not be run as root"},
		{name: "relative executable", uid: 501, executable: "bin/codock", want: "clean absolute path"},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			serviceCreated := false
			var stderr bytes.Buffer
			code := run(context.Background(), []string{"daemon", "install"}, &bytes.Buffer{}, &stderr, daemonDependencies{
				goos:           "darwin",
				userHomeDir:    func() (string, error) { return "/Users/alice", nil },
				uid:            func() int { return test.uid },
				executablePath: func() (string, error) { return test.executable, nil },
				newDarwinService: func(darwinplatform.ServiceOptions) (daemonService, error) {
					serviceCreated = true
					return &daemonServiceStub{}, nil
				},
			})
			if code != 1 || serviceCreated || !strings.Contains(stderr.String(), test.want) {
				t.Fatalf("exit = %d, service created = %t, stderr = %q", code, serviceCreated, stderr.String())
			}
		})
	}
}

func TestRunDaemonInstallReportsUnavailableGUIService(t *testing.T) {
	var stderr bytes.Buffer
	code := run(context.Background(), []string{"daemon", "install"}, &bytes.Buffer{}, &stderr, daemonDependencies{
		goos:           "darwin",
		userHomeDir:    func() (string, error) { return "/Users/alice", nil },
		uid:            func() int { return 501 },
		executablePath: func() (string, error) { return "/usr/local/bin/codock", nil },
		newDarwinService: func(darwinplatform.ServiceOptions) (daemonService, error) {
			return &daemonServiceStub{mode: darwinplatform.ForegroundMode}, nil
		},
	})
	if code != 1 || !strings.Contains(stderr.String(), "GUI launchd domain is unavailable") {
		t.Fatalf("exit = %d, stderr = %q", code, stderr.String())
	}
}

type daemonServiceStub struct {
	mode           darwinplatform.ServiceMode
	installContext context.Context
}

func (service *daemonServiceStub) Install(ctx context.Context) (darwinplatform.ServiceMode, error) {
	service.installContext = ctx
	return service.mode, nil
}
