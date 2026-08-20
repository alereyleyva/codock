package app

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/alereyleyva/codock/internal/hosthelper"
)

func TestServeHostHelperRunsTempRootWithInjectedSystemOperations(t *testing.T) {
	root, err := os.MkdirTemp("/tmp", "cd-app-helper-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(root) })
	profile, paths, err := hosthelper.LoadRuntimeProfile(hosthelper.RuntimeProfileOptions{GOOS: "linux", InstallMode: hosthelper.InstallModeSourceDevelopment, FilesystemRoot: root})
	if err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{paths.StateParent, filepath.Dir(paths.RuntimeParent), filepath.Dir(paths.HostsPath)} {
		if err := os.MkdirAll(path, 0o755); err != nil {
			t.Fatal(err)
		}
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
		if err := os.Chmod(path, mode); err != nil {
			t.Fatal(err)
		}
	}
	if err := hosthelper.Enroll([]string{"--installation", "app-runtime", "--uid", "501", "--loopback-cidr", "127.80.0.0/16"}, hosthelper.EnrollmentOptions{
		ReceiptRoot: paths.StateParent, ReceiptPath: paths.ReceiptPath, HelperPath: paths.HelperPath, ServicePath: paths.ServicePath, Authority: "app test", Output: &bytes.Buffer{},
		LookupAccount: func(uid int) (hosthelper.LocalAccount, error) {
			return hosthelper.LocalAccount{UID: uid, Username: "alice", Local: true}, nil
		},
		EffectiveUID: func() int { return 0 },
		OwnerUID:     func(string, os.FileInfo) (int, error) { return 0, nil },
	}); err != nil {
		t.Fatal(err)
	}

	ownerUID := func(path string, _ os.FileInfo) (int, error) {
		if path == paths.SocketPath {
			return 501, nil
		}
		return 0, nil
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	chowned := make(chan struct{}, 1)
	go func() {
		done <- ServeHostHelper(ctx, HostHelperOptions{
			Profile: profile, Paths: paths, EffectiveUID: func() int { return 0 }, OwnerUID: ownerUID,
			Chown: func(path string, uid, gid int) error {
				if path != paths.SocketPath || uid != 501 || gid != -1 {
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
		t.Fatal("ServeHostHelper() did not create the socket")
	}
	cancel()
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("ServeHostHelper() error = %v", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("ServeHostHelper() did not stop")
	}
}
