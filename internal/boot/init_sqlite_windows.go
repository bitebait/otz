// SPDX-License-Identifier: GPL-3.0-or-later

package boot

import "golang.org/x/sys/windows"

func publishFileExclusive(from, to string) error {
	source, err := windows.UTF16PtrFromString(from)
	if err != nil {
		return err
	}
	destination, err := windows.UTF16PtrFromString(to)
	if err != nil {
		return err
	}
	return windows.MoveFile(source, destination)
}
