package hosthelper

import (
	"errors"
	"net"

	"golang.org/x/sys/unix"
)

func sendFileDescriptor(connection *net.UnixConn, descriptor int) error {
	_, _, err := connection.WriteMsgUnix([]byte{0}, unix.UnixRights(descriptor), nil)
	return err
}

func fileDescriptors(control []byte) ([]int, error) {
	messages, err := unix.ParseSocketControlMessage(control)
	if err != nil {
		return nil, err
	}
	for _, message := range messages {
		descriptors, parseErr := unix.ParseUnixRights(&message)
		if parseErr == nil && len(descriptors) > 0 {
			return descriptors, nil
		}
	}
	return nil, errors.New("host helper response did not include a descriptor")
}
