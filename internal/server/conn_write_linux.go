// SPDX-License-Identifier: GPL-3.0-or-later

package server

import (
	"net"
	"syscall"
)

func socketBurstWriter(nc net.Conn) func([]byte) (int, error) {
	tcp, ok := nc.(*net.TCPConn)
	if !ok {
		return nil
	}
	raw, err := tcp.SyscallConn()
	if err != nil {
		return nil
	}
	return func(buf []byte) (n int, err error) {
		// The connection writer owns the stream. Do not wait for socket capacity here.
		if controlErr := raw.Control(func(fd uintptr) {
			n, err = syscall.SendmsgN(int(fd), buf, nil, nil, syscall.MSG_DONTWAIT|syscall.MSG_NOSIGNAL)
		}); controlErr != nil {
			return 0, controlErr
		}
		return n, err
	}
}
