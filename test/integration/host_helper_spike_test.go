//go:build integration

package integration_test

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net"
	"net/http"
	"net/netip"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"sync"
	"testing"
	"time"

	"github.com/alereyleyva/codock/internal/hosthelper"
)

const hostHelperSpikeInstallationID = "01JHOSTHELPERSPIKE"

func TestHostHelperSpikePackageTrustAndAdministratorEnrollment(t *testing.T) {
	root := t.TempDir()
	paths, err := hosthelper.ResolveInstalledArtifactPaths(root)
	if err != nil {
		t.Fatal(err)
	}
	for path, mode := range map[string]os.FileMode{paths.Helper: 0o755, paths.Service: 0o644} {
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte("trusted package artifact\n"), mode); err != nil {
			t.Fatal(err)
		}
	}
	trust := hosthelper.InstalledTrustOptions{
		Paths:                   paths,
		RequiredOwnerUID:        os.Geteuid(),
		ExpectedInstallationID:  hostHelperSpikeInstallationID,
		ExpectedProtocolVersion: hosthelper.ProtocolVersion,
		ExpectedAuthority:       "Codock integration authority",
		ExpectedPackage:         "codock-host-helper",
	}
	if runtime.GOOS == "darwin" {
		trust.SignerRecords = map[string]hosthelper.SignerRecord{}
		for _, path := range []string{paths.Helper, paths.Service} {
			trust.SignerRecords[path] = hosthelper.SignerRecord{Trusted: true, Authority: trust.ExpectedAuthority, InstallationID: hostHelperSpikeInstallationID, ProtocolVersion: hosthelper.ProtocolVersion}
		}
	} else {
		trust.PackageRecords = map[string]hosthelper.PackageRecord{}
		for _, path := range []string{paths.Helper, paths.Service} {
			trust.PackageRecords[path] = hosthelper.PackageRecord{Trusted: true, Package: trust.ExpectedPackage, Authority: trust.ExpectedAuthority, InstallationID: hostHelperSpikeInstallationID, ProtocolVersion: hosthelper.ProtocolVersion}
		}
	}
	if _, err := hosthelper.VerifyInstalledArtifacts(trust); err != nil {
		t.Fatalf("VerifyInstalledArtifacts() error = %v", err)
	}
	if runtime.GOOS == "darwin" {
		record := trust.SignerRecords[paths.Helper]
		record.Trusted = false
		trust.SignerRecords[paths.Helper] = record
	} else {
		record := trust.PackageRecords[paths.Helper]
		record.Trusted = false
		trust.PackageRecords[paths.Helper] = record
	}
	if _, err := hosthelper.VerifyInstalledArtifacts(trust); err == nil {
		t.Fatal("VerifyInstalledArtifacts() accepted an untrusted package artifact")
	}

	receiptRoot := t.TempDir()
	options := hosthelper.EnrollmentOptions{
		ReceiptRoot: receiptRoot,
		ReceiptPath: filepath.Join(receiptRoot, "receipts.json"),
		HelperPath:  paths.Helper,
		ServicePath: paths.Service,
		Authority:   "administrator authority limited to the Codock host API",
		Output:      &bytes.Buffer{},
		LookupAccount: func(uid int) (hosthelper.LocalAccount, error) {
			return hosthelper.LocalAccount{UID: uid, Username: "integration-user", Local: true}, nil
		},
		EffectiveUID: func() int { return 1000 },
		OwnerUID:     func(string, os.FileInfo) (int, error) { return 0, nil },
	}
	activationCalls := 0
	options.ActivateService = func() error {
		activationCalls++
		return nil
	}
	arguments := []string{"--installation", hostHelperSpikeInstallationID, "--uid", strconv.Itoa(os.Getuid()), "--loopback-cidr", "127.80.0.0/16"}
	if err := hosthelper.Enroll(arguments, options); err == nil {
		t.Fatal("Enroll() accepted enrollment without administrator authority")
	}
	options.EffectiveUID = func() int { return 0 }
	if err := hosthelper.Enroll(arguments, options); err != nil {
		t.Fatalf("Enroll() error = %v", err)
	}
	receiptPath := filepath.Join(receiptRoot, hosthelper.EnrollmentReceiptFilename)
	receipt, err := hosthelper.ReadEnrollmentReceipt(receiptPath)
	if err != nil {
		t.Fatal(err)
	}
	if receipt.AuthorizedUID != os.Getuid() || receipt.InstallationID != hostHelperSpikeInstallationID || receipt.LoopbackCIDR != "127.80.0.0/16" {
		t.Fatalf("enrollment receipt = %+v", receipt)
	}
	if err := hosthelper.Enroll(arguments, options); err != nil {
		t.Fatalf("idempotent enrollment error = %v", err)
	}
	if activationCalls != 2 {
		t.Fatalf("service activation calls = %d, want 2", activationCalls)
	}
}

func TestHostHelperSpikePeerAuthenticationDescriptorHostsInterruptionAndUninstall(t *testing.T) {
	root := t.TempDir()
	hostsPath := filepath.Join(root, "hosts")
	receiptPath := filepath.Join(root, "receipts.json")
	initialHosts := []byte("127.0.0.1 localhost\n# retained by host-helper spike\n")
	if err := os.WriteFile(hostsPath, initialHosts, 0o644); err != nil {
		t.Fatal(err)
	}
	socketRoot, err := os.MkdirTemp("/tmp", "cd-hh-spike-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(socketRoot) })
	socketPath := filepath.Join(socketRoot, "helper.sock")
	options := hosthelper.ServerOptions{
		SocketPath:     socketPath,
		HostsPath:      hostsPath,
		ReceiptPath:    receiptPath,
		InstallationID: hostHelperSpikeInstallationID,
		AuthorizedUID:  os.Getuid(),
		LoopbackCIDR:   netip.MustParsePrefix("127.80.0.0/16"),
		CommandRunner:  spikeCommandRunner{},
	}

	_, stop := startSpikeHostHelper(t, options)
	assertMode(t, socketPath, 0o600)
	assertMode(t, receiptPath, 0o600)

	client := dialSpikeHostHelper(t, socketPath)
	port := availableSpikePort(t)
	record := hosthelper.HostRecord{Address: "127.0.0.1", Hostname: "db.spike.dev.test", ListenerID: "endpoint:db", PublicPort: port, Transport: hosthelper.TransportTCP}
	if _, err := client.ReconcileHosts(context.Background(), hosthelper.HostsRequest{InstallationID: hostHelperSpikeInstallationID, Generation: 1, Records: []hosthelper.HostRecord{record}}); err != nil {
		t.Fatalf("ReconcileHosts() error = %v", err)
	}
	if _, err := client.ReconcileLoopback(context.Background(), hosthelper.LoopbackRequest{InstallationID: hostHelperSpikeInstallationID, Generation: 1, Addresses: []string{"127.0.0.1"}}); err != nil {
		t.Fatalf("ReconcileLoopback() error = %v", err)
	}
	listener, metadata, err := client.AcquireListener(context.Background(), hosthelper.ListenerRequest{
		InstallationID: hostHelperSpikeInstallationID,
		Generation:     1,
		ListenerID:     record.ListenerID,
		Purpose:        hosthelper.ListenerPurposeTCPEndpoint,
		Address:        record.Address,
		Port:           record.PublicPort,
		Transport:      record.Transport,
		Hostname:       record.Hostname,
	})
	if err != nil {
		t.Fatalf("AcquireListener() error = %v", err)
	}
	if metadata.ReceiptID == "" || metadata.Port != port {
		t.Fatalf("listener metadata = %+v", metadata)
	}
	accepted := make(chan error, 1)
	go func() {
		connection, acceptErr := listener.Accept()
		if acceptErr == nil {
			_, acceptErr = connection.Write([]byte("descriptor transferred\n"))
			_ = connection.Close()
		}
		accepted <- acceptErr
	}()
	connection, err := net.DialTimeout("tcp4", net.JoinHostPort(record.Address, strconv.Itoa(port)), time.Second)
	if err != nil {
		t.Fatal(err)
	}
	transferred := make([]byte, 23)
	if _, err := io.ReadFull(connection, transferred); err != nil {
		t.Fatal(err)
	}
	_ = connection.Close()
	_ = listener.Close()
	if err := <-accepted; err != nil {
		t.Fatal(err)
	}
	if string(transferred) != "descriptor transferred\n" {
		t.Fatalf("descriptor listener response = %q", transferred)
	}

	readerDone := make(chan struct{})
	readerErrors := make(chan error, 1)
	go observeCompleteHostsTransactions(hostsPath, hostHelperSpikeInstallationID, readerDone, readerErrors)
	var finalRecords []hosthelper.HostRecord
	for generation := int64(2); generation <= 20; generation++ {
		finalRecords = []hosthelper.HostRecord{{Address: "127.0.0.1", Hostname: "web-" + strconv.FormatInt(generation, 10) + ".spike.dev.test"}}
		if _, err := client.ReconcileHosts(context.Background(), hosthelper.HostsRequest{InstallationID: hostHelperSpikeInstallationID, Generation: generation, Records: finalRecords}); err != nil {
			close(readerDone)
			t.Fatal(err)
		}
	}
	close(readerDone)
	if err := <-readerErrors; err != nil {
		t.Fatal(err)
	}
	client.Close()
	stop()

	_, stopRestarted := startSpikeHostHelper(t, options)
	defer stopRestarted()
	client = dialSpikeHostHelper(t, socketPath)
	defer client.Close()
	resumed, err := client.ReconcileHosts(context.Background(), hosthelper.HostsRequest{InstallationID: hostHelperSpikeInstallationID, Generation: 20, Records: finalRecords})
	if err != nil {
		t.Fatalf("resumed ReconcileHosts() error = %v", err)
	}
	if resumed.Changed {
		t.Fatal("resumed host transaction duplicated an already committed change")
	}
	result, err := client.Uninstall(context.Background(), 20)
	if err != nil {
		t.Fatalf("Uninstall() error = %v", err)
	}
	if result.Status != hosthelper.UninstallStatusRemoved || !result.ReceiptRemoved || len(result.Conflicts) != 0 {
		t.Fatalf("Uninstall() = %+v", result)
	}
	contents, err := os.ReadFile(hostsPath)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(contents, initialHosts) {
		t.Fatalf("hosts after uninstall = %q", contents)
	}
	if _, err := os.Lstat(receiptPath); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("receipt after uninstall error = %v", err)
	}
}

func TestHostHelperSpikeRejectsUnauthorizedSubprocessPeer(t *testing.T) {
	root := t.TempDir()
	hostsPath := filepath.Join(root, "hosts")
	if err := os.WriteFile(hostsPath, []byte("127.0.0.1 localhost\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	socketRoot, err := os.MkdirTemp("/tmp", "cd-hh-peer-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(socketRoot) })
	socketPath := filepath.Join(socketRoot, "helper.sock")
	_, stop := startSpikeHostHelper(t, hosthelper.ServerOptions{
		SocketPath: socketPath, HostsPath: hostsPath, ReceiptPath: filepath.Join(root, "receipts.json"),
		InstallationID: hostHelperSpikeInstallationID, AuthorizedUID: os.Getuid() + 1,
		LoopbackCIDR: netip.MustParsePrefix("127.80.0.0/16"), CommandRunner: spikeCommandRunner{},
	})
	defer stop()
	if err := os.Chmod(socketPath, 0o666); err != nil {
		t.Fatal(err)
	}
	status, err := runSecurityAPISubprocess(-1, socketPath, "/v1/hosts/reconcile", `{"installation_id":"01JHOSTHELPERSPIKE","generation":0,"records":[]}`)
	if err != nil {
		t.Fatal(err)
	}
	if status != http.StatusUnauthorized {
		t.Fatalf("unauthorized subprocess status = %d", status)
	}
}

func startSpikeHostHelper(t *testing.T, options hosthelper.ServerOptions) (*hosthelper.Server, func()) {
	t.Helper()
	server, err := hosthelper.NewServer(options)
	if err != nil {
		t.Fatal(err)
	}
	serveErrors := make(chan error, 1)
	go func() { serveErrors <- server.Serve() }()
	var once sync.Once
	stop := func() {
		once.Do(func() {
			_ = server.Close()
			select {
			case err := <-serveErrors:
				if err != nil && !errors.Is(err, http.ErrServerClosed) && !errors.Is(err, net.ErrClosed) {
					t.Errorf("host-helper Serve() error = %v", err)
				}
			case <-time.After(time.Second):
				t.Error("host-helper server did not stop")
			}
		})
	}
	t.Cleanup(stop)
	return server, stop
}

func dialSpikeHostHelper(t *testing.T, socketPath string) *hosthelper.Client {
	t.Helper()
	client, err := hosthelper.Dial(context.Background(), hosthelper.ClientOptions{
		SocketPath: socketPath, InstallationID: hostHelperSpikeInstallationID, Timeout: 2 * time.Second,
		OwnerUID: func(path string, _ os.FileInfo) (int, error) {
			if path == socketPath {
				return os.Getuid(), nil
			}
			return 0, nil
		},
		PeerUID: func(net.Conn) (int, error) { return 0, nil },
	})
	if err != nil {
		t.Fatal(err)
	}
	return client
}

func availableSpikePort(t *testing.T) int {
	t.Helper()
	listener, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	port := listener.Addr().(*net.TCPAddr).Port
	if err := listener.Close(); err != nil {
		t.Fatal(err)
	}
	return port
}

func observeCompleteHostsTransactions(path, installationID string, done <-chan struct{}, result chan<- error) {
	begin := []byte("# BEGIN CODOCK " + installationID)
	end := []byte("# END CODOCK " + installationID)
	for {
		contents, err := os.ReadFile(path)
		if err != nil {
			result <- err
			return
		}
		if bytes.Count(contents, begin) != 1 || bytes.Count(contents, end) != 1 || bytes.Index(contents, begin) > bytes.Index(contents, end) || !bytes.HasSuffix(contents, []byte("\n")) {
			result <- errors.New("observed a partial hosts transaction")
			return
		}
		select {
		case <-done:
			result <- nil
			return
		default:
		}
	}
}

func assertMode(t *testing.T, path string, want os.FileMode) {
	t.Helper()
	info, err := os.Lstat(path)
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != want {
		t.Fatalf("%s mode = %#o, want %#o", path, info.Mode().Perm(), want)
	}
}

type spikeCommandRunner struct{}

func (spikeCommandRunner) Run(context.Context, string, ...string) ([]byte, error) {
	return []byte("inet 127.0.0.1 local 127.0.0.0/8 dev lo\n"), nil
}

var _ hosthelper.CommandRunner = spikeCommandRunner{}
