//go:build windows

// SPDX-License-Identifier: GPL-3.0-or-later

package testclient

import (
	"net"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"
)

// PeekQueued reports bytes the kernel already holds without reading them.
// FIONREAD does not post a receive, so a quiet Windows socket does not wait.
func PeekQueued(c net.Conn) (int, error) {
	sc, ok := c.(syscall.Conn)
	if !ok {
		return 0, ErrPeekUnsupported
	}
	raw, err := sc.SyscallConn()
	if err != nil {
		return 0, err
	}
	var queued uint32
	var ioctlErr error
	if err := raw.Read(func(fd uintptr) bool {
		var returned uint32
		ioctlErr = windows.WSAIoctl(windows.Handle(fd), fionread, nil, 0,
			(*byte)(unsafe.Pointer(&queued)), uint32(unsafe.Sizeof(queued)), &returned, nil, 0)
		return true
	}); err != nil {
		return 0, err
	}
	if ioctlErr != nil {
		return 0, ioctlErr
	}
	return int(queued), nil
}
