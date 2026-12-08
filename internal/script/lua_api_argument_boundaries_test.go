// SPDX-License-Identifier: GPL-3.0-or-later

package script

import (
	"io"
	"math"
	"slices"
	"strings"
	"testing"

	lua "github.com/yuin/gopher-lua"

	"github.com/bitebait/otz/internal/config"
	"github.com/bitebait/otz/internal/items"
	"github.com/bitebait/otz/internal/luavm"
	"github.com/bitebait/otz/internal/persist/persisttest"
)

func TestLuaPushNumPreservesBits(t *testing.T) {
	L := lua.NewState(lua.Options{SkipOpenLibs: true})
	defer L.Close()
	for _, n := range []float64{
		-2, -1, -0.5, math.Copysign(0, -1), 0, 0.5, 255, 255.5, 256, math.Inf(1),
		math.Float64frombits(0x7ff8000000000001),
	} {
		pushNum(L, n)
		got, ok := L.Get(-1).(lua.LNumber)
		if !ok || math.Float64bits(float64(got)) != math.Float64bits(n) {
			t.Errorf("pushNum(%#x) returned %#x, number: %t", math.Float64bits(n), math.Float64bits(float64(got)), ok)
		}
		L.Pop(1)
	}
}

func TestLuaAPIEdgeArguments(t *testing.T) {
	catalog := new(items.Catalog)
	host := newFakeHost(catalog)
	host.testNPCHost = new(npcTestHost)
	host.store = persisttest.Stub{}
	d := &Deps{
		Stack:  luavm.NewEnvStack(io.Discard),
		Items:  catalog,
		Config: new(config.Config),
	}
	setTestPorts(d, host)
	manager := NewScriptRuntime(d)
	manager.TalkActions = NewTalkActions(d)
	defer manager.TalkActions.Close()
	var names []string
	in := luavm.New(luavm.Options{
		Name:  "Lua API",
		Stack: d.Stack,
		Register: func(in *luavm.Interface) {
			globals := in.State().G.Global
			stdlib := make(map[lua.LValue]lua.LValue)
			globals.ForEach(func(key, value lua.LValue) { stdlib[key] = value })
			d.Binder.Register(in)
			d.Binder.RegisterExtra(in, "npc", "movements")
			globals.ForEach(func(key, value lua.LValue) {
				name, isString := key.(lua.LString)
				fn, isFunc := value.(*lua.LFunction)
				if !isString || !isFunc || stdlib[key] == fn {
					return
				}
				for _, prefix := range []string{"do", "get", "is", "set"} {
					if strings.HasPrefix(string(name), prefix) {
						names = append(names, string(name))
						break
					}
				}
			})
		},
	})
	if !in.InitState() {
		t.Fatal("failed to initialize Lua state")
	}
	defer in.Close()
	if len(names) == 0 {
		t.Fatal("no game Lua globals registered")
	}
	slices.Sort(names)

	L := in.State()
	L.Options.IncludeGoStackTrace = true
	edges := []struct {
		name  string
		value lua.LValue
	}{
		{"nil", lua.LNil},
		{"zero", lua.LNumber(0)},
		{"min-int32", lua.LNumber(math.MinInt32)},
		{"max-int32", lua.LNumber(math.MaxInt32)},
		{"min-int64", lua.LNumber(math.MinInt64)},
		{"above-max-int64", lua.LNumber(0x1p63)},
		{"nan", lua.LNumber(math.NaN())},
		{"positive-infinity", lua.LNumber(math.Inf(1))},
		{"negative-infinity", lua.LNumber(math.Inf(-1))},
		{"empty-string", lua.LString("")},
		{"long-string", lua.LString(strings.Repeat("x", 4096))},
		{"false", lua.LFalse},
		{"true", lua.LTrue},
		{"empty-table", L.NewTable()},
	}
	type argumentCase struct {
		first string
		args  []lua.LValue
	}
	cases := []argumentCase{{first: "none"}}
	for argc := 1; argc <= 8; argc++ {
		// Rotate through all values at each argument position.
		for start, edge := range edges {
			args := make([]lua.LValue, argc)
			for i := range args {
				args[i] = edges[(start+i)%len(edges)].value
			}
			cases = append(cases, argumentCase{edge.name, args})
		}
	}
	t.Logf("%d globals, %d cases per global, %d total calls", len(names), len(cases), len(names)*len(cases))
	for _, name := range names {
		t.Run(name, func(t *testing.T) {
			call := lua.P{Fn: L.GetGlobal(name), NRet: 0, Protect: true}
			for _, tc := range cases {
				if !in.ReserveEnv() {
					t.Fatal("failed to reserve Lua script environment")
				}
				in.Env().SetScriptID(luavm.EventIDUser, in)
				err := L.CallByParam(call, tc.args...)
				in.ReleaseEnv()
				// Argument rejections are Lua runtime errors. PCall also converts Go panics to errors.
				if apiErr, ok := err.(*lua.ApiError); err != nil && (!ok || apiErr.Type != lua.ApiErrorRun) {
					t.Errorf("%d args starting with %s: %v", len(tc.args), tc.first, err)
				}
			}
		})
	}
}
