// SPDX-License-Identifier: GPL-3.0-or-later

//go:build unix

package main

import (
	"os"
	"syscall"
)

// stopSignals end the run so the report is written.
// A hung-up terminal is included. The default disposition would kill the process first.
func stopSignals() []os.Signal {
	return []os.Signal{os.Interrupt, syscall.SIGTERM, syscall.SIGHUP}
}
