// SPDX-License-Identifier: GPL-3.0-or-later

package testclient

import "net"

type peerQueue interface {
	Queued() int
}

// connLayer is a wrapper that does not publish a peer queue.
// Underlying reaches the connection that does, or the kernel socket.
type connLayer interface {
	Underlying() net.Conn
}

func queuedBytes(c net.Conn) int {
	for range 8 {
		if c == nil {
			return 0
		}
		if q, ok := c.(peerQueue); ok {
			return q.Queued()
		}
		n, raw, err := socketQueued(c)
		if raw {
			// The socket was reached. A failed probe contributes no bytes.
			if err != nil {
				return 0
			}
			return n
		}
		layer, ok := c.(connLayer)
		if !ok {
			return 0
		}
		next := layer.Underlying()
		if next == nil || next == c {
			return 0
		}
		c = next
	}
	return 0
}
