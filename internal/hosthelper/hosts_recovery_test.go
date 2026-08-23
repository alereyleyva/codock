package hosthelper

import (
	"net/netip"
	"os"
	"path/filepath"
	"testing"
)

func TestHostsReconcileFinalizesPendingReceiptAfterPublishedReplacement(t *testing.T) {
	root := t.TempDir()
	hostsPath := filepath.Join(root, "hosts")
	receiptPath := filepath.Join(root, "receipts.json")
	original := []byte("127.0.0.1 localhost\n")
	if err := os.WriteFile(hostsPath, original, 0o644); err != nil {
		t.Fatal(err)
	}
	prefix := netip.MustParsePrefix("127.80.0.0/16")
	store, err := openReceiptStore(receiptPath, "installation-1", os.Getuid(), prefix)
	if err != nil {
		t.Fatal(err)
	}
	records := []HostRecord{{Hostname: "db.payments.dev.test", Address: "127.80.0.2", ListenerID: "endpoint:listener-1", PublicPort: 5432, Transport: TransportTCP}}
	desiredDigest, err := digestJSON(records)
	if err != nil {
		t.Fatal(err)
	}
	block := renderHostsBlock("installation-1", records)
	replacement := append(append([]byte(nil), original...), block...)
	next := hostsReceipt{
		ReceiptID: "receipt-1", Generation: 1, DesiredDigest: desiredDigest,
		BlockDigest: digestBytes(block), ContentDigest: digestBytes(replacement), Records: records,
	}
	store.state.PendingHosts = &pendingHostsReceipt{PreviousContentDigest: digestBytes(original), Next: next}
	if err := store.save(); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(hostsPath, replacement, 0o644); err != nil {
		t.Fatal(err)
	}
	manager := hostsManager{path: hostsPath, installationID: "installation-1", loopbackCIDR: prefix, store: store}
	result, err := manager.reconcile(HostsRequest{InstallationID: "installation-1", Generation: 1, Records: records})
	if err != nil {
		t.Fatal(err)
	}
	if result.Changed || result.ReceiptID != "receipt-1" {
		t.Fatalf("result = %#v", result)
	}
	if store.state.PendingHosts != nil || store.state.Hosts == nil || store.state.Hosts.ReceiptID != "receipt-1" {
		t.Fatalf("receipt state = %#v", store.state)
	}
}

func TestHostsReconcileClearsPendingReceiptWhenReplacementWasNotPublished(t *testing.T) {
	root := t.TempDir()
	hostsPath := filepath.Join(root, "hosts")
	receiptPath := filepath.Join(root, "receipts.json")
	original := []byte("127.0.0.1 localhost\n")
	if err := os.WriteFile(hostsPath, original, 0o644); err != nil {
		t.Fatal(err)
	}
	prefix := netip.MustParsePrefix("127.80.0.0/16")
	store, err := openReceiptStore(receiptPath, "installation-1", os.Getuid(), prefix)
	if err != nil {
		t.Fatal(err)
	}
	records := []HostRecord{{Hostname: "api.payments.dev.test", Address: "127.0.0.1"}}
	desiredDigest, err := digestJSON(records)
	if err != nil {
		t.Fatal(err)
	}
	block := renderHostsBlock("installation-1", records)
	replacement := append(append([]byte(nil), original...), block...)
	store.state.PendingHosts = &pendingHostsReceipt{PreviousContentDigest: digestBytes(original), Next: hostsReceipt{
		ReceiptID: "receipt-1", Generation: 1, DesiredDigest: desiredDigest,
		BlockDigest: digestBytes(block), ContentDigest: digestBytes(replacement), Records: records,
	}}
	if err := store.save(); err != nil {
		t.Fatal(err)
	}
	manager := hostsManager{path: hostsPath, installationID: "installation-1", loopbackCIDR: prefix, store: store}
	result, err := manager.reconcile(HostsRequest{InstallationID: "installation-1", Generation: 1, Records: records})
	if err != nil {
		t.Fatal(err)
	}
	if !result.Changed || store.state.PendingHosts != nil || store.state.Hosts == nil {
		t.Fatalf("result = %#v, receipt state = %#v", result, store.state)
	}
	if contents, err := os.ReadFile(hostsPath); err != nil || digestBytes(contents) != digestBytes(replacement) {
		t.Fatalf("hosts contents digest = %s, error = %v", digestBytes(contents), err)
	}
}

func TestRejectExternalHostConflictsIsCaseInsensitive(t *testing.T) {
	content := managedHostsContent{before: []byte("127.0.0.1 API.Payments.Dev.Test\n")}
	records := []HostRecord{{Hostname: "api.payments.dev.test", Address: "127.0.0.1"}}
	if err := rejectExternalHostConflicts(content, records); err == nil {
		t.Fatal("case-insensitive external host conflict was accepted")
	}
}
