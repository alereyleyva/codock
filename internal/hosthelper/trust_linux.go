//go:build linux

package hosthelper

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"syscall"
)

type InstalledArtifactPaths struct {
	Root    string
	Helper  string
	Service string
}

type SignerRecord struct {
	Trusted         bool
	Authority       string
	InstallationID  string
	ProtocolVersion int
}

type PackageRecord struct {
	Trusted         bool
	Package         string
	Authority       string
	InstallationID  string
	ProtocolVersion int
}

type InstalledTrustOptions struct {
	Paths                   InstalledArtifactPaths
	RequiredOwnerUID        int
	ExpectedInstallationID  string
	ExpectedProtocolVersion int
	ExpectedAuthority       string
	ExpectedPackage         string
	SignerRecords           map[string]SignerRecord
	PackageRecords          map[string]PackageRecord
}

type InstalledInstallation struct {
	HelperPath      string
	ServicePath     string
	Authority       string
	InstallationID  string
	ProtocolVersion int
}

func ResolveInstalledArtifactPaths(root string) (InstalledArtifactPaths, error) {
	if !filepath.IsAbs(root) || filepath.Clean(root) != root {
		return InstalledArtifactPaths{}, errors.New("installed-artifact filesystem root must be clean and absolute")
	}
	return InstalledArtifactPaths{
		Root:    root,
		Helper:  filepath.Join(root, "usr", "libexec", "codock-host-helper"),
		Service: filepath.Join(root, "usr", "lib", "systemd", "system", "codock-host-helper.service"),
	}, nil
}

func VerifyInstalledArtifacts(options InstalledTrustOptions) (InstalledInstallation, error) {
	expectedPaths, err := ResolveInstalledArtifactPaths(options.Paths.Root)
	if err != nil {
		return InstalledInstallation{}, err
	}
	if options.Paths != expectedPaths {
		return InstalledInstallation{}, errors.New("installed artifacts are not at the fixed platform paths")
	}
	if !installationIDPattern.MatchString(options.ExpectedInstallationID) || options.ExpectedProtocolVersion != ProtocolVersion || options.ExpectedAuthority == "" || options.ExpectedPackage == "" {
		return InstalledInstallation{}, errors.New("installed-artifact trust expectations are invalid")
	}
	for path, mode := range map[string]os.FileMode{options.Paths.Helper: 0o755, options.Paths.Service: 0o644} {
		if err := verifyInstalledArtifactFile(path, mode, options.RequiredOwnerUID); err != nil {
			return InstalledInstallation{}, err
		}
		record, ok := options.PackageRecords[path]
		if !ok || !record.Trusted || record.Package != options.ExpectedPackage || record.Authority != options.ExpectedAuthority {
			return InstalledInstallation{}, fmt.Errorf("installed artifact %q does not have the trusted package record", path)
		}
		if record.InstallationID != options.ExpectedInstallationID || record.ProtocolVersion != options.ExpectedProtocolVersion {
			return InstalledInstallation{}, fmt.Errorf("installed artifact %q identity or protocol does not match", path)
		}
	}
	return InstalledInstallation{
		HelperPath:      options.Paths.Helper,
		ServicePath:     options.Paths.Service,
		Authority:       options.ExpectedAuthority,
		InstallationID:  options.ExpectedInstallationID,
		ProtocolVersion: options.ExpectedProtocolVersion,
	}, nil
}

func verifyInstalledArtifactFile(path string, requiredMode os.FileMode, requiredOwnerUID int) error {
	info, err := os.Lstat(path)
	if err != nil {
		return fmt.Errorf("inspect installed artifact %q: %w", path, err)
	}
	if !info.Mode().IsRegular() || info.Mode()&os.ModeSymlink != 0 {
		return fmt.Errorf("installed artifact %q must be a regular file and not a symbolic link", path)
	}
	if info.Mode().Perm() != requiredMode {
		return fmt.Errorf("installed artifact %q mode is %04o, want %04o", path, info.Mode().Perm(), requiredMode)
	}
	metadata, ok := info.Sys().(*syscall.Stat_t)
	if !ok || int(metadata.Uid) != requiredOwnerUID {
		return fmt.Errorf("installed artifact %q has an unexpected owner", path)
	}
	return nil
}
