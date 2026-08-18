package daemon

import (
	"errors"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"syscall"
	"testing"

	"github.com/alereyleyva/codock/internal/platform"
)

func TestPrepareRuntimeCreatesPrivateDirectoriesAndSetsUmask(t *testing.T) {
	root := t.TempDir()
	command := exec.Command(os.Args[0], "-test.run=^TestPrepareRuntimeHelper$")
	command.Env = append(os.Environ(), "CODOCK_RUNTIME_HELPER=create", "CODOCK_RUNTIME_ROOT="+root)
	output, err := command.CombinedOutput()
	if err != nil {
		t.Fatalf("runtime helper failed: %v\n%s", err, output)
	}
}

func TestPrepareRuntimeRejectsBroadPrivateDirectory(t *testing.T) {
	root := t.TempDir()
	runtimeDir := filepath.Join(root, "runtime")
	if err := os.Mkdir(runtimeDir, 0o755); err != nil {
		t.Fatal(err)
	}

	command := exec.Command(os.Args[0], "-test.run=^TestPrepareRuntimeHelper$")
	command.Env = append(os.Environ(), "CODOCK_RUNTIME_HELPER=reject-broad", "CODOCK_RUNTIME_ROOT="+root)
	output, err := command.CombinedOutput()
	if err != nil {
		t.Fatalf("runtime helper failed: %v\n%s", err, output)
	}
}

func TestPrepareRuntimeHelper(t *testing.T) {
	scenario := os.Getenv("CODOCK_RUNTIME_HELPER")
	if scenario == "" {
		t.Skip("helper process only")
	}

	root := os.Getenv("CODOCK_RUNTIME_ROOT")
	paths := runtimeTestPaths(root)
	syscall.Umask(0)
	err := PrepareRuntime(paths)

	switch scenario {
	case "create":
		if err != nil {
			t.Fatal(err)
		}
		for _, path := range []string{paths.ConfigDir, paths.StateDir, paths.RuntimeDir, paths.GeneratedDir} {
			info, statErr := os.Stat(path)
			if statErr != nil {
				t.Fatal(statErr)
			}
			if !info.IsDir() {
				t.Fatalf("%s is not a directory", path)
			}
			if info.Mode().Perm() != platform.PrivateDirMode {
				t.Fatalf("%s mode = %#o, want %#o", path, info.Mode().Perm(), platform.PrivateDirMode)
			}
		}

		probePath := filepath.Join(paths.StateDir, "umask-probe")
		if err := os.WriteFile(probePath, nil, 0o666); err != nil {
			t.Fatal(err)
		}
		info, err := os.Stat(probePath)
		if err != nil {
			t.Fatal(err)
		}
		if info.Mode().Perm() != platform.PrivateFileMode {
			t.Fatalf("umask probe mode = %#o, want %#o", info.Mode().Perm(), platform.PrivateFileMode)
		}
	case "reject-broad":
		if err == nil {
			t.Fatal("PrepareRuntime() error = nil")
		}
	default:
		t.Fatalf("unknown helper scenario %q", scenario)
	}
}

func TestCleanupSocketRemovesStaleSocket(t *testing.T) {
	dir, err := os.MkdirTemp("/tmp", "codock-daemon-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := os.RemoveAll(dir); err != nil {
			t.Error(err)
		}
	})
	socketPath := filepath.Join(dir, "codock.sock")
	listener, err := net.Listen("unix", socketPath)
	if err != nil {
		t.Fatal(err)
	}
	listener.(*net.UnixListener).SetUnlinkOnClose(false)
	if err := listener.Close(); err != nil {
		t.Fatal(err)
	}

	if err := cleanupSocket(socketPath); err != nil {
		t.Fatalf("cleanupSocket() error = %v", err)
	}
	if _, err := os.Lstat(socketPath); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("Lstat() error = %v, want file not found", err)
	}
}

func TestCleanupSocketRefusesSymlink(t *testing.T) {
	dir := t.TempDir()
	target := filepath.Join(dir, "target")
	if err := os.WriteFile(target, []byte("keep"), platform.PrivateFileMode); err != nil {
		t.Fatal(err)
	}
	socketPath := filepath.Join(dir, "codock.sock")
	if err := os.Symlink(target, socketPath); err != nil {
		t.Fatal(err)
	}

	if err := cleanupSocket(socketPath); err == nil {
		t.Fatal("cleanupSocket() error = nil")
	}
	contents, err := os.ReadFile(target)
	if err != nil {
		t.Fatal(err)
	}
	if string(contents) != "keep" {
		t.Fatalf("target contents = %q, want %q", contents, "keep")
	}
}

func TestCleanupSocketRefusesNonSocket(t *testing.T) {
	socketPath := filepath.Join(t.TempDir(), "codock.sock")
	if err := os.WriteFile(socketPath, []byte("keep"), platform.PrivateFileMode); err != nil {
		t.Fatal(err)
	}

	if err := cleanupSocket(socketPath); err == nil {
		t.Fatal("cleanupSocket() error = nil")
	}
	contents, err := os.ReadFile(socketPath)
	if err != nil {
		t.Fatal(err)
	}
	if string(contents) != "keep" {
		t.Fatalf("contents = %q, want %q", contents, "keep")
	}
}

func TestProcessLockRejectsActiveProcessAndReacquiresAfterRelease(t *testing.T) {
	lockPath := filepath.Join(t.TempDir(), "codock.lock")
	runProcessLockHelper(t, "leave-stale", lockPath)
	if _, err := os.Stat(lockPath); err != nil {
		t.Fatalf("stale lock file missing: %v", err)
	}

	lock, err := AcquireProcessLock(lockPath)
	if err != nil {
		t.Fatalf("AcquireProcessLock() stale lock error = %v", err)
	}
	runProcessLockHelper(t, "expect-active", lockPath)

	if err := lock.Release(); err != nil {
		t.Fatalf("Release() error = %v", err)
	}
	reacquired, err := AcquireProcessLock(lockPath)
	if err != nil {
		t.Fatalf("AcquireProcessLock() after release error = %v", err)
	}
	if err := reacquired.Release(); err != nil {
		t.Fatalf("second Release() error = %v", err)
	}
}

func TestProcessLockHelper(t *testing.T) {
	scenario := os.Getenv("CODOCK_LOCK_HELPER")
	if scenario == "" {
		t.Skip("helper process only")
	}

	lock, err := AcquireProcessLock(os.Getenv("CODOCK_LOCK_PATH"))
	switch scenario {
	case "leave-stale":
		if err != nil {
			t.Fatal(err)
		}
		if lock == nil {
			t.Fatal("AcquireProcessLock() lock = nil")
		}
	case "expect-active":
		if !errors.Is(err, ErrDaemonAlreadyRunning) {
			t.Fatalf("AcquireProcessLock() error = %v, want %v", err, ErrDaemonAlreadyRunning)
		}
	default:
		t.Fatalf("unknown helper scenario %q", scenario)
	}
}

func runProcessLockHelper(t *testing.T, scenario, lockPath string) {
	t.Helper()
	command := exec.Command(os.Args[0], "-test.run=^TestProcessLockHelper$")
	command.Env = append(os.Environ(), "CODOCK_LOCK_HELPER="+scenario, "CODOCK_LOCK_PATH="+lockPath)
	output, err := command.CombinedOutput()
	if err != nil {
		t.Fatalf("process lock helper %q failed: %v\n%s", scenario, err, output)
	}
}

func runtimeTestPaths(root string) platform.Paths {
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
