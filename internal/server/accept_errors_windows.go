// SPDX-License-Identifier: GPL-3.0-or-later

package server

import (
	"errors"
	"syscall"
)

func transientAcceptErrno(err error) bool {
	const (
		wsaEMFILE       syscall.Errno = 10024
		wsaENOBUFS      syscall.Errno = 10055
		wsaECONNABORTED syscall.Errno = 10053
		wsaECONNRESET   syscall.Errno = 10054
	)
	return errors.Is(err, wsaEMFILE) ||
		errors.Is(err, wsaENOBUFS) ||
		errors.Is(err, wsaECONNABORTED) ||
		errors.Is(err, wsaECONNRESET)
}
