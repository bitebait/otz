// SPDX-License-Identifier: GPL-3.0-or-later

//go:build !tfsassert

package luavm

// SetOwnerCheck stores the ownership check supplied by the Lua interface caller.
func (in *Interface) SetOwnerCheck(check func() bool) { in.ownerCheck = check }

func (in *Interface) assertOwner(string) {}
