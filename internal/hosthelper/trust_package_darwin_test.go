package hosthelper

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"testing"
)

func TestVerifyInstalledPackageUsesCodeSignatureAndInstallerReceipts(t *testing.T) {
	root := t.TempDir()
	paths, err := ResolveInstalledArtifactPaths(root)
	if err != nil {
		t.Fatal(err)
	}
	for path, mode := range map[string]os.FileMode{paths.Helper: 0o755, paths.Service: 0o644} {
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(filepath.Base(path)), mode); err != nil {
			t.Fatal(err)
		}
	}
	runner := &packageCommandRunnerStub{outputs: [][]byte{
		{},
		[]byte("pkgid: com.codock.host-helper.pkg\npkg-version: 1.2.3\n"),
		[]byte("pkgid: com.codock.host-helper.pkg\npkg-version: 1.2.3\n"),
		[]byte("package-id: com.codock.host-helper.pkg\nversion: 1.2.3\n"),
	}}
	identity, err := VerifyInstalledPackage(context.Background(), PackageTrustOptions{
		FilesystemRoot:    root,
		ExpectedVersion:   "1.2.3",
		ExpectedAuthority: "ABCDE12345",
		RequiredOwnerUID:  os.Geteuid(),
		Runner:            runner,
	})
	if err != nil {
		t.Fatal(err)
	}
	if identity.Name != DarwinPackageIdentifier || identity.Version != "1.2.3" || identity.Authority != "ABCDE12345" {
		t.Fatalf("identity = %#v", identity)
	}
	wantCommands := []packageCommand{
		{name: "/usr/bin/codesign", arguments: []string{"--verify", "--strict", "--verbose=2", "--test-requirement", `=anchor apple generic and identifier "com.codock.host-helper" and certificate leaf[subject.OU] = "ABCDE12345" and certificate leaf[field.1.2.840.113635.100.6.1.13] exists`, paths.Helper}},
		{name: "/usr/sbin/pkgutil", arguments: []string{"--file-info", paths.Helper}},
		{name: "/usr/sbin/pkgutil", arguments: []string{"--file-info", paths.Service}},
		{name: "/usr/sbin/pkgutil", arguments: []string{"--pkg-info", DarwinPackageIdentifier}},
	}
	if !slices.EqualFunc(runner.commands, wantCommands, func(left, right packageCommand) bool {
		return left.name == right.name && slices.Equal(left.arguments, right.arguments)
	}) {
		t.Fatalf("commands = %#v, want %#v", runner.commands, wantCommands)
	}
}

func TestVerifyInstalledPackageRejectsMismatchedReceiptVersion(t *testing.T) {
	root := t.TempDir()
	paths, err := ResolveInstalledArtifactPaths(root)
	if err != nil {
		t.Fatal(err)
	}
	for path, mode := range map[string]os.FileMode{paths.Helper: 0o755, paths.Service: 0o644} {
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte("artifact"), mode); err != nil {
			t.Fatal(err)
		}
	}
	runner := &packageCommandRunnerStub{outputs: [][]byte{
		{},
		[]byte("pkgid: com.codock.host-helper.pkg\npkg-version: 1.2.3\n"),
		[]byte("pkgid: com.codock.host-helper.pkg\npkg-version: 9.9.9\n"),
	}}
	if _, err := VerifyInstalledPackage(context.Background(), PackageTrustOptions{
		FilesystemRoot: root, ExpectedVersion: "1.2.3", ExpectedAuthority: "ABCDE12345",
		RequiredOwnerUID: os.Geteuid(), Runner: runner,
	}); err == nil {
		t.Fatal("VerifyInstalledPackage() accepted a mismatched service receipt")
	}
}

type packageCommand struct {
	name      string
	arguments []string
}

type packageCommandRunnerStub struct {
	commands []packageCommand
	outputs  [][]byte
	errors   []error
}

func (runner *packageCommandRunnerStub) Run(_ context.Context, name string, arguments ...string) ([]byte, error) {
	runner.commands = append(runner.commands, packageCommand{name: name, arguments: slices.Clone(arguments)})
	index := len(runner.commands) - 1
	if index >= len(runner.outputs) {
		return nil, fmt.Errorf("unexpected command %s", name)
	}
	var err error
	if index < len(runner.errors) {
		err = runner.errors[index]
	}
	return runner.outputs[index], err
}
