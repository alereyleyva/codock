package hosthelper

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/netip"
	"os"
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
	return receipt, nil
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
