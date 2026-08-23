package contract_test

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestReleasePackageBuildPlans(t *testing.T) {
	repository := packageRepositoryRoot(t)
	tests := []struct {
		script   string
		required []string
	}{
		{
			script: "build-release-macos.sh",
			required: []string{
				"validate version, architecture, source date, and signing mode",
				"build release-mode codock and codock-host-helper binaries",
				"assemble /Applications/Codock.app and /usr/local/bin/codock",
				"assemble /Library/PrivilegedHelperTools/com.codock.host-helper",
				"assemble /Library/LaunchDaemons/com.codock.host-helper.plist",
				"prepare /Library/Application Support/Codock for enrollment receipts",
				"include package lifecycle scripts",
				"sign the app, helper, and installer or require explicit --unsigned",
				"notarize and staple signed installers",
				"write a SHA-256 checksum",
			},
		},
		{
			script: "build-release-debian.sh",
			required: []string{
				"validate version, architecture, and source date",
				"build release-mode codock and codock-host-helper binaries",
				"assemble /usr/bin/codock and /usr/libexec/codock-host-helper",
				"assemble systemd and tmpfiles metadata",
				"build a root-owned Debian package",
				"write a SHA-256 checksum",
			},
		},
	}
	for _, test := range tests {
		t.Run(test.script, func(t *testing.T) {
			path := filepath.Join(repository, "scripts", test.script)
			output, err := exec.Command("sh", path, "--print-plan").CombinedOutput()
			if err != nil {
				t.Fatalf("%s --print-plan: %v: %s", test.script, err, output)
			}
			for _, required := range test.required {
				if !strings.Contains(string(output), required) {
					t.Errorf("%s plan omitted %q: %s", test.script, required, output)
				}
			}
		})
	}
}

func TestMacOSReleasePackageIncludesEnrollmentStateAndLifecycle(t *testing.T) {
	repository := packageRepositoryRoot(t)
	builder, err := os.ReadFile(filepath.Join(repository, "scripts", "build-release-macos.sh"))
	if err != nil {
		t.Fatal(err)
	}
	for _, required := range []string{
		`STATE_ROOT="$ROOT/Library/Application Support/Codock"`,
		`install -d -m 0700 "$STATE_ROOT"`,
		`--scripts "$REPOSITORY/packaging/macos/scripts"`,
		`--identifier com.codock.host-helper`,
	} {
		if !strings.Contains(string(builder), required) {
			t.Errorf("macOS package builder omitted %q", required)
		}
	}
	distribution, err := os.ReadFile(filepath.Join(repository, "packaging", "macos", "distribution.xml"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(distribution), `require-scripts="true"`) {
		t.Error("macOS distribution does not allow lifecycle scripts")
	}
	for _, name := range []string{"preinstall", "postinstall"} {
		info, err := os.Stat(filepath.Join(repository, "packaging", "macos", "scripts", name))
		if err != nil {
			t.Errorf("macOS lifecycle script %s: %v", name, err)
			continue
		}
		if info.Mode().Perm()&0o111 == 0 {
			t.Errorf("macOS lifecycle script %s is not executable", name)
		}
	}
}

func TestMacOSReleaseBundleMetadataMatchesRuntimePaths(t *testing.T) {
	repository := packageRepositoryRoot(t)
	contents, err := os.ReadFile(filepath.Join(repository, "packaging", "macos", "Info.plist"))
	if err != nil {
		t.Fatal(err)
	}
	metadata := string(contents)
	for _, expected := range []string{
		"<string>com.codock.app</string>",
		"<string>codock</string>",
		"<string>Codock</string>",
	} {
		if !strings.Contains(metadata, expected) {
			t.Errorf("Info.plist omitted %q", expected)
		}
	}
}

func TestHostHelperBuildMetadataTargetsMainPackage(t *testing.T) {
	repository := packageRepositoryRoot(t)
	for _, script := range []string{
		"build-release-macos.sh",
		"build-release-debian.sh",
	} {
		t.Run(script, func(t *testing.T) {
			contents, err := os.ReadFile(filepath.Join(repository, "scripts", script))
			if err != nil {
				t.Fatal(err)
			}
			if !strings.Contains(string(contents), "HELPER_PACKAGE=main") {
				t.Fatalf("%s does not target package main for host-helper linker metadata", script)
			}
		})
	}
}

func TestReleaseBuildsEmbedPlatformPackageAuthority(t *testing.T) {
	repository := packageRepositoryRoot(t)
	tests := []struct {
		script    string
		authority string
	}{
		{script: "build-release-macos.sh", authority: "CODOCK_DEVELOPER_TEAM_ID"},
		{script: "build-release-debian.sh", authority: "CODOCK_APT_SIGNING_KEY_FINGERPRINT"},
	}
	for _, test := range tests {
		t.Run(test.script, func(t *testing.T) {
			contents, err := os.ReadFile(filepath.Join(repository, "scripts", test.script))
			if err != nil {
				t.Fatal(err)
			}
			for _, required := range []string{test.authority, "releaseAuthority=$RELEASE_AUTHORITY"} {
				if !strings.Contains(string(contents), required) {
					t.Errorf("%s omitted %q", test.script, required)
				}
			}
		})
	}
}

func packageRepositoryRoot(t *testing.T) string {
	t.Helper()
	_, filename, _, ok := runtime.Caller(0)
	if !ok {
		t.Fatal("resolve package contract path")
	}
	return filepath.Clean(filepath.Join(filepath.Dir(filename), "..", ".."))
}
