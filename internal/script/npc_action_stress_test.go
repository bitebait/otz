// SPDX-License-Identifier: GPL-3.0-or-later

//go:build stress

package script

import "testing"

func TestStressRegisteredNPCBufferLifetime(t *testing.T) {
	checkRegisteredNPCBufferLifetime(t, 10_000)
}
