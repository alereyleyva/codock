package linux

import (
	"context"
	"errors"
	"os"
	"slices"
	"testing"
)

func TestServiceInstallSystemdUserUnit(t *testing.T) {
	files := newFakeFileSystem()
	commands := &fakeCommandRunner{}
	service, err := NewService(ServiceOptions{
		HomeDir:        "/home/alice",
		ExecutablePath: "/opt/Codock App/codock",
		LookupEnv:      serviceMapLookup(map[string]string{"XDG_CONFIG_HOME": "/config/alice"}),
		Files:          files,
		Commands:       commands,
	})
	if err != nil {
		t.Fatal(err)
	}

	mode, err := service.Install(context.Background())
	if err != nil {
		t.Fatalf("Install() error = %v", err)
	}
	if mode != SystemdUserMode {
		t.Fatalf("Install() mode = %q, want %q", mode, SystemdUserMode)
	}

	const servicePath = "/config/alice/systemd/user/codock.service"
	if !slices.Equal(files.directories, []directoryCall{{path: "/config/alice/systemd/user", mode: 0o700}}) {
		t.Fatalf("directories = %#v", files.directories)
	}
	written, ok := files.files[servicePath]
	if !ok {
		t.Fatalf("service definition %q was not written", servicePath)
	}
	if written.mode != 0o600 {
		t.Fatalf("service mode = %#o, want 0600", written.mode)
	}
	const want = `[Unit]
Description=Codock per-user daemon

[Service]
Type=simple
ExecStart="/opt/Codock App/codock" daemon run
Restart=on-failure
RestartSec=2

[Install]
WantedBy=default.target
`
	if string(written.content) != want {
		t.Fatalf("service definition:\n%s\nwant:\n%s", written.content, want)
	}
	wantCommands := []commandCall{
		{name: "systemctl", arguments: []string{"--user", "show-environment"}},
		{name: "systemctl", arguments: []string{"--user", "daemon-reload"}},
		{name: "systemctl", arguments: []string{"--user", "enable", "codock.service"}},
		{name: "systemctl", arguments: []string{"--user", "restart", "codock.service"}},
	}
	if !slices.EqualFunc(commands.calls, wantCommands, equalCommandCall) {
		t.Fatalf("commands = %#v, want %#v", commands.calls, wantCommands)
	}
}

func TestServiceInstallUsesDefaultXDGConfigHome(t *testing.T) {
	files := newFakeFileSystem()
	service, err := NewService(ServiceOptions{
		HomeDir:        "/home/alice",
		ExecutablePath: "/usr/bin/codock",
		LookupEnv:      serviceMapLookup(map[string]string{"XDG_CONFIG_HOME": "relative"}),
		Files:          files,
		Commands:       &fakeCommandRunner{},
	})
	if err != nil {
		t.Fatal(err)
	}

	if _, err := service.Install(context.Background()); err != nil {
		t.Fatal(err)
	}
	if _, ok := files.files["/home/alice/.config/systemd/user/codock.service"]; !ok {
		t.Fatalf("files = %#v", files.files)
	}
}

func TestServiceInstallFallsBackToForeground(t *testing.T) {
	files := newFakeFileSystem()
	commands := &fakeCommandRunner{results: []error{errors.New("systemd user manager is unavailable")}}
	service, err := NewService(ServiceOptions{
		HomeDir:        "/home/alice",
		ExecutablePath: "/usr/bin/codock",
		Files:          files,
		Commands:       commands,
	})
	if err != nil {
		t.Fatal(err)
	}

	mode, err := service.Install(context.Background())
	if err != nil {
		t.Fatalf("Install() error = %v", err)
	}
	if mode != ForegroundMode {
		t.Fatalf("Install() mode = %q, want %q", mode, ForegroundMode)
	}
	if len(files.files) != 0 || len(files.directories) != 0 {
		t.Fatalf("fallback changed files: %#v %#v", files.directories, files.files)
	}
	if err := service.RunForeground(context.Background()); err != nil {
		t.Fatalf("RunForeground() error = %v", err)
	}
	want := []commandCall{
		{name: "systemctl", arguments: []string{"--user", "show-environment"}},
		{name: "/usr/bin/codock", arguments: []string{"daemon", "run"}},
	}
	if !slices.EqualFunc(commands.calls, want, equalCommandCall) {
		t.Fatalf("commands = %#v, want %#v", commands.calls, want)
	}
}

func TestServiceRemoveSystemdUserUnit(t *testing.T) {
	files := newFakeFileSystem()
	commands := &fakeCommandRunner{}
	service, err := NewService(ServiceOptions{
		HomeDir:        "/home/alice",
		ExecutablePath: "/usr/bin/codock",
		Files:          files,
		Commands:       commands,
	})
	if err != nil {
		t.Fatal(err)
	}

	if err := service.Remove(context.Background()); err != nil {
		t.Fatalf("Remove() error = %v", err)
	}
	const servicePath = "/home/alice/.config/systemd/user/codock.service"
	if !slices.Equal(files.removed, []string{servicePath}) {
		t.Fatalf("removed = %#v, want %q", files.removed, servicePath)
	}
	want := []commandCall{
		{name: "systemctl", arguments: []string{"--user", "show-environment"}},
		{name: "systemctl", arguments: []string{"--user", "cat", "codock.service"}},
		{name: "systemctl", arguments: []string{"--user", "disable", "--now", "codock.service"}},
		{name: "systemctl", arguments: []string{"--user", "daemon-reload"}},
	}
	if !slices.EqualFunc(commands.calls, want, equalCommandCall) {
		t.Fatalf("commands = %#v, want %#v", commands.calls, want)
	}
}

func TestServiceRemovePreservesDefinitionWhenDisableFails(t *testing.T) {
	files := newFakeFileSystem()
	commands := &fakeCommandRunner{results: []error{nil, nil, errors.New("disable failed")}}
	service, err := NewService(ServiceOptions{
		HomeDir:        "/home/alice",
		ExecutablePath: "/usr/bin/codock",
		Files:          files,
		Commands:       commands,
	})
	if err != nil {
		t.Fatal(err)
	}

	if err := service.Remove(context.Background()); err == nil {
		t.Fatal("Remove() error = nil")
	}
	if len(files.removed) != 0 {
		t.Fatalf("removed = %#v", files.removed)
	}
}

func TestServiceRemoveWithoutSystemdUserManager(t *testing.T) {
	files := newFakeFileSystem()
	commands := &fakeCommandRunner{results: []error{errors.New("systemd user manager is unavailable")}}
	service, err := NewService(ServiceOptions{
		HomeDir:        "/home/alice",
		ExecutablePath: "/usr/bin/codock",
		Files:          files,
		Commands:       commands,
	})
	if err != nil {
		t.Fatal(err)
	}

	if err := service.Remove(context.Background()); err != nil {
		t.Fatalf("Remove() error = %v", err)
	}
	if !slices.Equal(files.removed, []string{"/home/alice/.config/systemd/user/codock.service"}) {
		t.Fatalf("removed = %#v", files.removed)
	}
}

func TestServiceRejectsUnsafeOptions(t *testing.T) {
	for _, options := range []ServiceOptions{
		{HomeDir: "home/alice", ExecutablePath: "/usr/bin/codock"},
		{HomeDir: "/home/alice", ExecutablePath: "codock"},
		{HomeDir: "/home/alice", ExecutablePath: "/usr/bin/codock\nOther"},
		{HomeDir: "/home/alice", ExecutablePath: "/usr/bin/codock", LookupEnv: serviceMapLookup(map[string]string{"XDG_CONFIG_HOME": "/config\x00escape"})},
	} {
		if _, err := NewService(options); err == nil {
			t.Fatalf("NewService(%#v) error = nil", options)
		}
	}
}

type directoryCall struct {
	path string
	mode os.FileMode
}

type writtenFile struct {
	content []byte
	mode    os.FileMode
}

type fakeFileSystem struct {
	directories []directoryCall
	files       map[string]writtenFile
	removed     []string
}

func newFakeFileSystem() *fakeFileSystem {
	return &fakeFileSystem{files: make(map[string]writtenFile)}
}

func (files *fakeFileSystem) MkdirAll(path string, mode os.FileMode) error {
	files.directories = append(files.directories, directoryCall{path: path, mode: mode})
	return nil
}

func (files *fakeFileSystem) WriteFile(path string, content []byte, mode os.FileMode) error {
	files.files[path] = writtenFile{content: slices.Clone(content), mode: mode}
	return nil
}

func (files *fakeFileSystem) Remove(path string) error {
	files.removed = append(files.removed, path)
	delete(files.files, path)
	return nil
}

type commandCall struct {
	name      string
	arguments []string
}

type fakeCommandRunner struct {
	calls   []commandCall
	results []error
}

func (runner *fakeCommandRunner) Run(_ context.Context, name string, arguments ...string) ([]byte, error) {
	runner.calls = append(runner.calls, commandCall{name: name, arguments: slices.Clone(arguments)})
	if len(runner.results) == 0 {
		return nil, nil
	}
	err := runner.results[0]
	runner.results = runner.results[1:]
	return nil, err
}

func equalCommandCall(left, right commandCall) bool {
	return left.name == right.name && slices.Equal(left.arguments, right.arguments)
}

func serviceMapLookup(values map[string]string) func(string) (string, bool) {
	return func(name string) (string, bool) {
		value, ok := values[name]
		return value, ok
	}
}
