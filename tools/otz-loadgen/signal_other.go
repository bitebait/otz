// SPDX-License-Identifier: GPL-3.0-or-later

//go:build !unix

package main

import (
	"os"
	"syscall"
)

// stopSignals end the run so the report is written.
func stopSignals() []os.Signal {
	return []os.Signal{os.Interrupt, syscall.SIGTERM}
}
