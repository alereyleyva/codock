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
	attempts := 0
	activationError := errors.New("service unavailable")
	options := EnrollmentOptions{
		ReceiptRoot: root,
		HelperPath:  filepath.Join(root, "fixed-helper"),
		Authority:   "test authority",
		Output:      &bytes.Buffer{},
		LookupAccount: func(uid int) (LocalAccount, error) {
			return LocalAccount{UID: uid, Username: "alice", Local: true}, nil
		},
		EffectiveUID: func() int { return 0 },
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
	if err := Enroll(arguments, options); err != nil {
		t.Fatalf("repeated Enroll() error = %v", err)
	}
	if attempts != 2 {
		t.Fatalf("activation attempts = %d, want 2", attempts)
	}

	different := []string{"--installation", "installation-1", "--uid", "502", "--loopback-cidr", "127.80.0.0/16"}
	if err := Enroll(different, options); !errors.Is(err, ErrAlreadyEnrolled) {
		t.Fatalf("different Enroll() error = %v", err)
	}
}
