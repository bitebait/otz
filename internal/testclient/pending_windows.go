//go:build windows

// SPDX-License-Identifier: GPL-3.0-or-later

package testclient

import (
	"errors"
	"net"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"
)

// FIONREAD reports bytes the kernel has already queued for the socket.
const fionread = 0x4004667f

// socketQueued reports bytes the kernel has already queued.
// raw is true only after a valid RawConn, so a false raw lets the caller look
// through a wrapper. Control does not arm the read path: an expired read
// deadline must not hide those bytes. SyscallConn, Control, and ioctl keep
// their cause. A nil RawConn or a count that does not fit in int is an error.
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
	var queued uint32
	var ioctlErr error
	if err := raw.Control(func(fd uintptr) {
		var returned uint32
		ioctlErr = windows.WSAIoctl(windows.Handle(fd), fionread, nil, 0,
			(*byte)(unsafe.Pointer(&queued)), uint32(unsafe.Sizeof(queued)), &returned, nil, 0)
	}); err != nil {
		return 0, true, err
	}
	if ioctlErr != nil {
		return 0, true, ioctlErr
	}
	if uint64(queued) > uint64(^uint(0)>>1) {
		return 0, true, errors.New("socket queue count is invalid")
	}
	return int(queued), true, nil
}
