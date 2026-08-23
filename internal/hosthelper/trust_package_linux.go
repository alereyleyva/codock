package hosthelper

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"strings"
)

var aptFingerprintPattern = regexp.MustCompile(`^[A-F0-9]{40}$`)

func VerifyInstalledPackage(ctx context.Context, options PackageTrustOptions) (InstalledPackageIdentity, error) {
	if ctx == nil {
		return InstalledPackageIdentity{}, errors.New("package verification context is required")
	}
	if err := validatePackageTrustOptions(options); err != nil {
		return InstalledPackageIdentity{}, err
	}
	if !aptFingerprintPattern.MatchString(options.ExpectedAuthority) {
		return InstalledPackageIdentity{}, errors.New("Codock APT signing-key fingerprint is invalid")
	}
	paths, err := ResolveInstalledArtifactPaths(options.FilesystemRoot)
	if err != nil {
		return InstalledPackageIdentity{}, err
	}
	if err := verifyInstalledArtifactFile(paths.Helper, 0o755, options.RequiredOwnerUID); err != nil {
		return InstalledPackageIdentity{}, err
	}
	if err := verifyInstalledArtifactFile(paths.Service, 0o644, options.RequiredOwnerUID); err != nil {
		return InstalledPackageIdentity{}, err
	}
	runner := options.Runner
	if runner == nil {
		runner = commandRunner{}
	}
	for _, path := range []string{paths.Helper, paths.Service} {
		output, err := runner.Run(ctx, "/usr/bin/dpkg-query", "--search", path)
		if err != nil {
			return InstalledPackageIdentity{}, commandTrustError("inspect Debian package ownership", output, err)
		}
		if err := verifyDpkgOwnership(output, path); err != nil {
			return InstalledPackageIdentity{}, err
		}
	}
	output, err := runner.Run(ctx, "/usr/bin/dpkg-query", "--show", "--showformat=${db:Status-Status}\t${binary:Package}\t${Version}\n", LinuxPackageName)
	if err != nil {
		return InstalledPackageIdentity{}, commandTrustError("inspect Debian package status", output, err)
	}
	if err := verifyDpkgStatus(output, options.ExpectedVersion); err != nil {
		return InstalledPackageIdentity{}, err
	}
	return InstalledPackageIdentity{
		Name: LinuxPackageName, Version: options.ExpectedVersion, Authority: options.ExpectedAuthority,
		HelperPath: paths.Helper, ServicePath: paths.Service,
	}, nil
}

func verifyDpkgOwnership(output []byte, expectedPath string) error {
	line := strings.TrimSpace(string(output))
	owner, path, found := strings.Cut(line, ": ")
	if !found || path != expectedPath {
		return errors.New("Debian package ownership record is malformed")
	}
	name, _, _ := strings.Cut(owner, ":")
	if name != LinuxPackageName {
		return fmt.Errorf("installed artifact belongs to unexpected package %q", owner)
	}
	return nil
}

func verifyDpkgStatus(output []byte, expectedVersion string) error {
	fields := strings.Split(strings.TrimSpace(string(output)), "\t")
	if len(fields) != 3 || fields[0] != "installed" {
		return errors.New("Codock Debian package is not fully installed")
	}
	name, _, _ := strings.Cut(fields[1], ":")
	if name != LinuxPackageName {
		return errors.New("Debian package status names an unexpected package")
	}
	if fields[2] != expectedVersion {
		return errors.New("Debian package version does not match this Codock build")
	}
	return nil
}
