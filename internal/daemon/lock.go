package daemon

import (
	"errors"
	"fmt"
	"os"
	"syscall"

	"github.com/alereyleyva/codock/internal/platform"
)

var ErrDaemonAlreadyRunning = errors.New("daemon is already running")

type ProcessLock struct {
	file *os.File
}

func AcquireProcessLock(path string) (*ProcessLock, error) {
	file, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR|syscall.O_NOFOLLOW, platform.PrivateFileMode)
	if err != nil {
		return nil, fmt.Errorf("open process lock: %w", err)
	}

	info, err := file.Stat()
	if err != nil {
		file.Close()
		return nil, fmt.Errorf("inspect process lock: %w", err)
	}
	if !info.Mode().IsRegular() {
		file.Close()
		return nil, errors.New("process lock is not a regular file")
	}
	if err := file.Chmod(platform.PrivateFileMode); err != nil {
		file.Close()
		return nil, fmt.Errorf("set process lock mode: %w", err)
	}

	if err := syscall.Flock(int(file.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		file.Close()
		if errors.Is(err, syscall.EWOULDBLOCK) || errors.Is(err, syscall.EAGAIN) {
			return nil, ErrDaemonAlreadyRunning
		}
		return nil, fmt.Errorf("acquire process lock: %w", err)
	}
	return &ProcessLock{file: file}, nil
}

func (lock *ProcessLock) Release() error {
	if lock == nil || lock.file == nil {
		return nil
	}
	file := lock.file
	lock.file = nil
	if err := syscall.Flock(int(file.Fd()), syscall.LOCK_UN); err != nil {
		file.Close()
		return fmt.Errorf("release process lock: %w", err)
	}
	if err := file.Close(); err != nil {
		return fmt.Errorf("close process lock: %w", err)
	}
	return nil
}
