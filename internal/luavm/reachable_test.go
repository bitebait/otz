// SPDX-License-Identifier: GPL-3.0-or-later

package luavm

import (
	"testing"

	lua "github.com/yuin/gopher-lua"
)

func TestReachableWitnessesLinearChain(t *testing.T) {
	for _, n := range []int{1000, 2000} {
		in := New(Options{Stack: NewEnvStack(nil)})
		if !in.InitState() {
			t.Fatal("InitState failed")
		}
		t.Cleanup(in.Close)
		const firstID = 1 << 24
		var head *lua.LTable
		for i := n - 1; i >= 0; i-- {
			node := in.L.NewTable()
			node.RawSetString("id", lua.LNumber(firstID+i))
			if head != nil {
				node.RawSetString("next", head)
			}
			head = node
		}
		in.L.SetGlobal("saved", head)

		indexVisits := 0
		keepers, witnesses := visitReachable([]*Interface{in}, nil, func(value lua.LValue, _ func(ReachableFunction), timer bool) bool {
			id, ok := value.(lua.LNumber)
			return !timer && ok && id >= firstID && id < lua.LNumber(firstID+n)
		}, func() { indexVisits++ })
		if len(keepers) != 0 || witnesses.Lost(in, false) {
			t.Fatalf("N=%d: intact witnesses without timers should survive", n)
		}
		tableReads := 0
		if witnesses.lost(in, false, func(w *reachabilityWitness) bool {
			if w.edge == reachTableKey || w.edge == reachTableValue {
				tableReads++
			}
			return w.matches()
		}) {
			t.Fatalf("N=%d: intact witnesses reported lost", n)
		}
		if indexVisits != 3*n || tableReads != 2*n {
			t.Fatalf("N=%d: index visits=%d, table reads=%d, want %d and %d", n, indexVisits, tableReads, 3*n, 2*n)
		}
		t.Logf("N=%d: index visits=%d, table reads=%d", n, indexVisits, tableReads)
		head.RawSetString("next", lua.LNil)
		if !witnesses.Lost(in, false) {
			t.Fatalf("N=%d: detached chain should invalidate its witnesses", n)
		}
	}
}

func TestReachableWitnessesAcrossCallbacks(t *testing.T) {
	newInterface := func() *Interface {
		in := New(Options{Stack: NewEnvStack(nil)})
		if !in.InitState() {
			t.Fatal("InitState failed")
		}
		t.Cleanup(in.Close)
		return in
	}
	root, callbackVM := newInterface(), newInterface()
	const link, nestedLink, retained, unrelated = lua.LNumber(1 << 24), lua.LNumber(1<<24 + 1), lua.LNumber(1<<24 + 2), lua.LNumber(1<<24 + 3)
	table := root.L.NewTable()
	table.RawSetString("link", link)
	table.RawSetString("unrelated", unrelated)
	root.L.SetGlobal("saved", table)
	noop := func(*lua.LState) int { return 0 }
	fn := callbackVM.L.NewClosure(noop, nestedLink)
	nested := callbackVM.L.NewClosure(noop, retained)
	var firstChecks, nestedChecks int
	_, witnesses := VisitReachable([]*Interface{callbackVM, root}, nil, func(value lua.LValue, add func(ReachableFunction), _ bool) bool {
		switch value {
		case link:
			add(ReachableFunction{Interface: callbackVM, Get: func() *lua.LFunction {
				firstChecks++
				return fn
			}})
		case nestedLink:
			add(ReachableFunction{Interface: callbackVM, Get: func() *lua.LFunction {
				nestedChecks++
				return nested
			}})
		case retained, unrelated:
			return true
		}
		return false
	})
	firstChecks, nestedChecks = 0, 0
	if witnesses.Lost(callbackVM, true) || firstChecks != 1 || nestedChecks != 1 {
		t.Fatalf("intact callbacks checked %d and %d times, want once each", firstChecks, nestedChecks)
	}
	table.RawSetString("unrelated", lua.LNil)
	if witnesses.Lost(callbackVM, false) || !witnesses.Lost(root, false) {
		t.Fatal("the unrelated branch should only invalidate the root VM's witnesses")
	}
	table.RawSetString("link", lua.LNil)
	if !witnesses.Lost(callbackVM, false) {
		t.Fatal("removing a callback's ancestor in another VM should invalidate its witness")
	}
	fn = nil
	if witnesses.Lost(nil, false) || !witnesses.Lost(nil, true) {
		t.Fatal("callback replacement should also be visible to a loader with no witnesses")
	}
}
