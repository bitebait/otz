// SPDX-License-Identifier: GPL-3.0-or-later

package script

import (
	lua "github.com/yuin/gopher-lua"

	"github.com/bitebait/otz/internal/datapack"
	"github.com/bitebait/otz/internal/enums"
	"github.com/bitebait/otz/internal/luavm"
	"github.com/bitebait/otz/internal/position"
	"github.com/bitebait/otz/internal/world"
)

const (
	npcAppear = iota
	npcDisappear
	npcMove
	npcSay
	npcThink
	npcCloseChannel
	npcEndTrade
)

var npcEventNames = [...]string{
	"onCreatureAppear", "onCreatureDisappear", "onCreatureMove", "onCreatureSay",
	"onThink", "onPlayerCloseChannel", "onPlayerEndTrade",
}

type npcRuntime struct {
	actionBuffers map[*world.NPC]map[*datapack.NpcAction]*luavm.BufferTemplate
	iface         *luavm.Interface
	handlers      map[*world.NPC][len(npcEventNames)]int32
	responses     map[*world.NPC]map[string]int32
	generation    uint64
	nextRef       int32
	shop          map[int32]npcShopCallback
}

type npcShopCallback struct {
	npc  *world.NPC
	fn   *lua.LFunction
	sell bool
}

func npcAuditRegistration(npc *world.NPC, selector AuditSelector, callback string, mode AuditMode) AuditRegistration {
	reg := AuditRegistration{Mechanism: "npc", Selector: selector, Callback: callback, Mode: mode}
	if def := npc.Definition(); def != nil {
		reg.XMLFile, reg.ScriptFile = def.File(), def.Script()
	}
	return reg
}

func (rt *npcRuntime) appendAuditRegistrations(out []AuditRegistration) []AuditRegistration {
	seen := map[AuditRegistration]bool{}
	for npc, handlers := range rt.handlers {
		if npc.IsRemoved() {
			continue
		}
		for i, id := range handlers {
			if id == -1 {
				continue
			}
			name := npcEventNames[i]
			reg := npcAuditRegistration(npc, AuditSelector{Kind: "name", Name: name}, name, AuditScript)
			if !seen[reg] {
				out = append(out, reg)
				seen[reg] = true
			}
		}
	}
	return out
}

func (h *Hooks) beginNPCAudit(npc *world.NPC, selector AuditSelector, callback string, mode AuditMode) *auditCall {
	if h.d.auditObserver == nil {
		return nil
	}
	audit := h.d.beginAudit(npcAuditRegistration(npc, selector, callback, mode), npc.Position())
	audit.call.NPCID = npc.ID()
	return audit
}

func (d *Deps) newNPCInterface() *luavm.Interface {
	in := d.newInterface("NpcScript Interface", "npc")
	in.InitState()
	in.LoadFile(d.DataDir + "npc/lib/npc.lua")
	return in
}

func (h *Hooks) sharedNPCInterface() *luavm.Interface {
	rt := &h.m.npc
	if rt.iface == nil {
		rt.generation++
		rt.handlers = make(map[*world.NPC][len(npcEventNames)]int32)
		rt.responses = make(map[*world.NPC]map[string]int32)
		rt.shop = make(map[int32]npcShopCallback)
		rt.nextRef = 0
		rt.iface = h.d.newNPCInterface()
		if rt.iface.LoadFile(h.d.DataDir + "npc/lib/npcsystem/main.lua") {
			h.guardNPCFocus(rt.iface.State())
		}
	}
	return rt.iface
}

// Leave the pending player's focus for the disappearance callback to release.
func (h *Hooks) guardNPCFocus(L *lua.LState) {
	handler, ok := L.GetGlobal("NpcHandler").(*lua.LTable)
	if !ok {
		return
	}
	for _, method := range [...]string{"isInRange", "onWalkAway"} {
		original, ok := handler.RawGetString(method).(*lua.LFunction)
		if !ok {
			continue
		}
		handler.RawSetString(method, L.NewFunction(func(L *lua.LState) int {
			if h.npcThinkHasPendingDeparture(uint32(luavm.ToNumber(L.Get(2)))) {
				if method == "isInRange" {
					return pushBool(L, false)
				}
				return 0
			}
			n := L.GetTop()
			L.Insert(original, 1)
			L.Call(n, lua.MultRet)
			return L.GetTop()
		}))
	}
}

func (h *Hooks) npcThinkHasPendingDeparture(cid uint32) bool {
	if h.d.Stack.Depth() == 0 || h.d.EntityLookup == nil || cid < creatureUIDBase {
		return false
	}
	env := h.d.Stack.Env()
	if env.Interface != h.m.npc.iface {
		return false
	}
	handlers, ok := h.m.npc.handlers[h.d.envOf(env).npc]
	if !ok || handlers[npcThink] != env.ScriptID {
		return false
	}
	c := h.d.EntityLookup.CreatureByID(cid)
	return c != nil && !c.IsRemoved() && c.LoggingOut()
}

func (h *Hooks) npcContext(env *luavm.Env, npc *world.NPC) *scriptEnv {
	se := h.d.envOf(env)
	se.npc, se.realPos = npc, npc.Position()
	return se
}

// LoadNPC loads the Lua event handlers for an NPC definition.
func (h *Hooks) LoadNPC(npc *world.NPC, def *datapack.NpcType) bool {
	in := h.sharedNPCInterface()
	h.m.npc.discardEvents(npc)
	if !def.HasScript() {
		return true
	}
	if !in.LoadFileWith(def.Script(), func(env *luavm.Env) { h.npcContext(env, npc) }) {
		h.d.log("[Warning - NpcEvents::NpcEvents] Cannot load script: " + def.Script() + "\n" + in.LastError() + "\n")
		for _, name := range npcEventNames {
			in.State().SetGlobal(name, lua.LNil)
		}
		return false
	}

	var events [len(npcEventNames)]int32
	for i, name := range npcEventNames {
		events[i] = in.GetEvent(name)
	}
	h.m.npc.handlers[npc] = events
	return true
}

func (rt *npcRuntime) discardEvents(npc *world.NPC) {
	if events, ok := rt.handlers[npc]; ok {
		for _, id := range events {
			rt.iface.DiscardEvent(id)
		}
	}
	for _, id := range rt.responses[npc] {
		rt.iface.DiscardEvent(id)
	}
	delete(rt.handlers, npc)
	delete(rt.responses, npc)
	delete(rt.actionBuffers, npc)
}

// DiscardNPC removes an NPC's Lua events, shop callbacks, and cached wrapper.
func (h *Hooks) DiscardNPC(npc *world.NPC) {
	h.d.forgetNPC(npc)
	rt := &h.m.npc
	rt.discardEvents(npc)
	for id, callback := range rt.shop {
		if callback.npc == npc {
			delete(rt.shop, id)
		}
	}
}

// ResetNPCVM reinitializes the shared Lua runtime used by NPCs.
func (h *Hooks) ResetNPCVM() {
	rt := &h.m.npc
	if rt.iface != nil {
		rt.iface.Close()
	}
	*rt = npcRuntime{generation: rt.generation}
}

func (h *Hooks) withNPCEnv(in *luavm.Interface, npc *world.NPC, id int32, who string, restorePrevious bool, call func(*lua.LState, *scriptEnv)) bool {
	if !in.ReserveEnv() {
		h.d.log("[Error - " + who + "] NPC Name: " + npc.Name() + " - Call stack overflow.\n")
		return false
	}
	defer in.ReleaseEnv()
	env := in.Env()
	env.SetScriptID(id, in)
	se := h.d.envOf(env)
	if restorePrevious {
		se.previousNPC = se.npc
	}
	call(in.State(), h.npcContext(env, npc))
	if previous := se.previousNPC; previous != nil {
		se.npc, se.realPos = previous, previous.Position()
	}
	return true
}

func (h *Hooks) callNPCLua(in *luavm.Interface, npc *world.NPC, params int, name string) bool {
	if h.d.profiler == nil {
		return in.CallFunction(params)
	}
	reg := npcAuditRegistration(npc, AuditSelector{}, name, AuditScript)
	return h.d.callLua(in, params, &reg)
}

func (h *Hooks) npcEvent(npc *world.NPC, event int, args func(*lua.LState, *scriptEnv) int) {
	events, ok := h.m.npc.handlers[npc]
	if !ok || events[event] == -1 {
		return
	}
	if event == npcEndTrade && events[npcCloseChannel] == -1 {
		return
	}
	in := h.m.npc.iface
	id := events[event]
	name := npcEventNames[event]
	audit := h.beginNPCAudit(npc, AuditSelector{Kind: "name", Name: name}, name, AuditScript)
	defer audit.restore()
	var result any
	if !h.withNPCEnv(in, npc, id, "NpcEvents::"+name, false, func(L *lua.LState, env *scriptEnv) {
		if in.PushFunction(id) {
			count := args(L, env)
			audit.enter()
			result = h.callNPCLua(in, npc, count, name)
		} else {
			audit.addError(name, "Lua event function missing.")
		}
	}) {
		audit.addError(name, "Call stack overflow.")
	}
	audit.exit(result)
}

func (h *Hooks) npcCreatureEvent(npc *world.NPC, event int, c *world.Creature, extra ...lua.LValue) {
	h.npcEvent(npc, event, func(L *lua.LState, env *scriptEnv) int {
		L.Push(lua.LNumber(env.addThing(creatureThing(h.d.EntityLookup.WrapCreature(c)))))
		for _, arg := range extra {
			L.Push(arg)
		}
		return 1 + len(extra)
	})
}

// OnNPCAppear notifies an NPC script when a creature appears.
func (h *Hooks) OnNPCAppear(npc *world.NPC, c *world.Creature) {
	h.npcCreatureEvent(npc, npcAppear, c)
}

// OnNPCDisappear notifies an NPC script when a creature disappears.
func (h *Hooks) OnNPCDisappear(npc *world.NPC, c *world.Creature) {
	h.npcCreatureEvent(npc, npcDisappear, c)
}

// OnNPCMove notifies an NPC script of a creature's old and new positions.
func (h *Hooks) OnNPCMove(npc *world.NPC, c *world.Creature, oldPos, newPos position.Position) {
	h.npcEvent(npc, npcMove, func(L *lua.LState, env *scriptEnv) int {
		L.Push(lua.LNumber(env.addThing(creatureThing(h.d.EntityLookup.WrapCreature(c)))))
		L.Push(pushPosition(L, oldPos, 0))
		L.Push(pushPosition(L, newPos, 0))
		return 3
	})
}

// OnNPCSay forwards a creature's speech and speak class to an NPC script.
func (h *Hooks) OnNPCSay(npc *world.NPC, c *world.Creature, class enums.SpeakClasses, text string) {
	h.npcCreatureEvent(npc, npcSay, c, lua.LNumber(class), lua.LString(cString(text)))
}

// OnNPCThink runs the NPC's think callback.
func (h *Hooks) OnNPCThink(npc *world.NPC) {
	h.npcEvent(npc, npcThink, func(*lua.LState, *scriptEnv) int { return 0 })
}

// OnNPCCloseChannel notifies an NPC script when a player closes its channel.
func (h *Hooks) OnNPCCloseChannel(npc *world.NPC, p *world.Player) {
	h.npcCreatureEvent(npc, npcCloseChannel, &p.Creature)
}

// OnNPCEndTrade notifies an NPC script when a player's shop session ends.
func (h *Hooks) OnNPCEndTrade(npc *world.NPC, p *world.Player) {
	h.npcCreatureEvent(npc, npcEndTrade, &p.Creature)
}

func (rt *npcRuntime) reserveShopRef(L *lua.LState, npc *world.NPC, v lua.LValue, sell bool) world.ShopRef {
	fn, ok := v.(*lua.LFunction)
	if !ok || rt.iface == nil || L != rt.iface.State() {
		return world.ShopRef{ID: -1}
	}
	rt.nextRef++
	rt.shop[rt.nextRef] = npcShopCallback{npc: npc, fn: fn, sell: sell}
	return world.ShopRef{Generation: rt.generation, ID: rt.nextRef}
}

func (rt *npcRuntime) shopCallback(npc *world.NPC, ref world.ShopRef) *lua.LFunction {
	if ref.ID <= 0 || ref.Generation != rt.generation {
		return nil
	}
	if cb := rt.shop[ref.ID]; cb.npc == npc {
		return cb.fn
	}
	return nil
}

func (rt *npcRuntime) releaseShopRefs(npc *world.NPC, refs ...world.ShopRef) {
	for _, ref := range refs {
		if rt.shopCallback(npc, ref) != nil {
			delete(rt.shop, ref.ID)
		}
	}
}

// ReleaseShopRefs releases the Lua callbacks for the NPC shop's buy and sell operations.
func (h *Hooks) ReleaseShopRefs(npc *world.NPC, buy, sell world.ShopRef) {
	h.m.npc.releaseShopRefs(npc, buy, sell)
}

// OnNPCShop calls the NPC shop callback for a player's transaction.
func (h *Hooks) OnNPCShop(npc *world.NPC, ref world.ShopRef, p *world.Player, itemID uint32, subType, amount uint8, ignore, backpacks bool) {
	rt := &h.m.npc
	fn := rt.shopCallback(npc, ref)
	if _, hasHandler := rt.handlers[npc]; fn == nil || !hasHandler {
		return
	}
	ignoreEquipped := ignore && rt.shop[ref.ID].sell
	in := rt.iface
	const name = "onPlayerTrade"
	audit := h.beginNPCAudit(npc, AuditSelector{Kind: "shopref", ID: ref.ID, Generation: ref.Generation}, name, AuditScript)
	defer audit.restore()
	if audit != nil && fn.Proto != nil {
		audit.call.Registration.ScriptFile = fn.Proto.SourceName
	}
	var result any
	if !h.withNPCEnv(in, npc, -1, "NpcEvents::"+name, false, func(L *lua.LState, env *scriptEnv) {
		env.npcSaleIgnoreEquipped = ignoreEquipped
		L.Push(fn)
		L.Push(lua.LNumber(env.addThing(creatureThing(h.wrapPlayer(p)))))
		L.Push(lua.LNumber(uint16(itemID)))
		L.Push(lua.LNumber(subType))
		L.Push(lua.LNumber(amount))
		L.Push(lua.LBool(ignore))
		L.Push(lua.LBool(backpacks))
		audit.enter()
		result = h.callNPCLua(in, npc, 6, name)
	}) {
		audit.addError(name, "Call stack overflow.")
	}
	audit.exit(result)
}
