// SPDX-License-Identifier: GPL-3.0-or-later

package luavm

import (
	"strconv"
	"strings"
	"testing"
	"time"

	lua "github.com/yuin/gopher-lua"
)

func TestReInitStateCancelsTimers(t *testing.T) {
	pending := map[uint64]bool{7: true, 8: true}
	in := New(Options{
		Stack:     NewEnvStack(nil),
		StopTimer: func(id uint64) { delete(pending, id) },
	})
	if !in.InitState() {
		t.Fatal("InitState failed")
	}
	t.Cleanup(in.Close)
	in.Timers[1001] = &TimerEvent{EventID: 7}
	in.Timers[1002] = &TimerEvent{EventID: 6} // Already dispatched.

	if !in.ReInitState() {
		t.Fatal("ReInitState failed")
	}
	if len(in.Timers) != 0 || len(pending) != 1 || !pending[8] {
		t.Errorf("Lua timers = %d, pending events = %v", len(in.Timers), pending)
	}
	if _, executed := in.ExecuteTimerObserved(1002, nil); executed {
		t.Error("previously dispatched timer ran after reload")
	}

	in.Timers[1003] = &TimerEvent{EventID: 8}
	in.Close()
	if len(in.Timers) != 0 || len(pending) != 0 {
		t.Errorf("after Close: Lua timers = %d, pending events = %v", len(in.Timers), pending)
	}
}

func TestTimerIsRemovedBeforeCallback(t *testing.T) {
	in := New(Options{Stack: NewEnvStack(nil)})
	if !in.InitState() {
		t.Fatal("InitState failed")
	}
	t.Cleanup(in.Close)
	const eventID = 1001
	const otherID = 1002
	in.Timers[otherID] = &TimerEvent{}
	in.Timers[eventID] = &TimerEvent{
		Function: in.L.NewFunction(func(L *lua.LState) int {
			if _, pending := in.Timers[eventID]; pending {
				t.Error("running timer is still pending")
			}
			if _, pending := in.Timers[otherID]; !pending {
				t.Error("another timer was removed")
			}
			L.Push(lua.LTrue)
			return 1
		}),
	}
	if result, executed := in.ExecuteTimerObserved(eventID, nil); !result || !executed {
		t.Fatalf("timer result, executed = %v, %v", result, executed)
	}
	if _, executed := in.ExecuteTimerObserved(eventID, nil); executed {
		t.Error("same timer executed twice")
	}
}

func TestNPCExpandStringAndDSTLibraries(t *testing.T) {
	for _, tc := range []struct {
		name, zone string
		datapack   bool
	}{
		{name: "npc"},
		{name: "npcOriginal", datapack: true},
		{name: "expand"},
		{name: "expandOriginal", datapack: true},
		{name: "byte"},
		{name: "match"},
		{name: "find"},
		{name: "isdst", zone: "America/New_York"},
		{name: "isdstHalfHour", zone: "Australia/Lord_Howe"},
		{name: "isdstUTC", zone: "UTC"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if tc.datapack {
				requireReference3777(t)
			}
			if tc.zone != "" {
				loc, err := time.LoadLocation(tc.zone)
				if err != nil {
					t.Fatal(err)
				}
				original := time.Local
				time.Local = loc
				t.Cleanup(func() { time.Local = original })
			}
			in, log := newTestInterface(t, "")
			if !in.LoadFile("testdata/npc_strings_and_dst.lua") {
				t.Fatalf("%s\n%s", in.LastError(), log)
			}
			if err := DoString(in.State(), "runLibraryCase("+strconv.Quote(tc.name)+")"); err != nil {
				t.Fatal(err)
			}
		})
	}
}

func TestProtectedErrorRestoresCallerStack(t *testing.T) {
	for _, tc := range []struct {
		name, script string
	}{
		{"recursion", `
			local function descend() return 1 + descend() end
			local ok, err = pcall(descend)
			assert(not ok and err:find("stack overflow", 1, true), tostring(err))
			assert((function(x) return x + 1 end)(41) == 42)
		`},
		{"coroutine", `
			local function descend(n)
				if n == 0 then
					coroutine.yield("paused")
					error("nested coroutine error", 0)
				end
				local child = coroutine.create(descend)
				local ok, value = coroutine.resume(child, n - 1)
				assert(ok and value == "paused", tostring(value))
				coroutine.yield(value)
				ok, value = coroutine.resume(child)
				assert(not ok and value == "nested coroutine error", tostring(value))
				assert(coroutine.status(child) == "dead")
				error(value, 0)
			end
			local root = coroutine.create(descend)
			local ok, value = coroutine.resume(root, 24)
			assert(ok and value == "paused", tostring(value))
			assert(coroutine.status(root) == "suspended")
			ok, value = coroutine.resume(root)
			assert(not ok and value == "nested coroutine error", tostring(value))
			assert(coroutine.status(root) == "dead")
			assert(coroutine.wrap(function() return 42 end)() == 42)
		`},
		{"sort", `
			local t = {}
			for i = 256, 1, -1 do t[#t + 1] = i end
			local ok, err = pcall(table.sort, t, function() return true end)
			assert(not ok and err:find("invalid order function for sorting", 1, true), tostring(err))
			ok, err = pcall(table.sort, t, function() error("comparator failed", 0) end)
			assert(not ok and err == "comparator failed", tostring(err))
			table.sort(t)
			for i = 1, 256 do assert(t[i] == i) end
		`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			in, log := newTestInterface(t, "")
			marker := lua.LString("caller stack")
			in.L.Push(marker)
			if !in.LoadBuffer(tc.script) {
				t.Fatal(log.String())
			}
			if in.L.GetTop() != 1 || in.L.Get(1) != marker || in.stack.Depth() != 0 {
				t.Fatalf("stack after callback: Lua=%d env=%d", in.L.GetTop(), in.stack.Depth())
			}
		})
	}
}

func TestCallFunctionRecoversUpvaluesAndCoroutines(t *testing.T) {
	in, log := newTestInterface(t, "")
	if !in.LoadBuffer(`
		function failing()
			local value = 1
			saved = function() return value end
			local ok, err = pcall(function() error("plain error", 0) end)
			assert(not ok and err == "plain error")
			value = 2
			local ok, err = xpcall(function()
				local captured = "xpcall"
				savedProtected = function() return captured end
				assert(pcall(function() end))
				error("protected error", 0)
			end, function(err) return err end)
			assert(not ok and err == "protected error")
			value = 3
			local resumed, reason = coroutine.resume(coroutine.create(function()
				local parent = coroutine.running()
				local failure = {}
				local child
				local wrapped = coroutine.wrap(function()
					child = coroutine.running()
					error(failure)
				end)
				local ok, err = pcall(wrapped)
				assert(not ok and err == failure)
				assert(coroutine.running() == parent and coroutine.status(child) == "dead")
				local again, message = pcall(wrapped)
				assert(not again and string.find(message, "dead", 1, true))
				assert(coroutine.resume(coroutine.create(function() end)))
				again, message = pcall(wrapped)
				assert(not again and string.find(message, "dead", 1, true))
			end))
			assert(resumed, reason)
			error("callback failed", 0)
		end

		function followup()
			return saved() == 3 and savedProtected() == "xpcall"
		end
	`) {
		t.Fatal(in.LastError())
	}

	if !in.ReserveEnv() {
		t.Fatal("ReserveEnv")
	}
	defer in.ReleaseEnv()
	first := in.GetEvent("failing")
	in.Env().SetScriptID(first, in)
	if !in.PushFunction(first) || in.CallFunction(0) || !strings.Contains(log.String(), "callback failed") {
		t.Fatalf("expected callback failure, got %q", log.String())
	}

	second := in.GetEvent("followup")
	in.Env().SetScriptID(second, in)
	if !in.PushFunction(second) || !in.CallFunction(0) {
		t.Fatalf("follow-up lost captured values: %s", log.String())
	}
	if in.L.GetTop() != 0 || in.L.G.CurrentThread != in.L {
		t.Fatal("callback did not restore the main thread and its stack")
	}
}

func TestLua51RuntimeParity(t *testing.T) {
	in, log := newTestInterface(t, "")
	if !in.LoadFile("testdata/lua51_runtime_parity.lua") {
		t.Fatalf("%s\n%s", in.LastError(), log)
	}
}

func TestPatternFrontierAndChunkReader(t *testing.T) {
	for _, name := range []string{"testFrontierClasses", "testLoadReaderSource"} {
		t.Run(name, func(t *testing.T) {
			in, log := newTestInterface(t, "")
			if !in.LoadFile("testdata/pattern_frontier_and_chunk_reader.lua") {
				t.Fatalf("%s\n%s", in.LastError(), log)
			}
			if err := DoString(in.State(), name+"()"); err != nil {
				t.Fatal(err)
			}
		})
	}
}

func TestLuaErrorHandlersAreNotReusedAfterTraceback(t *testing.T) {
	in, log := newTestInterface(t, "")
	if !in.LoadBuffer(`
		handlers = {}
		debug.traceback = function(message)
			handlers[#handlers + 1] = debug.getinfo(2, "f").func
			return message
		end
		function good() return true end
		function inner() error("inner failure") end
		function outer() reenter(); error("outer failure") end
	`) {
		t.Fatal(log)
	}
	good, inner, outer := in.GetEvent("good"), in.GetEvent("inner"), in.GetEvent("outer")
	call := func(id int32) bool {
		t.Helper()
		if !in.ReserveEnv() {
			t.Fatal("reserve environment")
		}
		defer in.ReleaseEnv()
		in.Env().SetScriptID(id, in)
		if !in.PushFunction(id) {
			t.Fatal("push callback")
		}
		return in.CallFunction(0)
	}
	L := in.State()
	L.SetGlobal("reenter", L.NewFunction(func(*lua.LState) int {
		in.PushFunction(inner)
		in.CallFunction(0)
		return 0
	}))
	if !call(good) || call(outer) || call(inner) || !call(good) || L.GetTop() != 0 {
		t.Fatalf("unexpected results or unbalanced stack: %s", log)
	}
	handlers := L.GetGlobal("handlers").(*lua.LTable)
	first, second, third := handlers.RawGetInt(1), handlers.RawGetInt(2), handlers.RawGetInt(3)
	if handlers.Len() != 3 || first == lua.LNil || second == lua.LNil || third == lua.LNil ||
		first == second || first == third || second == third {
		t.Fatalf("tracebacks did not expose distinct handlers: %v, %v, %v", first, second, third)
	}
}
