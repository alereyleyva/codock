package daemon

import (
	"errors"
	"net"
	"syscall"
	"unsafe"
)

const (
	solLocal      = 0
	localPeerCred = 1
)

type xucred struct {
	Version uint32
	UID     uint32
	NGroups int16
	Padding [2]byte
	Groups  [16]uint32
}

func peerUID(connection net.Conn) (int, error) {
	unixConnection, ok := connection.(*net.UnixConn)
	if !ok {
		return 0, errors.New("daemon connection is not a Unix socket")
	}
	rawConnection, err := unixConnection.SyscallConn()
	if err != nil {
		return 0, err
	}
	var credential xucred
	credentialLength := uint32(unsafe.Sizeof(credential))
	var socketError error
	err = rawConnection.Control(func(fd uintptr) {
		_, _, errno := syscall.Syscall6(
			syscall.SYS_GETSOCKOPT,
			fd,
			solLocal,
			localPeerCred,
			uintptr(unsafe.Pointer(&credential)),
			uintptr(unsafe.Pointer(&credentialLength)),
			0,
		)
		if errno != 0 {
			socketError = errno
		}
	})
	if err != nil {
		return 0, err
	}
	if socketError != nil {
		return 0, socketError
	}
	return int(credential.UID), nil
}
