// SPDX-License-Identifier: GPL-3.0-or-later

//go:build unix

package boot

import (
	"errors"
	"os"
	"syscall"
)

func publishFileExclusive(from, to string) error {
	err := os.Link(from, to)
	if errors.Is(err, syscall.EPERM) || errors.Is(err, syscall.ENOTSUP) ||
		errors.Is(err, syscall.EOPNOTSUPP) || errors.Is(err, syscall.ENOSYS) {
		// Keep publication atomic on filesystems without hard links.
		return renameSQLiteExclusive(from, to)
	}
	return err
}
