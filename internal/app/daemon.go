package app

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/netip"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/alereyleyva/codock/internal/daemon"
	"github.com/alereyleyva/codock/internal/diagnostics"
	"github.com/alereyleyva/codock/internal/docker"
	"github.com/alereyleyva/codock/internal/domain"
	"github.com/alereyleyva/codock/internal/hosthelper"
	"github.com/alereyleyva/codock/internal/logging"
	"github.com/alereyleyva/codock/internal/platform"
	"github.com/alereyleyva/codock/internal/reconcile"
	"github.com/alereyleyva/codock/internal/state"
)

const (
	StateDatabaseFile  = "codock.db"
	DaemonLockFile     = "codock.lock"
	DaemonLogFile      = "codock.log"
	InstallationIDFile = "installation-id"
)

type DaemonOptions struct {
	Paths           platform.Paths
	BuildInfo       BuildInfo
	InstallationID  string
	AuthorizedUID   int
	LogWriter       io.Writer
	ShutdownTimeout time.Duration
	UpRunner        daemon.UpRunner
	DownRunner      daemon.DownRunner
	HostRuntime     reconcile.HostRuntime
	SetupRunner     daemon.SetupRunner
	UninstallRunner daemon.UninstallRunner
}

func RunDaemon(ctx context.Context, options DaemonOptions) (result error) {
	if ctx == nil {
		return errors.New("daemon context is required")
	}
	paths, err := resolveDaemonPaths(options.Paths)
	if err != nil {
		return err
	}
	shutdownRequested := make(chan struct{})
	var shutdownOnce sync.Once
	if err := daemon.PrepareRuntime(paths); err != nil {
		return fmt.Errorf("prepare daemon runtime: %w", err)
	}

	logWriter, closeLog, err := daemonLogWriter(paths.StateDir, options.LogWriter)
	if err != nil {
		return err
	}
	defer func() { result = errors.Join(result, closeLog()) }()
	logger := logging.New(logWriter, nil)

	processLock, err := daemon.AcquireProcessLock(filepath.Join(paths.RuntimeDir, DaemonLockFile))
	if err != nil {
		return fmt.Errorf("acquire daemon singleton: %w", err)
	}
	defer func() { result = errors.Join(result, processLock.Release()) }()

	if err := daemon.CleanupSocket(paths.DaemonSocket); err != nil {
		return fmt.Errorf("prepare daemon socket: %w", err)
	}
	store, err := state.Open(ctx, filepath.Join(paths.StateDir, StateDatabaseFile))
	if err != nil {
		if contextEnded(ctx, err) {
			return nil
		}
		return fmt.Errorf("open daemon state: %w", err)
	}
	defer func() { result = errors.Join(result, store.Close()) }()

	installationID, err := resolveInstallationID(paths.StateDir, options.InstallationID)
	if err != nil {
		return err
	}
	now := time.Now().UTC()
	if err := store.EnsureInstallation(ctx, domain.Installation{
		ID: domain.ID(installationID), OwnerUID: os.Getuid(), SchemaVersion: 1, Domain: "dev.test",
		LoopbackCIDR: netip.MustParsePrefix("127.80.0.0/16"), CreatedAt: now, UpdatedAt: now,
	}); err != nil {
		return fmt.Errorf("initialize installation state: %w", err)
	}
	authorizedUID := options.AuthorizedUID
	if authorizedUID == 0 && os.Getuid() != 0 {
		authorizedUID = os.Getuid()
	}
	hostRuntime := options.HostRuntime
	productionHostRuntime := false
	installMode := CurrentInstallMode()
	if hostRuntime == nil {
		if err := validateInstallMode(installMode); err != nil {
			return err
		}
		controller, err := reconcile.NewHostRuntimeController(reconcile.HostRuntimeControllerOptions{
			InstallationID: installationID, AuthorizedUID: authorizedUID, InstallMode: installMode,
			GOOS: runtime.GOOS, FilesystemRoot: "/", RuntimeDir: paths.RuntimeDir, State: store,
			ReportTCPError: func(endpointID string, err error) {
				logger.Warn("TCP proxy connection failed", "endpoint_id", endpointID, "error", err)
			},
		})
		if err != nil {
			return fmt.Errorf("initialize host runtime controller: %w", err)
		}
		hostRuntime = controller
		productionHostRuntime = true
	}
	if closer, ok := hostRuntime.(interface{ Close() error }); ok {
		defer func() { result = errors.Join(result, closer.Close()) }()
	}
	if productionHostRuntime {
		if installMode == hosthelper.InstallModeRelease {
			if err := verifyCurrentReleasePackage(ctx, "/"); err != nil {
				logger.WarnContext(ctx, "host runtime activation blocked by package verification", "error", err)
			} else {
				activateProductionHostRuntime(ctx, hostRuntime.(runtimeActivator), logger)
			}
		} else {
			activateProductionHostRuntime(ctx, hostRuntime.(runtimeActivator), logger)
		}
	}
	upRunner := options.UpRunner
	if upRunner == nil {
		upRunner = lazyProductionRunner{store: store, paths: paths, host: hostRuntime}
	}
	downRunner := options.DownRunner
	if downRunner == nil {
		downRunner, _ = upRunner.(daemon.DownRunner)
	}
	operations, err := daemon.NewOperationService(daemon.OperationServiceOptions{
		Context: ctx, InstallationID: domain.ID(installationID), Store: store, Reconciler: upRunner,
		DownReconciler: downRunner, GeneratedRoot: paths.GeneratedDir, DockerEvents: daemonDockerEventSource{},
	})
	if err != nil {
		return fmt.Errorf("initialize environment operations: %w", err)
	}
	setupRunner := options.SetupRunner
	if setupRunner == nil {
		activator, ok := hostRuntime.(runtimeActivator)
		if !ok {
			activator = activeInjectedRuntime{}
		}
		setupRunner, err = newProductionSetupReconciler(productionSetupOptions{
			InstallMode: CurrentInstallMode(), GOOS: runtime.GOOS, FilesystemRoot: "/",
			InstallationID: installationID, AuthorizedUID: authorizedUID, LoopbackCIDR: "127.80.0.0/16",
			Paths: paths, Runtime: activator,
		})
		if err != nil {
			return fmt.Errorf("initialize production setup: %w", err)
		}
	}
	uninstallRunner := options.UninstallRunner
	if uninstallRunner == nil {
		if provider, ok := hostRuntime.(interface {
			UninstallAdapter() reconcile.HostUninstallAdapter
		}); ok {
			uninstallRunner, err = reconcile.NewUninstallReconciler(reconcile.UninstallOptions{
				Runtime: provider.UninstallAdapter(), GeneratedRoot: paths.GeneratedDir, Artifacts: store, ProjectData: store,
			})
			if err != nil {
				return fmt.Errorf("initialize production uninstall: %w", err)
			}
		}
	}
	maintenance, err := daemon.NewMaintenanceService(daemon.MaintenanceServiceOptions{
		Context: ctx, Store: store, Setup: setupRunner, Uninstall: uninstallRunner, Drain: operations.DrainEnvironmentQueues,
		Finalize: func() { shutdownOnce.Do(func() { close(shutdownRequested) }) },
	})
	if err != nil {
		return fmt.Errorf("initialize setup operations: %w", err)
	}
	defer maintenance.Close()
	if err := operations.AttachMaintenance(maintenance); err != nil {
		return fmt.Errorf("attach setup operations: %w", err)
	}
	buildInfo := options.BuildInfo
	if buildInfo.ProtocolMin == 0 {
		buildInfo = CurrentBuildInfo()
	}
	server, err := daemon.NewServer(daemon.ServerOptions{
		SocketPath:     paths.DaemonSocket,
		AuthorizedUID:  authorizedUID,
		BuildInfo:      buildInfo,
		InstallationID: installationID,
		Handler:        daemon.NewEnvironmentHandler(operations, daemonDoctorRunner(paths, hostRuntime, operations)),
		ErrorLog:       slog.NewLogLogger(logger.Handler(), slog.LevelError),
	})
	if err != nil {
		return fmt.Errorf("start daemon protocol server: %w", err)
	}
	defer func() {
		if err := server.Close(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			result = errors.Join(result, fmt.Errorf("close daemon server: %w", err))
		}
	}()

	logger.InfoContext(ctx, "daemon started", "version", buildInfo.Version)
	serveResult := make(chan error, 1)
	go func() { serveResult <- server.Serve() }()

	select {
	case err := <-serveResult:
		if err == nil || errors.Is(err, http.ErrServerClosed) {
			return nil
		}
		return fmt.Errorf("serve daemon protocol: %w", err)
	case <-ctx.Done():
		return shutdownDaemonServer(server, serveResult, options.ShutdownTimeout, logger)
	case <-shutdownRequested:
		return shutdownDaemonServer(server, serveResult, options.ShutdownTimeout, logger)
	}
}

func shutdownDaemonServer(server *daemon.Server, serveResult <-chan error, timeout time.Duration, logger *slog.Logger) error {
	if timeout <= 0 {
		timeout = 5 * time.Second
	}
	shutdownCtx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	shutdownErr := server.Shutdown(shutdownCtx)
	serveErr := <-serveResult
	if errors.Is(serveErr, http.ErrServerClosed) {
		serveErr = nil
	}
	logger.Info("daemon stopped")
	return errors.Join(shutdownErr, serveErr)
}

func daemonDoctorRunner(paths platform.Paths, hostRuntime reconcile.HostRuntime, operations *daemon.OperationService) *diagnostics.Runner {
	boundaries := diagnostics.DefaultBoundaries(paths)
	boundaries.RetainedRoots = operations.DiagnosticRetainedRoots
	boundaries.Endpoints = operations.DiagnosticEndpoints
	boundaries.Resolver = operations.DiagnosticResolver
	if health, available := hostRuntime.(interface{ LoopbackHealth(context.Context) error }); available {
		boundaries.Loopback = health.LoopbackHealth
	}
	if health, available := hostRuntime.(reconcile.HostHealth); available {
		boundaries.Gateway = health.GatewayHealth
		boundaries.TCP = health.TCPHealth
		boundaries.HTTPPort = health.GatewayHealth
	}
	if health, available := hostRuntime.(interface{ HelperHealth(context.Context) error }); available {
		boundaries.Helper = health.HelperHealth
	}
	return diagnostics.NewRunner(diagnostics.SystemChecks(boundaries)...)
}

type activeInjectedRuntime struct{}

func (activeInjectedRuntime) Activate(context.Context) error { return nil }
func (activeInjectedRuntime) IsActive() bool                 { return true }

func activateProductionHostRuntime(ctx context.Context, runtime runtimeActivator, logger *slog.Logger) {
	if err := runtime.Activate(ctx); err != nil {
		logger.WarnContext(ctx, "host runtime activation deferred", "error", err)
	}
}

type daemonDockerEventSource struct{}

func (daemonDockerEventSource) Subscribe(ctx context.Context, labels map[string]string) (<-chan docker.Event, <-chan error) {
	events := make(chan docker.Event)
	errs := make(chan error, 1)
	client, err := docker.NewClient(ctx)
	if err != nil {
		close(events)
		errs <- err
		close(errs)
		return events, errs
	}
	sourceEvents, sourceErrors := client.Subscribe(ctx, labels)
	containers, listErr := client.ListManagedContainers(ctx, labels)
	go func() {
		defer close(events)
		defer close(errs)
		defer client.Close()
		if listErr != nil {
			select {
			case errs <- listErr:
			case <-ctx.Done():
				return
			}
			return
		}
		for _, container := range containers {
			select {
			case events <- docker.Event{ResourceType: "container", Action: "snapshot", ResourceID: container.ID, Labels: container.Labels}:
			case <-ctx.Done():
				return
			}
		}
		for sourceEvents != nil || sourceErrors != nil {
			select {
			case <-ctx.Done():
				return
			case event, ok := <-sourceEvents:
				if !ok {
					sourceEvents = nil
					continue
				}
				select {
				case events <- event:
				case <-ctx.Done():
					return
				}
			case sourceErr, ok := <-sourceErrors:
				if !ok {
					sourceErrors = nil
					continue
				}
				select {
				case errs <- sourceErr:
				case <-ctx.Done():
					return
				}
			}
		}
	}()
	return events, errs
}

type lazyProductionRunner struct {
	store *state.Store
	paths platform.Paths
	host  reconcile.HostRuntime
}

func (runner lazyProductionRunner) Up(ctx context.Context, request reconcile.Request) (reconcile.Result, error) {
	dockerClient, err := docker.NewClient(ctx)
	if err != nil {
		return reconcile.Result{}, err
	}
	defer dockerClient.Close()
	adapter, err := reconcile.NewProductionAdapter(reconcile.ProductionOptions{
		Store: runner.store, Paths: runner.paths, Docker: dockerClient, Host: runner.host,
	})
	if err != nil {
		return reconcile.Result{}, err
	}
	return reconcile.NewUpReconciler(adapter).Up(ctx, request)
}

func (runner lazyProductionRunner) Down(ctx context.Context, request reconcile.Request, options reconcile.DownOptions) (reconcile.DownResult, error) {
	dockerClient, err := docker.NewClient(ctx)
	if err != nil {
		return reconcile.DownResult{}, err
	}
	defer dockerClient.Close()
	adapter, err := reconcile.NewProductionAdapter(reconcile.ProductionOptions{
		Store: runner.store, Paths: runner.paths, Docker: dockerClient, Host: runner.host,
	})
	if err != nil {
		return reconcile.DownResult{}, err
	}
	return reconcile.NewDownReconciler(adapter).Down(ctx, request, options)
}

func resolveDaemonPaths(paths platform.Paths) (platform.Paths, error) {
	if paths != (platform.Paths{}) {
		return paths, nil
	}
	resolved, err := platform.Current()
	if err != nil {
		return platform.Paths{}, fmt.Errorf("resolve daemon paths: %w", err)
	}
	return resolved, nil
}

func daemonLogWriter(stateDir string, writer io.Writer) (io.Writer, func() error, error) {
	if writer != nil {
		return writer, func() error { return nil }, nil
	}
	path := filepath.Join(stateDir, DaemonLogFile)
	file, err := os.OpenFile(path, os.O_CREATE|os.O_APPEND|os.O_WRONLY|syscall.O_NOFOLLOW, platform.PrivateFileMode)
	if err != nil {
		return nil, nil, fmt.Errorf("open daemon log: %w", err)
	}
	info, err := file.Stat()
	if err != nil {
		_ = file.Close()
		return nil, nil, fmt.Errorf("inspect daemon log: %w", err)
	}
	if !info.Mode().IsRegular() {
		_ = file.Close()
		return nil, nil, errors.New("daemon log is not a regular file")
	}
	if err := file.Chmod(platform.PrivateFileMode); err != nil {
		_ = file.Close()
		return nil, nil, fmt.Errorf("secure daemon log: %w", err)
	}
	return file, file.Close, nil
}

func resolveInstallationID(stateDir, configured string) (string, error) {
	if strings.TrimSpace(configured) != "" {
		return configured, nil
	}
	path := filepath.Join(stateDir, InstallationIDFile)
	file, err := os.OpenFile(path, os.O_RDONLY|syscall.O_NOFOLLOW, 0)
	if err == nil {
		defer file.Close()
		info, statErr := file.Stat()
		if statErr != nil {
			return "", fmt.Errorf("inspect installation ID: %w", statErr)
		}
		if !info.Mode().IsRegular() || info.Mode().Perm() != platform.PrivateFileMode {
			return "", errors.New("installation ID file must be a private regular file")
		}
		value, readErr := io.ReadAll(io.LimitReader(file, 256))
		if readErr != nil {
			return "", fmt.Errorf("read installation ID: %w", readErr)
		}
		installationID := strings.TrimSpace(string(value))
		if installationID == "" {
			return "", errors.New("installation ID file is empty")
		}
		return installationID, nil
	}
	if !errors.Is(err, os.ErrNotExist) {
		return "", fmt.Errorf("open installation ID: %w", err)
	}
	random := make([]byte, 16)
	if _, err := rand.Read(random); err != nil {
		return "", fmt.Errorf("generate installation ID: %w", err)
	}
	installationID := "codock-" + hex.EncodeToString(random)
	file, err = os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY|syscall.O_NOFOLLOW, platform.PrivateFileMode)
	if err != nil {
		return "", fmt.Errorf("create installation ID: %w", err)
	}
	if _, err := io.WriteString(file, installationID+"\n"); err != nil {
		_ = file.Close()
		_ = os.Remove(path)
		return "", fmt.Errorf("write installation ID: %w", err)
	}
	if err := file.Sync(); err != nil {
		_ = file.Close()
		_ = os.Remove(path)
		return "", fmt.Errorf("sync installation ID: %w", err)
	}
	if err := file.Close(); err != nil {
		_ = os.Remove(path)
		return "", fmt.Errorf("close installation ID: %w", err)
	}
	return installationID, nil
}

func contextEnded(ctx context.Context, err error) bool {
	return ctx.Err() != nil && errors.Is(err, ctx.Err())
}
