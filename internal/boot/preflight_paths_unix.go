// SPDX-License-Identifier: GPL-3.0-or-later
//go:build unix

package boot

import "syscall"

func preflightDirAccess(path string, _ bool) error {
	const writeAndSearch = 3
	if err := syscall.Access(path, writeAndSearch); err != nil {
		if err == syscall.EROFS || err == syscall.EPERM {
			return syscall.EACCES
		}
		return err
	}
	return nil
}
