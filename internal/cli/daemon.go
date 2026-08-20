package cli

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"unicode"

	"github.com/alereyleyva/codock/internal/app"
	"github.com/alereyleyva/codock/internal/logging"
	darwinplatform "github.com/alereyleyva/codock/internal/platform/darwin"
)

type daemonRunner func(context.Context, app.DaemonOptions) error

type daemonService interface {
	Install(context.Context) (darwinplatform.ServiceMode, error)
}

type daemonDependencies struct {
	runDaemon        daemonRunner
	goos             string
	userHomeDir      func() (string, error)
	uid              func() int
	executablePath   func() (string, error)
	newDarwinService func(darwinplatform.ServiceOptions) (daemonService, error)
}

func productionDaemonDependencies() daemonDependencies {
	return daemonDependencies{
		runDaemon:      app.RunDaemon,
		goos:           runtime.GOOS,
		userHomeDir:    os.UserHomeDir,
		uid:            os.Getuid,
		executablePath: os.Executable,
		newDarwinService: func(options darwinplatform.ServiceOptions) (daemonService, error) {
			return darwinplatform.NewService(options)
		},
	}
}

func run(ctx context.Context, args []string, stdout, stderr io.Writer, dependencies daemonDependencies) int {
	if len(args) != 2 || args[0] != "daemon" || (args[1] != "run" && args[1] != "install") {
		_, _ = fmt.Fprintln(stderr, "Usage: codock daemon <install|run>")
		return 2
	}
	if args[1] == "install" {
		if err := installDaemon(ctx, dependencies); err != nil {
			_, _ = fmt.Fprintf(stderr, "codock daemon install failed: %s\n", logging.Redact(err.Error()))
			return 1
		}
		_, _ = fmt.Fprintln(stdout, "Codock daemon installed and started with launchd.")
		return 0
	}
	if dependencies.runDaemon == nil {
		_, _ = fmt.Fprintln(stderr, "codock daemon run is unavailable")
		return 1
	}
	if err := dependencies.runDaemon(ctx, app.DaemonOptions{}); err != nil {
		_, _ = fmt.Fprintf(stderr, "codock daemon could not start: %s\n", logging.Redact(err.Error()))
		_, _ = fmt.Fprintln(stderr, "Check private path permissions and whether another daemon is already running, then retry.")
		return 1
	}
	return 0
}

func installDaemon(ctx context.Context, dependencies daemonDependencies) error {
	if dependencies.goos != "darwin" {
		return fmt.Errorf("codock daemon install is unsupported on %s; macOS is required", dependencies.goos)
	}
	if dependencies.uid == nil || dependencies.userHomeDir == nil || dependencies.executablePath == nil || dependencies.newDarwinService == nil {
		return errors.New("daemon installation dependencies are unavailable")
	}
	uid := dependencies.uid()
	if uid == 0 {
		return errors.New("codock daemon install must not be run as root")
	}
	homeDir, err := dependencies.userHomeDir()
	if err != nil {
		return fmt.Errorf("resolve current user home directory: %w", err)
	}
	executablePath, err := dependencies.executablePath()
	if err != nil {
		return fmt.Errorf("resolve current executable: %w", err)
	}
	if !filepath.IsAbs(executablePath) || filepath.Clean(executablePath) != executablePath || strings.IndexFunc(executablePath, unicode.IsControl) >= 0 {
		return errors.New("current executable must be a clean absolute path without control characters")
	}
	service, err := dependencies.newDarwinService(darwinplatform.ServiceOptions{
		HomeDir:        homeDir,
		UID:            uid,
		ExecutablePath: executablePath,
	})
	if err != nil {
		return fmt.Errorf("configure current user's LaunchAgent: %w", err)
	}
	mode, err := service.Install(ctx)
	if err != nil {
		return err
	}
	if mode != darwinplatform.LaunchAgentMode {
		return errors.New("current user's GUI launchd domain is unavailable; log in to a macOS GUI session and retry")
	}
	return nil
}
