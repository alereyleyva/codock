package hosthelper

import (
	"context"
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"net/netip"
	"os"
	"path/filepath"
	"reflect"
	"testing"
	"time"
)

func TestServerStopsAuthorizationAndTerminatesAfterUninstallResponse(t *testing.T) {
	root, err := os.MkdirTemp("/tmp", "ch-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(root) })
	socketPath := filepath.Join(root, "helper.sock")
	hostsPath := filepath.Join(root, "hosts")
	receiptPath := filepath.Join(root, "receipts.json")
	enrollmentPath := filepath.Join(root, EnrollmentReceiptFilename)
	installationID := "installation-1"
	if err := os.WriteFile(hostsPath, []byte("127.0.0.1 localhost\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	writeUninstallReceipt(t, receiptPath, receiptState{InstallationID: installationID, AuthorizedUID: os.Getuid(), LoopbackCIDR: "127.80.0.0/16"})
	writeEnrollmentForUninstall(t, enrollmentPath, installationID)
	server, err := NewServer(ServerOptions{
		SocketPath: socketPath, HostsPath: hostsPath, ReceiptPath: receiptPath,
		InstallationID: installationID, AuthorizedUID: os.Getuid(), LoopbackCIDR: netip.MustParsePrefix("127.80.0.0/16"),
		HelperVersion: "test", InstallMode: InstallModeSourceDevelopment,
	})
	if err != nil {
		t.Fatal(err)
	}
	served := make(chan error, 1)
	go func() { served <- server.Serve() }()
	client, err := Dial(context.Background(), ClientOptions{
		SocketPath: socketPath, InstallationID: installationID, EnrolledUID: os.Getuid(),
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
	defer client.Close()
	result, err := client.Uninstall(context.Background(), 1)
	if err != nil {
		t.Fatalf("uninstall response: %v", err)
	}
	if !result.ReceiptRemoved {
		t.Fatalf("uninstall result = %#v", result)
	}
	if _, err := client.InspectInstallation(context.Background()); err == nil {
		t.Fatal("host helper authorized a request after successful uninstall")
	}
	select {
	case err := <-served:
		if !errors.Is(err, http.ErrServerClosed) {
			t.Fatalf("Serve() error = %v", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("host helper did not terminate after uninstall response")
	}
}

func TestServerFlushesUninstallResponseAndClosesSocketBeforeFinalCleanup(t *testing.T) {
	root, err := os.MkdirTemp("/tmp", "ch-final-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(root) })
	socketPath := filepath.Join(root, "helper.sock")
	hostsPath := filepath.Join(root, "hosts")
	receiptPath := filepath.Join(root, "receipts.json")
	enrollmentPath := filepath.Join(root, EnrollmentReceiptFilename)
	installationID := "installation-1"
	if err := os.WriteFile(hostsPath, []byte("127.0.0.1 localhost\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	writeUninstallReceipt(t, receiptPath, receiptState{InstallationID: installationID, AuthorizedUID: os.Getuid(), LoopbackCIDR: "127.80.0.0/16"})
	writeEnrollmentForUninstall(t, enrollmentPath, installationID)
	finalizing := make(chan error, 1)
	release := make(chan struct{})
	server, err := NewServer(ServerOptions{
		SocketPath: socketPath, HostsPath: hostsPath, ReceiptPath: receiptPath,
		InstallationID: installationID, AuthorizedUID: os.Getuid(), LoopbackCIDR: netip.MustParsePrefix("127.80.0.0/16"),
		FinalCleanup: func() error {
			_, statErr := os.Lstat(socketPath)
			finalizing <- statErr
			<-release
			return nil
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	served := make(chan error, 1)
	go func() { served <- server.Serve() }()
	client, err := Dial(context.Background(), ClientOptions{
		SocketPath: socketPath, InstallationID: installationID, EnrolledUID: os.Getuid(),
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
	result, err := client.Uninstall(context.Background(), 1)
	if err != nil || !result.ReceiptRemoved {
		t.Fatalf("Uninstall() = %#v, %v", result, err)
	}
	select {
	case statErr := <-finalizing:
		if !errors.Is(statErr, os.ErrNotExist) {
			t.Fatalf("socket existed when final cleanup started: %v", statErr)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("final cleanup did not start after the response")
	}
	close(release)
	select {
	case <-served:
	case <-time.After(2 * time.Second):
		t.Fatal("server did not finish final cleanup")
	}
}

func TestUninstallRemovesOnlyReceiptVerifiedArtifactsAndReceiptLast(t *testing.T) {
	root := t.TempDir()
	hostsPath := filepath.Join(root, "hosts")
	receiptPath := filepath.Join(root, "receipts.json")
	enrollmentPath := filepath.Join(root, EnrollmentReceiptFilename)
	servicePath := filepath.Join(root, "helper.service")
	installationID := "installation-1"
	records := []HostRecord{{Address: "127.0.0.1", Hostname: "api.dev.test"}}
	block := renderHostsBlock(installationID, records)
	hosts := append([]byte("127.0.0.1 localhost\n"), block...)
	if err := os.WriteFile(hostsPath, hosts, 0o644); err != nil {
		t.Fatal(err)
	}
	service := []byte("owned service\n")
	if err := os.WriteFile(servicePath, service, 0o600); err != nil {
		t.Fatal(err)
	}
	writeUninstallReceipt(t, receiptPath, receiptState{
		InstallationID: installationID, AuthorizedUID: os.Geteuid(), LoopbackCIDR: "127.80.0.0/16",
		Hosts:            &hostsReceipt{ReceiptID: "hosts-receipt", Generation: 20, DesiredDigest: mustDigestJSON(t, records), BlockDigest: digestBytes(block), ContentDigest: digestBytes(hosts), Records: records},
		Loopback:         &loopbackReceipt{ReceiptID: "alias-receipt", Generation: 20, DesiredDigest: mustDigestJSON(t, []string{"127.80.0.2"}), Addresses: []string{"127.80.0.2"}},
		Listeners:        []string{"http-gateway"},
		ServiceArtifacts: []artifactReceipt{{Path: servicePath, ContentDigest: digestBytes(service)}},
	})
	writeEnrollmentForUninstall(t, enrollmentPath, installationID)

	var calls []string
	result, err := Uninstall(context.Background(), UninstallOptions{
		ReceiptPath: receiptPath, EnrollmentReceiptPath: enrollmentPath, HostsPath: hostsPath,
		InstallationID: installationID, AuthorizedUID: os.Geteuid(), LoopbackCIDR: netip.MustParsePrefix("127.80.0.0/16"), Generation: 20,
		CloseListener: func(_ context.Context, id string) error { calls = append(calls, "listener:"+id); return nil },
		RemoveAliases: func(_ context.Context, aliases []string) error {
			calls = append(calls, "aliases:"+aliases[0])
			return nil
		},
		BeforeReceiptRemoval: func() {
			if _, err := os.Lstat(enrollmentPath); !errors.Is(err, os.ErrNotExist) {
				t.Fatalf("enrollment receipt remained before final receipt removal: %v", err)
			}
			if _, err := os.Lstat(receiptPath); err != nil {
				t.Fatalf("runtime receipt was not removed last: %v", err)
			}
			calls = append(calls, "receipt")
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	if result.Status != UninstallStatusRemoved || len(result.Conflicts) != 0 || !result.ReceiptRemoved {
		t.Fatalf("result = %#v", result)
	}
	if !reflect.DeepEqual(calls, []string{"listener:http-gateway", "aliases:127.80.0.2", "receipt"}) {
		t.Fatalf("calls = %v", calls)
	}
	if contents, err := os.ReadFile(hostsPath); err != nil || string(contents) != "127.0.0.1 localhost\n" {
		t.Fatalf("hosts = %q, %v", contents, err)
	}
	for _, path := range []string{servicePath, enrollmentPath, receiptPath} {
		if _, err := os.Lstat(path); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("artifact remains at %s: %v", path, err)
		}
	}
}

func TestReleaseUninstallLeavesPackageOwnedArtifacts(t *testing.T) {
	root := t.TempDir()
	hostsPath := filepath.Join(root, "hosts")
	receiptPath := filepath.Join(root, "receipts.json")
	enrollmentPath := filepath.Join(root, EnrollmentReceiptFilename)
	servicePath := filepath.Join(root, "helper.service")
	installationID := "installation-1"
	if err := os.WriteFile(hostsPath, []byte("127.0.0.1 localhost\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	service := []byte("package-owned service\n")
	if err := os.WriteFile(servicePath, service, 0o644); err != nil {
		t.Fatal(err)
	}
	writeUninstallReceipt(t, receiptPath, receiptState{
		InstallationID: installationID, AuthorizedUID: os.Geteuid(), LoopbackCIDR: "127.80.0.0/16",
		ServiceArtifacts: []artifactReceipt{{Path: servicePath, ContentDigest: digestBytes(service)}},
	})
	writeEnrollmentForUninstall(t, enrollmentPath, installationID)
	result, err := Uninstall(context.Background(), UninstallOptions{
		InstallMode: InstallModeRelease,
		ReceiptPath: receiptPath, EnrollmentReceiptPath: enrollmentPath, HostsPath: hostsPath,
		InstallationID: installationID, AuthorizedUID: os.Geteuid(), LoopbackCIDR: netip.MustParsePrefix("127.80.0.0/16"), Generation: 1,
	})
	if err != nil {
		t.Fatal(err)
	}
	if result.Status != UninstallStatusRemoved || !result.ReceiptRemoved {
		t.Fatalf("result = %#v", result)
	}
	if contents, err := os.ReadFile(servicePath); err != nil || !reflect.DeepEqual(contents, service) {
		t.Fatalf("package artifact = %q, error = %v", contents, err)
	}
}

func TestUninstallMakesPartialProgressAndRetainsReceiptForConflicts(t *testing.T) {
	root := t.TempDir()
	hostsPath := filepath.Join(root, "hosts")
	receiptPath := filepath.Join(root, "receipts.json")
	enrollmentPath := filepath.Join(root, EnrollmentReceiptFilename)
	servicePath := filepath.Join(root, "helper.service")
	installationID := "installation-1"
	records := []HostRecord{{Address: "127.0.0.1", Hostname: "api.dev.test"}}
	originalBlock := renderHostsBlock(installationID, records)
	modifiedHosts := []byte("127.0.0.1 localhost\n# BEGIN CODOCK installation-1\n127.80.0.9\tmodified.dev.test\n# END CODOCK installation-1\n")
	if err := os.WriteFile(hostsPath, modifiedHosts, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(servicePath, []byte("externally modified\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	writeUninstallReceipt(t, receiptPath, receiptState{
		InstallationID: installationID, AuthorizedUID: os.Geteuid(), LoopbackCIDR: "127.80.0.0/16",
		Hosts:            &hostsReceipt{ReceiptID: "hosts-receipt", Generation: 20, DesiredDigest: mustDigestJSON(t, records), BlockDigest: digestBytes(originalBlock), ContentDigest: digestBytes(append([]byte("127.0.0.1 localhost\n"), originalBlock...)), Records: records},
		Loopback:         &loopbackReceipt{ReceiptID: "alias-receipt", Generation: 20, DesiredDigest: mustDigestJSON(t, []string{"127.80.0.2"}), Addresses: []string{"127.80.0.2"}},
		ServiceArtifacts: []artifactReceipt{{Path: servicePath, ContentDigest: digestBytes([]byte("owned service\n"))}},
	})
	writeEnrollmentForUninstall(t, enrollmentPath, installationID)
	aliasCalls := 0
	result, err := Uninstall(context.Background(), UninstallOptions{
		ReceiptPath: receiptPath, EnrollmentReceiptPath: enrollmentPath, HostsPath: hostsPath,
		InstallationID: installationID, AuthorizedUID: os.Geteuid(), LoopbackCIDR: netip.MustParsePrefix("127.80.0.0/16"), Generation: 20,
		CloseListener: func(context.Context, string) error { return nil },
		RemoveAliases: func(context.Context, []string) error { aliasCalls++; return nil },
	})
	if err != nil {
		t.Fatal(err)
	}
	if result.Status != UninstallStatusResidual || len(result.Conflicts) != 2 || result.ReceiptRemoved || aliasCalls != 1 {
		t.Fatalf("result = %#v, alias calls = %d", result, aliasCalls)
	}
	if contents, _ := os.ReadFile(hostsPath); !reflect.DeepEqual(contents, modifiedHosts) {
		t.Fatalf("modified hosts were overwritten: %q", contents)
	}
	if _, err := os.Stat(receiptPath); err != nil {
		t.Fatalf("receipt was removed before conflicts were resolved: %v", err)
	}
	var persisted receiptState
	data, err := os.ReadFile(receiptPath)
	if err != nil || json.Unmarshal(data, &persisted) != nil {
		t.Fatal(err)
	}
	if persisted.Loopback != nil || persisted.Hosts == nil || len(persisted.ServiceArtifacts) != 1 {
		t.Fatalf("partial receipt state = %#v", persisted)
	}
}

func writeUninstallReceipt(t *testing.T, path string, receipt receiptState) {
	t.Helper()
	data, err := json.Marshal(receipt)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, append(data, '\n'), 0o600); err != nil {
		t.Fatal(err)
	}
}

func writeEnrollmentForUninstall(t *testing.T, path, installationID string) {
	t.Helper()
	receipt := EnrollmentReceipt{InstallationID: installationID, AuthorizedUID: os.Geteuid(), LoopbackCIDR: "127.80.0.0/16", HelperPath: filepath.Join(filepath.Dir(path), "helper"), Authority: "test", ProtocolVersion: ProtocolVersion}
	data, err := json.Marshal(receipt)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, append(data, '\n'), 0o600); err != nil {
		t.Fatal(err)
	}
}

func mustDigestJSON(t *testing.T, value any) string {
	t.Helper()
	digest, err := digestJSON(value)
	if err != nil {
		t.Fatal(err)
	}
	return digest
}
