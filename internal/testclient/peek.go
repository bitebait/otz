// SPDX-License-Identifier: GPL-3.0-or-later

package testclient

import "errors"

// ErrPeekUnsupported is returned where the socket has no non-consuming queue probe.
var ErrPeekUnsupported = errors.New("socket queue probe is not available")
