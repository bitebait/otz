// SPDX-License-Identifier: GPL-3.0-or-later

package script

import (
	"fmt"

	lua "github.com/yuin/gopher-lua"

	"github.com/bitebait/otz/internal/position"
	"github.com/bitebait/otz/internal/world"
)

func (m *MoveEvent) execMoveEvent(who string, pos position.Position, locals func(*scriptEnv, *eventLocals), args func(*lua.LState, *scriptEnv) int, key AuditSelector) bool {
	previous := m.owner.lastScriptEvent
	m.owner.lastScriptEvent = m
	defer func() { m.owner.lastScriptEvent = previous }()
	return m.execEvent(who, pos, locals, args, key)
}

func (m *MoveEvents) callFunction(L *lua.LState) int {
	refuse := func(text string) int {
		m.iface.Error("luaCallFunction", text)
		return pushBool(L, false)
	}
	event := m.lastScriptEvent
	env := m.deps.currentEnv()
	if event == nil || env == nil {
		return refuse("MoveEvent not set!")
	}

	p := newPopper(L)
	switch event.eventType {
	case MoveEventEquip, MoveEventDeEquip:
		check := p.number() != 0
		rawSlot := p.number()
		item := env.getItemByUID(p.uid())
		if item == nil {
			return refuse(luaErrItemNotFound.String())
		}
		player := env.getPlayerByUID(p.uid())
		if player == nil {
			return refuse(luaErrPlayerNotFound.String())
		}
		// Reject invalid slots before uint8 narrowing could turn them into valid inventory slots.
		if rawSlot < 0 || rawSlot > int64(world.SLOT_LAST) {
			return pushBool(L, false)
		}
		slot := world.Slot(rawSlot)
		if event.eventType == MoveEventEquip {
			return pushBool(L, m.deps.WorldItems.EquipItem(player.ID(), item, slot, check, event.wieldReq()))
		}
		return pushBool(L, m.deps.WorldItems.DeEquipItem(player.ID(), item, slot, check))
	case MoveEventStepIn:
		item := env.getItemByUID(p.uid())
		if item == nil {
			return refuse(luaErrItemNotFound.String())
		}
		creature := env.getCreatureByUID(p.uid())
		if creature == nil {
			return refuse(luaErrCreatureNotFound.String())
		}
		return pushBool(L, event.stepInField(creature, item) != 0)
	case MoveEventAddItem:
		item := env.getItemByUID(p.uid())
		if item == nil {
			return refuse(luaErrItemNotFound.String())
		}
		return pushBool(L, event.addItemField(item) != 0)
	default:
		return refuse("callFunction not available for current event.")
	}
}

func (m *MoveEvent) executeStep(actor, creature Creature, item *world.Item, pos, lastPos, fromPos, toPos position.Position, key AuditSelector) bool {
	return m.execMoveEvent("MoveEvent::executeStep", creature.Position(),
		func(env *scriptEnv, b *eventLocals) {
			fields := thingTableFields(itemThing(item), env, 0)
			bufferNumber(b, "cid", env.addThing(creatureThing(creature)))
			var buf [96]byte
			dst := fields.appendLua(append(buf[:0], '{'), ", ")
			b.add("item", string(append(dst, '}')), fields.bufferTable(b.L))
			for _, arg := range []struct {
				name string
				pos  position.Position
			}{{"position", pos}, {"lastPosition", lastPos}, {"fromPosition", fromPos}, {"toPosition", toPos}} {
				text := fmt.Sprintf("{x = %d, y = %d, z = %d, stackpos = 0}", arg.pos.X, arg.pos.Y, arg.pos.Z)
				b.add(arg.name, text, pushPosition(b.L, arg.pos, 0))
			}
			bufferNumber(b, "actor", env.addThing(creatureThing(actor)))
		},
		func(L *lua.LState, env *scriptEnv) int {
			L.Push(lua.LNumber(env.addThing(creatureThing(creature))))
			L.Push(pushThing(L, itemThing(item), env, 0))
			L.Push(pushPosition(L, pos, 0))
			L.Push(pushPosition(L, lastPos, 0))
			L.Push(pushPosition(L, fromPos, 0))
			L.Push(pushPosition(L, toPos, 0))
			L.Push(lua.LNumber(env.addThing(creatureThing(actor))))
			return 7
		}, key)
}

func (m *MoveEvent) executeEquip(p Player, item *world.Item, slot world.Slot, boolean bool, key AuditSelector) bool {
	return m.execMoveEvent("MoveEvent::executeEquip", p.Position(),
		func(env *scriptEnv, b *eventLocals) {
			bufferNumber(b, "cid", env.addThing(creatureThing(p)))
			b.thingTable("item", itemThing(item), env, env.addThing(itemThing(item)))
			bufferNumber(b, "slot", slot)
			b.boolean("boolean", boolean)
		},
		func(L *lua.LState, env *scriptEnv) int {
			L.Push(lua.LNumber(env.addThing(creatureThing(p))))
			L.Push(pushThing(L, itemThing(item), env, env.addThing(itemThing(item))))
			L.Push(lua.LNumber(slot))
			L.Push(lua.LBool(boolean))
			return 4
		}, key)
}

func (m *MoveEvent) executeAddRemItem(actor Creature, item, tileItem *world.Item, pos position.Position, key AuditSelector) bool {
	return m.execMoveEvent("MoveEvent::executeAddRemItem", pos,
		func(env *scriptEnv, b *eventLocals) {
			b.thingTable("moveItem", itemThing(item), env, env.addThing(itemThing(item)))
			b.thingTable("tileItem", itemThing(tileItem), env, env.addThing(itemThing(tileItem)))
			b.position("position", pos, 0)
			bufferNumber(b, "cid", env.addThing(creatureThing(actor)))
		},
		func(L *lua.LState, env *scriptEnv) int {
			L.Push(pushThing(L, itemThing(item), env, env.addThing(itemThing(item))))
			L.Push(pushThing(L, itemThing(tileItem), env, env.addThing(itemThing(tileItem))))
			L.Push(pushPosition(L, pos, 0))
			L.Push(lua.LNumber(env.addThing(creatureThing(actor))))
			return 4
		}, key)
}
