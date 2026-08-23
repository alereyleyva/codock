package hosthelper

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"testing"
)

func TestVerifyInstalledPackageUsesDpkgOwnershipAndStatus(t *testing.T) {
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
	runner := &linuxPackageCommandRunnerStub{outputs: [][]byte{
		[]byte("codock: " + paths.Helper + "\n"),
		[]byte("codock: " + paths.Service + "\n"),
		[]byte("installed\tcodock\t1.2.3\n"),
	}}
	identity, err := VerifyInstalledPackage(context.Background(), PackageTrustOptions{
		FilesystemRoot: root, ExpectedVersion: "1.2.3", ExpectedAuthority: "0123456789ABCDEF0123456789ABCDEF01234567",
		RequiredOwnerUID: os.Geteuid(), Runner: runner,
	})
	if err != nil {
		t.Fatal(err)
	}
	if identity.Name != LinuxPackageName || identity.Version != "1.2.3" {
		t.Fatalf("identity = %#v", identity)
	}
	want := []linuxPackageCommand{
		{name: "/usr/bin/dpkg-query", arguments: []string{"--search", paths.Helper}},
		{name: "/usr/bin/dpkg-query", arguments: []string{"--search", paths.Service}},
		{name: "/usr/bin/dpkg-query", arguments: []string{"--show", "--showformat=${db:Status-Status}\t${binary:Package}\t${Version}\n", LinuxPackageName}},
	}
	if !slices.EqualFunc(runner.commands, want, func(left, right linuxPackageCommand) bool {
		return left.name == right.name && slices.Equal(left.arguments, right.arguments)
	}) {
		t.Fatalf("commands = %#v, want %#v", runner.commands, want)
	}
}

type linuxPackageCommand struct {
	name      string
	arguments []string
}

type linuxPackageCommandRunnerStub struct {
	commands []linuxPackageCommand
	outputs  [][]byte
}

func (runner *linuxPackageCommandRunnerStub) Run(_ context.Context, name string, arguments ...string) ([]byte, error) {
	runner.commands = append(runner.commands, linuxPackageCommand{name: name, arguments: slices.Clone(arguments)})
	index := len(runner.commands) - 1
	if index >= len(runner.outputs) {
		return nil, fmt.Errorf("unexpected command %s", name)
	}
	return runner.outputs[index], nil
}
