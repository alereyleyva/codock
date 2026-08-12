package platform

import (
	"net"
	"os"
	"path/filepath"
	"strconv"
	"testing"
)

func TestResolvePaths(t *testing.T) {
	tests := []struct {
		name      string
		goos      string
		home      string
		uid       int
		env       map[string]string
		config    string
		state     string
		runtime   string
		generated string
		socket    string
	}{
		{
			name: "linux XDG paths",
			goos: "linux",
			home: "/home/alice",
			uid:  1000,
			env: map[string]string{
				"XDG_CONFIG_HOME": "/config/alice",
				"XDG_STATE_HOME":  "/state/alice",
				"XDG_RUNTIME_DIR": "/run/user/1000",
			},
			config:    "/config/alice/codock",
			state:     "/state/alice/codock",
			runtime:   "/run/user/1000/codock",
			generated: "/state/alice/codock/generated",
			socket:    "/run/user/1000/codock/codock.sock",
		},
		{
			name:      "linux fallbacks",
			goos:      "linux",
			home:      "/home/alice",
			uid:       1000,
			config:    "/home/alice/.config/codock",
			state:     "/home/alice/.local/state/codock",
			runtime:   "/home/alice/.local/state/codock/runtime",
			generated: "/home/alice/.local/state/codock/generated",
			socket:    "/home/alice/.local/state/codock/runtime/codock.sock",
		},
		{
			name: "linux ignores unsafe relative XDG values",
			goos: "linux",
			home: "/home/alice",
			uid:  1000,
			env: map[string]string{
				"XDG_CONFIG_HOME": "relative/config",
				"XDG_STATE_HOME":  "../state",
				"XDG_RUNTIME_DIR": "runtime",
			},
			config:    "/home/alice/.config/codock",
			state:     "/home/alice/.local/state/codock",
			runtime:   "/home/alice/.local/state/codock/runtime",
			generated: "/home/alice/.local/state/codock/generated",
			socket:    "/home/alice/.local/state/codock/runtime/codock.sock",
		},
		{
			name:      "macOS application support and short runtime paths",
			goos:      "darwin",
			home:      "/Users/alice",
			uid:       501,
			config:    "/Users/alice/Library/Application Support/Codock",
			state:     "/Users/alice/Library/Application Support/Codock",
			runtime:   "/tmp/codock-501",
			generated: "/Users/alice/Library/Application Support/Codock/generated",
			socket:    "/tmp/codock-501/codock.sock",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			paths, err := Resolve(Options{
				GOOS:      tt.goos,
				HomeDir:   tt.home,
				UID:       tt.uid,
				LookupEnv: mapLookup(tt.env),
			})
			if err != nil {
				t.Fatalf("Resolve() error = %v", err)
			}

			if paths.ConfigDir != tt.config {
				t.Errorf("ConfigDir = %q, want %q", paths.ConfigDir, tt.config)
			}
			if paths.StateDir != tt.state {
				t.Errorf("StateDir = %q, want %q", paths.StateDir, tt.state)
			}
			if paths.RuntimeDir != tt.runtime {
				t.Errorf("RuntimeDir = %q, want %q", paths.RuntimeDir, tt.runtime)
			}
			if paths.GeneratedDir != tt.generated {
				t.Errorf("GeneratedDir = %q, want %q", paths.GeneratedDir, tt.generated)
			}
			if paths.DaemonSocket != tt.socket {
				t.Errorf("DaemonSocket = %q, want %q", paths.DaemonSocket, tt.socket)
			}
		})
	}
}

func TestResolveRejectsUnsafeInputs(t *testing.T) {
	tests := []struct {
		name    string
		options Options
	}{
		{
			name: "unsupported platform",
			options: Options{
				GOOS:    "windows",
				HomeDir: `C:\Users\alice`,
				UID:     1000,
			},
		},
		{
			name: "relative home",
			options: Options{
				GOOS:    "linux",
				HomeDir: "home/alice",
				UID:     1000,
			},
		},
		{
			name: "negative UID",
			options: Options{
				GOOS:    "darwin",
				HomeDir: "/Users/alice",
				UID:     -1,
			},
		},
		{
			name: "NUL in XDG value",
			options: Options{
				GOOS:      "linux",
				HomeDir:   "/home/alice",
				UID:       1000,
				LookupEnv: mapLookup(map[string]string{"XDG_STATE_HOME": "/state\x00escape"}),
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if _, err := Resolve(tt.options); err == nil {
				t.Fatal("Resolve() error = nil")
			}
		})
	}
}

func TestComposeOverridePath(t *testing.T) {
	paths := Paths{GeneratedDir: "/state/codock/generated"}

	got, err := paths.ComposeOverridePath("01JENVIRONMENT")
	if err != nil {
		t.Fatalf("ComposeOverridePath() error = %v", err)
	}
	want := "/state/codock/generated/01JENVIRONMENT/compose.override.yaml"
	if got != want {
		t.Fatalf("ComposeOverridePath() = %q, want %q", got, want)
	}
}

func TestComposeOverridePathRejectsEscapingEnvironmentID(t *testing.T) {
	paths := Paths{GeneratedDir: "/state/codock/generated"}

	for _, environmentID := range []string{"", ".", "..", "../outside", "nested/id", `nested\id`, "id\x00suffix"} {
		t.Run(strconv.Quote(environmentID), func(t *testing.T) {
			if _, err := paths.ComposeOverridePath(environmentID); err == nil {
				t.Fatal("ComposeOverridePath() error = nil")
			}
		})
	}
}

func TestPrivateModes(t *testing.T) {
	if PrivateDirMode != 0o700 {
		t.Fatalf("PrivateDirMode = %#o, want 0700", PrivateDirMode)
	}
	if PrivateFileMode != 0o600 {
		t.Fatalf("PrivateFileMode = %#o, want 0600", PrivateFileMode)
	}
}

func TestValidateExistingPrivatePaths(t *testing.T) {
	privateDir, err := os.MkdirTemp("/tmp", "codock-paths-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := os.RemoveAll(privateDir); err != nil {
			t.Error(err)
		}
	})
	socketPath := filepath.Join(privateDir, "codock.sock")
	listener, err := net.Listen("unix", socketPath)
	if err != nil {
		t.Fatal(err)
	}
	listener.(*net.UnixListener).SetUnlinkOnClose(false)
	if err := listener.Close(); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(socketPath, PrivateFileMode); err != nil {
		t.Fatal(err)
	}

	paths := Paths{
		ConfigDir:    privateDir,
		StateDir:     privateDir,
		RuntimeDir:   privateDir,
		GeneratedDir: filepath.Join(privateDir, "generated"),
		DaemonSocket: socketPath,
	}
	if err := paths.ValidateExisting(os.Getuid()); err != nil {
		t.Fatalf("ValidateExisting() error = %v", err)
	}
}

func TestValidateExistingPrivatePathsRejectsBroadDirectoryMode(t *testing.T) {
	runtimeDir := filepath.Join(t.TempDir(), "runtime")
	if err := os.Mkdir(runtimeDir, 0o755); err != nil {
		t.Fatal(err)
	}

	paths := Paths{RuntimeDir: runtimeDir}
	if err := paths.ValidateExisting(os.Getuid()); err == nil {
		t.Fatal("ValidateExisting() error = nil")
	}
}

func TestValidateExistingPrivatePathsRejectsUnexpectedOwner(t *testing.T) {
	runtimeDir := filepath.Join(t.TempDir(), "runtime")
	if err := os.Mkdir(runtimeDir, PrivateDirMode); err != nil {
		t.Fatal(err)
	}

	paths := Paths{RuntimeDir: runtimeDir}
	if err := paths.ValidateExisting(os.Getuid() + 1); err == nil {
		t.Fatal("ValidateExisting() error = nil")
	}
}

func TestValidateExistingPrivatePathsRejectsRuntimeSymlink(t *testing.T) {
	target := filepath.Join(t.TempDir(), "target")
	if err := os.Mkdir(target, PrivateDirMode); err != nil {
		t.Fatal(err)
	}
	runtimeDir := filepath.Join(t.TempDir(), "runtime")
	if err := os.Symlink(target, runtimeDir); err != nil {
		t.Fatal(err)
	}

	paths := Paths{RuntimeDir: runtimeDir}
	if err := paths.ValidateExisting(os.Getuid()); err == nil {
		t.Fatal("ValidateExisting() error = nil")
	}
}

func TestValidateExistingPrivatePathsRejectsSocketSymlink(t *testing.T) {
	dir := t.TempDir()
	target := filepath.Join(dir, "target")
	if err := os.WriteFile(target, nil, PrivateFileMode); err != nil {
		t.Fatal(err)
	}
	socketPath := filepath.Join(dir, "codock.sock")
	if err := os.Symlink(target, socketPath); err != nil {
		t.Fatal(err)
	}

	paths := Paths{DaemonSocket: socketPath}
	if err := paths.ValidateExisting(os.Getuid()); err == nil {
		t.Fatal("ValidateExisting() error = nil")
	}
}

func TestValidateExistingPrivatePathsRejectsBroadSocketMode(t *testing.T) {
	privateDir, err := os.MkdirTemp("/tmp", "codock-paths-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := os.RemoveAll(privateDir); err != nil {
			t.Error(err)
		}
	})
	socketPath := filepath.Join(privateDir, "codock.sock")
	listener, err := net.Listen("unix", socketPath)
	if err != nil {
		t.Fatal(err)
	}
	listener.(*net.UnixListener).SetUnlinkOnClose(false)
	if err := listener.Close(); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(socketPath, 0o666); err != nil {
		t.Fatal(err)
	}

	paths := Paths{DaemonSocket: socketPath}
	if err := paths.ValidateExisting(os.Getuid()); err == nil {
		t.Fatal("ValidateExisting() error = nil")
	}
}

func mapLookup(values map[string]string) func(string) (string, bool) {
	return func(name string) (string, bool) {
		value, ok := values[name]
		return value, ok
	}
}
