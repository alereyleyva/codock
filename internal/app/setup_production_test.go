package app

import (
	"context"
	"errors"
	"reflect"
	"testing"
	"time"

	"github.com/alereyleyva/codock/internal/hosthelper"
	"github.com/alereyleyva/codock/internal/reconcile"
)

func TestProductionSetupRequestsExactSourceHelperEnrollmentAndActivatesRuntime(t *testing.T) {
	activator := &setupRuntimeActivator{}
	root := t.TempDir()
	helperChecks := 0
	setup, err := newProductionSetupReconciler(productionSetupOptions{
		InstallMode:    hosthelper.InstallModeSourceDevelopment,
		GOOS:           "darwin",
		FilesystemRoot: root,
		InstallationID: "installation-1",
		AuthorizedUID:  501,
		LoopbackCIDR:   "127.80.0.0/16",
		Paths:          daemonTestPaths(root),
		Runtime:        activator,
		VerifyDocker:   func(context.Context) error { return nil },
		VerifyCompose:  func(context.Context) error { return nil },
		VerifyHelper: func(context.Context) error {
			helperChecks++
			if helperChecks == 1 {
				return errors.New("not enrolled")
			}
			return nil
		},
		InspectUserService: func(context.Context) error { return nil },
	})
	if err != nil {
		t.Fatal(err)
	}
	preview, err := setup.Preview(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	var elevation *reconcile.ElevationRequest
	for _, change := range preview.Changes {
		if change.Name == "host_helper" {
			elevation = change.Elevation
		}
		if change.Name == "user_service" && change.Status != reconcile.SetupChangeUnchanged {
			t.Fatalf("source-development user service change = %#v", change)
		}
	}
	_, helperPaths, err := hosthelper.LoadRuntimeProfile(hosthelper.RuntimeProfileOptions{GOOS: "darwin", InstallMode: hosthelper.InstallModeSourceDevelopment, FilesystemRoot: root})
	if err != nil {
		t.Fatal(err)
	}
	want := &reconcile.ElevationRequest{Executable: helperPaths.HelperPath, Arguments: []string{
		"enroll", "--installation", "installation-1", "--uid", "501", "--loopback-cidr", "127.80.0.0/16",
	}}
	if !reflect.DeepEqual(elevation, want) {
		t.Fatalf("elevation = %#v, want %#v", elevation, want)
	}
	if _, err := setup.Setup(context.Background()); err != nil {
		t.Fatal(err)
	}
	if activator.calls != 1 {
		t.Fatalf("runtime activations = %d, want 1", activator.calls)
	}
}

func TestProductionHelperEnrollmentWaitsForHelperSocketAfterServiceActivation(t *testing.T) {
	activator := &setupRuntimeActivator{}
	attempts := 0
	adapter := &productionHelperEnrollment{
		runtime: activator,
		verify: func(context.Context) error {
			attempts++
			if attempts < 3 {
				return errors.New("helper socket is not ready")
			}
			return nil
		},
		startupTimeout: 100 * time.Millisecond,
		retryInterval:  time.Millisecond,
	}
	if _, err := adapter.Apply(context.Background()); err != nil {
		t.Fatal(err)
	}
	if attempts != 3 || activator.calls != 1 {
		t.Fatalf("verification attempts = %d, activations = %d", attempts, activator.calls)
	}
}

func TestProductionReleaseSetupRejectsUntrustedPackageBeforeElevationOrActivation(t *testing.T) {
	activator := &setupRuntimeActivator{}
	root := t.TempDir()
	setup, err := newProductionSetupReconciler(productionSetupOptions{
		InstallMode:        hosthelper.InstallModeRelease,
		GOOS:               "darwin",
		FilesystemRoot:     root,
		InstallationID:     "installation-1",
		AuthorizedUID:      501,
		LoopbackCIDR:       "127.80.0.0/16",
		Paths:              daemonTestPaths(root),
		Runtime:            activator,
		VerifyDocker:       func(context.Context) error { return nil },
		VerifyCompose:      func(context.Context) error { return nil },
		VerifyPackage:      func(context.Context) error { return errors.New("package signature is untrusted") },
		VerifyHelper:       func(context.Context) error { return errors.New("not enrolled") },
		InspectUserService: func(context.Context) error { return nil },
	})
	if err != nil {
		t.Fatal(err)
	}
	preview, err := setup.Preview(context.Background())
	if err == nil || !errors.Is(err, errUntrustedInstalledPackage) {
		t.Fatalf("Preview() result = %#v, error = %v", preview, err)
	}
	for _, change := range preview.Changes {
		if change.Elevation != nil {
			t.Fatalf("untrusted package exposed elevation request: %#v", change)
		}
	}
	if activator.calls != 0 {
		t.Fatalf("runtime activations = %d, want 0", activator.calls)
	}
}

func TestProductionReleaseSetupRechecksPackageBeforeActivation(t *testing.T) {
	activator := &setupRuntimeActivator{}
	packageChecks := 0
	adapter := &productionHelperEnrollment{
		runtime: activator,
		verifyPackage: func(context.Context) error {
			packageChecks++
			if packageChecks > 1 {
				return errors.New("package changed after preview")
			}
			return nil
		},
		verify:         func(context.Context) error { return nil },
		startupTimeout: 100 * time.Millisecond,
		retryInterval:  time.Millisecond,
	}
	if _, err := adapter.Preview(context.Background()); err != nil {
		t.Fatal(err)
	}
	if _, err := adapter.Apply(context.Background()); !errors.Is(err, errUntrustedInstalledPackage) {
		t.Fatalf("Apply() error = %v", err)
	}
	if activator.calls != 0 {
		t.Fatalf("runtime activations = %d, want 0", activator.calls)
	}
}

type setupRuntimeActivator struct{ calls int }

func (runtime *setupRuntimeActivator) Activate(context.Context) error {
	runtime.calls++
	return nil
}
