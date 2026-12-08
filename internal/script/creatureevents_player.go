// SPDX-License-Identifier: GPL-3.0-or-later

package script

import (
	"slices"
	"strconv"
	"strings"

	lua "github.com/yuin/gopher-lua"

	"github.com/bitebait/otz/internal/position"
	"github.com/bitebait/otz/internal/world"
)

// Channel join and leave callbacks receive users in creature ID order.
func (c *CreatureEvent) executeChannelJoin(p Player, channel uint16, users []Player) bool {
	return c.executeChannel("CreatureEvent::executeChannelJoin", p, channel, users)
}

func (c *CreatureEvent) executeChannelLeave(p Player, channel uint16, users []Player) bool {
	return c.executeChannel("CreatureEvent::executeChannelLeave", p, channel, users)
}

func (c *CreatureEvent) executeChannel(who string, p Player, channel uint16, users []Player) bool {
	users = slices.DeleteFunc(slices.Clone(users), func(u Player) bool { return u.LoggingOut() })
	return c.execEvent(who, p.Position(),
		func(env *scriptEnv) string {
			var b strings.Builder
			b.WriteString("local cid = " + strconv.FormatUint(uint64(env.addThing(creatureThing(p))), 10) + "\n" +
				"local channel = " + strconv.FormatUint(uint64(channel), 10) + "\n" +
				"local users = {")
			for _, user := range users {
				b.WriteString(strconv.FormatUint(uint64(env.addThing(creatureThing(user))), 10))
				b.WriteByte(',')
			}
			b.WriteString("}\n")
			return b.String()
		},
		func(L *lua.LState, env *scriptEnv) int {
			L.Push(lua.LNumber(env.addThing(creatureThing(p))))
			L.Push(lua.LNumber(channel))
			t := L.NewTable()
			for i, u := range users {
				t.RawSetInt(i+1, lua.LNumber(env.addThing(creatureThing(u))))
			}
			L.Push(t)
			return 3
		})
}

func (c *CreatureEvent) executeAdvance(p Player, skill uint8, oldLevel, newLevel uint32) bool {
	return c.execEvent("CreatureEvent::executeAdvance", p.Position(),
		func(env *scriptEnv) string {
			return "local cid = " + strconv.FormatUint(uint64(env.addThing(creatureThing(p))), 10) + "\n" +
				"local skill = " + strconv.FormatUint(uint64(skill), 10) + "\n" +
				"local oldLevel = " + strconv.FormatUint(uint64(oldLevel), 10) + "\n" +
				"local newLevel = " + strconv.FormatUint(uint64(newLevel), 10) + "\n"
		},
		func(L *lua.LState, env *scriptEnv) int {
			L.Push(lua.LNumber(env.addThing(creatureThing(p))))
			L.Push(lua.LNumber(skill))
			L.Push(lua.LNumber(oldLevel))
			L.Push(lua.LNumber(newLevel))
			return 4
		})
}

func (c *CreatureEvent) executeLook(p Player, t thing, pos position.Position, stackpos int16, lookDistance int32) bool {
	return c.execEvent("CreatureEvent::executeLook", p.Position(),
		func(env *scriptEnv) string {
			return "local cid = " + strconv.FormatUint(uint64(env.addThing(creatureThing(p))), 10) + "\n" +
				"local thing = " + strconv.FormatUint(uint64(env.addThing(t)), 10) + "\n" +
				streamPosition("position", pos, int(stackpos)) +
				"local lookDistance = " + strconv.FormatInt(int64(lookDistance), 10) + "\n"
		},
		func(L *lua.LState, env *scriptEnv) int {
			L.Push(lua.LNumber(env.addThing(creatureThing(p))))
			L.Push(pushThing(L, t, env, env.addThing(t)))
			L.Push(pushPosition(L, pos, int64(stackpos)))
			L.Push(lua.LNumber(lookDistance))
			return 4
		})
}

func (c *CreatureEvent) executeTextEdit(p Player, item *world.Item, text string) bool {
	t := itemThing(item)
	return c.execEvent("CreatureEvent::executeTextEdit", p.Position(),
		func(env *scriptEnv) string {
			return "local cid = " + strconv.FormatUint(uint64(env.addThing(creatureThing(p))), 10) + "\n" +
				streamThing("item", t, env, env.addThing(t)) +
				"local newText = " + addQuoted(cString(text)) + "\n"
		},
		func(L *lua.LState, env *scriptEnv) int {
			L.Push(lua.LNumber(env.addThing(creatureThing(p))))
			L.Push(pushThing(L, t, env, env.addThing(t)))
			L.Push(lua.LString(cString(text)))
			return 3
		})
}

func (c *CreatureEvent) executeReportBug(p Player, comment string) bool {
	return c.execEvent("CreatureEvent::executeReportBug", p.Position(),
		func(env *scriptEnv) string {
			return "local cid = " + strconv.FormatUint(uint64(env.addThing(creatureThing(p))), 10) + "\n" +
				"local comment = " + addQuoted(cString(comment)) + "\n"
		},
		func(L *lua.LState, env *scriptEnv) int {
			L.Push(lua.LNumber(env.addThing(creatureThing(p))))
			L.Push(lua.LString(cString(comment)))
			return 2
		})
}

func (c *CreatureEvent) executeExtendedOpcode(p Player, opcode uint8, buffer string) bool {
	return c.execEvent("CreatureEvent::executeRemoved", p.Position(),
		func(env *scriptEnv) string {
			return "local cid = " + strconv.FormatUint(uint64(env.addThing(creatureThing(p))), 10) + "\n" +
				"local opcode = " + strconv.Itoa(int(opcode)) + "\n" +
				"local buffer = " + addQuoted(buffer) + "\n"
		},
		func(L *lua.LState, env *scriptEnv) int {
			L.Push(lua.LNumber(env.addThing(creatureThing(p))))
			L.Push(lua.LNumber(opcode))
			L.Push(lua.LString(buffer))
			return 3
		})
}

func (h *Hooks) wrapPlayer(p *world.Player) Player {
	if p == nil {
		return nil
	}
	return h.d.EntityLookup.WrapPlayer(p)
}

// OnJoinChannel dispatches a player's channel join event.
func (h *Hooks) OnJoinChannel(p *world.Player, ch uint16, users []*world.Player) {
	h.channelEvents(p, ch, users, CreatureEventChannelJoin)
}

// OnLeaveChannel dispatches a player's channel leave event.
func (h *Hooks) OnLeaveChannel(p *world.Player, ch uint16, users []*world.Player) {
	h.channelEvents(p, ch, users, CreatureEventChannelLeave)
}

func (h *Hooks) channelEvents(p *world.Player, ch uint16, users []*world.Player, typ CreatureEventType) {
	if h.d.EntityLookup == nil || p == nil {
		return
	}
	player := h.wrapPlayer(p)
	events := h.m.CreatureEvents.creatureEventsOf(player, typ)
	if len(events) == 0 {
		return
	}
	list := make([]Player, 0, len(users))
	for _, u := range users {
		if w := h.wrapPlayer(u); w != nil {
			list = append(list, w)
		}
	}
	for _, ev := range events {
		if typ == CreatureEventChannelJoin {
			ev.executeChannelJoin(player, ch, list)
		} else {
			ev.executeChannelLeave(player, ch, list)
		}
	}
}

// OnAdvance dispatches a player's skill advancement event.
func (h *Hooks) OnAdvance(p *world.Player, skill uint8, old, new uint32) {
	if h.d.EntityLookup == nil || p == nil {
		return
	}
	player := h.wrapPlayer(p)
	for _, ev := range h.m.CreatureEvents.creatureEventsOf(player, CreatureEventAdvance) {
		ev.executeAdvance(player, skill, old, new)
	}
}

// OnReportBug dispatches a player's bug report to their registered scripts.
func (h *Hooks) OnReportBug(p *world.Player, comment string) {
	if h.d.EntityLookup == nil || p == nil {
		return
	}
	player := h.wrapPlayer(p)
	for _, ev := range h.m.CreatureEvents.creatureEventsOf(player, CreatureEventReportBug) {
		ev.executeReportBug(player, comment)
	}
}

// OnExtendedOpcode dispatches a player's extended opcode and payload.
func (h *Hooks) OnExtendedOpcode(p *world.Player, op uint8, buffer string) {
	if h.d.EntityLookup == nil || p == nil {
		return
	}
	player := h.wrapPlayer(p)
	for _, ev := range h.m.CreatureEvents.creatureEventsOf(player, CreatureEventExtendedOpcode) {
		ev.executeExtendedOpcode(player, op, buffer)
	}
}

// OnTextEdit reports whether the player's scripts allow an item text edit.
func (h *Hooks) OnTextEdit(p *world.Player, it *world.Item, text string) bool {
	if h.d.EntityLookup == nil || p == nil {
		return true
	}
	player := h.wrapPlayer(p)
	deny := false
	for _, ev := range h.m.CreatureEvents.creatureEventsOf(player, CreatureEventTextEdit) {
		if !ev.executeTextEdit(player, it, text) {
			deny = true
		}
	}
	return !deny
}

// OnLook reports whether the player's scripts allow the default look operation.
func (h *Hooks) OnLook(p *world.Player, t world.Thing, pos position.Position, stack int16, lookDistance int32) bool {
	if h.d.EntityLookup == nil || p == nil {
		return true
	}
	player := h.wrapPlayer(p)
	var registered [4]*CreatureEvent
	events := h.m.CreatureEvents.appendCreatureEvents(registered[:0], player, CreatureEventLook)
	if len(events) == 0 {
		return true
	}
	var th thing
	switch {
	case t.Item != nil:
		th = itemThing(t.Item)
	case t.Creature != nil:
		th = creatureThing(h.wrapCreature(t.Creature))
	}
	deny := false
	for _, ev := range events {
		if !ev.executeLook(player, th, pos, stack, lookDistance) {
			deny = true
		}
	}
	return !deny
}

// HasCreatureEvent reports whether a named creature event is loaded.
func (h *Hooks) HasCreatureEvent(name string) bool {
	ev := h.m.CreatureEvents.GetEventByName(name)
	return ev != nil && ev.isLoaded
}
