// SPDX-License-Identifier: GPL-3.0-or-later

package script

import (
	"fmt"

	lua "github.com/yuin/gopher-lua"

	"github.com/bitebait/otz/internal/enums"
	"github.com/bitebait/otz/internal/position"
	"github.com/bitebait/otz/internal/world"
)

func (c *CreatureEvent) executeDirection(creature Creature, old, current position.Direction) bool {
	return c.execEvent("CreatureEvent::executeDirection", creature.Position(),
		func(env *scriptEnv, b *eventLocals) {
			bufferNumber(b, "cid", env.addThing(creatureThing(creature)))
			bufferNumber(b, "old", old)
			bufferNumber(b, "current", current)
		},
		func(L *lua.LState, env *scriptEnv) int {
			L.Push(lua.LNumber(env.addThing(creatureThing(creature))))
			L.Push(lua.LNumber(old))
			L.Push(lua.LNumber(current))
			return 3
		})
}

func streamOutfit(local string, outfit enums.Outfit) string {
	return fmt.Sprintf("local %s = {\nlookType = %d,\nlookTypeEx = %d,\nlookHead = %d,\nlookBody = %d,\n"+
		"lookLegs = %d,\nlookFeet = %d,\nlookAddons = %d\n}\n",
		local, outfit.LookType, outfit.LookTypeEx, outfit.LookHead, outfit.LookBody,
		outfit.LookLegs, outfit.LookFeet, outfit.LookAddons)
}

func (c *CreatureEvent) executeOutfit(creature Creature, old, current enums.Outfit) bool {
	return c.execEvent("CreatureEvent::executeOutfit", creature.Position(),
		func(env *scriptEnv, b *eventLocals) {
			bufferNumber(b, "cid", env.addThing(creatureThing(creature)))
			b.table("old", streamOutfit("old", old), pushOutfit(b.L, old))
			b.table("current", streamOutfit("current", current), pushOutfit(b.L, current))
		},
		func(L *lua.LState, env *scriptEnv) int {
			L.Push(lua.LNumber(env.addThing(creatureThing(creature))))
			L.Push(pushOutfit(L, old))
			L.Push(pushOutfit(L, current))
			return 3
		})
}

func (c *CreatureEvent) executeStatsChange(creature, attacker Creature, kind uint32, combat enums.CombatType, value int32) bool {
	return c.execEvent("CreatureEvent::executeStatsChange", creature.Position(),
		func(env *scriptEnv, b *eventLocals) {
			bufferNumber(b, "cid", env.addThing(creatureThing(creature)))
			bufferNumber(b, "attacker", env.addThing(creatureThing(attacker)))
			bufferNumber(b, "type", kind)
			bufferNumber(b, "combat", uint32(combat))
			bufferNumber(b, "value", value)
		},
		func(L *lua.LState, env *scriptEnv) int {
			L.Push(lua.LNumber(env.addThing(creatureThing(creature))))
			L.Push(lua.LNumber(env.addThing(creatureThing(attacker))))
			L.Push(lua.LNumber(kind))
			L.Push(lua.LNumber(uint32(combat)))
			L.Push(lua.LNumber(value))
			return 5
		})
}

func (c *CreatureEvent) executeCombatArea(creature Creature, tile *world.Tile, aggressive bool) bool {
	ground := itemThing(tile.Ground())
	return c.execEvent("CreatureEvent::executeAreaCombat", creature.Position(),
		func(env *scriptEnv, b *eventLocals) {
			bufferNumber(b, "cid", env.addThing(creatureThing(creature)))
			b.thingTable("ground", ground, env, env.addThing(ground))
			b.position("position", tile.Position(), 0)
			b.boolean("aggressive", aggressive)
		},
		func(L *lua.LState, env *scriptEnv) int {
			L.Push(lua.LNumber(env.addThing(creatureThing(creature))))
			L.Push(pushThing(L, ground, env, env.addThing(ground)))
			L.Push(pushPosition(L, tile.Position(), 0))
			L.Push(lua.LBool(aggressive))
			return 4
		})
}

func (c *CreatureEvent) executeCombat(creature, target Creature) bool {
	return c.executeCreatureTarget("CreatureEvent::executeCombat", creature, target)
}

func (c *CreatureEvent) executeAttack(creature, target Creature) bool {
	return c.executeCreatureTarget("CreatureEvent::executeAttack", creature, target)
}

func (c *CreatureEvent) executeFollow(creature, target Creature) bool {
	return c.executeCreatureTarget("CreatureEvent::executeFollow", creature, target)
}

func (c *CreatureEvent) executeCreatureTarget(who string, creature, target Creature) bool {
	return c.execEvent(who, creature.Position(),
		func(env *scriptEnv, b *eventLocals) {
			bufferNumber(b, "cid", env.addThing(creatureThing(creature)))
			bufferNumber(b, "target", env.addThing(creatureThing(target)))
		},
		func(L *lua.LState, env *scriptEnv) int {
			L.Push(lua.LNumber(env.addThing(creatureThing(creature))))
			L.Push(lua.LNumber(env.addThing(creatureThing(target))))
			return 2
		})
}
