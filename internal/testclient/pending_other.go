//go:build !unix && !windows

// SPDX-License-Identifier: GPL-3.0-or-later

package testclient

import "net"

func socketQueued(net.Conn) (int, bool) { return 0, false }
