package daemon

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"syscall"

	"github.com/alereyleyva/codock/internal/platform"
)

func PrepareRuntime(paths platform.Paths) error {
	syscall.Umask(0o077)

	if err := paths.ValidateExisting(os.Getuid()); err != nil {
		return fmt.Errorf("validate private paths: %w", err)
	}

	created := make(map[string]struct{})
	for _, path := range []string{paths.ConfigDir, paths.StateDir, paths.RuntimeDir, paths.GeneratedDir} {
		if path == "" {
			continue
		}
		if _, exists := created[path]; exists {
			continue
		}
		if err := createPrivateDirectory(path); err != nil {
			return fmt.Errorf("create private directory %s: %w", path, err)
		}
		created[path] = struct{}{}
	}

	if err := paths.ValidateExisting(os.Getuid()); err != nil {
		return fmt.Errorf("validate created private paths: %w", err)
	}
	return nil
}

func createPrivateDirectory(path string) error {
	err := os.Mkdir(path, platform.PrivateDirMode)
	if err == nil || errors.Is(err, os.ErrExist) {
		return nil
	}
	if !errors.Is(err, os.ErrNotExist) {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), platform.PrivateDirMode); err != nil {
		return err
	}
	err = os.Mkdir(path, platform.PrivateDirMode)
	if errors.Is(err, os.ErrExist) {
		return nil
	}
	return err
}

func CleanupSocket(path string) error {
	info, err := os.Lstat(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("inspect daemon socket: %w", err)
	}
	if info.Mode()&os.ModeSymlink != 0 {
		return errors.New("refuse to remove daemon socket symlink")
	}
	if info.Mode()&os.ModeSocket == 0 {
		return errors.New("refuse to remove non-socket daemon path")
	}
	if err := os.Remove(path); err != nil {
		return fmt.Errorf("remove stale daemon socket: %w", err)
	}
	return nil
}

func cleanupSocket(path string) error {
	return CleanupSocket(path)
}
