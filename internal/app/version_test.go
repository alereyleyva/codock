package app

import "testing"

func TestBuildInfoDefaultsAreDeterministic(t *testing.T) {
	info := CurrentBuildInfo()

	if info.Version != "dev" {
		t.Fatalf("Version = %q, want dev", info.Version)
	}
	if info.Commit != "unknown" {
		t.Fatalf("Commit = %q, want unknown", info.Commit)
	}
	if info.BuildDate != "unknown" {
		t.Fatalf("BuildDate = %q, want unknown", info.BuildDate)
	}
	if info.ProtocolMin != 1 || info.ProtocolMax != 1 {
		t.Fatalf("protocol range = %d-%d, want 1-1", info.ProtocolMin, info.ProtocolMax)
	}
}

func TestBuildInfoReturnsAValueCopy(t *testing.T) {
	first := CurrentBuildInfo()
	first.Version = "changed"

	if CurrentBuildInfo().Version != "dev" {
		t.Fatal("CurrentBuildInfo returned mutable shared metadata")
	}
}

func TestInstallModeDefaultsToSourceDevelopmentAndSupportsLdflags(t *testing.T) {
	original := installMode
	t.Cleanup(func() { installMode = original })
	if got := CurrentInstallMode(); got != "source-development" {
		t.Fatalf("CurrentInstallMode() = %q, want source-development", got)
	}
	installMode = "release"
	if got := CurrentInstallMode(); got != "release" {
		t.Fatalf("ldflags install mode = %q, want release", got)
	}
}
