package contract_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestDevelopmentInstallHostHelperMetadataTargetsMainPackage(t *testing.T) {
	repository := packageRepositoryRoot(t)
	for _, script := range []string{"install-development-macos.sh", "install-development-linux.sh"} {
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
