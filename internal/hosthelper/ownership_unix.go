//go:build darwin || linux

package hosthelper

import (
	"errors"
	"os"
	"syscall"
)

func fileOwnerUID(info os.FileInfo) (int, error) {
	metadata, ok := info.Sys().(*syscall.Stat_t)
	if !ok {
		return 0, errors.New("file ownership metadata is unavailable")
	}
	return int(metadata.Uid), nil
}
