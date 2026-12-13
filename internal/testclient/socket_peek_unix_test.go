//go:build unix

// SPDX-License-Identifier: GPL-3.0-or-later

package testclient_test

import (
	"errors"
	"net"
	"syscall"
)

// peekQueued reports bytes the kernel already holds.
// MSG_PEEK with MSG_DONTWAIT does not consume those bytes and does not wait.
func peekQueued(c net.Conn) (int, error) {
	sc, ok := c.(syscall.Conn)
	if !ok {
		return 0, errPeekUnsupported
	}
	raw, err := sc.SyscallConn()
	if err != nil {
		return 0, err
	}
	var n int
	var peekErr error
	if err := raw.Read(func(fd uintptr) bool {
		var buf [256]byte
		n, _, peekErr = syscall.Recvfrom(int(fd), buf[:], syscall.MSG_PEEK|syscall.MSG_DONTWAIT)
		return true
	}); err != nil {
		return 0, err
	}
	if n > 0 {
		return n, nil
	}
	if peekErr == nil {
		return 0, nil
	}
	var errno syscall.Errno
	if errors.As(peekErr, &errno) && (errno == syscall.EAGAIN || errno == syscall.EWOULDBLOCK) {
		return 0, nil
	}
	return 0, peekErr
}
