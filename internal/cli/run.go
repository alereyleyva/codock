package cli

import (
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"time"

	"github.com/alereyleyva/codock/internal/app"
	"github.com/alereyleyva/codock/internal/daemon"
	"github.com/alereyleyva/codock/internal/domain"
	"github.com/alereyleyva/codock/internal/manifest"
	"github.com/alereyleyva/codock/internal/platform"
	"github.com/alereyleyva/codock/internal/reconcile"
	"github.com/alereyleyva/codock/internal/state"
)

type DaemonClient interface {
	upClient
	ListEnvironments(context.Context, string, string) (daemon.EnvironmentListResponse, error)
	Endpoint(context.Context, string, string) (daemon.EndpointResponse, error)
}

type daemonClient interface {
	DaemonClient
	Close()
}

type completedUninstallStore interface {
	MaintenanceState(context.Context) (state.InstallationMaintenance, error)
	Operation(context.Context, domain.ID) (domain.Operation, error)
	MaintenanceResult(context.Context, domain.ID, any) error
	Close() error
}

const setupDaemonDialAttempts = 150

type runDependencies struct {
	dial            func(context.Context, daemon.ClientOptions) (daemonClient, error)
	paths           func() (platform.Paths, error)
	goos            string
	uid             func() int
	userHomeDir     func() (string, error)
	lookupEnv       func(string) (string, bool)
	lstat           func(string) (os.FileInfo, error)
	openState       func(context.Context, string) (completedUninstallStore, error)
	installDaemon   func(context.Context) error
	waitDaemonRetry func(context.Context) error
}

func Run(ctx context.Context, args []string, stdout, stderr io.Writer) int {
	return runCLI(ctx, args, stdout, stderr, productionRunDependencies())
}

func productionRunDependencies() runDependencies {
	return runDependencies{
		dial: func(ctx context.Context, options daemon.ClientOptions) (daemonClient, error) {
			return daemon.Dial(ctx, options)
		},
		paths:       platform.Current,
		goos:        runtime.GOOS,
		uid:         os.Getuid,
		userHomeDir: os.UserHomeDir,
		lookupEnv:   os.LookupEnv,
		lstat:       os.Lstat,
		openState: func(ctx context.Context, path string) (completedUninstallStore, error) {
			return state.OpenReadOnly(ctx, path)
		},
		installDaemon: func(ctx context.Context) error {
			return installDaemon(ctx, productionDaemonDependencies())
		},
		waitDaemonRetry: func(ctx context.Context) error {
			timer := time.NewTimer(100 * time.Millisecond)
			defer timer.Stop()
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-timer.C:
				return nil
			}
		},
	}
}

func runCLI(ctx context.Context, args []string, stdout, stderr io.Writer, dependencies runDependencies) int {
	if len(args) > 0 && args[0] == "setup" && !invalidClientCommand(args) && os.Geteuid() == 0 {
		_, _ = io.WriteString(stderr, "Do not run codock setup as root. Codock elevates only the fixed host-helper enrollment command.\n")
		return 1
	}
	if len(args) > 0 && (args[0] == "setup" || args[0] == "uninstall" || args[0] == "up" || args[0] == "down" || args[0] == "ps" || args[0] == "endpoint" || args[0] == "doctor") {
		if invalidClientCommand(args) {
			switch args[0] {
			case "setup":
				return runSetup(ctx, args[1:], stdout, stderr, setupDependencies{})
			case "uninstall":
				return runUninstall(ctx, args[1:], stdout, stderr, uninstallDependencies{})
			case "up":
				return runUp(ctx, args[1:], stdout, stderr, upDependencies{})
			case "down":
				return runDown(ctx, args[1:], stdout, stderr, downDependencies{})
			case "ps":
				return runPS(ctx, args[1:], stdout, stderr, nil)
			case "endpoint":
				return runEndpoint(ctx, args[1:], stdout, stderr, nil)
			case "doctor":
				return runDoctor(ctx, args[1:], stdout, stderr, nil)
			}
		}
		client, err := dependencies.dial(ctx, daemon.ClientOptions{BuildInfo: app.CurrentBuildInfo()})
		if err != nil && args[0] == "setup" {
			client, err = installAndDialSetupDaemon(ctx, dependencies)
		}
		if err != nil {
			if args[0] == "uninstall" {
				command, parseErr := ParseUninstallCommand(args[1:])
				if parseErr == nil && renderCompletedUninstall(ctx, stdout, command, dependencies) {
					return 0
				}
			}
			return renderCommandError(stderr, err)
		}
		defer client.Close()
		return RunWithClient(ctx, args, stdout, stderr, client)
	}
	return run(ctx, args, stdout, stderr, productionDaemonDependencies())
}

func installAndDialSetupDaemon(ctx context.Context, dependencies runDependencies) (daemonClient, error) {
	if dependencies.installDaemon == nil || dependencies.waitDaemonRetry == nil {
		return nil, errors.New("setup daemon bootstrap is unavailable")
	}
	if err := dependencies.installDaemon(ctx); err != nil {
		return nil, err
	}
	var lastErr error
	for attempt := 0; attempt < setupDaemonDialAttempts; attempt++ {
		client, err := dependencies.dial(ctx, daemon.ClientOptions{BuildInfo: app.CurrentBuildInfo()})
		if err == nil {
			return client, nil
		}
		lastErr = err
		if attempt == setupDaemonDialAttempts-1 {
			break
		}
		if err := dependencies.waitDaemonRetry(ctx); err != nil {
			return nil, err
		}
	}
	return nil, lastErr
}

func renderCompletedUninstall(ctx context.Context, stdout io.Writer, command UninstallCommand, dependencies runDependencies) bool {
	if dependencies.paths == nil || dependencies.uid == nil || dependencies.userHomeDir == nil || dependencies.lstat == nil || dependencies.openState == nil {
		return false
	}
	paths, err := dependencies.paths()
	if err != nil || !ownedPrivateDirectory(paths.StateDir, dependencies.uid(), dependencies.lstat) {
		return false
	}
	databasePath := filepath.Join(paths.StateDir, app.StateDatabaseFile)
	if !ownedPrivateFile(databasePath, dependencies.uid(), dependencies.lstat) {
		return false
	}
	if !pathAbsent(paths.DaemonSocket, dependencies.lstat) {
		return false
	}
	homeDir, err := dependencies.userHomeDir()
	if err != nil {
		return false
	}
	servicePath, err := userServiceDefinitionPath(dependencies.goos, homeDir, dependencies.lookupEnv)
	if err != nil || !pathAbsent(servicePath, dependencies.lstat) {
		return false
	}
	store, err := dependencies.openState(ctx, databasePath)
	if err != nil {
		return false
	}
	result, valid := completedUninstallResult(ctx, store)
	if err := store.Close(); err != nil {
		return false
	}
	if !valid {
		return false
	}
	response := daemon.UninstallResponse(result)
	if command.JSON {
		return jsonEncode(stdout, response) == nil
	}
	renderUninstallHuman(stdout, response)
	return true
}

func completedUninstallResult(ctx context.Context, store completedUninstallStore) (reconcile.UninstallResult, bool) {
	maintenance, err := store.MaintenanceState(ctx)
	if err != nil || maintenance.UninstallOperationID == "" {
		return reconcile.UninstallResult{}, false
	}
	operation, err := store.Operation(ctx, maintenance.UninstallOperationID)
	if err != nil || operation.Action != domain.OperationActionUninstall || operation.Status != domain.OperationStatusSucceeded {
		return reconcile.UninstallResult{}, false
	}
	var result reconcile.UninstallResult
	if err := store.MaintenanceResult(ctx, operation.ID, &result); err != nil || result.Status != reconcile.UninstallStatusRemoved || len(result.ResidualActions) != 0 {
		return reconcile.UninstallResult{}, false
	}
	return result, true
}

func ownedPrivateDirectory(path string, uid int, lstat func(string) (os.FileInfo, error)) bool {
	if !filepath.IsAbs(path) || filepath.Clean(path) != path {
		return false
	}
	info, err := lstat(path)
	return err == nil && info.IsDir() && info.Mode()&os.ModeSymlink == 0 && info.Mode().Perm() == platform.PrivateDirMode && ownedBy(info, uid)
}

func ownedPrivateFile(path string, uid int, lstat func(string) (os.FileInfo, error)) bool {
	info, err := lstat(path)
	return err == nil && info.Mode().IsRegular() && info.Mode()&os.ModeSymlink == 0 && info.Mode().Perm() == platform.PrivateFileMode && ownedBy(info, uid)
}

func ownedBy(info os.FileInfo, uid int) bool {
	metadata, ok := info.Sys().(*syscall.Stat_t)
	return ok && int(metadata.Uid) == uid
}

func pathAbsent(path string, lstat func(string) (os.FileInfo, error)) bool {
	if path == "" {
		return false
	}
	_, err := lstat(path)
	return errors.Is(err, os.ErrNotExist)
}

func userServiceDefinitionPath(goos, homeDir string, lookupEnv func(string) (string, bool)) (string, error) {
	if !filepath.IsAbs(homeDir) || filepath.Clean(homeDir) != homeDir {
		return "", errors.New("home directory must be a clean absolute path")
	}
	switch goos {
	case "darwin":
		return filepath.Join(homeDir, "Library", "LaunchAgents", "com.codock.daemon.plist"), nil
	case "linux":
		configHome := filepath.Join(homeDir, ".config")
		if lookupEnv != nil {
			if value, ok := lookupEnv("XDG_CONFIG_HOME"); ok {
				if strings.IndexByte(value, 0) >= 0 {
					return "", errors.New("XDG_CONFIG_HOME contains a NUL byte")
				}
				if filepath.IsAbs(value) {
					configHome = filepath.Clean(value)
				}
			}
		}
		return filepath.Join(configHome, "systemd", "user", "codock.service"), nil
	default:
		return "", errors.New("unsupported platform")
	}
}

func invalidClientCommand(args []string) bool {
	switch args[0] {
	case "setup":
		_, err := ParseSetupCommand(args[1:])
		return err != nil
	case "uninstall":
		_, err := ParseUninstallCommand(args[1:])
		return err != nil
	case "up":
		_, err := ParseUpCommand(args[1:])
		return err != nil
	case "down":
		_, err := ParseDownCommand(args[1:])
		return err != nil
	case "ps":
		_, err := ParsePSCommand(args[1:])
		return err != nil
	case "endpoint":
		_, err := ParseEndpointCommand(args[1:])
		return err != nil
	case "doctor":
		_, err := ParseDoctorCommand(args[1:])
		return err != nil
	default:
		return false
	}
}

func RunWithClient(ctx context.Context, args []string, stdout, stderr io.Writer, client DaemonClient) int {
	if len(args) == 0 || client == nil {
		_, _ = io.WriteString(stderr, "Usage: codock <setup|uninstall|up|down|ps|endpoint|doctor|daemon>\n")
		return 2
	}
	switch args[0] {
	case "setup":
		setup, ok := client.(setupClient)
		if !ok {
			return runSetup(ctx, args[1:], stdout, stderr, setupDependencies{})
		}
		return runSetup(ctx, args[1:], stdout, stderr, setupDependencies{client: setup, requestID: newRequestID, elevate: authorizeSetupChange})
	case "uninstall":
		uninstall, ok := client.(uninstallClient)
		if !ok {
			return runUninstall(ctx, args[1:], stdout, stderr, uninstallDependencies{})
		}
		dependencies := uninstallDependencies{client: uninstall, requestID: newRequestID}
		if finalization, ok := client.(uninstallFinalizationClient); ok {
			dependencies.finalize = func(ctx context.Context) error { return finalizeProductionUninstall(ctx, finalization) }
		}
		return runUninstall(ctx, args[1:], stdout, stderr, dependencies)
	case "up":
		return runUp(ctx, args[1:], stdout, stderr, upDependencies{
			discover:         manifest.Discover,
			client:           client,
			requestID:        newRequestID,
			workingDirectory: func() (string, error) { return os.Getwd() },
		})
	case "down":
		down, ok := client.(downClient)
		if !ok {
			return runDown(ctx, args[1:], stdout, stderr, downDependencies{})
		}
		return runDown(ctx, args[1:], stdout, stderr, downDependencies{
			discover: manifest.Discover, client: down, requestID: newRequestID,
			workingDirectory: func() (string, error) { return os.Getwd() },
		})
	case "ps":
		return runPS(ctx, args[1:], stdout, stderr, client)
	case "endpoint":
		return runEndpoint(ctx, args[1:], stdout, stderr, client)
	case "doctor":
		doctor, ok := client.(doctorClient)
		if !ok {
			return runDoctor(ctx, args[1:], stdout, stderr, nil)
		}
		return runDoctor(ctx, args[1:], stdout, stderr, doctor)
	default:
		_, _ = io.WriteString(stderr, "Usage: codock <setup|uninstall|up|down|ps|endpoint|doctor|daemon>\n")
		return 2
	}
}
