package hosthelper

import (
	"fmt"
	"os"
	"syscall"
)

func openHostsNoFollow(path string) (*os.File, error) {
	descriptor, err := syscall.Open(path, syscall.O_RDONLY|syscall.O_NOFOLLOW, 0)
	if err != nil {
		return nil, fmt.Errorf("open hosts file without following links: %w", err)
	}
	return os.NewFile(uintptr(descriptor), path), nil
}
