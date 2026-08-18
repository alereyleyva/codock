package hosthelper

import (
	"errors"
	"net"
	"syscall"
)

func peerUID(connection net.Conn) (int, error) {
	unixConnection, ok := connection.(*net.UnixConn)
	if !ok {
		return 0, errors.New("host-helper connection is not a Unix socket")
	}
	rawConnection, err := unixConnection.SyscallConn()
	if err != nil {
		return 0, err
	}
	var credential *syscall.Ucred
	var socketError error
	err = rawConnection.Control(func(descriptor uintptr) {
		credential, socketError = syscall.GetsockoptUcred(int(descriptor), syscall.SOL_SOCKET, syscall.SO_PEERCRED)
	})
	if err != nil {
		return 0, err
	}
	if socketError != nil {
		return 0, socketError
	}
	return int(credential.Uid), nil
}
