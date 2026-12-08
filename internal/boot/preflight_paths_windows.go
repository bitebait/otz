// SPDX-License-Identifier: GPL-3.0-or-later

package boot

import "syscall"

func preflightDirAccess(path string, createDirectory bool) error {
	name, err := syscall.UTF16PtrFromString(path)
	if err != nil {
		return err
	}
	const (
		fileAddFile         = 2
		fileAddSubdirectory = 4
	)
	access := uint32(fileAddFile)
	if createDirectory {
		access = fileAddSubdirectory
	}
	h, err := syscall.CreateFile(name, access,
		syscall.FILE_SHARE_READ|syscall.FILE_SHARE_WRITE|syscall.FILE_SHARE_DELETE, nil,
		syscall.OPEN_EXISTING, syscall.FILE_FLAG_BACKUP_SEMANTICS, 0)
	if err != nil {
		return err
	}
	return syscall.CloseHandle(h)
}
