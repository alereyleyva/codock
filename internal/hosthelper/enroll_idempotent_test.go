package hosthelper

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func TestEnrollExactRepeatRetriesFixedServiceActivation(t *testing.T) {
	root := t.TempDir()
	helperPath := filepath.Join(root, "fixed-helper")
	servicePath := filepath.Join(root, "fixed-helper.service")
	writeEnrollmentArtifact(t, helperPath, []byte("helper v1\n"), 0o755)
	writeEnrollmentArtifact(t, servicePath, []byte("service v1\n"), 0o644)
	attempts := 0
	activationError := errors.New("service unavailable")
	options := EnrollmentOptions{
		ReceiptRoot: root,
		ReceiptPath: filepath.Join(root, "receipts.json"),
		HelperPath:  helperPath,
		ServicePath: servicePath,
		Authority:   "test authority",
		Output:      &bytes.Buffer{},
		LookupAccount: func(uid int) (LocalAccount, error) {
			return LocalAccount{UID: uid, Username: "alice", Local: true}, nil
		},
		EffectiveUID: func() int { return 0 },
		OwnerUID:     func(string, os.FileInfo) (int, error) { return 0, nil },
		ActivateService: func() error {
			attempts++
			if attempts == 1 {
				return activationError
			}
			return nil
		},
	}
	arguments := []string{"--installation", "installation-1", "--uid", "501", "--loopback-cidr", "127.80.0.0/16"}
	if err := Enroll(arguments, options); !errors.Is(err, activationError) {
		t.Fatalf("first Enroll() error = %v", err)
	}
	if _, err := os.Stat(filepath.Join(root, EnrollmentReceiptFilename)); err != nil {
		t.Fatalf("receipt was not retained for activation retry: %v", err)
	}
	if len(readEnrollmentReceiptState(t, options.ReceiptPath).ServiceArtifacts) != 2 {
		t.Fatal("service artifacts were not durable before activation")
	}
	if err := Enroll(arguments, options); err != nil {
		t.Fatalf("repeated Enroll() error = %v", err)
	}
	if attempts != 2 {
		t.Fatalf("activation attempts = %d, want 2", attempts)
	}

	firstState := readEnrollmentReceiptState(t, options.ReceiptPath)
	if len(firstState.ServiceArtifacts) != 2 || firstState.ServiceArtifacts[0].Path != helperPath || firstState.ServiceArtifacts[1].Path != servicePath {
		t.Fatalf("service artifacts = %#v", firstState.ServiceArtifacts)
	}
	writeEnrollmentArtifact(t, helperPath, []byte("helper v2\n"), 0o755)
	if err := Enroll(arguments, options); err != nil {
		t.Fatalf("upgrade Enroll() error = %v", err)
	}
	upgradedState := readEnrollmentReceiptState(t, options.ReceiptPath)
	if upgradedState.ServiceArtifacts[0].ContentDigest != digestBytes([]byte("helper v2\n")) || upgradedState.ServiceArtifacts[1].ContentDigest != digestBytes([]byte("service v1\n")) {
		t.Fatalf("upgraded service artifacts = %#v", upgradedState.ServiceArtifacts)
	}

	different := []string{"--installation", "installation-1", "--uid", "502", "--loopback-cidr", "127.80.0.0/16"}
	if err := Enroll(different, options); !errors.Is(err, ErrAlreadyEnrolled) {
		t.Fatalf("different Enroll() error = %v", err)
	}
}

func TestEnrollRejectsUnsafeServiceArtifactsBeforeWritingReceipts(t *testing.T) {
	tests := []struct {
		name   string
		mutate func(*testing.T, string, string)
	}{
		{name: "missing helper", mutate: func(t *testing.T, helperPath, _ string) { t.Helper(); mustRemove(t, helperPath) }},
		{name: "helper symlink", mutate: func(t *testing.T, helperPath, servicePath string) {
			mustRemove(t, helperPath)
			if err := os.Symlink(servicePath, helperPath); err != nil {
				t.Fatal(err)
			}
		}},
		{name: "helper mode", mutate: func(t *testing.T, helperPath, _ string) {
			if err := os.Chmod(helperPath, 0o775); err != nil {
				t.Fatal(err)
			}
		}},
		{name: "service mode", mutate: func(t *testing.T, _, servicePath string) {
			if err := os.Chmod(servicePath, 0o600); err != nil {
				t.Fatal(err)
			}
		}},
		{name: "service owner", mutate: func(*testing.T, string, string) {}},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			root := t.TempDir()
			helperPath := filepath.Join(root, "helper")
			servicePath := filepath.Join(root, "helper.service")
			writeEnrollmentArtifact(t, helperPath, []byte("helper\n"), 0o755)
			writeEnrollmentArtifact(t, servicePath, []byte("service\n"), 0o644)
			test.mutate(t, helperPath, servicePath)
			options := enrollmentArtifactOptions(root, helperPath, servicePath)
			if test.name == "service owner" {
				options.OwnerUID = func(path string, _ os.FileInfo) (int, error) {
					if path == servicePath {
						return 501, nil
					}
					return 0, nil
				}
			}
			err := Enroll([]string{"--installation", "installation-1", "--uid", "501", "--loopback-cidr", "127.80.0.0/16"}, options)
			if err == nil {
				t.Fatal("Enroll() accepted an unsafe service artifact")
			}
			for _, path := range []string{filepath.Join(root, EnrollmentReceiptFilename), options.ReceiptPath} {
				if _, statErr := os.Lstat(path); !errors.Is(statErr, os.ErrNotExist) {
					t.Fatalf("receipt created at %s: %v", path, statErr)
				}
			}
		})
	}
}

func TestEnrollRetriesArtifactRegistrationBeforeActivation(t *testing.T) {
	root := t.TempDir()
	helperPath := filepath.Join(root, "helper")
	servicePath := filepath.Join(root, "helper.service")
	writeEnrollmentArtifact(t, helperPath, []byte("helper\n"), 0o755)
	writeEnrollmentArtifact(t, servicePath, []byte("service\n"), 0o644)
	options := enrollmentArtifactOptions(root, helperPath, servicePath)
	registrationError := errors.New("registration failed")
	registrations := 0
	activations := 0
	options.BeforeArtifactRegistration = func() error {
		registrations++
		if registrations == 1 {
			return registrationError
		}
		return nil
	}
	options.ActivateService = func() error { activations++; return nil }
	arguments := []string{"--installation", "installation-1", "--uid", "501", "--loopback-cidr", "127.80.0.0/16"}
	if err := Enroll(arguments, options); !errors.Is(err, registrationError) {
		t.Fatalf("first Enroll() error = %v", err)
	}
	if activations != 0 {
		t.Fatalf("activation calls after registration failure = %d", activations)
	}
	if _, err := os.Stat(filepath.Join(root, EnrollmentReceiptFilename)); err != nil {
		t.Fatalf("enrollment identity was not retained for retry: %v", err)
	}
	if err := Enroll(arguments, options); err != nil {
		t.Fatalf("retry Enroll() error = %v", err)
	}
	if activations != 1 || len(readEnrollmentReceiptState(t, options.ReceiptPath).ServiceArtifacts) != 2 {
		t.Fatalf("registrations = %d, activations = %d", registrations, activations)
	}
}

func enrollmentArtifactOptions(root, helperPath, servicePath string) EnrollmentOptions {
	return EnrollmentOptions{
		ReceiptRoot: root,
		ReceiptPath: filepath.Join(root, "receipts.json"),
		HelperPath:  helperPath,
		ServicePath: servicePath,
		Authority:   "test authority",
		Output:      &bytes.Buffer{},
		LookupAccount: func(uid int) (LocalAccount, error) {
			return LocalAccount{UID: uid, Username: "alice", Local: true}, nil
		},
		EffectiveUID: func() int { return 0 },
		OwnerUID:     func(string, os.FileInfo) (int, error) { return 0, nil },
	}
}

func writeEnrollmentArtifact(t *testing.T, path string, contents []byte, mode os.FileMode) {
	t.Helper()
	if err := os.WriteFile(path, contents, mode); err != nil {
		t.Fatal(err)
	}
}

func readEnrollmentReceiptState(t *testing.T, path string) receiptState {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var state receiptState
	if err := decodeStrictBytes(data, &state); err != nil {
		t.Fatal(err)
	}
	return state
}

func mustRemove(t *testing.T, path string) {
	t.Helper()
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
}
