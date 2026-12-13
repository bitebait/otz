// SPDX-License-Identifier: GPL-3.0-or-later

package testclient

import (
	"errors"
	"net"
)

// ErrPeekUnsupported is returned where the socket has no non-consuming queue probe.
var ErrPeekUnsupported = errors.New("socket queue probe is not available")

// PeekQueued reports bytes the kernel already holds for c.
// The count does not consume those bytes. It uses the same Control probe as
// the pending-byte check, so an expired read deadline does not hide them.
// A failed probe returns that error. ErrPeekUnsupported is reserved for a
// platform without the probe, or a connection that is not a raw socket.
func PeekQueued(c net.Conn) (int, error) {
	n, raw, err := socketQueued(c)
	if err != nil {
		return 0, err
	}
	if !raw {
		return 0, ErrPeekUnsupported
	}
	return n, nil
}
