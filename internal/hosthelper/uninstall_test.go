package hosthelper

import (
	"context"
	"encoding/json"
	"errors"
	"net/netip"
	"os"
	"path/filepath"
	"reflect"
	"testing"
)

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
		BeforeReceiptRemoval: func() { calls = append(calls, "receipt") },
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
