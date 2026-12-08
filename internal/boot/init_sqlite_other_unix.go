// SPDX-License-Identifier: GPL-3.0-or-later

//go:build unix && !linux && !darwin

package boot

import "syscall"

func renameSQLiteExclusive(_, _ string) error {
	return syscall.ENOTSUP
}
