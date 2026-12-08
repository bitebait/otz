// SPDX-License-Identifier: GPL-3.0-or-later

package boot

import "golang.org/x/sys/unix"

func renameSQLiteExclusive(from, to string) error {
	return unix.Renameat2(unix.AT_FDCWD, from, unix.AT_FDCWD, to, unix.RENAME_NOREPLACE)
}
