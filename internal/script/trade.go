// SPDX-License-Identifier: GPL-3.0-or-later

package script

import (
	"strconv"

	lua "github.com/yuin/gopher-lua"

	"github.com/bitebait/otz/internal/world"
)

func (c *CreatureEvent) executeTrade(p, partner Player, it, counter *world.Item) bool {
	accept := c.eventType == CreatureEventTradeAccept
	who := "CreatureEvent::executeTradeRequest"
	if accept {
		who = "CreatureEvent::executeTradeAccept"
	}
	item := itemOrNil(it)
	return c.execEvent(who, p.Position(), func(env *scriptEnv) string {
		return "local cid = " + strconv.FormatUint(uint64(env.addThing(creatureThing(p))), 10) + "\n" +
			"local target = " + strconv.FormatUint(uint64(env.addThing(creatureThing(partner))), 10) + "\n" +
			streamThing("item", item, env, env.addThing(item))
	}, func(L *lua.LState, env *scriptEnv) int {
		L.Push(lua.LNumber(env.addThing(creatureThing(p))))
		L.Push(lua.LNumber(env.addThing(creatureThing(partner))))
		L.Push(pushThing(L, item, env, env.addThing(item)))
		if accept {
			other := itemOrNil(counter)
			L.Push(pushThing(L, other, env, env.addThing(other)))
			return 4
		}
		return 3
	})
}

// OnTradeRequest runs trade request events and reports whether the request may proceed.
func (h *Hooks) OnTradeRequest(p, partner *world.Player, item *world.Item) bool {
	return h.tradeEvents(p, partner, item, nil, CreatureEventTradeRequest)
}

// OnTradeAccept runs trade acceptance events for the two offered items.
func (h *Hooks) OnTradeAccept(p, partner *world.Player, item, counter *world.Item) bool {
	return h.tradeEvents(p, partner, item, counter, CreatureEventTradeAccept)
}

func (h *Hooks) tradeEvents(p, partner *world.Player, item, counter *world.Item, typ CreatureEventType) bool {
	if h.d.EntityLookup == nil {
		return true
	}
	actor, other := h.wrapPlayer(p), h.wrapPlayer(partner)
	result := true
	for _, event := range h.m.CreatureEvents.creatureEventsOf(actor, typ) {
		if !event.executeTrade(actor, other, item, counter) {
			result = false
		}
	}
	return result
}
