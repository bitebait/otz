//go:build unix

// SPDX-License-Identifier: GPL-3.0-or-later

package testclient

import (
	"errors"
	"net"
	"syscall"

	"golang.org/x/sys/unix"
)

// socketQueued reports bytes the kernel has already queued.
// raw is true only after a valid RawConn, so a false raw lets the caller look
// through a wrapper. Control does not arm the read path: an expired read
// deadline must not hide those bytes. SyscallConn, Control, and ioctl keep
// their cause. A nil RawConn or a negative count is an explicit error.
func socketQueued(c net.Conn) (int, bool, error) {
	sc, ok := c.(syscall.Conn)
	if !ok {
		return 0, false, nil
	}
	raw, err := sc.SyscallConn()
	if err != nil {
		return 0, false, err
	}
	if raw == nil {
		return 0, false, errors.New("raw connection is nil")
	}
	var n int
	var ioctlErr error
	if err := raw.Control(func(fd uintptr) {
		n, ioctlErr = unix.IoctlGetInt(int(fd), queuedRequest())
	}); err != nil {
		return 0, true, err
	}
	if ioctlErr != nil {
		return 0, true, ioctlErr
	}
	if n < 0 {
		return 0, true, errors.New("socket queue count is invalid")
	}
	return n, true, nil
}
