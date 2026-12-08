// SPDX-License-Identifier: GPL-3.0-or-later

package luavm

import (
	"context"
	"strings"
	"testing"

	lua "github.com/yuin/gopher-lua"
)

func FuzzLuaCompileAndCall(f *testing.F) {
	for _, seed := range []string{
		"",
		"return 2 ^ 3, 'a' .. 'b'",
		"return function(",
		"local t = {}; return t.missing()",
		"while true do end",
		"local function f() return 1 + f() end; return f()",
		"local s = 'abc'; while true do s = s .. s end",
	} {
		f.Add(seed)
	}

	f.Fuzz(func(t *testing.T, source string) {
		if len(source) > 4<<10 {
			t.Skip()
		}

		L := lua.NewState(lua.Options{
			SkipOpenLibs:  true,
			CallStackSize: 64,
			RegistrySize:  512,
		})
		defer L.Close()

		chunk, err := Load(L, strings.NewReader(source), "=fuzz")
		if err != nil {
			if api, ok := err.(*lua.ApiError); !ok || api.Type != lua.ApiErrorSyntax {
				t.Fatalf("unexpected compile error: %v", err)
			}
			return
		}

		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		budget := &fuzzLuaBudget{Context: ctx, cancel: cancel, instructions: 1024}
		if strings.Contains(source, "..") {
			budget.strings = L
		}
		L.SetContext(budget)

		L.Push(chunk)
		if err := L.PCall(0, 0, nil); err != nil {
			if api, ok := err.(*lua.ApiError); !ok || api.Type != lua.ApiErrorRun {
				t.Fatalf("unexpected protected-call error: %v", err)
			}
		}
		if top := L.GetTop(); top != 0 {
			t.Fatalf("unbalanced Lua stack: %d", top)
		}
	})
}

type fuzzLuaBudget struct {
	context.Context
	cancel       context.CancelFunc
	instructions int
	strings      *lua.LState
}

func (b *fuzzLuaBudget) Done() <-chan struct{} {
	// The VM checks Done before each instruction. Count concatenation operands on the active frame.
	b.instructions--
	if b.instructions <= 0 {
		b.cancel()
	}
	if L := b.strings; L != nil {
		var size int
		for i := 1; i <= L.GetTop(); i++ {
			if s, ok := L.Get(i).(lua.LString); ok {
				size += len(s)
			}
		}
		if size > 64<<10 {
			b.cancel()
		}
	}
	return b.Context.Done()
}
