package contract_test

import (
	"bytes"
	"errors"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/alereyleyva/codock/internal/hosthelper"
)

func TestHostHelperInstalledArtifactTrust(t *testing.T) {
	tests := []struct {
		name   string
		mutate func(*testing.T, hosthelper.InstalledArtifactPaths, *hosthelper.InstalledTrustOptions)
	}{
		{name: "trusted installation"},
		{name: "helper owner", mutate: func(_ *testing.T, _ hosthelper.InstalledArtifactPaths, options *hosthelper.InstalledTrustOptions) {
			options.RequiredOwnerUID++
		}},
		{name: "helper mode", mutate: func(t *testing.T, paths hosthelper.InstalledArtifactPaths, _ *hosthelper.InstalledTrustOptions) {
			if err := os.Chmod(paths.Helper, 0o775); err != nil {
				t.Fatal(err)
			}
		}},
		{name: "service symlink", mutate: func(t *testing.T, paths hosthelper.InstalledArtifactPaths, _ *hosthelper.InstalledTrustOptions) {
			if err := os.Remove(paths.Service); err != nil {
				t.Fatal(err)
			}
			if err := os.Symlink(paths.Helper, paths.Service); err != nil {
				t.Fatal(err)
			}
		}},
		{name: "protocol", mutate: func(_ *testing.T, _ hosthelper.InstalledArtifactPaths, options *hosthelper.InstalledTrustOptions) {
			if runtime.GOOS == "darwin" {
				record := options.SignerRecords[options.Paths.Helper]
				record.ProtocolVersion++
				options.SignerRecords[options.Paths.Helper] = record
			} else {
				record := options.PackageRecords[options.Paths.Helper]
				record.ProtocolVersion++
				options.PackageRecords[options.Paths.Helper] = record
			}
		}},
		{name: "installation ID", mutate: func(_ *testing.T, _ hosthelper.InstalledArtifactPaths, options *hosthelper.InstalledTrustOptions) {
			if runtime.GOOS == "darwin" {
				record := options.SignerRecords[options.Paths.Service]
				record.InstallationID = "another-installation"
				options.SignerRecords[options.Paths.Service] = record
			} else {
				record := options.PackageRecords[options.Paths.Service]
				record.InstallationID = "another-installation"
				options.PackageRecords[options.Paths.Service] = record
			}
		}},
		{name: "signer or package trust", mutate: func(_ *testing.T, _ hosthelper.InstalledArtifactPaths, options *hosthelper.InstalledTrustOptions) {
			if runtime.GOOS == "darwin" {
				record := options.SignerRecords[options.Paths.Helper]
				record.Trusted = false
				options.SignerRecords[options.Paths.Helper] = record
			} else {
				record := options.PackageRecords[options.Paths.Helper]
				record.Trusted = false
				options.PackageRecords[options.Paths.Helper] = record
			}
		}},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			options := installedTrustFixture(t)
			if test.mutate != nil {
				test.mutate(t, options.Paths, &options)
			}
			installation, err := hosthelper.VerifyInstalledArtifacts(options)
			if test.mutate != nil {
				if err == nil {
					t.Fatalf("VerifyInstalledArtifacts() = %+v, want error", installation)
				}
				return
			}
			if err != nil {
				t.Fatalf("VerifyInstalledArtifacts() error = %v", err)
			}
			if installation.InstallationID != helperInstallationID || installation.ProtocolVersion != hosthelper.ProtocolVersion || installation.Authority != "Codock release authority" {
				t.Fatalf("VerifyInstalledArtifacts() = %+v", installation)
			}
		})
	}
}

func TestHostHelperEnrollmentBootstrapContract(t *testing.T) {
	tests := []struct {
		name string
		args []string
	}{
		{name: "missing UID", args: []string{"--installation", helperInstallationID, "--loopback-cidr", "127.80.0.0/16"}},
		{name: "project argument", args: validEnrollmentArgs("--project", "/tmp/project")},
		{name: "hostname argument", args: validEnrollmentArgs("--hostname", "payments.dev.test")},
		{name: "duplicate argument", args: validEnrollmentArgs("--uid", "501")},
		{name: "invalid UID", args: enrollmentArgs(helperInstallationID, "not-a-uid", "127.80.0.0/16")},
		{name: "unknown local UID", args: enrollmentArgs(helperInstallationID, "502", "127.80.0.0/16")},
		{name: "outside loopback", args: enrollmentArgs(helperInstallationID, "501", "10.80.0.0/16")},
		{name: "reserved loopback", args: enrollmentArgs(helperInstallationID, "501", "127.0.0.0/16")},
		{name: "non-canonical CIDR", args: enrollmentArgs(helperInstallationID, "501", "127.80.1.1/16")},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			root := t.TempDir()
			err := hosthelper.Enroll(test.args, enrollmentOptions(t, root, io.Discard, nil))
			if err == nil {
				t.Fatal("Enroll() error = nil")
			}
			if _, statErr := os.Stat(filepath.Join(root, hosthelper.EnrollmentReceiptFilename)); !errors.Is(statErr, os.ErrNotExist) {
				t.Fatalf("receipt stat error = %v", statErr)
			}
		})
	}
}

func TestHostHelperEnrollmentDisplaysAuthorityAndCreatesAtomicReceipt(t *testing.T) {
	root := t.TempDir()
	var output bytes.Buffer
	approvedAfterPreview := false
	options := enrollmentOptions(t, root, &output, func(preview hosthelper.EnrollmentPreview) error {
		approvedAfterPreview = strings.Contains(output.String(), preview.Authority)
		return nil
	})

	err := hosthelper.Enroll(enrollmentArgs(helperInstallationID, "501", "127.80.0.0/16"), options)
	if err != nil {
		t.Fatalf("Enroll() error = %v", err)
	}
	if !approvedAfterPreview {
		t.Fatal("approval occurred before the authority preview was displayed")
	}
	for _, value := range []string{"UID: 501", helperInstallationID, "127.80.0.0/16", options.HelperPath, options.Authority} {
		if !strings.Contains(output.String(), value) {
			t.Fatalf("enrollment output %q does not contain %q", output.String(), value)
		}
	}

	receiptPath := filepath.Join(root, hosthelper.EnrollmentReceiptFilename)
	receipt, err := hosthelper.ReadEnrollmentReceipt(receiptPath)
	if err != nil {
		t.Fatalf("ReadEnrollmentReceipt() error = %v", err)
	}
	if receipt.InstallationID != helperInstallationID || receipt.AuthorizedUID != 501 || receipt.LoopbackCIDR != "127.80.0.0/16" || receipt.ProtocolVersion != hosthelper.ProtocolVersion {
		t.Fatalf("receipt = %+v", receipt)
	}
	info, err := os.Lstat(receiptPath)
	if err != nil {
		t.Fatal(err)
	}
	if !info.Mode().IsRegular() || info.Mode().Perm() != 0o600 {
		t.Fatalf("receipt mode = %v", info.Mode())
	}
	temporaryFiles, err := filepath.Glob(filepath.Join(root, ".codock-enrollment-*"))
	if err != nil {
		t.Fatal(err)
	}
	if len(temporaryFiles) != 0 {
		t.Fatalf("temporary receipt files = %v", temporaryFiles)
	}
}

func TestHostHelperEnrollmentMakesExactConcurrentRepeatsIdempotent(t *testing.T) {
	root := t.TempDir()
	options := enrollmentOptions(t, root, io.Discard, nil)
	args := enrollmentArgs(helperInstallationID, "501", "127.80.0.0/16")
	start := make(chan struct{})
	errorsByAttempt := make(chan error, 2)
	var attempts sync.WaitGroup
	for range 2 {
		attempts.Add(1)
		go func() {
			defer attempts.Done()
			<-start
			errorsByAttempt <- hosthelper.Enroll(args, options)
		}()
	}
	close(start)
	attempts.Wait()
	close(errorsByAttempt)

	var succeeded int
	for err := range errorsByAttempt {
		switch {
		case err == nil:
			succeeded++
		default:
			t.Fatalf("Enroll() error = %v", err)
		}
	}
	if succeeded != 2 {
		t.Fatalf("enrollment results = %d succeeded", succeeded)
	}

	receiptPath := filepath.Join(root, hosthelper.EnrollmentReceiptFilename)
	original, err := os.ReadFile(receiptPath)
	if err != nil {
		t.Fatal(err)
	}
	err = hosthelper.Enroll(enrollmentArgs("01JREPLACEMENT", "501", "127.81.0.0/16"), options)
	if !errors.Is(err, hosthelper.ErrAlreadyEnrolled) {
		t.Fatalf("replacement Enroll() error = %v", err)
	}
	afterReplacement, err := os.ReadFile(receiptPath)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(original, afterReplacement) {
		t.Fatalf("receipt changed from %q to %q", original, afterReplacement)
	}
}

func installedTrustFixture(t *testing.T) hosthelper.InstalledTrustOptions {
	t.Helper()
	root := t.TempDir()
	paths, err := hosthelper.ResolveInstalledArtifactPaths(root)
	if err != nil {
		t.Fatal(err)
	}
	for path, mode := range map[string]os.FileMode{paths.Helper: 0o755, paths.Service: 0o644} {
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte("installed artifact\n"), mode); err != nil {
			t.Fatal(err)
		}
	}
	options := hosthelper.InstalledTrustOptions{
		Paths:                   paths,
		RequiredOwnerUID:        os.Geteuid(),
		ExpectedInstallationID:  helperInstallationID,
		ExpectedProtocolVersion: hosthelper.ProtocolVersion,
		ExpectedAuthority:       "Codock release authority",
		ExpectedPackage:         "codock-host-helper",
	}
	if runtime.GOOS == "darwin" {
		options.SignerRecords = map[string]hosthelper.SignerRecord{}
		for _, path := range []string{paths.Helper, paths.Service} {
			options.SignerRecords[path] = hosthelper.SignerRecord{Trusted: true, Authority: options.ExpectedAuthority, InstallationID: helperInstallationID, ProtocolVersion: hosthelper.ProtocolVersion}
		}
	} else {
		options.PackageRecords = map[string]hosthelper.PackageRecord{}
		for _, path := range []string{paths.Helper, paths.Service} {
			options.PackageRecords[path] = hosthelper.PackageRecord{Trusted: true, Package: options.ExpectedPackage, Authority: options.ExpectedAuthority, InstallationID: helperInstallationID, ProtocolVersion: hosthelper.ProtocolVersion}
		}
	}
	return options
}

func enrollmentOptions(t *testing.T, root string, output io.Writer, approve func(hosthelper.EnrollmentPreview) error) hosthelper.EnrollmentOptions {
	t.Helper()
	helperPath := filepath.Join(root, "codock-host-helper")
	servicePath := filepath.Join(root, "codock-host-helper.service")
	for path, mode := range map[string]os.FileMode{helperPath: 0o755, servicePath: 0o644} {
		if _, err := os.Stat(path); errors.Is(err, os.ErrNotExist) {
			if err := os.WriteFile(path, []byte(filepath.Base(path)+"\n"), mode); err != nil {
				t.Fatal(err)
			}
		}
	}
	return hosthelper.EnrollmentOptions{
		ReceiptRoot: root,
		ReceiptPath: filepath.Join(root, "receipts.json"),
		HelperPath:  helperPath,
		ServicePath: servicePath,
		Authority:   "root authority limited to Codock host operations",
		Output:      output,
		LookupAccount: func(uid int) (hosthelper.LocalAccount, error) {
			if uid != 501 {
				return hosthelper.LocalAccount{}, errors.New("local account not found")
			}
			return hosthelper.LocalAccount{UID: 501, Username: "alice", Local: true}, nil
		},
		EffectiveUID: func() int { return 0 },
		OwnerUID:     func(string, os.FileInfo) (int, error) { return 0, nil },
		Approve:      approve,
	}
}

func enrollmentArgs(installationID, uid, cidr string) []string {
	return []string{"--installation", installationID, "--uid", uid, "--loopback-cidr", cidr}
}

func validEnrollmentArgs(extra ...string) []string {
	return append(enrollmentArgs(helperInstallationID, "501", "127.80.0.0/16"), extra...)
}
