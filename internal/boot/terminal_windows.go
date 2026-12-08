// SPDX-License-Identifier: GPL-3.0-or-later

package boot

import (
	"os"
	"unsafe"

	"golang.org/x/sys/windows"
)

func isStandaloneConsole(stdin, stdout *os.File) bool {
	var mode uint32
	if windows.GetConsoleMode(windows.Handle(stdin.Fd()), &mode) != nil ||
		windows.GetConsoleMode(windows.Handle(stdout.Fd()), &mode) != nil {
		return false
	}
	getConsoleProcessList := windows.NewLazySystemDLL("kernel32.dll").NewProc("GetConsoleProcessList")
	var processes [2]uint32
	count, _, _ := getConsoleProcessList.Call(uintptr(unsafe.Pointer(&processes[0])), uintptr(len(processes)))
	return count == 1
}

func enableANSI(file *os.File) (func(), bool) {
	handle := windows.Handle(file.Fd())
	var mode uint32
	if err := windows.GetConsoleMode(handle, &mode); err != nil {
		return nil, false
	}
	ansiMode := mode | windows.ENABLE_PROCESSED_OUTPUT | windows.ENABLE_VIRTUAL_TERMINAL_PROCESSING
	if ansiMode == mode {
		return func() {}, true
	}
	if err := windows.SetConsoleMode(handle, ansiMode); err != nil {
		return nil, false
	}
	return func() { _ = windows.SetConsoleMode(handle, mode) }, true
}
