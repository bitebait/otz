// SPDX-License-Identifier: GPL-3.0-or-later

package luavm

import lua "github.com/yuin/gopher-lua"

type reachabilityWitness struct {
	luaReference
	parent      *reachabilityWitness
	owner       *Interface
	firstChild  *reachabilityWitness
	nextSibling *reachabilityWitness
	indexed     bool
}

// ReachabilityWitnesses stores the edges that justify retaining retired values.
type ReachabilityWitnesses struct {
	owners        map[*Interface][]*reachabilityWitness
	callbackLinks []*reachabilityWitness
}

// Lost reports whether the interface has lost a recorded path to a Lua object.
func (ws ReachabilityWitnesses) Lost(in *Interface, canReplaceCallbacks bool) bool {
	return ws.lost(in, canReplaceCallbacks, (*reachabilityWitness).matches)
}

func (ws ReachabilityWitnesses) lost(in *Interface, canReplaceCallbacks bool, matches func(*reachabilityWitness) bool) bool {
	owned := ws.owners[in]
	var checked map[*reachabilityWitness]struct{}
	// Only callback edges can introduce owners below a root.
	if len(owned) != 0 && len(ws.callbackLinks) != 0 {
		checked = make(map[*reachabilityWitness]struct{})
	}
	pending := append(make([]*reachabilityWitness, 0, 8), owned...)
	for len(pending) != 0 {
		last := len(pending) - 1
		w := pending[last]
		pending = pending[:last]
		if _, seen := checked[w]; seen {
			continue
		}
		if !matches(w) {
			return true
		}
		if checked != nil {
			checked[w] = struct{}{}
		}
		for child := w.firstChild; child != nil; child = child.nextSibling {
			pending = append(pending, child)
		}
	}
	// A callback in this VM may be reachable through a root in a different VM.
	for _, w := range owned {
		for parent := w.parent; parent != nil; parent = parent.parent {
			if _, seen := checked[parent]; seen {
				break
			}
			if !matches(parent) {
				return true
			}
			checked[parent] = struct{}{}
		}
	}
	// A script loading in one VM can replace a combat callback in another.
	if canReplaceCallbacks {
		for _, callback := range ws.callbackLinks {
			if _, seen := checked[callback]; !seen && !matches(callback) {
				return true
			}
		}
	}
	return false
}

func (w *reachabilityWitness) matches() bool {
	switch w.edge {
	case reachRoot:
		return w.owner == nil || w.owner.L == w.value
	case reachGlobal:
		return w.owner.L != nil && w.owner.L.G.Global == w.value
	case reachRegistry:
		return w.owner.L != nil && w.owner.L.G.Registry == w.value
	case reachEvent:
		return w.owner.events[int32(w.index)] == w.value
	case reachCallback:
		return w.callback.Get() == w.value
	case reachTableKey:
		return w.parent.value.(*lua.LTable).RawGet(w.value) != lua.LNil
	case reachTableValue:
		return w.parent.value.(*lua.LTable).RawGet(w.key) == w.value
	case reachMetatable:
		switch v := w.parent.value.(type) {
		case *lua.LTable:
			return v.Metatable == w.value
		case *lua.LUserData:
			return v.Metatable == w.value
		}
	case reachEnvironment:
		switch v := w.parent.value.(type) {
		case *lua.LFunction:
			return v.Env == w.value
		case *lua.LUserData:
			return v.Env == w.value
		case *lua.LState:
			return v.Env == w.value
		}
	case reachUpvalue:
		up := w.parent.value.(*lua.LFunction).Upvalues[w.index]
		return up != nil && up.Value() == w.value
	case reachStackValue:
		found := false
		w.parent.value.(*lua.LState).VisitStackValues(func(value lua.LValue) {
			found = found || value == w.value
		})
		return found
	}
	return false
}
