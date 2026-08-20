package cli

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"syscall"
	"time"

	"github.com/alereyleyva/codock/internal/app"
	"github.com/alereyleyva/codock/internal/daemon"
	"github.com/alereyleyva/codock/internal/domain"
	"github.com/alereyleyva/codock/internal/hosthelper"
	"github.com/alereyleyva/codock/internal/platform"
	platformdarwin "github.com/alereyleyva/codock/internal/platform/darwin"
	platformlinux "github.com/alereyleyva/codock/internal/platform/linux"
	"github.com/alereyleyva/codock/internal/reconcile"
)

type uninstallClient interface {
	SubmitUninstall(context.Context, daemon.UninstallRequest) (daemon.OperationAcceptedResponse, error)
	Operation(context.Context, string) (daemon.OperationResponse, error)
}

type uninstallFinalizationClient interface {
	FinalizeUninstall(context.Context) error
}

type userServiceUninstaller interface {
	Remove(context.Context) error
}

type postResultUninstallFinalizer struct {
	removeService func(context.Context) error
	shutdown      func(context.Context) error
	wait          func(context.Context) error
	cleanup       func() error
}

type uninstallDependencies struct {
	client    uninstallClient
	requestID func() string
	wait      func(context.Context) error
	finalize  func(context.Context) error
}

func runUninstall(ctx context.Context, args []string, stdout, stderr io.Writer, dependencies uninstallDependencies) int {
	command, err := ParseUninstallCommand(args)
	if err != nil {
		_, _ = fmt.Fprintln(stderr, "Usage: codock uninstall [--json]")
		return 2
	}
	if dependencies.client == nil || dependencies.requestID == nil {
		_, _ = fmt.Fprintln(stderr, "codock uninstall is unavailable because its runtime dependencies are not configured.")
		return 1
	}
	accepted, err := dependencies.client.SubmitUninstall(ctx, daemon.UninstallRequest{RequestID: dependencies.requestID()})
	if err != nil {
		return renderCommandError(stderr, err)
	}
	lastPhase := ""
	for {
		operation, err := dependencies.client.Operation(ctx, accepted.OperationID)
		if err != nil {
			return renderCommandError(stderr, err)
		}
		if operation.Status == domain.OperationStatusSucceeded || operation.Status == domain.OperationStatusFailed {
			if operation.Result == nil || operation.Result.Uninstall == nil {
				if operation.Problem != nil {
					return renderCommandError(stderr, operation.Problem)
				}
				_, _ = fmt.Fprintln(stderr, "Codock uninstall returned no uninstall result.")
				return 1
			}
			result := *operation.Result.Uninstall
			if command.JSON {
				if err := jsonEncode(stdout, result); err != nil {
					_, _ = fmt.Fprintln(stderr, "Codock could not encode the uninstall result.")
					return 1
				}
			} else {
				renderUninstallHuman(stdout, result)
			}
			if operation.Status == domain.OperationStatusSucceeded && result.Status == reconcile.UninstallStatusRemoved {
				if dependencies.finalize != nil {
					if err := dependencies.finalize(ctx); err != nil {
						_, _ = fmt.Fprintf(stderr, "Codock removed its managed resources but could not finish local cleanup: %s\n", err)
						return 1
					}
				}
				return 0
			}
			return 1
		}
		if operation.Phase != "" && operation.Phase != lastPhase {
			_, _ = fmt.Fprintf(stderr, "codock uninstall: %s\n", operation.Phase)
			lastPhase = operation.Phase
		}
		if dependencies.wait != nil {
			if err := dependencies.wait(ctx); err != nil {
				return 1
			}
			continue
		}
		timer := time.NewTimer(100 * time.Millisecond)
		select {
		case <-ctx.Done():
			timer.Stop()
			return 1
		case <-timer.C:
		}
	}
}

func renderUninstallHuman(writer io.Writer, result daemon.UninstallResponse) {
	if len(result.ResidualActions) == 0 {
		_, _ = fmt.Fprintln(writer, "Codock was removed.")
	} else if len(result.ResidualActions) == 1 {
		_, _ = fmt.Fprintln(writer, "Codock was removed with one manual action required.")
	} else {
		_, _ = fmt.Fprintf(writer, "Codock was removed with %d manual actions required.\n", len(result.ResidualActions))
	}
	for _, residual := range result.ResidualActions {
		_, _ = fmt.Fprintln(writer)
		_, _ = fmt.Fprintf(writer, "%s %s\n", residual.Resource, residual.Message)
		_, _ = fmt.Fprintln(writer, residual.Remediation)
	}
	for _, preserved := range result.PreservedProjectData {
		_, _ = fmt.Fprintf(writer, "%s was preserved.\n", preserved)
	}
}

func jsonEncode(writer io.Writer, value any) error {
	return json.NewEncoder(writer).Encode(value)
}

func finalizeProductionUninstall(ctx context.Context, client uninstallFinalizationClient) error {
	if client == nil {
		return errors.New("daemon uninstall finalization is unavailable")
	}
	paths, err := platform.Current()
	if err != nil {
		return err
	}
	homeDir, err := os.UserHomeDir()
	if err != nil {
		return err
	}
	executablePath, err := uninstallExecutablePath(app.CurrentInstallMode(), runtime.GOOS, os.Executable)
	if err != nil {
		return err
	}
	service, err := uninstallUserService(runtime.GOOS, homeDir, executablePath)
	if err != nil {
		return err
	}
	return (postResultUninstallFinalizer{
		removeService: service.Remove,
		shutdown:      client.FinalizeUninstall,
		wait:          func(ctx context.Context) error { return waitForDaemonExit(ctx, paths.DaemonSocket) },
		cleanup:       func() error { return removePrivateRuntime(paths.RuntimeDir) },
	}).Finalize(ctx)
}

func (finalizer postResultUninstallFinalizer) Finalize(ctx context.Context) error {
	if finalizer.removeService == nil || finalizer.shutdown == nil || finalizer.wait == nil || finalizer.cleanup == nil {
		return errors.New("post-result uninstall finalizer is incomplete")
	}
	shutdownErr := finalizer.shutdown(ctx)
	if err := finalizer.wait(ctx); err != nil {
		return errors.Join(shutdownErr, err)
	}
	if err := finalizer.removeService(ctx); err != nil {
		return errors.Join(shutdownErr, err)
	}
	if shutdownErr != nil {
		return shutdownErr
	}
	return finalizer.cleanup()
}

func uninstallExecutablePath(mode hosthelper.InstallMode, goos string, current func() (string, error)) (string, error) {
	if mode == hosthelper.InstallModeSourceDevelopment {
		return current()
	}
	if mode != hosthelper.InstallModeRelease {
		return "", errors.New("Codock install mode is invalid")
	}
	switch goos {
	case "darwin":
		return "/Applications/Codock.app/Contents/MacOS/codock", nil
	case "linux":
		return "/usr/bin/codock", nil
	default:
		return "", fmt.Errorf("unsupported platform %q", goos)
	}
}

func uninstallUserService(goos, homeDir, executablePath string) (userServiceUninstaller, error) {
	switch goos {
	case "darwin":
		return platformdarwin.NewService(platformdarwin.ServiceOptions{HomeDir: homeDir, UID: os.Getuid(), ExecutablePath: executablePath})
	case "linux":
		return platformlinux.NewService(platformlinux.ServiceOptions{HomeDir: homeDir, ExecutablePath: executablePath, LookupEnv: os.LookupEnv})
	default:
		return nil, fmt.Errorf("unsupported platform %q", goos)
	}
}

func waitForDaemonExit(ctx context.Context, socketPath string) error {
	for {
		if _, err := os.Lstat(socketPath); errors.Is(err, os.ErrNotExist) {
			return nil
		} else if err != nil {
			return err
		}
		timer := time.NewTimer(20 * time.Millisecond)
		select {
		case <-ctx.Done():
			timer.Stop()
			return ctx.Err()
		case <-timer.C:
		}
	}
}

func removePrivateRuntime(path string) error {
	info, err := os.Lstat(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	metadata, ok := info.Sys().(*syscall.Stat_t)
	if !info.IsDir() || info.Mode()&os.ModeSymlink != 0 || info.Mode().Perm() != platform.PrivateDirMode || !ok || int(metadata.Uid) != os.Getuid() {
		return errors.New("private runtime root is not an owned 0700 directory")
	}
	if filepath.Clean(path) != path || !filepath.IsAbs(path) {
		return errors.New("private runtime root must be clean and absolute")
	}
	return os.RemoveAll(path)
}
