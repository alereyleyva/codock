package support

import (
	"net"
	"path/filepath"
	"testing"
)

func UnixListener(t *testing.T) (net.Listener, string) {
	t.Helper()

	path := filepath.Join(t.TempDir(), "codock.sock")
	listener, err := net.Listen("unix", path)
	if err != nil {
		t.Fatalf("listen on Unix socket: %v", err)
	}
	t.Cleanup(func() { _ = listener.Close() })

	return listener, path
}
