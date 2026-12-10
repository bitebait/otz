// SPDX-License-Identifier: GPL-3.0-or-later

package luavm

import (
	"bytes"
	"strings"
	"testing"

	lua "github.com/yuin/gopher-lua"
)

func TestBufferBindingsAndCapturedValues(t *testing.T) {
	template := CompileBuffer(`local value = nil
function saved()
	return value ^ 2, label, "\000pow", "\000buffer", debug.getinfo(1, "l").currentline
end`, 1)
	a, _ := newTestInterface(t, "")
	b, _ := newTestInterface(t, "")
	first, second := a.BindBuffer(template), b.BindBuffer(template)
	a.State().SetGlobal("label", lua.LString("first"))
	b.State().SetGlobal("label", lua.LString("second"))
	run := func(in *Interface, bound *BoundBuffer, value int, label string, offset int) {
		t.Helper()
		if !in.RunBuffer(bound, BufferInvocation{Values: []lua.LValue{lua.LNumber(value)}, BodyOffset: offset}, nil) {
			t.Fatal("RunBuffer failed")
		}
		L := in.State()
		L.Push(L.GetGlobal("saved"))
		if err := L.PCall(0, 5, nil); err != nil {
			t.Fatal(err)
		}
		for i, want := range []lua.LValue{lua.LNumber(value * value), lua.LString(label), lua.LString("\x00pow"), lua.LString("\x00buffer"), lua.LNumber(3 + offset)} {
			if got := L.Get(i + 1); got != want {
				t.Errorf("result %d = %v, want %v", i+1, got, want)
			}
		}
		L.Pop(5)
	}
	if a.RunBuffer(second, BufferInvocation{}, nil) {
		t.Fatal("another interface accepted the binding")
	}
	run(a, first, 3, "first", 2)
	a.State().SetGlobal("old", a.State().GetGlobal("saved"))
	run(b, second, 4, "second", 0)
	run(a, first, 5, "first", 0)
	if !a.LoadBuffer(`local v = old(); assert(v == 9)`) {
		t.Error("old closure lost its captured local")
	}
	a.ReInitState()
	if first.proto != nil || a.RunBuffer(first, BufferInvocation{}, nil) {
		t.Error("retired binding survived a state reset")
	}
	run(b, second, 6, "second", 1)
}

func TestBufferSyntaxMatchesDirectLoad(t *testing.T) {
	for _, tc := range []struct{ name, body string }{
		{name: "illegal_token", body: "local var = @"},
		{name: "unexpected_eof", body: "local var = ("},
		{name: "break_outside_loop", body: "break"},
		{name: "missing_label", body: "goto missing"},
		{name: "duplicate_label", body: "::same::\n::same::"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			in, log := newTestInterface(t, "")
			source := "local value = \"a\\\nb\"\n" + tc.body
			if in.LoadBuffer(source) {
				t.Fatal("direct load accepted invalid source")
			}
			want := in.LastError()
			log.Reset()
			template := CompileBuffer("local value = nil\n"+tc.body, 1)
			bound := in.BindBuffer(template)
			if in.RunBuffer(bound, BufferInvocation{BodyOffset: 1}, func(*Env) { t.Error("setup ran on syntax error") }) {
				t.Fatal("bound buffer accepted invalid source")
			}
			if got := in.LastError(); got != want || !strings.Contains(log.String(), got) {
				t.Errorf("error = %q, want %q (log %q)", got, want, log.String())
			}
			if in.State().GetTop() != 0 {
				t.Error("syntax error left values on the stack")
			}
		})
	}
}

func TestBufferEnvironmentAndReentryMatchDirect(t *testing.T) {
	const body = `
		local n, v = debug.getlocal(1, 1)
		local f = function() return marker, value end
		setfenv(f, {marker = "separate"})
		local marker, captured = f()
		result = table.concat({result or "", n, v, tostring(getfenv() == getfenv(1)),
			tostring(getfenv(0) == _G), marker, captured, select("#", ...)}, "|")
		return 42
	`
	direct, directLog := newTestInterface(t, "")
	if !direct.LoadBufferWith("local value = 3\n"+body, func(*Env) {
		if !direct.LoadBuffer("local value = 4\n" + body) {
			t.Fatal(directLog.String())
		}
	}) {
		t.Fatal(directLog.String())
	}
	in, log := newTestInterface(t, "")
	bound := in.BindBuffer(CompileBuffer("local value = nil\n"+body, 1))
	if !in.RunBuffer(bound, BufferInvocation{Values: []lua.LValue{lua.LNumber(3)}}, func(*Env) {
		if !in.RunBuffer(bound, BufferInvocation{Values: []lua.LValue{lua.LNumber(4)}}, nil) {
			t.Fatal(log.String())
		}
	}) {
		t.Fatal(log.String())
	}
	if got, want := in.GlobalString("result", ""), direct.GlobalString("result", ""); got != want || got == "" {
		t.Errorf("reentrant buffer result %q, direct result %q", got, want)
	}
	if in.State().GetTop() != 0 {
		t.Error("buffer returned values to its caller")
	}
}

func BenchmarkLuaBuffer(b *testing.B) {
	type setupFunc func(*Interface, string, string, *BufferInvocation) func() bool
	modes := []struct {
		name       string
		usesValues bool
		setup      setupFunc
	}{
		{name: "direct", setup: func(in *Interface, _, direct string, _ *BufferInvocation) func() bool {
			return func() bool { return in.LoadBuffer(direct) }
		}},
		{name: "cold", usesValues: true, setup: func(in *Interface, stable, _ string, call *BufferInvocation) func() bool {
			return func() bool { return in.RunBuffer(in.BindBuffer(CompileBuffer(stable, 1)), *call, nil) }
		}},
		{name: "warm", usesValues: true, setup: func(in *Interface, stable, _ string, call *BufferInvocation) func() bool {
			bound := in.BindBuffer(CompileBuffer(stable, 1))
			return func() bool { return in.RunBuffer(bound, *call, nil) }
		}},
	}
	for _, tc := range []struct {
		name, body, prefix string
		value              lua.LValue
		offset             int
	}{
		{name: "power", body: "local function power() return value ^ 2 end\n_result = power() == 9",
			prefix: "local value = 3\n", value: lua.LNumber(3)},
		{name: "plain", body: "_result = value == 3", prefix: "local value = 3\n", value: lua.LNumber(3)},
		{name: "multiline", body: "_result = #value == 1", prefix: "local value = {\n3\n}\n", offset: 2},
	} {
		for _, mode := range modes {
			b.Run(tc.name+"/"+mode.name, func(b *testing.B) {
				in := New(Options{Stack: NewEnvStack(new(bytes.Buffer))})
				in.InitState()
				defer in.Close()
				const local = "local value = nil\n"
				stable, direct := local+tc.body, tc.prefix+tc.body
				call := BufferInvocation{LoadingText: direct, Values: []lua.LValue{tc.value}, BodyOffset: tc.offset}
				run := mode.setup(in, stable, direct, &call)
				b.ReportAllocs()
				for b.Loop() {
					if mode.usesValues && tc.value == nil {
						table := in.State().CreateTable(1, 0)
						table.Append(lua.LNumber(3))
						call.Values[0] = table
					}
					if !run() {
						b.Fatal(in.LastError())
					}
				}
			})
		}
	}
}
