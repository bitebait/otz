// SPDX-License-Identifier: GPL-3.0-or-later

package luavm

import (
	"bytes"
	"testing"

	lua "github.com/yuin/gopher-lua"
)

func BenchmarkLuaCallback(b *testing.B) {
	var log bytes.Buffer
	in := New(Options{Name: "benchmark", Stack: NewEnvStack(&log)})
	in.InitState()
	b.Cleanup(in.Close)
	if !in.LoadBuffer(`function onThink(cid, interval) return cid > 0 and interval == 1000 end`) {
		b.Fatal(&log)
	}
	id := in.GetEvent("onThink")
	L := in.State()
	for b.Loop() {
		if !in.ReserveEnv() {
			b.Fatal("reserve environment")
		}
		in.Env().SetScriptID(id, in)
		if !in.PushFunction(id) {
			b.Fatal("push callback")
		}
		L.Push(lua.LNumber(0x10000001))
		L.Push(lua.LNumber(1000))
		result := in.CallFunction(2)
		in.ReleaseEnv()
		if !result {
			b.Fatalf("onThink failed: %s", &log)
		}
	}
}
