//go:build !unix && !windows

// SPDX-License-Identifier: GPL-3.0-or-later

package testclient

import "net"

// PeekQueued reports that this platform has no non-consuming queue probe.
func PeekQueued(net.Conn) (int, error) { return 0, ErrPeekUnsupported }
