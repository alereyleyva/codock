package hosthelper

import (
	"context"
	"net"
	"net/netip"
	"os"
	"path/filepath"
	"testing"
)

func TestDialRequiresTrustedParentSocketAndServerPeer(t *testing.T) {
	root, err := os.MkdirTemp("/tmp", "cd-client-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(root) })
	hostsPath := filepath.Join(root, "hosts")
	if err := os.WriteFile(hostsPath, []byte("127.0.0.1 localhost\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	socketPath := filepath.Join(root, "helper.sock")
	server, err := NewServer(ServerOptions{
		SocketPath: socketPath, HostsPath: hostsPath, ReceiptPath: filepath.Join(root, "receipts.json"),
		InstallationID: "client-security", AuthorizedUID: os.Getuid(), LoopbackCIDR: netip.MustParsePrefix("127.80.0.0/16"),
	})
	if err != nil {
		t.Fatal(err)
	}
	serveResult := make(chan error, 1)
	go func() { serveResult <- server.Serve() }()
	t.Cleanup(func() {
		_ = server.Close()
		<-serveResult
	})

	ownerUID := func(path string, _ os.FileInfo) (int, error) {
		if path == socketPath {
			return os.Getuid(), nil
		}
		return 0, nil
	}
	options := ClientOptions{SocketPath: socketPath, InstallationID: "client-security", OwnerUID: ownerUID, PeerUID: func(net.Conn) (int, error) { return 0, nil }}
	client, err := Dial(context.Background(), options)
	if err != nil {
		t.Fatalf("Dial() error = %v", err)
	}
	client.Close()

	options.OwnerUID = func(string, os.FileInfo) (int, error) { return os.Getuid() + 1, nil }
	if _, err := Dial(context.Background(), options); err == nil {
		t.Fatal("Dial() accepted an untrusted parent or socket owner")
	}
	options.OwnerUID = ownerUID
	options.PeerUID = func(net.Conn) (int, error) { return 501, nil }
	if _, err := Dial(context.Background(), options); err == nil {
		t.Fatal("Dial() accepted a non-root server peer")
	}
	if err := os.Chmod(socketPath, 0o660); err != nil {
		t.Fatal(err)
	}
	options.PeerUID = func(net.Conn) (int, error) { return 0, nil }
	if _, err := Dial(context.Background(), options); err == nil {
		t.Fatal("Dial() accepted a writable socket")
	}
}
