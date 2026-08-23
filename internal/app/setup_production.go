package app

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"time"

	"github.com/alereyleyva/codock/internal/daemon"
	"github.com/alereyleyva/codock/internal/docker"
	"github.com/alereyleyva/codock/internal/hosthelper"
	"github.com/alereyleyva/codock/internal/platform"
	"github.com/alereyleyva/codock/internal/reconcile"
)

type runtimeActivator interface {
	Activate(context.Context) error
}

type runtimeStatus interface {
	IsActive() bool
}

var errUntrustedInstalledPackage = errors.New("installed Codock package is untrusted")

type productionSetupOptions struct {
	InstallMode        hosthelper.InstallMode
	GOOS               string
	FilesystemRoot     string
	InstallationID     string
	AuthorizedUID      int
	LoopbackCIDR       string
	Paths              platform.Paths
	Runtime            runtimeActivator
	VerifyDocker       func(context.Context) error
	VerifyCompose      func(context.Context) error
	VerifyPackage      func(context.Context) error
	VerifyHelper       func(context.Context) error
	InspectUserService func(context.Context) error
}

func newProductionSetupReconciler(options productionSetupOptions) (*reconcile.SetupReconciler, error) {
	if options.InstallMode != hosthelper.InstallModeRelease && options.InstallMode != hosthelper.InstallModeSourceDevelopment {
		return nil, errors.New("production setup install mode is invalid")
	}
	if options.GOOS != "darwin" && options.GOOS != "linux" {
		return nil, errors.New("production setup supports only macOS and Linux")
	}
	if options.Runtime == nil || options.InstallationID == "" || options.AuthorizedUID < 0 || options.LoopbackCIDR == "" {
		return nil, errors.New("production setup runtime identity is incomplete")
	}
	if options.VerifyPackage == nil {
		if options.InstallMode == hosthelper.InstallModeRelease {
			options.VerifyPackage = func(ctx context.Context) error {
				return verifyCurrentReleasePackage(ctx, options.FilesystemRoot)
			}
		} else {
			options.VerifyPackage = func(context.Context) error { return nil }
		}
	}
	_, helperPaths, err := hosthelper.LoadRuntimeProfile(hosthelper.RuntimeProfileOptions{
		GOOS: options.GOOS, InstallMode: options.InstallMode, FilesystemRoot: options.FilesystemRoot,
	})
	if err != nil {
		return nil, err
	}
	if options.VerifyDocker == nil {
		options.VerifyDocker = func(ctx context.Context) error {
			client, err := docker.NewClient(ctx)
			if err != nil {
				return err
			}
			return client.Close()
		}
	}
	if options.VerifyCompose == nil {
		options.VerifyCompose = func(ctx context.Context) error {
			return exec.CommandContext(ctx, "docker", "compose", "version", "--short").Run()
		}
	}
	if options.VerifyHelper == nil {
		options.VerifyHelper = func(ctx context.Context) error {
			client, err := hosthelper.Dial(ctx, hosthelper.ClientOptions{
				SocketPath: helperPaths.SocketPath, InstallationID: options.InstallationID, EnrolledUID: options.AuthorizedUID,
			})
			if err != nil {
				return err
			}
			defer client.Close()
			inspection, err := client.InspectInstallation(ctx)
			if err != nil {
				return err
			}
			if inspection.InstallMode != options.InstallMode || inspection.AuthorizedUID != options.AuthorizedUID || inspection.LoopbackCIDR != options.LoopbackCIDR {
				return errors.New("host helper enrollment does not match this daemon")
			}
			return nil
		}
	}
	if options.InspectUserService == nil {
		options.InspectUserService = func(context.Context) error {
			info, err := os.Lstat(options.Paths.DaemonSocket)
			if err != nil {
				return err
			}
			if info.Mode()&os.ModeSocket == 0 || info.Mode()&os.ModeSymlink != 0 {
				return errors.New("current daemon socket is invalid")
			}
			return nil
		}
	}

	capabilities := &productionSetupCapabilities{goos: options.GOOS, docker: options.VerifyDocker, compose: options.VerifyCompose}
	paths := &productionPrivatePaths{paths: options.Paths, uid: options.AuthorizedUID}
	helper := &productionHelperEnrollment{
		runtime: options.Runtime, verifyPackage: options.VerifyPackage, verify: options.VerifyHelper,
		startupTimeout: 5 * time.Second, retryInterval: 50 * time.Millisecond,
		elevation: reconcile.ElevationRequest{Executable: helperPaths.HelperPath, Arguments: []string{
			"enroll", "--installation", options.InstallationID, "--uid", strconv.Itoa(options.AuthorizedUID), "--loopback-cidr", options.LoopbackCIDR,
		}},
	}
	service := &productionUserService{mode: options.InstallMode, inspect: options.InspectUserService}
	shared := &productionSharedResources{runtime: options.Runtime}
	return reconcile.NewSetupReconciler(reconcile.SetupOptions{
		Capabilities: capabilities, Paths: paths, Helper: helper, Service: service, Shared: shared,
	})
}

func verifyCurrentReleasePackage(ctx context.Context, filesystemRoot string) error {
	_, err := hosthelper.VerifyInstalledPackage(ctx, hosthelper.PackageTrustOptions{
		FilesystemRoot: filesystemRoot, ExpectedVersion: CurrentBuildInfo().Version,
		ExpectedAuthority: CurrentReleaseAuthority(), RequiredOwnerUID: 0,
	})
	return err
}

type productionSetupCapabilities struct {
	goos    string
	docker  func(context.Context) error
	compose func(context.Context) error
}

func (adapter *productionSetupCapabilities) Verify(ctx context.Context) ([]reconcile.SetupCheck, error) {
	checks := []reconcile.SetupCheck{{Name: "platform", Status: reconcile.SetupCheckOK, Message: adapter.goos + " is supported"}}
	checks = append(checks, setupCapabilityCheck(ctx, "docker_engine", "Docker Engine is available", adapter.docker))
	checks = append(checks, setupCapabilityCheck(ctx, "docker_compose", "Docker Compose is available", adapter.compose))
	return checks, nil
}

func setupCapabilityCheck(ctx context.Context, name, success string, verify func(context.Context) error) reconcile.SetupCheck {
	if err := verify(ctx); err != nil {
		return reconcile.SetupCheck{Name: name, Status: reconcile.SetupCheckFailed, Message: name + " is unavailable"}
	}
	return reconcile.SetupCheck{Name: name, Status: reconcile.SetupCheckOK, Message: success}
}

type productionPrivatePaths struct {
	paths platform.Paths
	uid   int
}

func (adapter *productionPrivatePaths) Preview(context.Context) ([]reconcile.SetupChange, error) {
	status := reconcile.SetupChangeUnchanged
	if !adapter.ready() {
		status = reconcile.SetupChangePending
	}
	return []reconcile.SetupChange{{Name: "private_paths", Description: "Initialize private Codock paths", Status: status}}, nil
}

func (adapter *productionPrivatePaths) Apply(context.Context) ([]reconcile.SetupChange, error) {
	ready := adapter.ready()
	if err := daemon.PrepareRuntime(adapter.paths); err != nil {
		return nil, err
	}
	status := reconcile.SetupChangeUnchanged
	if !ready {
		status = reconcile.SetupChangeApplied
	}
	return []reconcile.SetupChange{{Name: "private_paths", Description: "Initialize private Codock paths", Status: status}}, nil
}

func (adapter *productionPrivatePaths) ready() bool {
	for _, path := range []string{adapter.paths.ConfigDir, adapter.paths.StateDir, adapter.paths.RuntimeDir, adapter.paths.GeneratedDir} {
		info, err := os.Lstat(path)
		if err != nil || !info.IsDir() {
			return false
		}
	}
	return adapter.paths.ValidateExisting(adapter.uid) == nil
}

type productionHelperEnrollment struct {
	runtime        runtimeActivator
	verifyPackage  func(context.Context) error
	verify         func(context.Context) error
	elevation      reconcile.ElevationRequest
	startupTimeout time.Duration
	retryInterval  time.Duration
}

func (adapter *productionHelperEnrollment) Preview(ctx context.Context) ([]reconcile.SetupChange, error) {
	if err := adapter.verifyInstalledPackage(ctx); err != nil {
		return nil, err
	}
	if status, ok := adapter.runtime.(runtimeStatus); ok && status.IsActive() {
		return []reconcile.SetupChange{{Name: "host_helper", Description: "Verify and activate the enrolled host helper", Status: reconcile.SetupChangeUnchanged}}, nil
	}
	change := reconcile.SetupChange{Name: "host_helper", Description: "Enroll the fixed host helper and activate host networking", Status: reconcile.SetupChangePending}
	if err := adapter.verify(ctx); err != nil {
		change.Privileged = true
		change.Elevation = &adapter.elevation
	}
	return []reconcile.SetupChange{change}, nil
}

func (adapter *productionHelperEnrollment) Apply(ctx context.Context) ([]reconcile.SetupChange, error) {
	if err := adapter.verifyInstalledPackage(ctx); err != nil {
		return nil, err
	}
	if err := waitForHelperStartup(ctx, adapter.verify, adapter.startupTimeout, adapter.retryInterval); err != nil {
		return nil, fmt.Errorf("verify enrolled host helper: %w", err)
	}
	wasActive := false
	if status, ok := adapter.runtime.(runtimeStatus); ok {
		wasActive = status.IsActive()
	}
	if err := adapter.runtime.Activate(ctx); err != nil {
		return nil, err
	}
	status := reconcile.SetupChangeApplied
	if wasActive {
		status = reconcile.SetupChangeUnchanged
	}
	return []reconcile.SetupChange{{Name: "host_helper", Description: "Verify and activate the enrolled host helper", Status: status}}, nil
}

func (adapter *productionHelperEnrollment) verifyInstalledPackage(ctx context.Context) error {
	if adapter.verifyPackage == nil {
		return nil
	}
	if err := adapter.verifyPackage(ctx); err != nil {
		return fmt.Errorf("%w: %v", errUntrustedInstalledPackage, err)
	}
	return nil
}

func waitForHelperStartup(ctx context.Context, verify func(context.Context) error, timeout, interval time.Duration) error {
	if timeout <= 0 {
		timeout = 5 * time.Second
	}
	if interval <= 0 {
		interval = 50 * time.Millisecond
	}
	startupCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	for {
		err := verify(startupCtx)
		if err == nil {
			return nil
		}
		timer := time.NewTimer(interval)
		select {
		case <-startupCtx.Done():
			timer.Stop()
			if ctx.Err() != nil {
				return errors.Join(err, ctx.Err())
			}
			return err
		case <-timer.C:
		}
	}
}

type productionUserService struct {
	mode    hosthelper.InstallMode
	inspect func(context.Context) error
}

func (adapter *productionUserService) Preview(ctx context.Context) ([]reconcile.SetupChange, error) {
	description := "Inspect the existing Codock user service"
	if adapter.mode == hosthelper.InstallModeSourceDevelopment {
		description = "Use the current source-development daemon without starting another service"
	}
	if err := adapter.inspect(ctx); err != nil {
		return nil, fmt.Errorf("inspect current Codock daemon: %w", err)
	}
	return []reconcile.SetupChange{{Name: "user_service", Description: description, Status: reconcile.SetupChangeUnchanged}}, nil
}

func (adapter *productionUserService) Apply(ctx context.Context) ([]reconcile.SetupChange, error) {
	return adapter.Preview(ctx)
}

type productionSharedResources struct {
	runtime runtimeActivator
}

func (adapter *productionSharedResources) Preview(context.Context) ([]reconcile.SetupChange, error) {
	status := reconcile.SetupChangePending
	if current, ok := adapter.runtime.(runtimeStatus); ok && current.IsActive() {
		status = reconcile.SetupChangeUnchanged
	}
	return []reconcile.SetupChange{{Name: "shared_resources", Description: "Activate shared resolver and proxy resources", Status: status}}, nil
}

func (adapter *productionSharedResources) Apply(context.Context) ([]reconcile.SetupChange, error) {
	status := reconcile.SetupChangeApplied
	if current, ok := adapter.runtime.(runtimeStatus); ok && current.IsActive() {
		status = reconcile.SetupChangeUnchanged
	}
	return []reconcile.SetupChange{{Name: "shared_resources", Description: "Activate shared resolver and proxy resources", Status: status}}, nil
}

func validateInstallMode(mode hosthelper.InstallMode) error {
	if mode != hosthelper.InstallModeRelease && mode != hosthelper.InstallModeSourceDevelopment {
		return fmt.Errorf("invalid Codock install mode %q", strings.TrimSpace(string(mode)))
	}
	return nil
}
