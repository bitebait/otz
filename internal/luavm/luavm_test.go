// SPDX-License-Identifier: GPL-3.0-or-later

package luavm

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	lua "github.com/yuin/gopher-lua"
)

func requireReference3777(t *testing.T) string {
	t.Helper()
	root := filepath.Join("..", "..", "reference", "3777")
	if _, err := os.Stat(root); os.IsNotExist(err) {
		t.Skip("reference/3777 is unavailable")
	} else if err != nil {
		t.Fatal(err)
	}
	return root
}

func newTestInterface(t *testing.T, libDir string) (*Interface, *bytes.Buffer) {
	t.Helper()
	var log bytes.Buffer
	in := New(Options{
		Name:   "Test Interface",
		Stack:  NewEnvStack(&log),
		LibDir: libDir,
		Register: func(in *Interface) {
			for _, tbl := range []struct {
				name  string
				names []string
				funcs map[string]lua.LGFunction
			}{
				{"bit", BitNames, BitFuncs()},
				{"os", OSNames, OSFuncs()},
				{"std", StdNames, StdFuncs(&log, &log, &log)},
			} {
				t := in.L.GetGlobal(tbl.name)
				table, ok := t.(*lua.LTable)
				if !ok {
					table = in.L.NewTable()
					in.L.SetGlobal(tbl.name, table)
				}
				for _, n := range tbl.names {
					in.L.SetField(table, n, in.L.NewFunction(tbl.funcs[n]))
				}
			}
		},
	})
	if !in.InitState() {
		t.Fatal("InitState")
	}
	t.Cleanup(in.Close)
	return in, &log
}

func evalNumber(t *testing.T, in *Interface, expr string) float64 {
	t.Helper()
	if !in.LoadBuffer("_r = " + expr) {
		t.Fatalf("LoadBuffer(%q) failed: %s", expr, in.LastError())
	}
	return in.GlobalDouble("_r", -12345)
}

func TestEnvStackDepth21(t *testing.T) {
	s := NewEnvStack(nil)
	for i := 0; i < MaxEnvDepth; i++ {
		if !s.Reserve() {
			t.Fatalf("Reserve %d failed", i)
		}
	}
	if s.Reserve() {
		t.Fatal("depth 22 should exceed the limit")
	}
	if s.Depth() != MaxEnvDepth {
		t.Fatalf("Depth = %d", s.Depth())
	}
	for i := 0; i < MaxEnvDepth+2; i++ {
		s.Release()
	}
	if s.Depth() != 0 {
		t.Fatalf("Depth after releases = %d", s.Depth())
	}
}

func TestBit(t *testing.T) {
	in, _ := newTestInterface(t, "")
	cases := []struct {
		expr string
		want float64
	}{
		{"bit.band(12, 10)", 8},
		{"bit.bor(12, 3)", 15},
		{"bit.bxor(12, 10)", 6},
		{"bit.band(7, 6, 4)", 4},
		{"bit.bnot(0)", -1},
		{"bit.ubnot(0)", 4294967295},
		{"bit.lshift(1, 4)", 16},
		{"bit.rshift(256, 4)", 16},
		{"bit.lshift(1, 31)", -2147483648},
		{"bit.ulshift(1, 31)", 2147483648},
		{"bit.rshift(-8, 1)", -4},
		{"bit.urshift(4294967288, 1)", 2147483644},
		{"bit.uband(4294967295, 255)", 255},
		{"bit.band(true, 1)", 1},
	}
	for _, c := range cases {
		if got := evalNumber(t, in, c.expr); got != c.want {
			t.Errorf("%s = %v, want %v", c.expr, got, c.want)
		}
	}
}

func TestStd(t *testing.T) {
	in, log := newTestInterface(t, "")
	if !in.LoadBuffer(`_a = std.md5("a"); _b = std.sha1("a", 1); _n = std.clog("x", 7, true)`) {
		t.Fatal(in.LastError())
	}
	if got := in.GlobalString("_a", ""); got != "0cc175b9c0f1b6a831c399e269772661" {
		t.Errorf("md5 = %s", got)
	}
	if got := in.GlobalString("_b", ""); got != "86F7E437FAA5A7FCE15D1DDCB9EAEAEA377667B8" {
		t.Errorf("uppercase SHA-1 = %s", got)
	}
	if got := in.GlobalDouble("_n", 0); got != 3 {
		t.Errorf("std.clog returned %v", got)
	}
	if got := log.String(); got != "x\n7\n\n" {
		t.Errorf("log = %q", got)
	}
}

func TestLoadFileGetEventCallFunction(t *testing.T) {
	dir := t.TempDir()
	f := filepath.Join(dir, "a.lua")
	_ = os.WriteFile(f, []byte("#!shebang\nfunction onUse(cid, n)\n  return n == 3\nend\nfunction onOther() end\n"), 0o644)
	in, log := newTestInterface(t, "")
	if !in.LoadFile(f) {
		t.Fatalf("LoadFile: %s", in.LastError())
	}
	id := in.GetEvent("onUse")
	if id != EventIDUser {
		t.Fatalf("id = %d", id)
	}
	if in.GetEvent("onUse") != -1 {
		t.Error("GetEvent should have cleared the global")
	}
	if got := in.GetScript(id); got != f+":onUse" {
		t.Errorf("GetScript = %q", got)
	}
	if got := in.GetEvent("naoExiste"); got != -1 {
		t.Errorf("missing event = %d", got)
	}

	if !in.ReserveEnv() {
		t.Fatal("ReserveEnv")
	}
	in.Env().SetScriptID(id, in)
	if !in.PushFunction(id) {
		t.Fatal("PushFunction")
	}
	in.L.Push(lua.LNumber(1))
	in.L.Push(lua.LNumber(3))
	if !in.CallFunction(2) {
		t.Error("onUse(1,3) should return true")
	}
	in.L.Push(in.events[id])
	in.L.Push(lua.LNumber(1))
	in.L.Push(lua.LNumber(4))
	if in.CallFunction(2) {
		t.Error("onUse(1,4) should return false")
	}
	if in.L.GetTop() != 0 {
		t.Errorf("Lua stack is still nonempty: %d", in.L.GetTop())
	}
	in.ReleaseEnv()
	if log.Len() != 0 {
		t.Errorf("unexpected log: %q", log.String())
	}
}

func TestRuntimeErrorFormat(t *testing.T) {
	dir := t.TempDir()
	f := filepath.Join(dir, "err.lua")
	_ = os.WriteFile(f, []byte("function onUse()\n  error('boom')\nend\n"), 0o644)
	in, log := newTestInterface(t, "")
	if !in.LoadFile(f) {
		t.Fatal(in.LastError())
	}
	id := in.GetEvent("onUse")
	in.ReserveEnv()
	in.Env().SetScriptID(id, in)
	in.PushFunction(id)
	if in.CallFunction(0) {
		t.Error("function with an error should return false")
	}
	in.ReleaseEnv()
	out := log.String()
	want := "\n[Error - Test Interface] \n" + f + ":onUse\nDescription: \n"
	if !strings.HasPrefix(out, want) {
		t.Fatalf("error format:\n%q\nwant prefix\n%q", out, want)
	}
	if !strings.Contains(out, "boom") {
		t.Errorf("missing message: %q", out)
	}
}

func TestSyntaxErrorAndMissingFile(t *testing.T) {
	dir := t.TempDir()
	f := filepath.Join(dir, "bad.lua")
	if err := os.WriteFile(f, []byte("local x = = 1\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	in, log := newTestInterface(t, "")
	if in.LoadFile(f) {
		t.Fatal("loaded a file with invalid syntax")
	}
	if !strings.HasPrefix(in.LastError(), chunkID(f)+":1:") {
		t.Errorf("LastError = %q", in.LastError())
	}
	if !strings.HasPrefix(log.String(), "[Error - LuaInterface::loadFile] "+chunkID(f)+":1:") {
		t.Errorf("log = %q", log.String())
	}
	log.Reset()
	missing := filepath.Join(dir, "missing.lua")
	if in.LoadFile(missing) {
		t.Fatal("loaded a missing file")
	}
	if !strings.HasPrefix(in.LastError(), "cannot open "+missing+": ") {
		t.Errorf("LastError = %q", in.LastError())
	}
	if got, want := log.String(), "[Error - LuaInterface::loadFile] "+in.LastError()+"\n"; got != want {
		t.Errorf("log = %q, want %q", got, want)
	}
}

func TestLoadBufferSyntaxErrorWithoutEnv(t *testing.T) {
	in, log := newTestInterface(t, "")
	if in.LoadBuffer("function (") {
		t.Fatal("LoadBuffer should reject invalid Lua syntax")
	}
	if !strings.HasPrefix(log.String(), "\n[Lua Error] \n") {
		t.Errorf("log = %q", log.String())
	}
}

func TestLoadDirectoryOrderAndLib(t *testing.T) {
	dir := t.TempDir()
	_ = os.WriteFile(filepath.Join(dir, "b.lua"), []byte("order = (order or '') .. 'b'"), 0o644)
	_ = os.WriteFile(filepath.Join(dir, "a.lua"), []byte("order = (order or '') .. 'a'"), 0o644)
	_ = os.WriteFile(filepath.Join(dir, "c.txt"), []byte("garbage"), 0o644)
	_ = os.WriteFile(filepath.Join(dir, ".lua"), []byte("garbage"), 0o644)
	in, _ := newTestInterface(t, dir+"/")
	if got := in.GlobalString("order", ""); got != "ab" {
		t.Errorf("order = %q", got)
	}
	if in.LoadDirectory(filepath.Join(dir, "missing")) {
		t.Error("missing directory should return false")
	}
}

func TestNotImplemented(t *testing.T) {
	in, log := newTestInterface(t, "")
	in.L.SetGlobal("getPlayerName", in.L.NewFunction(NotImplemented("getPlayerName")))
	if in.LoadBuffer("getPlayerName(1)") {
		t.Fatal("calling an unimplemented Lua function should fail")
	}
	if !strings.Contains(log.String(), "getPlayerName: lua function not implemented") {
		t.Errorf("log = %q", log.String())
	}
}

func TestTimerEnvironment(t *testing.T) {
	in, log := newTestInterface(t, "")
	if !in.LoadBuffer("function cb(a, b) got = a .. b end") {
		t.Fatal(in.LastError())
	}
	fn := in.L.GetGlobal("cb").(*lua.LFunction)
	in.Timers[7] = &TimerEvent{ScriptID: 1234, Function: fn, Params: []lua.LValue{lua.LString("x"), lua.LString("y")}}
	in.ExecuteTimer(7)
	if got := in.GlobalString("got", ""); got != "xy" {
		t.Errorf("callback received %q", got)
	}
	if _, ok := in.Timers[7]; ok {
		t.Error("timer should be removed")
	}
	if log.Len() != 0 {
		t.Errorf("log: %q", log.String())
	}
}

func TestChunkIDAndNumberFormat(t *testing.T) {
	for n, want := range map[int]int{50: 50, 52: 52, 53: 55, 59: 55, 60: 55, 80: 55} {
		name := "/" + strings.Repeat("a", n-5) + ".lua"
		got := chunkID(name)
		if len(got) != want || (want == 55 && (!strings.HasPrefix(got, "...") || !strings.HasSuffix(got, "a.lua"))) {
			t.Errorf("chunkID(%d bytes) = %q (%d bytes), want %d", n, got, len(got), want)
		}
	}
	for in, want := range map[float64]string{1000000: "1000000", 0.1: "0.1", 1e15: "1e+15", 3.14159265358979: "3.1415926535898", -5: "-5"} {
		if got := FormatNumber(in); got != want {
			t.Errorf("FormatNumber(%v) = %q, want %q", in, got, want)
		}
	}
}

func TestNestedCallbackErrorName(t *testing.T) {
	in, log := newTestInterface(t, "")
	if !in.ReserveEnv() {
		t.Fatal("ReserveEnv")
	}
	env := in.Env()
	env.SetScriptID(EventIDUser, in)
	if !env.SetCallbackID(7, in) {
		t.Fatal("the first callback should run")
	}
	if env.SetCallbackID(8, in) {
		t.Fatal("nested callback should be rejected")
	}
	in.ReleaseEnv()
	if !strings.Contains(log.String(), "(setCallbackId) Nested callbacks!\n") {
		t.Errorf("log = %q", log.String())
	}
}

func TestCallFunctionKeepsStackBalanced(t *testing.T) {
	dir := t.TempDir()
	f := filepath.Join(dir, "s.lua")
	_ = os.WriteFile(f, []byte("function ok(a, b) return a + b == 3 end\nfunction bad() error('x') end\nfunction many() return 1, 2, 3 end\nfunction none() end\n"), 0o644)
	in, log := newTestInterface(t, "")
	if !in.LoadFile(f) {
		t.Fatal(in.LastError())
	}
	in.L.Push(lua.LString("fica"))
	for _, c := range []struct {
		name   string
		args   []lua.LValue
		result bool
	}{
		{"ok", []lua.LValue{lua.LNumber(1), lua.LNumber(2)}, true},
		{"bad", nil, false},
		{"many", nil, true},
		{"none", nil, false},
	} {
		id := in.GetEvent(c.name)
		if id == -1 {
			t.Fatalf("GetEvent(%s)", c.name)
		}
		if !in.ReserveEnv() {
			t.Fatal("ReserveEnv")
		}
		in.Env().SetScriptID(id, in)
		if !in.PushFunction(id) {
			t.Fatalf("PushFunction(%s)", c.name)
		}
		for _, a := range c.args {
			in.L.Push(a)
		}
		if got := in.CallFunction(len(c.args)); got != c.result {
			t.Errorf("%s = %v, want %v", c.name, got, c.result)
		}
		if in.L.GetTop() != 1 {
			t.Errorf("%s: Lua stack depth = %d, want 1", c.name, in.L.GetTop())
		}
		in.ReleaseEnv()
	}
	if strings.Contains(log.String(), "Stack size changed!") {
		t.Errorf("unexpected report: %q", log.String())
	}
}
