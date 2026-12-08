//go:build !windows

// SPDX-License-Identifier: GPL-3.0-or-later

package server

import (
	"errors"
	"syscall"
)

func transientAcceptErrno(err error) bool {
	return errors.Is(err, syscall.EMFILE) ||
		errors.Is(err, syscall.ENFILE) ||
		errors.Is(err, syscall.ENOBUFS) ||
		errors.Is(err, syscall.ENOMEM) ||
		errors.Is(err, syscall.ECONNABORTED)
}
