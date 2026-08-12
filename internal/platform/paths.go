package platform

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"unicode"

	darwinpaths "github.com/alereyleyva/codock/internal/platform/darwin"
	linuxpaths "github.com/alereyleyva/codock/internal/platform/linux"
)

const (
	PrivateDirMode  os.FileMode = 0o700
	PrivateFileMode os.FileMode = 0o600
)

type Paths struct {
	ConfigDir    string
	StateDir     string
	RuntimeDir   string
	GeneratedDir string
	DaemonSocket string
}

type Options struct {
	GOOS      string
	HomeDir   string
	UID       int
	LookupEnv func(string) (string, bool)
}

func Current() (Paths, error) {
	homeDir, err := os.UserHomeDir()
	if err != nil {
		return Paths{}, fmt.Errorf("resolve home directory: %w", err)
	}

	return Resolve(Options{
		GOOS:      runtime.GOOS,
		HomeDir:   homeDir,
		UID:       os.Getuid(),
		LookupEnv: os.LookupEnv,
	})
}

func Resolve(options Options) (Paths, error) {
	if err := validateOptions(options); err != nil {
		return Paths{}, err
	}

	lookupEnv := options.LookupEnv
	if lookupEnv == nil {
		lookupEnv = func(string) (string, bool) { return "", false }
	}

	var paths Paths
	switch options.GOOS {
	case "darwin":
		resolved := darwinpaths.Resolve(options.HomeDir, options.UID)
		paths = Paths{
			ConfigDir:    resolved.ConfigDir,
			StateDir:     resolved.StateDir,
			RuntimeDir:   resolved.RuntimeDir,
			GeneratedDir: resolved.GeneratedDir,
			DaemonSocket: resolved.DaemonSocket,
		}
	case "linux":
		for _, name := range []string{"XDG_CONFIG_HOME", "XDG_STATE_HOME", "XDG_RUNTIME_DIR"} {
			if value, ok := lookupEnv(name); ok && strings.IndexByte(value, 0) >= 0 {
				return Paths{}, fmt.Errorf("%s contains a NUL byte", name)
			}
		}
		resolved := linuxpaths.Resolve(options.HomeDir, lookupEnv)
		paths = Paths{
			ConfigDir:    resolved.ConfigDir,
			StateDir:     resolved.StateDir,
			RuntimeDir:   resolved.RuntimeDir,
			GeneratedDir: resolved.GeneratedDir,
			DaemonSocket: resolved.DaemonSocket,
		}
	default:
		return Paths{}, fmt.Errorf("unsupported platform %q", options.GOOS)
	}

	if err := paths.validateLayout(); err != nil {
		return Paths{}, err
	}
	return paths, nil
}

func (paths Paths) ComposeOverridePath(environmentID string) (string, error) {
	if !validPathID(environmentID) {
		return "", errors.New("environment ID must be a single safe path component")
	}
	if !filepath.IsAbs(paths.GeneratedDir) || filepath.Clean(paths.GeneratedDir) != paths.GeneratedDir {
		return "", errors.New("generated directory must be a clean absolute path")
	}

	environmentDir := filepath.Join(paths.GeneratedDir, environmentID)
	if !isWithin(paths.GeneratedDir, environmentDir) {
		return "", errors.New("generated artifact path escapes generated directory")
	}
	return filepath.Join(environmentDir, "compose.override.yaml"), nil
}

func (paths Paths) ValidateExisting(uid int) error {
	if uid < 0 {
		return errors.New("UID must not be negative")
	}
	if err := paths.validateLayout(); err != nil {
		return err
	}

	seen := make(map[string]struct{})
	for _, entry := range []struct {
		name string
		path string
	}{
		{name: "config directory", path: paths.ConfigDir},
		{name: "state directory", path: paths.StateDir},
		{name: "runtime directory", path: paths.RuntimeDir},
		{name: "generated directory", path: paths.GeneratedDir},
	} {
		if entry.path == "" {
			continue
		}
		if _, ok := seen[entry.path]; ok {
			continue
		}
		seen[entry.path] = struct{}{}
		if err := validateExistingDirectory(entry.name, entry.path, uid); err != nil {
			return err
		}
	}

	if paths.DaemonSocket != "" {
		if err := validateExistingSocket(paths.DaemonSocket, uid); err != nil {
			return err
		}
	}
	return nil
}

func validateOptions(options Options) error {
	if options.UID < 0 {
		return errors.New("UID must not be negative")
	}
	if strings.IndexByte(options.HomeDir, 0) >= 0 {
		return errors.New("home directory contains a NUL byte")
	}
	if !filepath.IsAbs(options.HomeDir) || filepath.Clean(options.HomeDir) != options.HomeDir {
		return errors.New("home directory must be a clean absolute path")
	}
	return nil
}

func (paths Paths) validateLayout() error {
	for name, path := range map[string]string{
		"config directory":    paths.ConfigDir,
		"state directory":     paths.StateDir,
		"runtime directory":   paths.RuntimeDir,
		"generated directory": paths.GeneratedDir,
		"daemon socket":       paths.DaemonSocket,
	} {
		if path == "" {
			continue
		}
		if strings.IndexByte(path, 0) >= 0 || !filepath.IsAbs(path) || filepath.Clean(path) != path {
			return fmt.Errorf("%s must be a clean absolute path", name)
		}
	}
	if paths.StateDir != "" && paths.GeneratedDir != "" && !isWithin(paths.StateDir, paths.GeneratedDir) {
		return errors.New("generated directory must be inside state directory")
	}
	if paths.RuntimeDir != "" && paths.DaemonSocket != "" && filepath.Dir(paths.DaemonSocket) != paths.RuntimeDir {
		return errors.New("daemon socket must be directly inside runtime directory")
	}
	return nil
}

func validateExistingDirectory(name, path string, uid int) error {
	info, err := os.Lstat(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("inspect %s: %w", name, err)
	}
	if info.Mode()&os.ModeSymlink != 0 {
		return fmt.Errorf("%s is a symlink", name)
	}
	if !info.IsDir() {
		return fmt.Errorf("%s is not a directory", name)
	}
	if info.Mode().Perm() != PrivateDirMode {
		return fmt.Errorf("%s mode is %#o, want %#o", name, info.Mode().Perm(), PrivateDirMode)
	}
	if err := validateOwner(name, info, uid); err != nil {
		return err
	}
	return nil
}

func validateExistingSocket(path string, uid int) error {
	info, err := os.Lstat(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("inspect daemon socket: %w", err)
	}
	if info.Mode()&os.ModeSymlink != 0 {
		return errors.New("daemon socket is a symlink")
	}
	if info.Mode()&os.ModeSocket == 0 {
		return errors.New("daemon socket path is not a socket")
	}
	if info.Mode().Perm() != PrivateFileMode {
		return fmt.Errorf("daemon socket mode is %#o, want %#o", info.Mode().Perm(), PrivateFileMode)
	}
	return validateOwner("daemon socket", info, uid)
}

func validateOwner(name string, info os.FileInfo, uid int) error {
	stat, ok := info.Sys().(*syscall.Stat_t)
	if !ok {
		return fmt.Errorf("inspect %s owner", name)
	}
	if int(stat.Uid) != uid {
		return fmt.Errorf("%s owner is %d, want %d", name, stat.Uid, uid)
	}
	return nil
}

func validPathID(value string) bool {
	if value == "" || value == "." || value == ".." || strings.ContainsAny(value, `/\`) {
		return false
	}
	return strings.IndexFunc(value, unicode.IsControl) < 0
}

func isWithin(parent, child string) bool {
	relative, err := filepath.Rel(parent, child)
	return err == nil && relative != ".." && !strings.HasPrefix(relative, ".."+string(filepath.Separator))
}
