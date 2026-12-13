//go:build unix

// SPDX-License-Identifier: GPL-3.0-or-later

package testclient

import (
	"net"
	"syscall"

	"golang.org/x/sys/unix"
)

// socketQueued reports bytes the kernel has already queued.
// The boolean is false when this connection has no raw socket, so the caller
// can look through a wrapper. Control does not arm the read path: an expired
// read deadline must not hide those bytes.
func socketQueued(c net.Conn) (int, bool) {
	sc, ok := c.(syscall.Conn)
	if !ok {
		return 0, false
	}
	raw, err := sc.SyscallConn()
	if err != nil || raw == nil {
		return 0, false
	}
	var n int
	var ioctlErr error
	if err := raw.Control(func(fd uintptr) {
		n, ioctlErr = unix.IoctlGetInt(int(fd), queuedRequest())
	}); err != nil || ioctlErr != nil || n < 0 {
		return 0, true
	}
	return n, true
}
