// SPDX-License-Identifier: GPL-3.0-or-later

package luavm

import lua "github.com/yuin/gopher-lua"

// ReachableFunction is a combat callback conditional on its owning object.
type ReachableFunction struct {
	Interface *Interface
	Get       func() *lua.LFunction
}

// VisitReachable visits normal roots before timer roots. It returns the timers
// and the normal witnesses that reach values selected by visit.
func VisitReachable(interfaces []*Interface, roots []lua.LValue, visit func(lua.LValue, func(ReachableFunction), bool) bool) (map[*TimerEvent]struct{}, ReachabilityWitnesses) {
	return visitReachable(interfaces, roots, visit, nil)
}

func visitReachable(interfaces []*Interface, roots []lua.LValue, visit func(lua.LValue, func(ReachableFunction), bool) bool, inspectWitness func()) (map[*TimerEvent]struct{}, ReachabilityWitnesses) {
	var normal []reachabilityWitness
	addNormal := func(ref luaReference, parent *reachabilityWitness, owner *Interface) {
		if reachableType(ref.value) {
			normal = append(normal, reachabilityWitness{luaReference: ref, parent: parent, owner: owner})
		}
	}
	for _, root := range roots {
		addNormal(luaReference{value: root}, nil, nil)
	}
	for _, in := range interfaces {
		in.assertOwner("VisitReachable")
		addNormal(luaReference{value: in.L, edge: reachRoot}, nil, in)
		addNormal(luaReference{value: in.L.G.Registry, edge: reachRegistry}, nil, in)
		for id, fn := range in.events {
			if _, conditional := in.callbacks[id]; !conditional {
				addNormal(luaReference{value: fn, edge: reachEvent, index: int(id)}, nil, in)
			}
		}
		addNormal(luaReference{value: in.L.G.Global, edge: reachGlobal}, nil, in)
	}
	var witnesses ReachabilityWitnesses
	normalSeen := make(map[lua.LValue]struct{})
	for len(normal) != 0 {
		last := len(normal) - 1
		node := normal[last]
		normal[last] = reachabilityWitness{}
		normal = normal[:last]
		switch value := node.value; value.(type) {
		case lua.LNumber, lua.LString, lua.LBool:
			var link *reachabilityWitness
			save := func() *reachabilityWitness {
				if link == nil {
					saved := node
					link = &saved
				}
				return link
			}
			if visit(value, func(ref ReachableFunction) {
				if fn := ref.Get(); fn != nil {
					addNormal(luaReference{value: fn, edge: reachCallback, callback: ref}, save(), ref.Interface)
				}
			}, false) {
				for w := save(); w != nil; w = w.parent {
					if inspectWitness != nil {
						inspectWitness()
					}
					if w.indexed {
						break
					}
					w.indexed = true
					if w.parent != nil {
						w.nextSibling = w.parent.firstChild
						w.parent.firstChild = w
					}
					if w.edge == reachCallback {
						witnesses.callbackLinks = append(witnesses.callbackLinks, w)
					}
					if w.owner != nil {
						if witnesses.owners == nil {
							witnesses.owners = make(map[*Interface][]*reachabilityWitness)
						}
						witnesses.owners[w.owner] = append(witnesses.owners[w.owner], w)
					}
				}
			}
		default:
			if _, seen := normalSeen[value]; !seen {
				normalSeen[value] = struct{}{}
				link := node
				visitLuaReferences(value, func(ref luaReference) { addNormal(ref, &link, nil) })
			}
		}
	}
	return reachableTimers(interfaces, normalSeen, visit), witnesses
}
