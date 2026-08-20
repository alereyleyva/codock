package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/netip"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/alereyleyva/codock/internal/app"
	"github.com/alereyleyva/codock/internal/daemon"
	"github.com/alereyleyva/codock/internal/domain"
	"github.com/alereyleyva/codock/internal/hosthelper"
	"github.com/alereyleyva/codock/internal/platform"
	"github.com/alereyleyva/codock/internal/reconcile"
	"github.com/alereyleyva/codock/internal/state"
)

func TestRunUninstallRendersResidualActionsAndPreservedData(t *testing.T) {
	client := &uninstallClientStub{operations: []daemon.OperationResponse{
		{ID: "uninstall", Action: domain.OperationActionUninstall, Status: domain.OperationStatusRunning, Phase: "removing generated artifacts"},
		{ID: "uninstall", Action: domain.OperationActionUninstall, Status: domain.OperationStatusSucceeded, Phase: "complete", Result: &daemon.OperationResult{Uninstall: &daemon.UninstallResponse{Status: reconcile.UninstallStatusResidual, ResidualActions: []reconcile.ResidualAction{{Resource: "/tmp/hosts", Message: "contains a modified Codock block", Remediation: "Remove it manually."}}, PreservedProjectData: []string{"project_data volume"}}}},
	}}
	var stdout, stderr bytes.Buffer
	exit := runUninstall(context.Background(), nil, &stdout, &stderr, uninstallDependencies{client: client, requestID: func() string { return "request" }, wait: func(context.Context) error { return nil }})
	if exit != 1 || !strings.Contains(stdout.String(), "manual action required") || !strings.Contains(stdout.String(), "/tmp/hosts contains a modified Codock block") || !strings.Contains(stdout.String(), "project_data volume was preserved") || !strings.Contains(stderr.String(), "removing generated artifacts") {
		t.Fatalf("exit=%d stdout=%q stderr=%q", exit, stdout.String(), stderr.String())
	}
}

func TestRunUninstallJSONIsOneDocumentAndUsesResidualExit(t *testing.T) {
	result := daemon.UninstallResponse{Status: reconcile.UninstallStatusRemoved, Removed: []string{"runtime"}, PreservedProjectData: []string{"project data"}, ResidualActions: []reconcile.ResidualAction{}}
	client := &uninstallClientStub{operations: []daemon.OperationResponse{{ID: "uninstall", Action: domain.OperationActionUninstall, Status: domain.OperationStatusSucceeded, Phase: "complete", Result: &daemon.OperationResult{Uninstall: &result}}}}
	var stdout, stderr bytes.Buffer
	finalizedAfterOutput := false
	exit := runUninstall(context.Background(), []string{"--json"}, &stdout, &stderr, uninstallDependencies{client: client, requestID: func() string { return "request" }, finalize: func(context.Context) error {
		finalizedAfterOutput = stdout.Len() != 0
		return nil
	}})
	var decoded daemon.UninstallResponse
	if err := json.Unmarshal(stdout.Bytes(), &decoded); err != nil || exit != 0 || strings.Count(stdout.String(), "\n") != 1 || decoded.Status != reconcile.UninstallStatusRemoved {
		t.Fatalf("exit=%d result=%#v error=%v stdout=%q stderr=%q", exit, decoded, err, stdout.String(), stderr.String())
	}
	if !finalizedAfterOutput {
		t.Fatal("post-result finalizer did not run after rendering")
	}
}

func TestRunUninstallPreservesResidualStateWithoutFinalizing(t *testing.T) {
	result := daemon.UninstallResponse{Status: reconcile.UninstallStatusResidual, ResidualActions: []reconcile.ResidualAction{{Resource: "/etc/hosts"}}}
	client := &uninstallClientStub{operations: []daemon.OperationResponse{{Status: domain.OperationStatusSucceeded, Result: &daemon.OperationResult{Uninstall: &result}}}}
	finalized := false
	exit := runUninstall(context.Background(), nil, &bytes.Buffer{}, &bytes.Buffer{}, uninstallDependencies{
		client: client, requestID: func() string { return "request" }, finalize: func(context.Context) error { finalized = true; return nil },
	})
	if exit != 1 || finalized {
		t.Fatalf("exit = %d, finalized = %t", exit, finalized)
	}
}

func TestRunFallsBackToCompletedUninstallState(t *testing.T) {
	result := reconcile.UninstallResult{
		Status:               reconcile.UninstallStatusRemoved,
		Removed:              []string{"host helper", "generated override"},
		ResidualActions:      []reconcile.ResidualAction{},
		PreservedProjectData: []string{"project_data volume"},
	}
	for _, test := range []struct {
		name string
		goos string
		args []string
	}{
		{name: "darwin human", goos: "darwin", args: []string{"uninstall"}},
		{name: "linux JSON", goos: "linux", args: []string{"uninstall", "--json"}},
	} {
		t.Run(test.name, func(t *testing.T) {
			root := t.TempDir()
			stateDir := filepath.Join(root, "state")
			writeCompletedUninstallState(t, stateDir, domain.OperationStatusSucceeded, result)
			dependencies := completedUninstallRunDependencies(t, root, stateDir, test.goos)
			var stdout, stderr bytes.Buffer
			exit := runCLI(context.Background(), test.args, &stdout, &stderr, dependencies)
			if exit != 0 || stderr.Len() != 0 {
				t.Fatalf("exit = %d, stdout = %q, stderr = %q", exit, stdout.String(), stderr.String())
			}
			if test.args[len(test.args)-1] == "--json" {
				expected, err := json.Marshal(result)
				if err != nil {
					t.Fatal(err)
				}
				if stdout.String() != string(expected)+"\n" {
					t.Fatalf("stdout = %q, want %q", stdout.String(), string(expected)+"\n")
				}
			} else if stdout.String() != "Codock was removed.\nproject_data volume was preserved.\n" {
				t.Fatalf("stdout = %q", stdout.String())
			}
		})
	}
}

func TestRunRejectsIncompleteUninstallState(t *testing.T) {
	for _, test := range []struct {
		name   string
		status domain.OperationStatus
		result reconcile.UninstallResult
	}{
		{name: "residual", status: domain.OperationStatusSucceeded, result: reconcile.UninstallResult{Status: reconcile.UninstallStatusResidual, ResidualActions: []reconcile.ResidualAction{{Resource: "/etc/hosts"}}}},
		{name: "removed with residual action", status: domain.OperationStatusSucceeded, result: reconcile.UninstallResult{Status: reconcile.UninstallStatusRemoved, ResidualActions: []reconcile.ResidualAction{{Resource: "/etc/hosts"}}}},
		{name: "failed", status: domain.OperationStatusFailed, result: reconcile.UninstallResult{Status: reconcile.UninstallStatusRemoved, ResidualActions: []reconcile.ResidualAction{}}},
		{name: "running", status: domain.OperationStatusRunning, result: reconcile.UninstallResult{Status: reconcile.UninstallStatusRemoved, ResidualActions: []reconcile.ResidualAction{}}},
	} {
		t.Run(test.name, func(t *testing.T) {
			root := t.TempDir()
			stateDir := filepath.Join(root, "state")
			writeCompletedUninstallState(t, stateDir, test.status, test.result)
			assertDaemonCommunicationFailure(t, []string{"uninstall"}, completedUninstallRunDependencies(t, root, stateDir, "darwin"))
		})
	}
}

func TestRunRejectsUnsafeCompletedUninstallPaths(t *testing.T) {
	for _, test := range []struct {
		name   string
		unsafe func(*testing.T, string)
	}{
		{name: "state directory mode", unsafe: func(t *testing.T, stateDir string) {
			if err := os.Chmod(stateDir, 0o755); err != nil {
				t.Fatal(err)
			}
		}},
		{name: "database mode", unsafe: func(t *testing.T, stateDir string) {
			if err := os.Chmod(filepath.Join(stateDir, app.StateDatabaseFile), 0o644); err != nil {
				t.Fatal(err)
			}
		}},
		{name: "database symlink", unsafe: func(t *testing.T, stateDir string) {
			databasePath := filepath.Join(stateDir, app.StateDatabaseFile)
			targetPath := filepath.Join(filepath.Dir(stateDir), "target.db")
			if err := os.Rename(databasePath, targetPath); err != nil {
				t.Fatal(err)
			}
			if err := os.Symlink(targetPath, databasePath); err != nil {
				t.Fatal(err)
			}
		}},
	} {
		t.Run(test.name, func(t *testing.T) {
			root := t.TempDir()
			stateDir := filepath.Join(root, "state")
			writeCompletedUninstallState(t, stateDir, domain.OperationStatusSucceeded, reconcile.UninstallResult{Status: reconcile.UninstallStatusRemoved, ResidualActions: []reconcile.ResidualAction{}})
			test.unsafe(t, stateDir)
			assertDaemonCommunicationFailure(t, []string{"uninstall"}, completedUninstallRunDependencies(t, root, stateDir, "linux"))
		})
	}
}

func TestRunRejectsCompletedUninstallStateOwnedByAnotherUID(t *testing.T) {
	root := t.TempDir()
	stateDir := filepath.Join(root, "state")
	writeCompletedUninstallState(t, stateDir, domain.OperationStatusSucceeded, reconcile.UninstallResult{Status: reconcile.UninstallStatusRemoved, ResidualActions: []reconcile.ResidualAction{}})
	dependencies := completedUninstallRunDependencies(t, root, stateDir, "darwin")
	dependencies.uid = func() int { return os.Getuid() + 1 }
	assertDaemonCommunicationFailure(t, []string{"uninstall"}, dependencies)
}

func TestRunRejectsCompletedUninstallWhenRuntimeArtifactsRemain(t *testing.T) {
	for _, goos := range []string{"darwin", "linux"} {
		t.Run(goos+" service", func(t *testing.T) {
			root := t.TempDir()
			stateDir := filepath.Join(root, "state")
			writeCompletedUninstallState(t, stateDir, domain.OperationStatusSucceeded, reconcile.UninstallResult{Status: reconcile.UninstallStatusRemoved, ResidualActions: []reconcile.ResidualAction{}})
			dependencies := completedUninstallRunDependencies(t, root, stateDir, goos)
			servicePath := filepath.Join(root, "Library", "LaunchAgents", "com.codock.daemon.plist")
			if goos == "linux" {
				servicePath = filepath.Join(root, "config", "systemd", "user", "codock.service")
			}
			if err := os.MkdirAll(filepath.Dir(servicePath), 0o700); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(servicePath, []byte("service"), 0o600); err != nil {
				t.Fatal(err)
			}
			assertDaemonCommunicationFailure(t, []string{"uninstall"}, dependencies)
		})
	}

	t.Run("daemon socket", func(t *testing.T) {
		root := t.TempDir()
		stateDir := filepath.Join(root, "state")
		writeCompletedUninstallState(t, stateDir, domain.OperationStatusSucceeded, reconcile.UninstallResult{Status: reconcile.UninstallStatusRemoved, ResidualActions: []reconcile.ResidualAction{}})
		dependencies := completedUninstallRunDependencies(t, root, stateDir, "darwin")
		paths, err := dependencies.paths()
		if err != nil {
			t.Fatal(err)
		}
		if err := os.MkdirAll(filepath.Dir(paths.DaemonSocket), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(paths.DaemonSocket, []byte("socket"), 0o600); err != nil {
			t.Fatal(err)
		}
		assertDaemonCommunicationFailure(t, []string{"uninstall"}, dependencies)
	})
}

func TestRunDoesNotUseCompletedUninstallFallbackForOtherCommands(t *testing.T) {
	pathsCalled := false
	dependencies := runDependencies{
		dial: func(context.Context, daemon.ClientOptions) (daemonClient, error) {
			return nil, errors.New("dial failed")
		},
		paths: func() (platform.Paths, error) {
			pathsCalled = true
			return platform.Paths{}, errors.New("must not resolve paths")
		},
	}
	assertDaemonCommunicationFailure(t, []string{"ps"}, dependencies)
	if pathsCalled {
		t.Fatal("non-uninstall command attempted completed-uninstall fallback")
	}
}

func TestRunInvalidUninstallArgumentsDoNotDialOrFallBack(t *testing.T) {
	dialed := false
	pathsCalled := false
	dependencies := runDependencies{
		dial: func(context.Context, daemon.ClientOptions) (daemonClient, error) {
			dialed = true
			return nil, errors.New("must not dial")
		},
		paths: func() (platform.Paths, error) {
			pathsCalled = true
			return platform.Paths{}, errors.New("must not resolve paths")
		},
	}
	var stdout, stderr bytes.Buffer
	if exit := runCLI(context.Background(), []string{"uninstall", "--unknown"}, &stdout, &stderr, dependencies); exit != 2 || !strings.Contains(stderr.String(), "Usage: codock uninstall") {
		t.Fatalf("exit = %d, stdout = %q, stderr = %q", exit, stdout.String(), stderr.String())
	}
	if dialed || pathsCalled {
		t.Fatalf("dialed = %t, paths called = %t", dialed, pathsCalled)
	}
}

func TestUninstallExecutablePathUsesCurrentExecutableForSourceDevelopment(t *testing.T) {
	called := false
	path, err := uninstallExecutablePath(hosthelper.InstallModeSourceDevelopment, "darwin", func() (string, error) {
		called = true
		return "/tmp/codock-dev", nil
	})
	if err != nil || path != "/tmp/codock-dev" || !called {
		t.Fatalf("path = %q, called = %t, error = %v", path, called, err)
	}
	path, err = uninstallExecutablePath(hosthelper.InstallModeRelease, "linux", func() (string, error) {
		t.Fatal("release profile used current executable")
		return "", nil
	})
	if err != nil || path != "/usr/bin/codock" {
		t.Fatalf("release path = %q, error = %v", path, err)
	}
}

func TestPostResultUninstallFinalizerOrdersShutdownWaitServiceAndCleanup(t *testing.T) {
	var calls []string
	finalizer := postResultUninstallFinalizer{
		removeService: func(context.Context) error { calls = append(calls, "service"); return nil },
		shutdown:      func(context.Context) error { calls = append(calls, "shutdown"); return nil },
		wait:          func(context.Context) error { calls = append(calls, "wait"); return nil },
		cleanup:       func() error { calls = append(calls, "runtime"); return nil },
	}
	if err := finalizer.Finalize(context.Background()); err != nil {
		t.Fatal(err)
	}
	if strings.Join(calls, ",") != "shutdown,wait,service,runtime" {
		t.Fatalf("finalizer calls = %v", calls)
	}
}

type uninstallClientStub struct {
	operations []daemon.OperationResponse
	index      int
}

func writeCompletedUninstallState(t *testing.T, stateDir string, status domain.OperationStatus, result reconcile.UninstallResult) {
	t.Helper()
	if err := os.MkdirAll(stateDir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(stateDir, 0o700); err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	store, err := state.Open(ctx, filepath.Join(stateDir, app.StateDatabaseFile))
	if err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 8, 20, 12, 0, 0, 0, time.UTC)
	installation := domain.Installation{ID: "installation", OwnerUID: os.Getuid(), SchemaVersion: 1, Domain: "dev.test", LoopbackCIDR: netip.MustParsePrefix("127.80.0.0/16"), CreatedAt: now, UpdatedAt: now}
	if err := store.CreateInstallation(ctx, installation); err != nil {
		t.Fatal(err)
	}
	submitted, err := store.SubmitUninstall(ctx, state.MaintenanceSubmission{OperationID: "uninstall", RequestID: "request", CreatedAt: now})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.StartOrResumeMaintenanceOperation(ctx, submitted.Operation.ID, now.Add(time.Second)); err != nil {
		t.Fatal(err)
	}
	if err := store.SaveMaintenanceResult(ctx, submitted.Operation.ID, result); err != nil {
		t.Fatal(err)
	}
	if status != domain.OperationStatusRunning {
		var failure error
		if status == domain.OperationStatusFailed {
			failure = errors.New("uninstall failed")
		}
		if err := store.FinishMaintenanceOperation(ctx, submitted.Operation.ID, failure, now.Add(2*time.Second)); err != nil {
			t.Fatal(err)
		}
	}
	if err := store.Close(); err != nil {
		t.Fatal(err)
	}
}

func completedUninstallRunDependencies(t *testing.T, root, stateDir, goos string) runDependencies {
	t.Helper()
	runtimeDir := filepath.Join(root, "runtime")
	return runDependencies{
		dial: func(context.Context, daemon.ClientOptions) (daemonClient, error) {
			return nil, errors.New("dial failed")
		},
		paths: func() (platform.Paths, error) {
			return platform.Paths{StateDir: stateDir, RuntimeDir: runtimeDir, DaemonSocket: filepath.Join(runtimeDir, "codock.sock")}, nil
		},
		goos:        goos,
		uid:         os.Getuid,
		userHomeDir: func() (string, error) { return root, nil },
		lookupEnv: func(name string) (string, bool) {
			if name == "XDG_CONFIG_HOME" {
				return filepath.Join(root, "config"), true
			}
			return "", false
		},
		lstat: os.Lstat,
		openState: func(ctx context.Context, path string) (completedUninstallStore, error) {
			return state.OpenReadOnly(ctx, path)
		},
	}
}

func assertDaemonCommunicationFailure(t *testing.T, args []string, dependencies runDependencies) {
	t.Helper()
	var stdout, stderr bytes.Buffer
	exit := runCLI(context.Background(), args, &stdout, &stderr, dependencies)
	if exit != 1 || stdout.Len() != 0 || stderr.String() != "Codock could not communicate with the local daemon.\n" {
		t.Fatalf("exit = %d, stdout = %q, stderr = %q", exit, stdout.String(), stderr.String())
	}
}

func (client *uninstallClientStub) SubmitUninstall(context.Context, daemon.UninstallRequest) (daemon.OperationAcceptedResponse, error) {
	return daemon.OperationAcceptedResponse{OperationID: "uninstall", Status: domain.OperationStatusQueued}, nil
}
func (client *uninstallClientStub) Operation(context.Context, string) (daemon.OperationResponse, error) {
	operation := client.operations[client.index]
	if client.index < len(client.operations)-1 {
		client.index++
	}
	return operation, nil
}
