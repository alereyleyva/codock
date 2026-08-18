package hosthelper

import (
	"errors"
	"net"
	"syscall"
	"unsafe"
)

const (
	hostHelperSolLocal      = 0
	hostHelperLocalPeerCred = 1
)

type hostHelperXUCred struct {
	Version uint32
	UID     uint32
	NGroups int16
	Padding [2]byte
	Groups  [16]uint32
}

func peerUID(connection net.Conn) (int, error) {
	unixConnection, ok := connection.(*net.UnixConn)
	if !ok {
		return 0, errors.New("host-helper connection is not a Unix socket")
	}
	rawConnection, err := unixConnection.SyscallConn()
	if err != nil {
		return 0, err
	}
	var credential hostHelperXUCred
	credentialLength := uint32(unsafe.Sizeof(credential))
	var socketError error
	err = rawConnection.Control(func(descriptor uintptr) {
		_, _, errno := syscall.Syscall6(
			syscall.SYS_GETSOCKOPT,
			descriptor,
			hostHelperSolLocal,
			hostHelperLocalPeerCred,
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
