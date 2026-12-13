//go:build windows

// SPDX-License-Identifier: GPL-3.0-or-later

package testclient

import (
	"net"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"
)

// FIONREAD reports bytes the kernel has already queued for the socket.
const fionread = 0x4004667f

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
	var queued uint32
	var ioctlErr error
	if err := raw.Control(func(fd uintptr) {
		var returned uint32
		ioctlErr = windows.WSAIoctl(windows.Handle(fd), fionread, nil, 0,
			(*byte)(unsafe.Pointer(&queued)), uint32(unsafe.Sizeof(queued)), &returned, nil, 0)
	}); err != nil || ioctlErr != nil {
		return 0, true
	}
	return int(queued), true
}
