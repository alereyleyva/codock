package hosthelper

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"strings"
)

var darwinTeamIDPattern = regexp.MustCompile(`^[A-Z0-9]{10}$`)

func VerifyInstalledPackage(ctx context.Context, options PackageTrustOptions) (InstalledPackageIdentity, error) {
	if ctx == nil {
		return InstalledPackageIdentity{}, errors.New("package verification context is required")
	}
	if err := validatePackageTrustOptions(options); err != nil {
		return InstalledPackageIdentity{}, err
	}
	if !darwinTeamIDPattern.MatchString(options.ExpectedAuthority) {
		return InstalledPackageIdentity{}, errors.New("Codock Developer ID team identifier is invalid")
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
	requirement := fmt.Sprintf(`=anchor apple generic and identifier %q and certificate leaf[subject.OU] = %q and certificate leaf[field.1.2.840.113635.100.6.1.13] exists`, DarwinHelperIdentifier, options.ExpectedAuthority)
	if output, err := runner.Run(ctx, "/usr/bin/codesign", "--verify", "--strict", "--verbose=2", "--test-requirement", requirement, paths.Helper); err != nil {
		return InstalledPackageIdentity{}, commandTrustError("verify helper code signature", output, err)
	}
	for _, path := range []string{paths.Helper, paths.Service} {
		output, err := runner.Run(ctx, "/usr/sbin/pkgutil", "--file-info", path)
		if err != nil {
			return InstalledPackageIdentity{}, commandTrustError("inspect installer file receipt", output, err)
		}
		if err := verifyDarwinPackageRecord(output, "pkgid", "pkg-version", options.ExpectedVersion); err != nil {
			return InstalledPackageIdentity{}, fmt.Errorf("verify installer receipt for %s: %w", path, err)
		}
	}
	output, err := runner.Run(ctx, "/usr/sbin/pkgutil", "--pkg-info", DarwinPackageIdentifier)
	if err != nil {
		return InstalledPackageIdentity{}, commandTrustError("inspect installer package receipt", output, err)
	}
	if err := verifyDarwinPackageRecord(output, "package-id", "version", options.ExpectedVersion); err != nil {
		return InstalledPackageIdentity{}, err
	}
	return InstalledPackageIdentity{
		Name: DarwinPackageIdentifier, Version: options.ExpectedVersion, Authority: options.ExpectedAuthority,
		HelperPath: paths.Helper, ServicePath: paths.Service,
	}, nil
}

func verifyDarwinPackageRecord(output []byte, identifierKey, versionKey, expectedVersion string) error {
	values := make(map[string]string)
	for _, line := range strings.Split(string(output), "\n") {
		name, value, found := strings.Cut(line, ":")
		if found {
			values[strings.TrimSpace(name)] = strings.TrimSpace(value)
		}
	}
	if values[identifierKey] != DarwinPackageIdentifier {
		return errors.New("installer receipt has an unexpected package identifier")
	}
	if values[versionKey] != expectedVersion {
		return errors.New("installer receipt version does not match this Codock build")
	}
	return nil
}
