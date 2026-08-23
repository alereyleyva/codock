package hosthelper

import (
	"bytes"
	"os"
	"os/exec"
	"os/user"
	"path/filepath"
	"strings"
	"testing"
)

func TestReplaceHostsFilePreservesDarwinExtendedAttributesAndACLs(t *testing.T) {
	path := filepath.Join(t.TempDir(), "hosts")
	original := []byte("127.0.0.1 localhost\n")
	if err := os.WriteFile(path, original, 0o640); err != nil {
		t.Fatal(err)
	}
	if output, err := exec.Command("/usr/bin/xattr", "-w", "com.codock.test", "preserved", path).CombinedOutput(); err != nil {
		t.Fatalf("set xattr: %v: %s", err, output)
	}
	account, err := user.Current()
	if err != nil {
		t.Fatal(err)
	}
	acl := account.Username + " allow read"
	if output, err := exec.Command("/bin/chmod", "+a", acl, path).CombinedOutput(); err != nil {
		t.Fatalf("set ACL: %v: %s", err, output)
	}
	_, metadata, err := readHostsFile(path)
	if err != nil {
		t.Fatal(err)
	}
	replacement := []byte("127.0.0.1 localhost loopback\n")
	if err := replaceHostsFile(path, original, replacement, metadata); err != nil {
		t.Fatal(err)
	}
	xattr, err := exec.Command("/usr/bin/xattr", "-p", "com.codock.test", path).Output()
	if err != nil || !bytes.Equal(bytes.TrimSpace(xattr), []byte("preserved")) {
		t.Fatalf("xattr = %q, error = %v", xattr, err)
	}
	listing, err := exec.Command("/bin/ls", "-led", path).Output()
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(listing), acl) {
		t.Fatalf("ACL was not preserved: %s", listing)
	}
}
