package hosthelper

import (
	"context"
	"errors"
	"net"
	"os"
	"path/filepath"
	"reflect"
	"testing"
	"time"
)

func TestLoadRuntimeProfileUsesFixedNamespaces(t *testing.T) {
	tests := []struct {
		goos        string
		mode        InstallMode
		namespace   string
		helper      string
		service     string
		stateParent string
		runtime     string
	}{
		{goos: "linux", mode: InstallModeRelease, namespace: "codock", helper: "/usr/libexec/codock-host-helper", service: "/usr/lib/systemd/system/codock-host-helper.service", stateParent: "/var/lib/codock", runtime: "/run/codock"},
		{goos: "linux", mode: InstallModeSourceDevelopment, namespace: "codock-source", helper: "/usr/local/libexec/codock-host-helper", service: "/etc/systemd/system/codock-host-helper-source.service", stateParent: "/var/lib/codock-source", runtime: "/run/codock-source"},
		{goos: "darwin", mode: InstallModeRelease, namespace: "com.codock.host-helper", helper: "/Library/PrivilegedHelperTools/com.codock.host-helper", service: "/Library/LaunchDaemons/com.codock.host-helper.plist", stateParent: "/Library/Application Support/Codock", runtime: "/var/run/codock"},
		{goos: "darwin", mode: InstallModeSourceDevelopment, namespace: "com.codock.host-helper.source", helper: "/Library/PrivilegedHelperTools/com.codock.host-helper.source", service: "/Library/LaunchDaemons/com.codock.host-helper.source.plist", stateParent: "/Library/Application Support/Codock Source", runtime: "/var/run/codock-source"},
	}

	for _, test := range tests {
		t.Run(test.goos+"/"+string(test.mode), func(t *testing.T) {
			profile, paths, err := LoadRuntimeProfile(RuntimeProfileOptions{GOOS: test.goos, InstallMode: test.mode, FilesystemRoot: "/"})
			if err != nil {
				t.Fatal(err)
			}
			if profile.Namespace != test.namespace || profile.InstallMode != test.mode {
				t.Fatalf("profile = %+v", profile)
			}
			if paths.HelperPath != test.helper || paths.ServicePath != test.service || paths.StateParent != test.stateParent || paths.RuntimeParent != test.runtime {
				t.Fatalf("paths = %+v", paths)
			}
			if paths.EnrollmentReceiptPath != filepath.Join(test.stateParent, EnrollmentReceiptFilename) || paths.ReceiptPath != filepath.Join(test.stateParent, "receipts.json") || paths.SocketPath != filepath.Join(test.runtime, "host-helper.sock") || paths.HostsPath != "/etc/hosts" {
				t.Fatalf("derived paths = %+v", paths)
			}
		})
	}
}

func TestLoadRuntimeProfileRebasesFixedPathsForTests(t *testing.T) {
	root := t.TempDir()
	_, paths, err := LoadRuntimeProfile(RuntimeProfileOptions{GOOS: "linux", InstallMode: InstallModeRelease, FilesystemRoot: root})
	if err != nil {
		t.Fatal(err)
	}
	if paths.HostsPath != filepath.Join(root, "etc", "hosts") || paths.SocketPath != filepath.Join(root, "run", "codock", "host-helper.sock") {
		t.Fatalf("paths = %+v", paths)
	}
	if _, _, err := LoadRuntimeProfile(RuntimeProfileOptions{GOOS: "windows", InstallMode: InstallModeRelease, FilesystemRoot: root}); err == nil {
		t.Fatal("LoadRuntimeProfile() accepted an unsupported OS")
	}
	if _, _, err := LoadRuntimeProfile(RuntimeProfileOptions{GOOS: "linux", InstallMode: "custom", FilesystemRoot: root}); err == nil {
		t.Fatal("LoadRuntimeProfile() accepted a custom namespace")
	}
}

func TestServeRuntimeRequiresRoot(t *testing.T) {
	for _, mode := range []InstallMode{InstallModeRelease, InstallModeSourceDevelopment} {
		t.Run(string(mode), func(t *testing.T) {
			profile, paths := runtimeFixture(t, mode)
			err := ServeRuntime(context.Background(), ServeRuntimeOptions{
				Profile:      profile,
				Paths:        paths,
				EffectiveUID: func() int { return 501 },
			})
			if err == nil || err.Error() != "host-helper serve requires root" {
				t.Fatalf("ServeRuntime() error = %v", err)
			}
		})
	}
}

func TestServeRuntimeRejectsPathsOutsideFixedProfile(t *testing.T) {
	profile, paths := runtimeFixture(t, InstallModeSourceDevelopment)
	paths.HostsPath = filepath.Join(paths.FilesystemRoot, "tmp", "hosts")
	err := ServeRuntime(context.Background(), ServeRuntimeOptions{Profile: profile, Paths: paths, EffectiveUID: func() int { return os.Getuid() }})
	if err == nil {
		t.Fatal("ServeRuntime() accepted a non-fixed hosts path")
	}
}

func TestServeRuntimeValidatesEnrollmentAndRuntimeOwnership(t *testing.T) {
	profile, paths := runtimeFixture(t, InstallModeSourceDevelopment)
	writeRuntimeEnrollment(t, paths, 501)
	ownerUID := func(path string, _ os.FileInfo) (int, error) {
		if path == paths.StateParent {
			return 501, nil
		}
		return 0, nil
	}
	err := ServeRuntime(context.Background(), ServeRuntimeOptions{
		Profile:      profile,
		Paths:        paths,
		EffectiveUID: func() int { return 0 },
		OwnerUID:     ownerUID,
	})
	if err == nil {
		t.Fatal("ServeRuntime() accepted a non-root-owned receipt parent")
	}
}

func TestServeRuntimeRejectsModifiedRegisteredArtifactWithoutRefreshingReceipt(t *testing.T) {
	profile, paths := runtimeFixture(t, InstallModeSourceDevelopment)
	writeRuntimeEnrollment(t, paths, 501)
	original, err := os.ReadFile(paths.ReceiptPath)
	if err != nil {
		t.Fatal(err)
	}
	writeEnrollmentArtifact(t, paths.HelperPath, []byte("modified helper\n"), 0o755)
	err = ServeRuntime(context.Background(), ServeRuntimeOptions{
		Profile: profile, Paths: paths, EffectiveUID: func() int { return 0 }, OwnerUID: simulatedRuntimeOwner(paths, 501),
	})
	if err == nil {
		t.Fatal("ServeRuntime() accepted a modified registered helper")
	}
	after, readErr := os.ReadFile(paths.ReceiptPath)
	if readErr != nil || string(after) != string(original) {
		t.Fatalf("runtime startup refreshed the artifact receipt: %v", readErr)
	}
}

func TestFinalizeFixedRuntimeUsesExactProfileCommandsAndRemovesOnlyEmptyParents(t *testing.T) {
	tests := []struct {
		goos string
		name string
		args []string
	}{
		{goos: "darwin", name: "/bin/launchctl", args: []string{"bootout", "system/com.codock.host-helper.source"}},
		{goos: "linux", name: "/usr/bin/systemctl", args: []string{"disable", "--now", "codock-host-helper-source.service"}},
	}
	for _, test := range tests {
		t.Run(test.goos, func(t *testing.T) {
			root := t.TempDir()
			profile, paths, err := LoadRuntimeProfile(RuntimeProfileOptions{GOOS: test.goos, InstallMode: InstallModeSourceDevelopment, FilesystemRoot: root})
			if err != nil {
				t.Fatal(err)
			}
			for _, path := range []string{paths.StateParent, paths.RuntimeParent} {
				if err := os.MkdirAll(path, 0o755); err != nil {
					t.Fatal(err)
				}
			}
			var command string
			var arguments []string
			err = finalizeFixedRuntime(profile, paths, func(name string, args ...string) error {
				command = name
				arguments = append([]string(nil), args...)
				return nil
			})
			if err != nil {
				t.Fatal(err)
			}
			if command != test.name || !reflect.DeepEqual(arguments, test.args) {
				t.Fatalf("command = %q %v", command, arguments)
			}
			for _, path := range []string{paths.StateParent, paths.RuntimeParent} {
				if _, err := os.Lstat(path); !errors.Is(err, os.ErrNotExist) {
					t.Fatalf("empty parent remains at %s: %v", path, err)
				}
			}
		})
	}
}

func TestFinalizeFixedRuntimePreservesNonemptyParents(t *testing.T) {
	root := t.TempDir()
	profile, paths, err := LoadRuntimeProfile(RuntimeProfileOptions{GOOS: "linux", InstallMode: InstallModeSourceDevelopment, FilesystemRoot: root})
	if err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{paths.StateParent, paths.RuntimeParent} {
		if err := os.MkdirAll(path, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(path, "preserve"), []byte("data"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if err := finalizeFixedRuntime(profile, paths, func(string, ...string) error { return nil }); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{paths.StateParent, paths.RuntimeParent} {
		if _, err := os.Stat(filepath.Join(path, "preserve")); err != nil {
			t.Fatalf("nonempty parent changed at %s: %v", path, err)
		}
	}
}

func TestFinalizeReleaseRuntimeLeavesPackageOwnedStateParent(t *testing.T) {
	root := t.TempDir()
	profile, paths, err := LoadRuntimeProfile(RuntimeProfileOptions{GOOS: "linux", InstallMode: InstallModeRelease, FilesystemRoot: root})
	if err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{paths.StateParent, paths.RuntimeParent} {
		if err := os.MkdirAll(path, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if err := finalizeFixedRuntime(profile, paths, func(string, ...string) error { return nil }); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(paths.StateParent); err != nil {
		t.Fatalf("package-owned state parent was removed: %v", err)
	}
	if _, err := os.Stat(paths.RuntimeParent); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("runtime parent remains: %v", err)
	}
}

func TestServeRuntimeRemovesOnlySafeStaleSocketAndShutsDown(t *testing.T) {
	profile, paths := runtimeFixture(t, InstallModeSourceDevelopment)
	writeRuntimeEnrollment(t, paths, os.Getuid())
	if err := os.MkdirAll(paths.RuntimeParent, 0o755); err != nil {
		t.Fatal(err)
	}
	stale, err := netListenUnix(paths.SocketPath)
	if err != nil {
		t.Fatal(err)
	}
	if err := stale.Close(); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(paths.SocketPath, 0o600); err != nil {
		t.Fatal(err)
	}

	ctx, cancel := context.WithCancel(context.Background())
	chowned := make(chan struct{}, 1)
	done := make(chan error, 1)
	go func() {
		done <- ServeRuntime(ctx, ServeRuntimeOptions{
			Profile:      profile,
			Paths:        paths,
			EffectiveUID: func() int { return 0 },
			OwnerUID:     simulatedRuntimeOwner(paths, os.Getuid()),
			Chown: func(path string, uid, gid int) error {
				if path != paths.SocketPath || uid != os.Getuid() || gid != -1 {
					return errors.New("unexpected chown")
				}
				chowned <- struct{}{}
				return nil
			},
		})
	}()
	select {
	case <-chowned:
	case <-time.After(2 * time.Second):
		t.Fatal("ServeRuntime() did not create and chown the socket")
	}
	cancel()
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("ServeRuntime() error = %v", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("ServeRuntime() did not stop after cancellation")
	}
	if _, err := os.Lstat(paths.SocketPath); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("socket remains after shutdown: %v", err)
	}
}

func TestServeRuntimeRefusesUnsafeStaleSocket(t *testing.T) {
	profile, paths := runtimeFixture(t, InstallModeSourceDevelopment)
	writeRuntimeEnrollment(t, paths, os.Getuid())
	if err := os.MkdirAll(paths.RuntimeParent, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(paths.SocketPath, []byte("not a socket"), 0o600); err != nil {
		t.Fatal(err)
	}
	err := ServeRuntime(context.Background(), ServeRuntimeOptions{
		Profile:      profile,
		Paths:        paths,
		EffectiveUID: func() int { return os.Getuid() },
		OwnerUID:     simulatedRuntimeOwner(paths, os.Getuid()),
	})
	if err == nil {
		t.Fatal("ServeRuntime() removed a non-socket runtime entry")
	}
	if _, statErr := os.Stat(paths.SocketPath); statErr != nil {
		t.Fatalf("unsafe runtime entry was removed: %v", statErr)
	}
}

func TestPrepareRuntimeParentNormalizesLaunchdUmaskMode(t *testing.T) {
	profile, paths := runtimeFixture(t, InstallModeSourceDevelopment)
	if err := os.Mkdir(paths.RuntimeParent, 0o700); err != nil {
		t.Fatal(err)
	}
	err := prepareRuntimeParent(ServeRuntimeOptions{
		Profile: profile,
		Paths:   paths,
		OwnerUID: func(string, os.FileInfo) (int, error) {
			return 0, nil
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	info, err := os.Lstat(paths.RuntimeParent)
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0o755 {
		t.Fatalf("runtime parent mode = %04o, want 0755", info.Mode().Perm())
	}
}

func runtimeFixture(t *testing.T, mode InstallMode) (RuntimeProfile, RuntimePaths) {
	t.Helper()
	root, err := os.MkdirTemp("/tmp", "cd-runtime-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(root) })
	profile, paths, err := LoadRuntimeProfile(RuntimeProfileOptions{GOOS: "linux", InstallMode: mode, FilesystemRoot: root})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(paths.StateParent, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Dir(paths.RuntimeParent), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Dir(paths.HostsPath), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(paths.HostsPath, []byte("127.0.0.1 localhost\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	for path, mode := range map[string]os.FileMode{paths.HelperPath: 0o755, paths.ServicePath: 0o644} {
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(filepath.Base(path)+"\n"), mode); err != nil {
			t.Fatal(err)
		}
	}
	return profile, paths
}

func writeRuntimeEnrollment(t *testing.T, paths RuntimePaths, uid int) {
	t.Helper()
	receipt := EnrollmentReceipt{InstallationID: "runtime-test", AuthorizedUID: uid, LoopbackCIDR: "127.80.0.0/16", HelperPath: paths.HelperPath, Authority: "test authority", ProtocolVersion: ProtocolVersion}
	if err := createEnrollmentReceipt(paths.EnrollmentReceiptPath, receipt); err != nil {
		t.Fatal(err)
	}
	state := receiptState{
		InstallationID: "runtime-test", AuthorizedUID: uid, LoopbackCIDR: "127.80.0.0/16",
		ServiceArtifacts: []artifactReceipt{
			{Path: paths.HelperPath, ContentDigest: digestFileForTest(t, paths.HelperPath)},
			{Path: paths.ServicePath, ContentDigest: digestFileForTest(t, paths.ServicePath)},
		},
	}
	writeUninstallReceipt(t, paths.ReceiptPath, state)
}

func digestFileForTest(t *testing.T, path string) string {
	t.Helper()
	contents, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return digestBytes(contents)
}

func simulatedRuntimeOwner(paths RuntimePaths, enrolledUID int) func(string, os.FileInfo) (int, error) {
	return func(path string, _ os.FileInfo) (int, error) {
		if path == paths.SocketPath {
			return enrolledUID, nil
		}
		return 0, nil
	}
}

func netListenUnix(path string) (interface{ Close() error }, error) {
	listener, err := net.ListenUnix("unix", &net.UnixAddr{Name: path, Net: "unix"})
	if err != nil {
		return nil, err
	}
	listener.SetUnlinkOnClose(false)
	return listener, nil
}
