// SPDX-License-Identifier: GPL-3.0-or-later

//go:build stress

package script

import "testing"

func TestStressRegisteredBufferFollowsAliasesAndReload(t *testing.T) {
	checkRegisteredBufferFollowsAliasesAndReload(t, 10_000)
}

func TestStressRegisteredBufferCachesSyntaxFailure(t *testing.T) {
	checkRegisteredBufferCachesSyntaxFailure(t, 10_000)
}
