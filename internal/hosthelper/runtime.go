package hosthelper

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/netip"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"syscall"
	"time"
)

type InstallMode string

const (
	InstallModeRelease           InstallMode = "release"
	InstallModeSourceDevelopment InstallMode = "source-development"
)

type RuntimeProfile struct {
	InstallMode InstallMode
	Namespace   string
	GOOS        string
}

type RuntimePaths struct {
	FilesystemRoot        string
	HelperPath            string
	ServicePath           string
	StateParent           string
	RuntimeParent         string
	EnrollmentReceiptPath string
	ReceiptPath           string
	SocketPath            string
	HostsPath             string
}

type RuntimeProfileOptions struct {
	GOOS           string
	InstallMode    InstallMode
	FilesystemRoot string
}

type ServeRuntimeOptions struct {
	Profile       RuntimeProfile
	Paths         RuntimePaths
	HelperVersion string
	EffectiveUID  func() int
	OwnerUID      func(string, os.FileInfo) (int, error)
	Chown         func(string, int, int) error
	NewServer     func(ServerOptions) (*Server, error)
	StartCommand  func(string, ...string) error
}

func LoadRuntimeProfile(options RuntimeProfileOptions) (RuntimeProfile, RuntimePaths, error) {
	if options.GOOS != "darwin" && options.GOOS != "linux" {
		return RuntimeProfile{}, RuntimePaths{}, errors.New("host-helper runtime supports only macOS and Linux")
	}
	if options.InstallMode != InstallModeRelease && options.InstallMode != InstallModeSourceDevelopment {
		return RuntimeProfile{}, RuntimePaths{}, errors.New("host-helper install mode is invalid")
	}
	root := options.FilesystemRoot
	if root == "" {
		root = "/"
	}
	if !filepath.IsAbs(root) || filepath.Clean(root) != root {
		return RuntimeProfile{}, RuntimePaths{}, errors.New("host-helper filesystem root must be clean and absolute")
	}

	profile := RuntimeProfile{InstallMode: options.InstallMode, GOOS: options.GOOS}
	var helper, service, stateParent, runtimeParent string
	if options.GOOS == "linux" {
		if options.InstallMode == InstallModeRelease {
			profile.Namespace = "codock"
			helper = "/usr/libexec/codock-host-helper"
			service = "/usr/lib/systemd/system/codock-host-helper.service"
			stateParent = "/var/lib/codock"
			runtimeParent = "/run/codock"
		} else {
			profile.Namespace = "codock-source"
			helper = "/usr/local/libexec/codock-host-helper"
			service = "/etc/systemd/system/codock-host-helper-source.service"
			stateParent = "/var/lib/codock-source"
			runtimeParent = "/run/codock-source"
		}
	} else if options.InstallMode == InstallModeRelease {
		profile.Namespace = "com.codock.host-helper"
		helper = "/Library/PrivilegedHelperTools/com.codock.host-helper"
		service = "/Library/LaunchDaemons/com.codock.host-helper.plist"
		stateParent = "/Library/Application Support/Codock"
		runtimeParent = "/var/run/codock"
	} else {
		profile.Namespace = "com.codock.host-helper.source"
		helper = "/Library/PrivilegedHelperTools/com.codock.host-helper.source"
		service = "/Library/LaunchDaemons/com.codock.host-helper.source.plist"
		stateParent = "/Library/Application Support/Codock Source"
		runtimeParent = "/var/run/codock-source"
	}

	rebase := func(path string) string {
		if root == "/" {
			return path
		}
		return filepath.Join(root, path[1:])
	}
	paths := RuntimePaths{
		FilesystemRoot: root,
		HelperPath:     rebase(helper),
		ServicePath:    rebase(service),
		StateParent:    rebase(stateParent),
		RuntimeParent:  rebase(runtimeParent),
		HostsPath:      rebase("/etc/hosts"),
	}
	paths.EnrollmentReceiptPath = filepath.Join(paths.StateParent, EnrollmentReceiptFilename)
	paths.ReceiptPath = filepath.Join(paths.StateParent, "receipts.json")
	paths.SocketPath = filepath.Join(paths.RuntimeParent, "host-helper.sock")
	return profile, paths, nil
}

func ServeRuntime(ctx context.Context, options ServeRuntimeOptions) error {
	if ctx == nil {
		return errors.New("host-helper serve context is required")
	}
	if err := validateRuntimeIdentity(options); err != nil {
		return err
	}
	receipt, err := validateRuntimeEnrollment(options)
	if err != nil {
		return err
	}
	if err := prepareRuntimeParent(options); err != nil {
		return err
	}
	if err := removeStaleRuntimeSocket(options, receipt.AuthorizedUID); err != nil {
		return err
	}
	prefix, err := netip.ParsePrefix(receipt.LoopbackCIDR)
	if err != nil {
		return err
	}
	newServer := options.NewServer
	if newServer == nil {
		newServer = NewServer
	}
	server, err := newServer(ServerOptions{
		SocketPath:     options.Paths.SocketPath,
		HostsPath:      options.Paths.HostsPath,
		ReceiptPath:    options.Paths.ReceiptPath,
		InstallationID: receipt.InstallationID,
		AuthorizedUID:  receipt.AuthorizedUID,
		LoopbackCIDR:   prefix,
		HelperVersion:  options.HelperVersion,
		InstallMode:    options.Profile.InstallMode,
		FinalCleanup: func() error {
			return finalizeFixedRuntime(options.Profile, options.Paths, options.StartCommand)
		},
	})
	if err != nil {
		return err
	}
	chown := options.Chown
	if chown == nil {
		chown = os.Chown
	}
	if err := chown(options.Paths.SocketPath, receipt.AuthorizedUID, -1); err != nil {
		_ = server.Close()
		return fmt.Errorf("assign host-helper socket to enrolled UID: %w", err)
	}
	if err := os.Chmod(options.Paths.SocketPath, 0o600); err != nil {
		_ = server.Close()
		return fmt.Errorf("secure host-helper socket: %w", err)
	}

	serveResult := make(chan error, 1)
	go func() { serveResult <- server.Serve() }()
	select {
	case err := <-serveResult:
		_ = server.Close()
		if errors.Is(err, http.ErrServerClosed) || errors.Is(err, net.ErrClosed) {
			return nil
		}
		return err
	case <-ctx.Done():
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if err := server.Shutdown(shutdownCtx); err != nil {
			_ = server.Close()
			return fmt.Errorf("shut down host-helper server: %w", err)
		}
		err := <-serveResult
		if err != nil && !errors.Is(err, http.ErrServerClosed) && !errors.Is(err, net.ErrClosed) {
			return err
		}
		return nil
	}
}

func validateRuntimeIdentity(options ServeRuntimeOptions) error {
	if options.Profile.GOOS != "darwin" && options.Profile.GOOS != "linux" {
		return errors.New("host-helper runtime profile is invalid")
	}
	if options.Profile.InstallMode != InstallModeRelease && options.Profile.InstallMode != InstallModeSourceDevelopment {
		return errors.New("host-helper runtime profile is invalid")
	}
	expectedProfile, expectedPaths, err := LoadRuntimeProfile(RuntimeProfileOptions{
		GOOS: options.Profile.GOOS, InstallMode: options.Profile.InstallMode, FilesystemRoot: options.Paths.FilesystemRoot,
	})
	if err != nil || expectedProfile != options.Profile || expectedPaths != options.Paths {
		return errors.New("host-helper runtime paths do not match the fixed profile")
	}
	effectiveUID := options.EffectiveUID
	if effectiveUID == nil {
		effectiveUID = os.Geteuid
	}
	if effectiveUID() != 0 {
		return errors.New("host-helper serve requires root")
	}
	return nil
}

func validateRuntimeEnrollment(options ServeRuntimeOptions) (EnrollmentReceipt, error) {
	if err := validateSecureDirectory(options.Paths.StateParent, options.OwnerUID); err != nil {
		return EnrollmentReceipt{}, fmt.Errorf("validate host-helper receipt parent: %w", err)
	}
	info, err := os.Lstat(options.Paths.EnrollmentReceiptPath)
	if err != nil {
		return EnrollmentReceipt{}, fmt.Errorf("inspect host-helper enrollment receipt: %w", err)
	}
	owner, err := pathOwnerUID(options.Paths.EnrollmentReceiptPath, info, options.OwnerUID)
	if err != nil || owner != 0 {
		return EnrollmentReceipt{}, errors.New("host-helper enrollment receipt must be root-owned")
	}
	receipt, err := ReadEnrollmentReceipt(options.Paths.EnrollmentReceiptPath)
	if err != nil {
		return EnrollmentReceipt{}, err
	}
	if receipt.HelperPath != options.Paths.HelperPath {
		return EnrollmentReceipt{}, errors.New("host-helper enrollment receipt names an unexpected helper path")
	}
	if receipt.ProtocolVersion != ProtocolVersion {
		return EnrollmentReceipt{}, errors.New("host-helper enrollment receipt protocol is unsupported")
	}
	prefix, err := netip.ParsePrefix(receipt.LoopbackCIDR)
	if err != nil {
		return EnrollmentReceipt{}, err
	}
	state, err := readRuntimeReceiptState(options.Paths.ReceiptPath, options.OwnerUID, prefix)
	if err != nil {
		return EnrollmentReceipt{}, err
	}
	if state.InstallationID != receipt.InstallationID || state.AuthorizedUID != receipt.AuthorizedUID || state.LoopbackCIDR != receipt.LoopbackCIDR {
		return EnrollmentReceipt{}, errors.New("host-helper artifact receipts do not match enrollment identity")
	}
	expectedArtifacts, err := inspectEnrollmentArtifacts(EnrollmentOptions{
		HelperPath: options.Paths.HelperPath, ServicePath: options.Paths.ServicePath, OwnerUID: options.OwnerUID,
	})
	if err != nil {
		return EnrollmentReceipt{}, err
	}
	if len(state.ServiceArtifacts) != len(expectedArtifacts) {
		return EnrollmentReceipt{}, errors.New("host-helper artifact receipts are incomplete")
	}
	for index := range expectedArtifacts {
		if state.ServiceArtifacts[index] != expectedArtifacts[index] {
			return EnrollmentReceipt{}, errors.New("host-helper service artifact does not match its enrollment receipt")
		}
	}
	return receipt, nil
}

func readRuntimeReceiptState(path string, ownerUID func(string, os.FileInfo) (int, error), loopbackCIDR netip.Prefix) (receiptState, error) {
	info, err := os.Lstat(path)
	if err != nil {
		return receiptState{}, fmt.Errorf("inspect host-helper artifact receipts: %w", err)
	}
	owner, ownerErr := pathOwnerUID(path, info, ownerUID)
	if !info.Mode().IsRegular() || info.Mode()&os.ModeSymlink != 0 || info.Mode().Perm() != 0o600 || ownerErr != nil || owner != 0 {
		return receiptState{}, errors.New("host-helper artifact receipts must be a root-owned regular 0600 file and not a symbolic link")
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return receiptState{}, err
	}
	var state receiptState
	if err := decodeStrictBytes(data, &state); err != nil {
		return receiptState{}, fmt.Errorf("decode host-helper artifact receipts: %w", err)
	}
	if err := validateReceiptState(state, loopbackCIDR); err != nil {
		return receiptState{}, fmt.Errorf("validate host-helper artifact receipts: %w", err)
	}
	return state, nil
}

func prepareRuntimeParent(options ServeRuntimeOptions) error {
	_, err := os.Lstat(options.Paths.RuntimeParent)
	if errors.Is(err, os.ErrNotExist) {
		if err := os.Mkdir(options.Paths.RuntimeParent, 0o755); err != nil {
			return fmt.Errorf("create host-helper runtime parent: %w", err)
		}
	} else if err != nil {
		return fmt.Errorf("inspect host-helper runtime parent: %w", err)
	}
	if err := validateSecureDirectory(options.Paths.RuntimeParent, options.OwnerUID); err != nil {
		return fmt.Errorf("validate host-helper runtime parent: %w", err)
	}
	if err := os.Chmod(options.Paths.RuntimeParent, 0o755); err != nil {
		return fmt.Errorf("set host-helper runtime parent mode: %w", err)
	}
	return nil
}

func validateSecureDirectory(path string, ownerUID func(string, os.FileInfo) (int, error)) error {
	info, err := os.Lstat(path)
	if err != nil {
		return err
	}
	if !info.IsDir() || info.Mode()&os.ModeSymlink != 0 || info.Mode().Perm()&0o022 != 0 {
		return errors.New("path must be a non-writable directory and not a symbolic link")
	}
	owner, err := pathOwnerUID(path, info, ownerUID)
	if err != nil {
		return err
	}
	if owner != 0 {
		return errors.New("path must be root-owned")
	}
	return nil
}

func removeStaleRuntimeSocket(options ServeRuntimeOptions, enrolledUID int) error {
	info, err := os.Lstat(options.Paths.SocketPath)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("inspect host-helper runtime socket: %w", err)
	}
	owner, ownerErr := pathOwnerUID(options.Paths.SocketPath, info, options.OwnerUID)
	if info.Mode()&os.ModeSymlink != 0 || info.Mode()&os.ModeSocket == 0 || info.Mode().Perm() != 0o600 || ownerErr != nil || owner != enrolledUID {
		return errors.New("host-helper runtime socket is not a safe enrolled-user-owned 0600 Unix socket")
	}
	connection, dialErr := net.DialTimeout("unix", options.Paths.SocketPath, 100*time.Millisecond)
	if dialErr == nil {
		_ = connection.Close()
		return errors.New("host-helper runtime socket is already serving")
	}
	if !errors.Is(dialErr, syscall.ECONNREFUSED) {
		return fmt.Errorf("verify stale host-helper runtime socket: %w", dialErr)
	}
	current, err := os.Lstat(options.Paths.SocketPath)
	if err != nil {
		return fmt.Errorf("reinspect stale host-helper runtime socket: %w", err)
	}
	if !os.SameFile(info, current) {
		return errors.New("host-helper runtime socket changed during stale cleanup")
	}
	if err := os.Remove(options.Paths.SocketPath); err != nil {
		return fmt.Errorf("remove stale host-helper runtime socket: %w", err)
	}
	return nil
}

func pathOwnerUID(path string, info os.FileInfo, injected func(string, os.FileInfo) (int, error)) (int, error) {
	if injected != nil {
		return injected(path, info)
	}
	return fileOwnerUID(info)
}

func DefaultRuntimeProfile(mode InstallMode) (RuntimeProfile, RuntimePaths, error) {
	return LoadRuntimeProfile(RuntimeProfileOptions{GOOS: runtime.GOOS, InstallMode: mode, FilesystemRoot: "/"})
}

func finalizeFixedRuntime(profile RuntimeProfile, paths RuntimePaths, startCommand func(string, ...string) error) error {
	expectedProfile, expectedPaths, err := LoadRuntimeProfile(RuntimeProfileOptions{GOOS: profile.GOOS, InstallMode: profile.InstallMode, FilesystemRoot: paths.FilesystemRoot})
	if err != nil || expectedProfile != profile || expectedPaths != paths {
		return errors.New("host-helper final cleanup paths do not match the fixed profile")
	}
	var cleanupErrors []error
	parents := []string{paths.RuntimeParent}
	if profile.InstallMode != InstallModeRelease {
		parents = append(parents, paths.StateParent)
	}
	for _, path := range parents {
		if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) && !errors.Is(err, syscall.ENOTEMPTY) {
			cleanupErrors = append(cleanupErrors, fmt.Errorf("remove empty host-helper runtime parent %s: %w", path, err))
		}
	}
	if startCommand == nil {
		startCommand = runFinalCommand
	}
	if profile.GOOS == "darwin" {
		cleanupErrors = append(cleanupErrors, startCommand("/bin/launchctl", "bootout", "system/"+profile.Namespace))
	} else {
		cleanupErrors = append(cleanupErrors, startCommand("/usr/bin/systemctl", "disable", "--now", filepath.Base(paths.ServicePath)))
	}
	return errors.Join(cleanupErrors...)
}

func runFinalCommand(name string, arguments ...string) error {
	return exec.Command(name, arguments...).Run()
}
