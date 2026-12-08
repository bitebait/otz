//go:build !unix

// SPDX-License-Identifier: GPL-3.0-or-later

package server

import (
	"fmt"
	"net"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"
)

// FIONREAD reports bytes already queued. A receive with no overlapped result
// waits on a quiet Windows socket, so the probe must not post one.
const fionread = 0x4004667f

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
	var queued uint32
	var ioctlErr error
	if err := raw.Read(func(fd uintptr) bool {
		var returned uint32
		ioctlErr = windows.WSAIoctl(windows.Handle(fd), fionread, nil, 0,
			(*byte)(unsafe.Pointer(&queued)), uint32(unsafe.Sizeof(queued)), &returned, nil, 0)
		return true
	}); err != nil {
		return false, err
	}
	if ioctlErr != nil {
		return false, ioctlErr
	}
	return queued > 0, nil
}
