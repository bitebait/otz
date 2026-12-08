// SPDX-License-Identifier: GPL-3.0-or-later

package script

import (
	"slices"

	lua "github.com/yuin/gopher-lua"

	"github.com/bitebait/otz/internal/luavm"
)

// The three kinds of opaque Lua IDs must not alias each other or small constants.
const firstScriptObjectID = 1 << 24

func (r *runtimeState) nextObjectID() uint32 {
	r.lastObject++
	return r.lastObject
}

func (r *runtimeState) requestSweep(stack *luavm.EnvStack) {
	if r.retired == 0 {
		r.sweepPending = false
		r.normalKeeps = luavm.ReachabilityWitnesses{}
		r.timerKeepers = nil
		return
	}
	r.sweepPending = true
	if stack.Depth() == 0 {
		r.collectRetired()
	}
}

func (c *luaCallback) reachableFunction() luavm.ReachableFunction {
	return luavm.ReachableFunction{Interface: c.iface, Get: c.luaFunction}
}

func (r *runtimeState) collectRetired() {
	if r.retired == 0 || r.sweepBatches != 0 {
		return
	}
	r.sweepCount++
	r.sweepPending = false
	retired := make(map[uint32]struct{}, r.retired)
	interfaces := make([]*luavm.Interface, 0, len(r.objects))
	for in, owned := range r.objects {
		if in.State() != nil {
			interfaces = append(interfaces, in)
		}
		for _, id := range owned.retired {
			retired[id] = struct{}{}
		}
	}
	var roots []lua.LValue
	for id := range r.combats {
		if _, pending := retired[id]; !pending {
			roots = append(roots, lua.LNumber(id))
		}
	}

	marked := make(map[uint32]bool)
	r.timerKeepers, r.normalKeeps = luavm.VisitReachable(interfaces, roots, func(value lua.LValue, add func(luavm.ReachableFunction), timer bool) bool {
		id := uint32(luavm.ToNumber(value))
		if normal, seen := marked[id]; seen && normal {
			return false
		}
		model := r.combats[id]
		_, pending := retired[id]
		if model == nil && !pending {
			return false
		}
		marked[id] = !timer
		if model != nil {
			params := &model.combat.Params
			for _, cb := range []any{params.Value, params.Tile, params.Target} {
				if ref, ok := cb.(interface {
					reachableFunction() luavm.ReachableFunction
				}); ok {
					add(ref.reachableFunction())
				}
			}
		}
		return pending
	})
	for _, owned := range r.objects {
		owned.retired = slices.DeleteFunc(owned.retired, func(id uint32) bool {
			if _, live := marked[id]; live {
				return false
			}
			r.releaseObject(id)
			r.retired--
			return true
		})
	}
}
