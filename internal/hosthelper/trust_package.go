package hosthelper

import (
	"errors"
	"fmt"
	"path/filepath"
	"strings"
)

const (
	DarwinPackageIdentifier = "com.codock.host-helper.pkg"
	DarwinHelperIdentifier  = "com.codock.host-helper"
	LinuxPackageName        = "codock"
)

type PackageTrustOptions struct {
	FilesystemRoot    string
	ExpectedVersion   string
	ExpectedAuthority string
	RequiredOwnerUID  int
	Runner            CommandRunner
}

type InstalledPackageIdentity struct {
	Name        string
	Version     string
	Authority   string
	HelperPath  string
	ServicePath string
}

func validatePackageTrustOptions(options PackageTrustOptions) error {
	if !filepath.IsAbs(options.FilesystemRoot) || filepath.Clean(options.FilesystemRoot) != options.FilesystemRoot {
		return errors.New("package-trust filesystem root must be clean and absolute")
	}
	if options.RequiredOwnerUID < 0 || strings.TrimSpace(options.ExpectedVersion) != options.ExpectedVersion || options.ExpectedVersion == "" {
		return errors.New("package-trust version or owner is invalid")
	}
	if strings.TrimSpace(options.ExpectedAuthority) != options.ExpectedAuthority || options.ExpectedAuthority == "" {
		return errors.New("package-trust authority is invalid")
	}
	return nil
}

func commandTrustError(action string, output []byte, err error) error {
	detail := strings.TrimSpace(string(output))
	if detail == "" {
		return fmt.Errorf("%s: %w", action, err)
	}
	return fmt.Errorf("%s: %w: %s", action, err, detail)
}
