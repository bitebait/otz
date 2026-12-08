//go:build unix

// SPDX-License-Identifier: GPL-3.0-or-later

package server

import (
	"errors"
	"fmt"
	"net"
	"syscall"
)

// bufferedSocketByte reports a payload byte the kernel already holds.
// net.Conn.Read with a past deadline returns before that read.
func bufferedSocketByte(c net.Conn) (bool, error) {
	sc, ok := c.(syscall.Conn)
	if !ok {
		return false, fmt.Errorf("%T has no raw socket", c)
	}
	raw, err := sc.SyscallConn()
	if err != nil {
		return false, err
	}
	var n int
	var peekErr error
	if err := raw.Read(func(fd uintptr) bool {
		var buf [1]byte
		n, _, peekErr = syscall.Recvfrom(int(fd), buf[:], syscall.MSG_PEEK|syscall.MSG_DONTWAIT)
		return true
	}); err != nil {
		return false, err
	}
	if n > 0 {
		return true, nil
	}
	if peekErr == nil {
		return false, nil
	}
	var errno syscall.Errno
	if errors.As(peekErr, &errno) && (errno == syscall.EAGAIN || errno == syscall.EWOULDBLOCK) {
		return false, nil
	}
	return false, peekErr
}
