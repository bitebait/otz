// SPDX-License-Identifier: GPL-3.0-or-later

package script

import (
	"crypto/sha256"
	"fmt"

	lua "github.com/yuin/gopher-lua"

	"github.com/bitebait/otz/internal/datapack"
	"github.com/bitebait/otz/internal/luavm"
	"github.com/bitebait/otz/internal/world"
)

func pushNPCState(L *lua.LState, s world.NPCState, temporary bool) *lua.LTable {
	t := L.NewTable()
	setString := func(key, value string) {
		if !temporary {
			value = cString(value)
		}
		t.RawSetString(key, lua.LString(value))
	}
	t.RawSetString("topic", lua.LNumber(s.Topic))
	t.RawSetString("itemid", lua.LNumber(s.ItemID))
	t.RawSetString("subtype", lua.LNumber(s.SubType))
	t.RawSetString("amount", lua.LNumber(s.Amount))
	t.RawSetString("price", lua.LNumber(s.Price))
	t.RawSetString("level", lua.LNumber(s.Level))
	setString("spellname", s.SpellName)
	setString("listname", s.ListName)
	setString("listpname", s.ListPluralName)
	t.RawSetString("n1", lua.LNumber(s.N1))
	t.RawSetString("n2", lua.LNumber(s.N2))
	t.RawSetString("n3", lua.LNumber(s.N3))
	t.RawSetString("b1", lua.LBool(s.B1))
	t.RawSetString("b2", lua.LBool(s.B2))
	t.RawSetString("b3", lua.LBool(s.B3))
	setString("s1", s.S1)
	setString("s2", s.S2)
	setString("s3", s.S3)
	if temporary {
		t.RawSetString("ignore", lua.LNumber(boolInt32(s.Ignore)))
		t.RawSetString("ignorecapacity", L.GetGlobal("ignore"))
		t.RawSetString("ignoreequipped", L.GetGlobal("ignore"))
		t.RawSetString("inbackpacks", lua.LNumber(boolInt32(s.InBackpacks)))
	} else {
		t.RawSetString("ignore", lua.LBool(s.Ignore))
		t.RawSetString("ignorecapacity", lua.LBool(s.Ignore))
		t.RawSetString("ignoreequipped", lua.LBool(s.Ignore))
		t.RawSetString("inbackpacks", lua.LBool(s.InBackpacks))
		t.RawSetString("isidle", lua.LBool(s.IsIdle))
	}
	return t
}

func boolInt32(v bool) int32 {
	if v {
		return 1
	}
	return 0
}

type npcStateHost interface {
	NPCState(*world.NPC, uint32) world.NPCState
	SetNPCState(*world.NPC, uint32, world.NPCState)
}

func popNPCState(L *lua.LState, t lua.LValue, host npcStateHost, npc *world.NPC, playerID uint32) {
	s := host.NPCState(npc, playerID)
	field := func(key string) lua.LValue {
		host.SetNPCState(npc, playerID, s)
		value := L.GetField(t, key)
		s = host.NPCState(npc, playerID)
		return value
	}
	num := func(k string) int32 { return int32(int64(luavm.ToFloat(field(k)))) }
	bl := func(k string) bool { return lua.LVAsBool(field(k)) }
	str := func(k string) string { return luavm.ToString(field(k)) }

	s.Price = num("price")
	s.Amount = num("amount")
	s.ItemID = num("itemid")
	s.SubType = num("subtype")
	s.Ignore = bl("ignore") || bl("ignorecapacity") || bl("ignoreequipped")
	s.InBackpacks = bl("inbackpacks")
	s.Topic = num("topic")
	s.Level = num("level")
	s.SpellName = str("spellname")
	s.ListName = str("listname")
	s.ListPluralName = str("listpname")
	s.IsIdle = bl("isidle")
	s.N1 = num("n1")
	s.N2 = num("n2")
	s.N3 = num("n3")
	s.B1 = bl("b1")
	s.B2 = bl("b2")
	s.N3 = boolInt32(bl("b3"))
	s.S1 = str("s1")
	s.S2 = str("s2")
	s.S3 = str("s3")
	host.SetNPCState(npc, playerID, s)
}

func pushNPCList(L *lua.LState, items []world.NPCListItem) *lua.LTable {
	t := L.CreateTable(len(items), 0)
	for _, item := range items {
		row := L.CreateTable(0, 5)
		row.RawSetString("id", lua.LNumber(item.ItemID))
		row.RawSetString("subType", lua.LNumber(item.SubType))
		row.RawSetString("buy", lua.LNumber(item.BuyPrice))
		row.RawSetString("sell", lua.LNumber(item.SellPrice))
		row.RawSetString("name", lua.LString(item.Name))
		t.Append(row)
	}
	return t
}

func readNPCActionState(in *luavm.Interface, host npcStateHost, npc *world.NPC, playerID uint32) (world.NPCState, bool) {
	L := in.State()
	L.Push(L.NewFunction(func(L *lua.LState) int {
		popNPCState(L, L.Get(1), host, npc, playerID)
		return 0
	}))
	L.Push(L.GetGlobal("_state"))
	_, ok := in.CallRaw(1, 0)
	return host.NPCState(npc, playerID), ok
}

func npcActionProfileRegistration(npc *world.NPC, callback string, mode AuditMode, xmlFile string, line int) AuditRegistration {
	reg := npcAuditRegistration(npc, AuditSelector{}, callback, mode)
	if xmlFile != "" {
		reg.XMLFile, reg.XMLLine = xmlFile, line
	}
	return reg
}

// RunNPCAction executes an NPC action for a player and returns the resulting state.
func (h *Hooks) RunNPCAction(npc *world.NPC, p *world.Player, action world.NPCActionContext) (world.NPCState, bool) {
	if npc == nil || h.d.NPCControl == nil || h.d.EntityLookup == nil {
		return action.State, false
	}
	player := h.wrapPlayer(p)
	if player == nil {
		return action.State, false
	}
	if action.Temporary {
		var audit *auditCall
		if h.d.auditObserver != nil {
			key := AuditSelector{Kind: "response-buffer", Name: fmt.Sprintf("%x", sha256.Sum256([]byte(action.Code)))}
			audit = h.beginNPCAudit(npc, key, "ACTION_SCRIPT", AuditBuffer)
			audit.call.Registration.ScriptFile = ""
		}
		defer audit.restore()
		state, ok := h.runTemporaryNPCAction(npc, player, action, audit)
		audit.exit(ok)
		return state, ok
	}
	in := h.sharedNPCInterface()
	audit := h.beginNPCAudit(npc, AuditSelector{Kind: "response", Name: action.Code}, action.Code, AuditScript)
	defer audit.restore()
	responses := h.m.npc.responses[npc]
	if responses == nil {
		responses = make(map[string]int32)
		h.m.npc.responses[npc] = responses
	}
	id, cached := responses[action.Code]
	if !cached {
		id = in.GetEvent(action.Code)
		responses[action.Code] = id
	}
	state, ok := action.State, false
	var result any
	if id == -1 {
		audit.addError("Npc::executeResponse", "Lua response function missing.")
		audit.exit(nil)
		return state, false
	}
	if !h.withNPCEnv(in, npc, id, "Npc::executeResponse", true, func(L *lua.LState, env *scriptEnv) {
		if !in.PushFunction(id) {
			audit.addError("Npc::executeResponse", "Lua response function missing.")
			return
		}
		h.d.NPCControl.SetNPCState(npc, player.ID(), state)
		L.SetGlobal("_state", pushNPCState(L, state, false))
		if audit != nil {
			fn, _ := L.Get(-1).(*lua.LFunction)
			if fn != nil && fn.Proto != nil {
				audit.call.Registration.ScriptFile = fn.Proto.SourceName
			}
		}
		count := 0
	params:
		for _, param := range action.Params {
			switch param {
			case "|PLAYER|":
				L.Push(lua.LNumber(env.addThing(creatureThing(player))))
			case "|TEXT|":
				L.Push(lua.LString(cString(action.Text)))
			default:
				h.d.log("[Warning - Npc::executeResponse] Unknown script param: " + param + "\n")
				break params
			}
			count++
		}
		audit.enter()
		if h.d.profiler == nil {
			result = in.CallFunction(count)
		} else {
			reg := npcActionProfileRegistration(npc, action.Code, AuditScript, action.XMLFile, action.Line)
			result = h.d.callLua(in, count, &reg)
		}
		state, ok = readNPCActionState(in, h.d.NPCControl, npc, player.ID())
	}) {
		audit.addError("Npc::executeResponse", "Call stack overflow.")
	}
	audit.exit(result)
	return state, ok
}

func (h *Hooks) runTemporaryNPCAction(npc *world.NPC, player Player, action world.NPCActionContext, audit *auditCall) (world.NPCState, bool) {
	in := h.d.newNPCInterface()
	defer in.Close()
	return h.runNPCActionBuffer(in, npc, player, action, audit)
}

func (h *Hooks) runNPCActionBuffer(in *luavm.Interface, npc *world.NPC, player Player, action world.NPCActionContext, audit *auditCall) (world.NPCState, bool) {
	const args = "__tfs_npc_action_args"
	const prefix = "local cid, text, name, idletime, idleinterval, itemlist = " + args + "()\n"
	// Only buffer loading installs the current NPC. popState restores the outer environment.
	if !in.ReserveEnv() {
		h.d.log("[Error - Npc::executeResponse] NPC Name: " + npc.Name() + " - Call stack overflow.\n")
		audit.addError("Npc::executeResponse", "Call stack overflow.")
		return action.State, false
	}
	defer in.ReleaseEnv()
	L := in.State()
	var reg AuditRegistration
	if h.d.profiler != nil {
		reg = npcActionProfileRegistration(npc, "ACTION_SCRIPT", AuditBuffer, action.XMLFile, action.Line)
	}
	setup := func(inner *luavm.Env) {
		se := h.npcContext(inner, npc)
		cid := se.addThing(creatureThing(player))
		h.d.NPCControl.SetNPCState(npc, player.ID(), action.State)
		L.SetGlobal("_state", pushNPCState(L, action.State, true))
		previous := L.GetGlobal(args)
		L.SetGlobal(args, L.NewFunction(func(L *lua.LState) int {
			L.SetGlobal(args, previous)
			L.Push(lua.LNumber(cid))
			L.Push(lua.LString(action.Text))
			L.Push(lua.LString(player.Name()))
			L.Push(lua.LNumber(action.IdleTime)) // Idle interval in signed seconds.
			L.Push(lua.LNumber(action.IdleInterval))
			L.Push(pushNPCList(L, action.Items))
			return 6
		}))
		audit.enter()
	}
	code := prefix + action.Code
	var ok bool
	if action.Action == nil {
		ok = h.d.loadLuaBuffer(in, code, setup, &reg)
	} else {
		template := h.npcActionTemplate(npc, action.Action, code)
		bound := in.BindBuffer(template)
		ok = h.d.profileLuaBuffer(func(setup func(*luavm.Env)) bool {
			return in.RunBuffer(bound, luavm.BufferInvocation{LoadingText: code}, setup)
		}, setup, &reg)
	}
	if !ok {
		audit.ensureError("Npc::executeResponse", "Call stack overflow.")
		return action.State, false
	}
	return readNPCActionState(in, h.d.NPCControl, npc, player.ID())
}

func (h *Hooks) npcActionTemplate(npc *world.NPC, action *datapack.NpcAction, code string) *luavm.BufferTemplate {
	rt := &h.m.npc
	if rt.actionBuffers == nil {
		rt.actionBuffers = make(map[*world.NPC]map[*datapack.NpcAction]*luavm.BufferTemplate)
	}
	actions := rt.actionBuffers[npc]
	if actions == nil {
		actions = make(map[*datapack.NpcAction]*luavm.BufferTemplate)
		rt.actionBuffers[npc] = actions
	}
	template := actions[action]
	if template == nil {
		template = h.d.compileBuffer(code, 0)
		actions[action] = template
	}
	return template
}
