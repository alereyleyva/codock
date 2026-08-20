package darwin

import (
	"context"
	"errors"
	"os"
	"slices"
	"testing"
)

func TestServiceInstallLaunchAgent(t *testing.T) {
	files := newFakeFileSystem()
	commands := &fakeCommandRunner{}
	service, err := NewService(ServiceOptions{
		HomeDir:        "/Users/alice",
		UID:            501,
		ExecutablePath: "/Applications/Codock.app/Contents/MacOS/codock",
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
	if mode != LaunchAgentMode {
		t.Fatalf("Install() mode = %q, want %q", mode, LaunchAgentMode)
	}

	const servicePath = "/Users/alice/Library/LaunchAgents/com.codock.daemon.plist"
	if !slices.Equal(files.directories, []directoryCall{{path: "/Users/alice/Library/LaunchAgents", mode: 0o700}}) {
		t.Fatalf("directories = %#v", files.directories)
	}
	written, ok := files.files[servicePath]
	if !ok {
		t.Fatalf("service definition %q was not written", servicePath)
	}
	if written.mode != 0o600 {
		t.Fatalf("service mode = %#o, want 0600", written.mode)
	}
	const want = `<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0">
<dict>
  <key>Label</key>
  <string>com.codock.daemon</string>
  <key>ProgramArguments</key>
  <array>
    <string>/Applications/Codock.app/Contents/MacOS/codock</string>
    <string>daemon</string>
    <string>run</string>
  </array>
  <key>EnvironmentVariables</key>
  <dict>
    <key>HOME</key>
    <string>/Users/alice</string>
    <key>PATH</key>
    <string>/usr/local/bin:/opt/homebrew/bin:/usr/bin:/bin:/usr/sbin:/sbin</string>
  </dict>
  <key>RunAtLoad</key>
  <true/>
  <key>KeepAlive</key>
  <dict>
    <key>SuccessfulExit</key>
    <false/>
  </dict>
  <key>ProcessType</key>
  <string>Background</string>
</dict>
</plist>
`
	if string(written.content) != want {
		t.Fatalf("service definition:\n%s\nwant:\n%s", written.content, want)
	}
	wantCommands := []commandCall{
		{name: "/bin/launchctl", arguments: []string{"print", "gui/501"}},
		{name: "/bin/launchctl", arguments: []string{"print", "gui/501/com.codock.daemon"}},
		{name: "/bin/launchctl", arguments: []string{"bootout", "gui/501", servicePath}},
		{name: "/bin/launchctl", arguments: []string{"bootstrap", "gui/501", servicePath}},
		{name: "/bin/launchctl", arguments: []string{"kickstart", "-k", "gui/501/com.codock.daemon"}},
	}
	if !slices.EqualFunc(commands.calls, wantCommands, equalCommandCall) {
		t.Fatalf("commands = %#v, want %#v", commands.calls, wantCommands)
	}
}

func TestServiceInstallFallsBackToForeground(t *testing.T) {
	files := newFakeFileSystem()
	commands := &fakeCommandRunner{results: []error{errors.New("launchd user domain is unavailable")}}
	service, err := NewService(ServiceOptions{
		HomeDir:        "/Users/alice",
		UID:            501,
		ExecutablePath: "/usr/local/bin/codock",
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
		{name: "/bin/launchctl", arguments: []string{"print", "gui/501"}},
		{name: "/usr/local/bin/codock", arguments: []string{"daemon", "run"}},
	}
	if !slices.EqualFunc(commands.calls, want, equalCommandCall) {
		t.Fatalf("commands = %#v, want %#v", commands.calls, want)
	}
}

func TestServiceRemoveLaunchAgent(t *testing.T) {
	files := newFakeFileSystem()
	commands := &fakeCommandRunner{}
	service, err := NewService(ServiceOptions{
		HomeDir:        "/Users/alice",
		UID:            501,
		ExecutablePath: "/usr/local/bin/codock",
		Files:          files,
		Commands:       commands,
	})
	if err != nil {
		t.Fatal(err)
	}

	if err := service.Remove(context.Background()); err != nil {
		t.Fatalf("Remove() error = %v", err)
	}
	const servicePath = "/Users/alice/Library/LaunchAgents/com.codock.daemon.plist"
	if !slices.Equal(files.removed, []string{servicePath}) {
		t.Fatalf("removed = %#v, want %q", files.removed, servicePath)
	}
	want := []commandCall{
		{name: "/bin/launchctl", arguments: []string{"print", "gui/501"}},
		{name: "/bin/launchctl", arguments: []string{"print", "gui/501/com.codock.daemon"}},
		{name: "/bin/launchctl", arguments: []string{"bootout", "gui/501", servicePath}},
	}
	if !slices.EqualFunc(commands.calls, want, equalCommandCall) {
		t.Fatalf("commands = %#v, want %#v", commands.calls, want)
	}
}

func TestServiceRemovePreservesDefinitionWhenBootoutFails(t *testing.T) {
	files := newFakeFileSystem()
	commands := &fakeCommandRunner{results: []error{nil, nil, errors.New("bootout failed")}}
	service, err := NewService(ServiceOptions{
		HomeDir:        "/Users/alice",
		UID:            501,
		ExecutablePath: "/usr/local/bin/codock",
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

func TestServiceRejectsUnsafeOptions(t *testing.T) {
	for _, options := range []ServiceOptions{
		{HomeDir: "Users/alice", UID: 501, ExecutablePath: "/usr/local/bin/codock"},
		{HomeDir: "/Users/alice", UID: -1, ExecutablePath: "/usr/local/bin/codock"},
		{HomeDir: "/Users/alice", UID: 501, ExecutablePath: "codock"},
		{HomeDir: "/Users/alice", UID: 501, ExecutablePath: "/usr/local/bin/codock\nOther"},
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
