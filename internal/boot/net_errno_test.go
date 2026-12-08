// SPDX-License-Identifier: GPL-3.0-or-later

package boot

import (
	"errors"
	"runtime"
	"syscall"
)

// Winsock uses different error codes from the generic syscall constants.
const (
	wsaAddrInUse   = syscall.Errno(10048)
	wsaConnAborted = syscall.Errno(10053)
	wsaConnReset   = syscall.Errno(10054)
)

func isAddrInUse(err error) bool {
	return errors.Is(err, syscall.EADDRINUSE) ||
		(runtime.GOOS == "windows" && errors.Is(err, wsaAddrInUse))
}

func isConnReset(err error) bool {
	return errors.Is(err, syscall.ECONNRESET) ||
		(runtime.GOOS == "windows" && (errors.Is(err, wsaConnReset) || errors.Is(err, wsaConnAborted)))
}
