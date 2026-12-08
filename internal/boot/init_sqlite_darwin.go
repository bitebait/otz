// SPDX-License-Identifier: GPL-3.0-or-later

package boot

import "golang.org/x/sys/unix"

func renameSQLiteExclusive(from, to string) error {
	return unix.RenamexNp(from, to, unix.RENAME_EXCL)
}
