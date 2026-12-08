// SPDX-License-Identifier: GPL-3.0-or-later

//go:build tfsassert

package luavm

import "testing"

func TestOwnerCheckPanics(t *testing.T) {
	in, _ := newTestInterface(t, "")
	in.SetOwnerCheck(func() bool { return true })
	if !in.LoadBuffer("x = 1") {
		t.Fatal(in.LastError())
	}
	in.SetOwnerCheck(func() bool { return false })
	defer func() {
		r := recover()
		if r == nil {
			t.Fatal("expected a panic outside the VM's owning goroutine")
		}
		in.SetOwnerCheck(nil)
	}()
	in.LoadBuffer("x = 2")
}
