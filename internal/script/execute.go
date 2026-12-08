// SPDX-License-Identifier: GPL-3.0-or-later

package script

import (
	"maps"
	"strconv"
	"strings"

	lua "github.com/yuin/gopher-lua"

	"github.com/bitebait/otz/internal/luavm"
	"github.com/bitebait/otz/internal/position"
	"github.com/bitebait/otz/internal/world"
)

func (e *Event) execEvent(who string, pos position.Position, locals func(env *scriptEnv) string, args func(L *lua.LState, env *scriptEnv) int, selectors ...AuditSelector) bool {
	return e.execWithBufferEnv(who, pos, locals, args, true, selectors...)
}

// Buffer events build locals in the outer environment before loading into a nested one.
func (c *CreatureEvent) execEvent(who string, pos position.Position, locals func(env *scriptEnv) string, args func(L *lua.LState, env *scriptEnv) int, selectors ...AuditSelector) bool {
	return c.Event.execWithBufferEnv(who, pos, locals, args, false, selectors...)
}

func (e *Event) execWithBufferEnv(who string, pos position.Position, locals func(env *scriptEnv) string, args func(L *lua.LState, env *scriptEnv) int, inheritBufferEnv bool, selectors ...AuditSelector) bool {
	var key AuditSelector
	if len(selectors) != 0 {
		key = selectors[0]
	}
	audit := e.beginAudit(key, pos)
	defer audit.restore()

	in := e.iface
	if !in.ReserveEnv() {
		if prefix, colon := strings.CutSuffix(who, ":"); colon {
			e.logf("[Error - " + prefix + "]: Call stack overflow.\n")
		} else {
			e.logf("[Error - " + who + "] Call stack overflow.\n")
		}
		audit.addError(who, "Call stack overflow.")
		audit.exit(nil)
		return false
	}
	defer in.ReleaseEnv()

	env := e.deps.envOf(in.Env())
	e.resources.retain()
	defer e.resources.release()
	env.resources = e.resources
	if e.scripted == eventScriptBuffer {
		env.realPos = pos
		result := true
		if e.deps.loadLuaBuffer(in, locals(env)+e.scriptData, func(inner *luavm.Env) {
			if inheritBufferEnv {
				buffer := e.deps.envOf(inner)
				buffer.bufferParent = env
				buffer.realPos = env.realPos
				maps.Copy(buffer.local, env.local)
			}
			audit.enter()
		}, &e.audit) {
			result = in.GlobalBool("_result", true)
		} else {
			audit.ensureError(who, "Call stack overflow.")
		}
		audit.exit(result)
		return result
	}

	in.Env().SetScriptID(e.scriptID, in)
	env.realPos = pos
	if !in.PushFunction(e.scriptID) {
		audit.addError(who, "Lua event function missing.")
		audit.exit(nil)
		return false
	}
	params := args(in.State(), env)
	audit.enter()
	result := e.deps.callLua(in, params, &e.audit)
	audit.exit(result)
	return result
}

func (e *Event) execVariant(who string, p Creature, v luaVariant) bool {
	return e.execEvent(who, p.Position(),
		func(env *scriptEnv) string {
			return "local cid = " + strconv.FormatUint(uint64(env.addThing(creatureThing(p))), 10) + "\n" + streamVariant(v)
		},
		func(L *lua.LState, env *scriptEnv) int {
			L.Push(lua.LNumber(env.addThing(creatureThing(p))))
			pushVariant(L, v)
			return 2
		})
}

func (c *CreatureEvent) executeLogin(p Player) bool {
	return c.execEvent("CreatureEvent::executeLogin", p.Position(),
		func(env *scriptEnv) string {
			return "local cid = " + strconv.FormatUint(uint64(env.addThing(creatureThing(p))), 10) + "\n"
		},
		func(L *lua.LState, env *scriptEnv) int {
			L.Push(lua.LNumber(env.addThing(creatureThing(p))))
			return 1
		})
}

func (c *CreatureEvent) executeLogout(p Player, forceLogout bool) bool {
	return c.execEvent("CreatureEvent::executeLogout", p.Position(),
		func(env *scriptEnv) string {
			return "local cid = " + strconv.FormatUint(uint64(env.addThing(creatureThing(p))), 10) + "\n" +
				"local forceLogout = " + strconv.FormatBool(forceLogout) + "\n"
		},
		func(L *lua.LState, env *scriptEnv) int {
			L.Push(lua.LNumber(env.addThing(creatureThing(p))))
			L.Push(lua.LBool(forceLogout))
			return 2
		})
}

func (c *CreatureEvent) executeThink(cr Creature, interval uint32) bool {
	return c.execEvent("CreatureEvent::executeThink", cr.Position(),
		func(env *scriptEnv) string {
			return "local cid = " + strconv.FormatUint(uint64(env.addThing(creatureThing(cr))), 10) + "\n" +
				"local interval = " + strconv.FormatUint(uint64(interval), 10) + "\n"
		},
		func(L *lua.LState, env *scriptEnv) int {
			L.Push(lua.LNumber(env.addThing(creatureThing(cr))))
			L.Push(lua.LNumber(interval))
			return 2
		})
}

func (c *CreatureEvents) playerLogin(p Player) bool {
	result := true
	for _, ev := range c.creatureEvents {
		if ev.eventType == CreatureEventLogin && ev.isLoaded && !ev.executeLogin(p) && result {
			result = false
		}
	}
	return result
}

func (c *CreatureEvents) playerLogout(p Player, forceLogout bool) bool {
	result := true
	for _, ev := range c.creatureEvents {
		if ev.eventType == CreatureEventLogout && ev.isLoaded && !ev.executeLogout(p, forceLogout) && result {
			result = false
		}
	}
	return result
}

// Loaded creature events run in registration order.
func (c *CreatureEvents) creatureEventsOf(cr interface{ Events() []string }, t CreatureEventType) []*CreatureEvent {
	return c.appendCreatureEvents(nil, cr, t)
}

func (c *CreatureEvents) appendCreatureEvents(out []*CreatureEvent, cr interface{ Events() []string }, t CreatureEventType) []*CreatureEvent {
	for _, name := range cr.Events() {
		if ev := c.GetEventByName(name); ev != nil && ev.eventType == t && ev.isLoaded {
			out = append(out, ev)
		}
	}
	return out
}

func (c *CreatureEvents) creatureThink(cr Creature, interval uint32) {
	var events [4]*CreatureEvent
	for _, ev := range c.appendCreatureEvents(events[:0], cr, CreatureEventThink) {
		ev.executeThink(cr, interval)
	}
}

func (c *CreatureEvent) executeMail(owner, other Player, item *world.Item, openBox bool) bool {
	who, counterpart := "CreatureEvent::executeMailReceive", "sender"
	if c.eventType == CreatureEventMailSend {
		who, counterpart = "CreatureEvent::executeMailSend", "receiver"
	}
	otherUID := func(env *scriptEnv) uint32 {
		if other == nil || other.ID() == 0 {
			return 0
		}
		return env.addThing(creatureThing(other))
	}
	t := itemThing(item)
	return c.execEvent(who, owner.Position(),
		func(env *scriptEnv) string {
			return "local cid = " + strconv.FormatUint(uint64(env.addThing(creatureThing(owner))), 10) + "\n" +
				"local " + counterpart + " = " + strconv.FormatUint(uint64(otherUID(env)), 10) + "\n" +
				streamThing("item", t, env, env.addThing(t)) +
				"local openBox = " + strconv.FormatBool(openBox) + "\n"
		},
		func(L *lua.LState, env *scriptEnv) int {
			L.Push(lua.LNumber(env.addThing(creatureThing(owner))))
			L.Push(lua.LNumber(otherUID(env)))
			L.Push(pushThing(L, t, env, env.addThing(t)))
			L.Push(lua.LBool(openBox))
			return 4
		})
}

func (c *CreatureEvent) executeMoveItem(actor Creature, item *world.Item, from, to position.Position) bool {
	return c.execEvent("CreatureEvent::executeMoveItem", to,
		func(env *scriptEnv) string {
			return streamThing("moveItem", itemThing(item), env, env.addThing(itemThing(item))) +
				streamPosition("position", from, 0) + streamPosition("position", to, 0) +
				"local cid = " + strconv.FormatUint(uint64(env.addThing(creatureThing(actor))), 10) + "\n"
		},
		func(L *lua.LState, env *scriptEnv) int {
			L.Push(pushThing(L, itemThing(item), env, env.addThing(itemThing(item))))
			L.Push(pushPosition(L, from, 0))
			L.Push(pushPosition(L, to, 0))
			L.Push(lua.LNumber(env.addThing(creatureThing(actor))))
			return 4
		})
}

// Move-item events stop at the first veto, without filtering out unloaded registrations.
func (c *CreatureEvents) executeMoveItems(actor Creature, item *world.Item, from, to position.Position) bool {
	for _, ev := range c.creatureEvents {
		if ev.eventType == CreatureEventMoveItem && ev.isLoaded && !ev.executeMoveItem(actor, item, from, to) {
			return false
		}
	}
	return true
}

func (c *CreatureEvent) executePush(p Player, target Creature) bool {
	return c.execEvent("CreatureEvent::executePush", p.Position(),
		func(env *scriptEnv) string {
			return "local cid = " + strconv.FormatUint(uint64(env.addThing(creatureThing(p))), 10) + "\n" +
				"local target = " + strconv.FormatUint(uint64(env.addThing(creatureThing(target))), 10) + "\n"
		},
		func(L *lua.LState, env *scriptEnv) int {
			L.Push(lua.LNumber(env.addThing(creatureThing(p))))
			L.Push(lua.LNumber(env.addThing(creatureThing(target))))
			return 2
		})
}

func (c *CreatureEvent) deathKiller(env *scriptEnv, e world.DeathEntry) (uid uint32, name string, creature bool) {
	if e.CreatureID == 0 {
		return 0, e.Name, false
	}
	if host := c.deps.EntityLookup; host != nil {
		if cr := host.CreatureByID(e.CreatureID); cr != nil {
			return env.addThing(creatureThing(cr)), "", true
		}
	}
	return 0, "", true
}

func (c *CreatureEvent) pushDeathList(L *lua.LState, env *scriptEnv, list []world.DeathEntry) {
	t := L.NewTable()
	for i, e := range list {
		uid, name, creature := c.deathKiller(env, e)
		if creature {
			t.RawSetInt(i+1, lua.LNumber(uid))
		} else {
			t.RawSetInt(i+1, lua.LString(name))
		}
	}
	L.Push(t)
}

func (c *CreatureEvent) streamDeathList(env *scriptEnv, list []world.DeathEntry) string {
	var b strings.Builder
	b.WriteString("local deathList = {}\n")
	for _, e := range list {
		uid, name, creature := c.deathKiller(env, e)
		b.WriteString("deathList:insert(")
		if creature {
			b.WriteString(strconv.FormatUint(uint64(uid), 10))
		} else {
			b.WriteString(name)
		}
		b.WriteString(")\n")
	}
	return b.String()
}

func (c *CreatureEvent) executePrepareDeath(cr Creature, list []world.DeathEntry) bool {
	return c.execEvent("CreatureEvent::executePrepareDeath", cr.Position(),
		func(env *scriptEnv) string {
			return "local cid = " + strconv.FormatUint(uint64(env.addThing(creatureThing(cr))), 10) + "\n" + c.streamDeathList(env, list)
		},
		func(L *lua.LState, env *scriptEnv) int {
			L.Push(lua.LNumber(env.addThing(creatureThing(cr))))
			c.pushDeathList(L, env, list)
			return 2
		})
}

func (c *CreatureEvent) executeDeath(cr Creature, corpse *world.Item, list []world.DeathEntry) bool {
	return c.execEvent("CreatureEvent::executeDeath", cr.Position(),
		func(env *scriptEnv) string {
			env.addVirtual(corpse)
			return "local cid = " + strconv.FormatUint(uint64(env.addThing(creatureThing(cr))), 10) + "\n" +
				streamThing("corpse", itemOrNil(corpse), env, env.addThing(itemOrNil(corpse))) + c.streamDeathList(env, list)
		},
		func(L *lua.LState, env *scriptEnv) int {
			env.addVirtual(corpse)
			L.Push(lua.LNumber(env.addThing(creatureThing(cr))))
			L.Push(pushThing(L, itemOrNil(corpse), env, env.addThing(itemOrNil(corpse))))
			c.pushDeathList(L, env, list)
			return 3
		})
}

func (c *CreatureEvent) executeKill(killer, target Creature, e world.DeathEntry) bool {
	var flags uint32
	if e.Last {
		flags |= 1
	}
	if e.Justify {
		flags |= 2
	}
	if e.Unjustified {
		flags |= 4
	}
	return c.execEvent("CreatureEvent::executeKill", killer.Position(),
		func(env *scriptEnv) string {
			return "local cid = " + strconv.FormatUint(uint64(env.addThing(creatureThing(killer))), 10) + "\n" +
				"local target = " + strconv.FormatUint(uint64(env.addThing(creatureThing(target))), 10) + "\n" +
				"local damage = " + strconv.FormatInt(int64(e.Damage), 10) + "\n" +
				"local flags = " + strconv.FormatUint(uint64(flags), 10) + "\n" +
				"local war = " + strconv.FormatUint(uint64(e.WarID), 10) + "\n"
		},
		func(L *lua.LState, env *scriptEnv) int {
			L.Push(lua.LNumber(env.addThing(creatureThing(killer))))
			L.Push(lua.LNumber(env.addThing(creatureThing(target))))
			L.Push(lua.LNumber(e.Damage))
			L.Push(lua.LNumber(flags))
			L.Push(lua.LNumber(e.WarID))
			return 5
		})
}
