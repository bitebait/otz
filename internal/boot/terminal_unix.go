// SPDX-License-Identifier: GPL-3.0-or-later

//go:build unix

package boot

import (
	"os"

	"golang.org/x/sys/unix"
)

func isStandaloneConsole(_, _ *os.File) bool { return false }

func enableANSI(file *os.File) (func(), bool) {
	_, err := unix.IoctlGetWinsize(int(file.Fd()), unix.TIOCGWINSZ)
	return func() {}, err == nil
}
