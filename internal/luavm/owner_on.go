// SPDX-License-Identifier: GPL-3.0-or-later

//go:build tfsassert

package luavm

// SetOwnerCheck enables VM ownership assertions after boot, when the world queue owns the VM.
func (in *Interface) SetOwnerCheck(check func() bool) { in.ownerCheck = check }

func (in *Interface) assertOwner(where string) {
	if in.ownerCheck != nil && !in.ownerCheck() {
		panic("luavm: " + in.Name + " " + where + " called outside the VM's owning goroutine")
	}
}
