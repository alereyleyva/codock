package cli

import (
	"bytes"
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/alereyleyva/codock/internal/app"
	darwinplatform "github.com/alereyleyva/codock/internal/platform/darwin"
	linuxplatform "github.com/alereyleyva/codock/internal/platform/linux"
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
	service := &darwinDaemonServiceStub{mode: darwinplatform.LaunchAgentMode}
	var options darwinplatform.ServiceOptions
	var stdout, stderr bytes.Buffer
	code := run(ctx, []string{"daemon", "install"}, &stdout, &stderr, daemonDependencies{
		goos:        "darwin",
		userHomeDir: func() (string, error) { return "/Users/alice", nil },
		uid:         func() int { return 501 },
		executablePath: func() (string, error) {
			return "/Users/alice/Library/Application Support/Codock Source/bin/codock", nil
		},
		newDarwinService: func(got darwinplatform.ServiceOptions) (darwinDaemonService, error) {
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

func TestRunInstallsCurrentExecutableAsLinuxSystemdUserService(t *testing.T) {
	ctx := context.Background()
	service := &linuxDaemonServiceStub{mode: linuxplatform.SystemdUserMode}
	lookupEnv := func(name string) (string, bool) {
		if name == "XDG_CONFIG_HOME" {
			return "/home/alice/.config-source", true
		}
		return "", false
	}
	var options linuxplatform.ServiceOptions
	var stdout, stderr bytes.Buffer
	code := run(ctx, []string{"daemon", "install"}, &stdout, &stderr, daemonDependencies{
		goos:           "linux",
		userHomeDir:    func() (string, error) { return "/home/alice", nil },
		uid:            func() int { return 1000 },
		executablePath: func() (string, error) { return "/home/alice/.local/lib/codock-source/codock", nil },
		lookupEnv:      lookupEnv,
		newLinuxService: func(got linuxplatform.ServiceOptions) (linuxDaemonService, error) {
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
	if options.HomeDir != "/home/alice" || options.ExecutablePath != "/home/alice/.local/lib/codock-source/codock" {
		t.Fatalf("service options = %#v", options)
	}
	if value, ok := options.LookupEnv("XDG_CONFIG_HOME"); !ok || value != "/home/alice/.config-source" {
		t.Fatalf("service LookupEnv(XDG_CONFIG_HOME) = %q, %t", value, ok)
	}
	if stdout.String() != "Codock daemon installed and started with systemd.\n" {
		t.Fatalf("stdout = %q", stdout.String())
	}
}

func TestRunDaemonInstallRejectsUnsupportedPlatformWithoutSideEffects(t *testing.T) {
	called := false
	var stderr bytes.Buffer
	code := run(context.Background(), []string{"daemon", "install"}, &bytes.Buffer{}, &stderr, daemonDependencies{
		goos: "windows",
		userHomeDir: func() (string, error) {
			called = true
			return `C:\Users\alice`, nil
		},
	})
	if code != 1 || called {
		t.Fatalf("exit code = %d, dependency called = %t", code, called)
	}
	if !strings.Contains(stderr.String(), "unsupported on windows") || !strings.Contains(stderr.String(), "macOS and Linux") {
		t.Fatalf("stderr = %q", stderr.String())
	}
}

func TestRunDaemonInstallRejectsRootAndUnsafeExecutable(t *testing.T) {
	tests := []struct {
		name       string
		goos       string
		uid        int
		executable string
		want       string
	}{
		{name: "Darwin root", goos: "darwin", uid: 0, executable: "/usr/local/bin/codock", want: "must not be run as root"},
		{name: "Linux root", goos: "linux", uid: 0, executable: "/usr/local/bin/codock", want: "must not be run as root"},
		{name: "Darwin relative executable", goos: "darwin", uid: 501, executable: "bin/codock", want: "clean absolute path"},
		{name: "Linux relative executable", goos: "linux", uid: 1000, executable: "bin/codock", want: "clean absolute path"},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			serviceCreated := false
			var stderr bytes.Buffer
			code := run(context.Background(), []string{"daemon", "install"}, &bytes.Buffer{}, &stderr, daemonDependencies{
				goos:           test.goos,
				userHomeDir:    func() (string, error) { return "/home/alice", nil },
				uid:            func() int { return test.uid },
				executablePath: func() (string, error) { return test.executable, nil },
				newDarwinService: func(darwinplatform.ServiceOptions) (darwinDaemonService, error) {
					serviceCreated = true
					return &darwinDaemonServiceStub{}, nil
				},
				newLinuxService: func(linuxplatform.ServiceOptions) (linuxDaemonService, error) {
					serviceCreated = true
					return &linuxDaemonServiceStub{}, nil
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
		newDarwinService: func(darwinplatform.ServiceOptions) (darwinDaemonService, error) {
			return &darwinDaemonServiceStub{mode: darwinplatform.ForegroundMode}, nil
		},
	})
	if code != 1 || !strings.Contains(stderr.String(), "GUI launchd domain is unavailable") {
		t.Fatalf("exit = %d, stderr = %q", code, stderr.String())
	}
}

func TestRunDaemonInstallReportsUnavailableSystemdUserManager(t *testing.T) {
	var stderr bytes.Buffer
	code := run(context.Background(), []string{"daemon", "install"}, &bytes.Buffer{}, &stderr, daemonDependencies{
		goos:           "linux",
		userHomeDir:    func() (string, error) { return "/home/alice", nil },
		uid:            func() int { return 1000 },
		executablePath: func() (string, error) { return "/home/alice/.local/lib/codock-source/codock", nil },
		lookupEnv:      func(string) (string, bool) { return "", false },
		newLinuxService: func(linuxplatform.ServiceOptions) (linuxDaemonService, error) {
			return &linuxDaemonServiceStub{mode: linuxplatform.ForegroundMode}, nil
		},
	})
	if code != 1 || !strings.Contains(stderr.String(), "systemd user manager is unavailable") || !strings.Contains(stderr.String(), "systemctl --user") {
		t.Fatalf("exit = %d, stderr = %q", code, stderr.String())
	}
}

type darwinDaemonServiceStub struct {
	mode           darwinplatform.ServiceMode
	installContext context.Context
}

func (service *darwinDaemonServiceStub) Install(ctx context.Context) (darwinplatform.ServiceMode, error) {
	service.installContext = ctx
	return service.mode, nil
}

type linuxDaemonServiceStub struct {
	mode           linuxplatform.ServiceMode
	installContext context.Context
}

func (service *linuxDaemonServiceStub) Install(ctx context.Context) (linuxplatform.ServiceMode, error) {
	service.installContext = ctx
	return service.mode, nil
}
