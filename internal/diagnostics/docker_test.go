package diagnostics

import "testing"

func TestVersionAtLeastAcceptsDistributionBuildMetadata(t *testing.T) {
	for _, version := range []string{"2.40.3+ds1-0ubuntu1~24.04.1", "v2.40.3+ds1"} {
		if !versionAtLeast(version, 2, 24, 4) {
			t.Fatalf("versionAtLeast(%q) = false", version)
		}
	}
}
