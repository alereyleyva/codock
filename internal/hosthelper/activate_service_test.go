package hosthelper

import (
	"errors"
	"reflect"
	"testing"
)

func TestActivateFixedDarwinServiceBootstrapsWhenNotLoaded(t *testing.T) {
	profile, paths, err := LoadRuntimeProfile(RuntimeProfileOptions{GOOS: "darwin", InstallMode: InstallModeRelease, FilesystemRoot: "/"})
	if err != nil {
		t.Fatal(err)
	}
	var calls [][]string
	run := func(name string, arguments ...string) ([]byte, error) {
		calls = append(calls, append([]string{name}, arguments...))
		if len(calls) == 1 {
			return []byte("service not found"), errors.New("exit status 3")
		}
		return nil, nil
	}
	if err := activateFixedServiceWithRunner(profile, paths, run); err != nil {
		t.Fatal(err)
	}
	want := [][]string{
		{"/bin/launchctl", "print", "system/com.codock.host-helper"},
		{"/bin/launchctl", "bootstrap", "system", "/Library/LaunchDaemons/com.codock.host-helper.plist"},
		{"/bin/launchctl", "kickstart", "-k", "system/com.codock.host-helper"},
	}
	if !reflect.DeepEqual(calls, want) {
		t.Fatalf("calls = %#v, want %#v", calls, want)
	}
}

func TestActivateFixedLinuxServiceRestartsInstalledVersion(t *testing.T) {
	profile, paths, err := LoadRuntimeProfile(RuntimeProfileOptions{GOOS: "linux", InstallMode: InstallModeRelease, FilesystemRoot: "/"})
	if err != nil {
		t.Fatal(err)
	}
	var calls [][]string
	run := func(name string, arguments ...string) ([]byte, error) {
		calls = append(calls, append([]string{name}, arguments...))
		return nil, nil
	}
	if err := activateFixedServiceWithRunner(profile, paths, run); err != nil {
		t.Fatal(err)
	}
	want := [][]string{
		{"/usr/bin/systemctl", "enable", "codock-host-helper.service"},
		{"/usr/bin/systemctl", "restart", "codock-host-helper.service"},
	}
	if !reflect.DeepEqual(calls, want) {
		t.Fatalf("calls = %#v, want %#v", calls, want)
	}
}
