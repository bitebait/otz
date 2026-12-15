// SPDX-License-Identifier: GPL-3.0-or-later

//go:build unix

package main

import (
	"syscall"
	"testing"
)

func TestStopSignalsIncludeHangup(t *testing.T) {
	for _, sig := range stopSignals() {
		if sig == syscall.SIGHUP {
			return
		}
	}
	t.Fatal("hangup is not a stop signal")
}
