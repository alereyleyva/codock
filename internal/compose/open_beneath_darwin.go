//go:build darwin

package compose

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"golang.org/x/sys/unix"
)

func openProjectRoot(root string) (int, error) {
	return unix.Open(root, unix.O_RDONLY|unix.O_DIRECTORY|unix.O_CLOEXEC|unix.O_NOFOLLOW, 0)
}

func closeProjectRoot(fd int) error {
	return unix.Close(fd)
}

func projectRootMatches(rootDescriptor int, root string) (bool, error) {
	current, err := openProjectRoot(root)
	if err != nil {
		return false, err
	}
	defer unix.Close(current)
	var capturedStat, currentStat unix.Stat_t
	if err := unix.Fstat(rootDescriptor, &capturedStat); err != nil {
		return false, err
	}
	if err := unix.Fstat(current, &currentStat); err != nil {
		return false, err
	}
	return capturedStat.Dev == currentStat.Dev && capturedStat.Ino == currentStat.Ino, nil
}

func readFileBeneath(rootDescriptor int, relativePath string, limit int64) ([]byte, error) {
	fd, err := openAtBeneath(rootDescriptor, relativePath, false)
	if err != nil {
		return nil, err
	}
	file := os.NewFile(uintptr(fd), filepath.Base(relativePath))
	defer file.Close()
	contents, err := io.ReadAll(io.LimitReader(file, limit+1))
	if err != nil {
		return nil, err
	}
	if int64(len(contents)) > limit {
		clear(contents)
		return nil, fmt.Errorf("file exceeds %d bytes", limit)
	}
	return contents, nil
}

func validateDirectoryBeneath(rootDescriptor int, relativePath string) error {
	fd, err := openAtBeneath(rootDescriptor, relativePath, true)
	if err == nil {
		err = unix.Close(fd)
	}
	return err
}

func openAtBeneath(rootDescriptor int, relativePath string, directory bool) (int, error) {
	current, err := unix.Dup(rootDescriptor)
	if err != nil {
		return -1, err
	}
	components := splitRelativePath(relativePath)
	if len(components) == 0 {
		return current, nil
	}
	for index, component := range components {
		flags := unix.O_RDONLY | unix.O_CLOEXEC | unix.O_NOFOLLOW
		if index < len(components)-1 || directory {
			flags |= unix.O_DIRECTORY
		}
		next, openErr := unix.Openat(current, component, flags, 0)
		_ = unix.Close(current)
		if openErr != nil {
			return -1, openErr
		}
		current = next
	}
	if !directory {
		var stat unix.Stat_t
		if err := unix.Fstat(current, &stat); err != nil {
			_ = unix.Close(current)
			return -1, err
		}
		if stat.Mode&unix.S_IFMT != unix.S_IFREG {
			_ = unix.Close(current)
			return -1, fmt.Errorf("not a regular file")
		}
	}
	return current, nil
}

func splitRelativePath(path string) []string {
	if path == "." || path == "" {
		return nil
	}
	return strings.Split(filepath.ToSlash(path), "/")
}
