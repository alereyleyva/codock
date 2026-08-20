package app

import (
	"bytes"
	"context"
	"database/sql"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/alereyleyva/codock/internal/daemon"
	"github.com/alereyleyva/codock/internal/domain"
	"github.com/alereyleyva/codock/internal/hosthelper"
	"github.com/alereyleyva/codock/internal/logging"
	"github.com/alereyleyva/codock/internal/platform"
	"github.com/alereyleyva/codock/internal/reconcile"
	"github.com/alereyleyva/codock/internal/state"
)

func TestDaemonDoctorUsesHostHealthHooks(t *testing.T) {
	host := &diagnosticHost{UnavailableHostRuntime: reconcile.NewUnavailableHostRuntime(errors.New("unavailable"))}
	runner := daemonDoctorRunner(platform.Paths{}, host, nil)
	for _, check := range runner.Checks {
		if check.Name() == "loopback_range" || check.Name() == "gateway" || check.Name() == "tcp_forwarding" {
			_ = check.Run(context.Background())
		}
	}
	if host.loopbackChecks != 1 || host.gatewayChecks != 1 || host.tcpChecks != 1 {
		t.Fatalf("host health checks = loopback:%d gateway:%d TCP:%d, want 1 each", host.loopbackChecks, host.gatewayChecks, host.tcpChecks)
	}
}

type diagnosticHost struct {
	*reconcile.UnavailableHostRuntime
	loopbackChecks int
	gatewayChecks  int
	tcpChecks      int
}

func (host *diagnosticHost) LoopbackHealth(context.Context) error {
	host.loopbackChecks++
	return errors.New("loopback unhealthy")
}

func (host *diagnosticHost) GatewayHealth(context.Context) error {
	host.gatewayChecks++
	return errors.New("gateway unhealthy")
}

func (host *diagnosticHost) TCPHealth(context.Context) error {
	host.tcpChecks++
	return errors.New("TCP unhealthy")
}

func TestRunDaemonOwnsLifecycle(t *testing.T) {
	paths := daemonTestPaths(tempDaemonRoot(t))
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() {
		done <- RunDaemon(ctx, DaemonOptions{
			Paths:     paths,
			BuildInfo: BuildInfo{Version: "test", ProtocolMin: 1, ProtocolMax: 1},
		})
	}()

	client := dialDaemon(t, paths.DaemonSocket, done)
	if info := client.Info(); !strings.HasPrefix(info.InstallationID, "codock-") || info.DaemonVersion != "test" {
		t.Fatalf("handshake info = %+v", info)
	}
	preview, err := client.PreviewSetup(context.Background())
	if err != nil {
		t.Fatalf("fresh daemon setup preview: %v", err)
	}
	_, helperPaths, err := hosthelper.DefaultRuntimeProfile(CurrentInstallMode())
	if err != nil {
		t.Fatal(err)
	}
	var elevation *reconcile.ElevationRequest
	for _, change := range preview.Changes {
		if change.Name == "host_helper" {
			elevation = change.Elevation
		}
	}
	if elevation == nil || elevation.Executable != helperPaths.HelperPath || strings.Join(elevation.Arguments, "|") != strings.Join([]string{
		"enroll", "--installation", client.Info().InstallationID, "--uid", fmt.Sprint(os.Getuid()), "--loopback-cidr", "127.80.0.0/16",
	}, "|") {
		t.Fatalf("fresh daemon helper elevation = %#v", elevation)
	}
	var accepted daemon.OperationAcceptedResponse
	err = client.Do(context.Background(), "POST", "/environments/up", daemon.UpRequest{}, &accepted)
	var problem *domain.Problem
	if !errors.As(err, &problem) || problem.Code != domain.ErrorCodeInvalidArgument {
		t.Fatalf("environment handler error = %v, want invalid_argument", err)
	}
	client.Close()

	for _, path := range []string{paths.ConfigDir, paths.StateDir, paths.RuntimeDir, paths.GeneratedDir} {
		info, err := os.Stat(path)
		if err != nil {
			t.Fatalf("stat private path %s: %v", path, err)
		}
		if !info.IsDir() || info.Mode().Perm() != platform.PrivateDirMode {
			t.Fatalf("private path %s mode = %v, want directory 0700", path, info.Mode())
		}
	}

	lock, err := daemon.AcquireProcessLock(filepath.Join(paths.RuntimeDir, DaemonLockFile))
	if !errors.Is(err, daemon.ErrDaemonAlreadyRunning) {
		if lock != nil {
			_ = lock.Release()
		}
		t.Fatalf("second process lock error = %v, want %v", err, daemon.ErrDaemonAlreadyRunning)
	}

	assertInitialMigrationApplied(t, filepath.Join(paths.StateDir, StateDatabaseFile))
	if store, err := state.Open(context.Background(), filepath.Join(paths.StateDir, StateDatabaseFile)); !errors.Is(err, state.ErrDatabaseOwned) {
		if store != nil {
			_ = store.Close()
		}
		t.Fatalf("second state owner error = %v, want %v", err, state.ErrDatabaseOwned)
	}

	cancel()
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("RunDaemon() error = %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("RunDaemon() did not stop after cancellation")
	}

	if _, err := os.Lstat(paths.DaemonSocket); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("socket remains after shutdown: %v", err)
	}
	logContents, err := os.ReadFile(filepath.Join(paths.StateDir, DaemonLogFile))
	if err != nil {
		t.Fatalf("read daemon log: %v", err)
	}
	logInfo, err := os.Stat(filepath.Join(paths.StateDir, DaemonLogFile))
	if err != nil {
		t.Fatalf("stat daemon log: %v", err)
	}
	if !logInfo.Mode().IsRegular() || logInfo.Mode().Perm() != platform.PrivateFileMode {
		t.Fatalf("daemon log mode = %v, want regular file 0600", logInfo.Mode())
	}
	if !strings.Contains(string(logContents), `"msg":"daemon started"`) || !strings.Contains(string(logContents), `"msg":"daemon stopped"`) {
		t.Fatalf("daemon log is missing lifecycle entries: %s", logContents)
	}
	installationInfo, err := os.Stat(filepath.Join(paths.StateDir, InstallationIDFile))
	if err != nil {
		t.Fatalf("stat installation ID: %v", err)
	}
	if !installationInfo.Mode().IsRegular() || installationInfo.Mode().Perm() != platform.PrivateFileMode {
		t.Fatalf("installation ID mode = %v, want regular file 0600", installationInfo.Mode())
	}
	reacquired, err := daemon.AcquireProcessLock(filepath.Join(paths.RuntimeDir, DaemonLockFile))
	if err != nil {
		t.Fatalf("reacquire process lock: %v", err)
	}
	if err := reacquired.Release(); err != nil {
		t.Fatalf("release reacquired process lock: %v", err)
	}
	store, err := state.Open(context.Background(), filepath.Join(paths.StateDir, StateDatabaseFile))
	if err != nil {
		t.Fatalf("reopen state after shutdown: %v", err)
	}
	if err := store.Close(); err != nil {
		t.Fatalf("close reopened state: %v", err)
	}
}

func TestRunDaemonClosesInjectedHostRuntime(t *testing.T) {
	paths := daemonTestPaths(tempDaemonRoot(t))
	host := &closingHostRuntime{UnavailableHostRuntime: reconcile.NewUnavailableHostRuntime(nil)}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() {
		done <- RunDaemon(ctx, DaemonOptions{Paths: paths, HostRuntime: host})
	}()
	client := dialDaemon(t, paths.DaemonSocket, done)
	client.Close()
	cancel()
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("RunDaemon did not stop")
	}
	if host.closeCalls != 1 {
		t.Fatalf("host runtime close calls = %d, want 1", host.closeCalls)
	}
}

func TestActivateProductionHostRuntimeDoesNotBlockDaemonStartup(t *testing.T) {
	var logs bytes.Buffer
	runtime := &failingRuntimeActivator{err: errors.New("helper is not enrolled")}
	activateProductionHostRuntime(context.Background(), runtime, logging.New(&logs, nil))
	if runtime.calls != 1 {
		t.Fatalf("activation calls = %d, want 1", runtime.calls)
	}
	if !strings.Contains(logs.String(), "host runtime activation deferred") {
		t.Fatalf("logs = %q", logs.String())
	}
}

func TestRunDaemonWiresProductionUninstallByDefault(t *testing.T) {
	paths := daemonTestPaths(tempDaemonRoot(t))
	host := &uninstallingHostRuntime{UnavailableHostRuntime: reconcile.NewUnavailableHostRuntime(nil)}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan error, 1)
	go func() {
		done <- RunDaemon(ctx, DaemonOptions{Paths: paths, HostRuntime: host})
	}()
	client := dialDaemon(t, paths.DaemonSocket, done)
	accepted, err := client.SubmitUninstall(context.Background(), daemon.UninstallRequest{RequestID: "uninstall"})
	if err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		operation, err := client.Operation(context.Background(), accepted.OperationID)
		if err != nil {
			t.Fatal(err)
		}
		if operation.Status == domain.OperationStatusSucceeded {
			if operation.Result == nil || operation.Result.Uninstall == nil || operation.Result.Uninstall.Status != reconcile.UninstallStatusRemoved || host.calls != 1 {
				t.Fatalf("operation = %#v, runtime calls = %d", operation, host.calls)
			}
			if err := client.FinalizeUninstall(context.Background()); err != nil {
				t.Fatalf("finalize uninstall response: %v", err)
			}
			client.Close()
			select {
			case err := <-done:
				if err != nil {
					t.Fatal(err)
				}
			case <-time.After(2 * time.Second):
				t.Fatal("daemon did not stop after finalization response")
			}
			if _, err := os.Lstat(paths.DaemonSocket); !errors.Is(err, os.ErrNotExist) {
				t.Fatalf("daemon socket remains after finalization: %v", err)
			}
			return
		}
		time.Sleep(time.Millisecond)
	}
	t.Fatal("default uninstall did not finish")
}

type closingHostRuntime struct {
	*reconcile.UnavailableHostRuntime
	closeCalls int
}

type failingRuntimeActivator struct {
	calls int
	err   error
}

func (runtime *failingRuntimeActivator) Activate(context.Context) error {
	runtime.calls++
	return runtime.err
}

type uninstallingHostRuntime struct {
	*reconcile.UnavailableHostRuntime
	calls int
}

func (host *uninstallingHostRuntime) UninstallAdapter() reconcile.HostUninstallAdapter {
	return host
}

func (host *uninstallingHostRuntime) QuiesceAndUninstall(context.Context) (reconcile.HelperUninstallResult, error) {
	host.calls++
	return reconcile.HelperUninstallResult{Removed: []string{"host helper"}}, nil
}

func (host *closingHostRuntime) Close() error {
	host.closeCalls++
	return nil
}

func tempDaemonRoot(t *testing.T) string {
	t.Helper()
	root, err := os.MkdirTemp("/tmp", "cda-")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(root, platform.PrivateDirMode); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := os.RemoveAll(root); err != nil {
			t.Error(err)
		}
	})
	return root
}

func dialDaemon(t *testing.T, socketPath string, done <-chan error) *daemon.Client {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		select {
		case err := <-done:
			t.Fatalf("RunDaemon() returned before serving: %v", err)
		default:
		}
		client, err := daemon.Dial(context.Background(), daemon.ClientOptions{
			SocketPath: socketPath,
			UID:        os.Getuid(),
			BuildInfo:  BuildInfo{Version: "test-client", ProtocolMin: 1, ProtocolMax: 1},
			Timeout:    5 * time.Second,
		})
		if err == nil {
			return client
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("daemon did not serve a handshake before timeout")
	return nil
}

func assertInitialMigrationApplied(t *testing.T, databasePath string) {
	t.Helper()
	database, err := sql.Open("sqlite", databasePath)
	if err != nil {
		t.Fatal(err)
	}
	defer database.Close()
	var count int
	if err := database.QueryRow(`SELECT count(*) FROM schema_migrations WHERE version = 1`).Scan(&count); err != nil {
		t.Fatalf("query migration ledger after server started: %v", err)
	}
	if count != 1 {
		t.Fatalf("initial migration count = %d, want 1", count)
	}
}

func daemonTestPaths(root string) platform.Paths {
	stateDir := filepath.Join(root, "state")
	runtimeDir := filepath.Join(root, "runtime")
	return platform.Paths{
		ConfigDir:    filepath.Join(root, "config"),
		StateDir:     stateDir,
		RuntimeDir:   runtimeDir,
		GeneratedDir: filepath.Join(stateDir, "generated"),
		DaemonSocket: filepath.Join(runtimeDir, "codock.sock"),
	}
}
