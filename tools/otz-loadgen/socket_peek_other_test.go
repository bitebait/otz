//go:build !unix && !windows

// SPDX-License-Identifier: GPL-3.0-or-later

package main

import "net"

func peekQueued(net.Conn) (int, error) { return 0, errPeekUnsupported }
