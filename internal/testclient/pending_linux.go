//go:build linux

// SPDX-License-Identifier: GPL-3.0-or-later

package testclient

import "golang.org/x/sys/unix"

func queuedRequest() uint { return uint(unix.TIOCINQ) }
