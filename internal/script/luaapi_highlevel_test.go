// SPDX-License-Identifier: GPL-3.0-or-later

package script

import (
	"testing"

	"github.com/bitebait/otz/internal/enums"
)

func TestContainerCapAndInstantSpellInfo(t *testing.T) {
	w := newTestWorld(t)
	tile := w.host.Tile(testPos)
	first, second := w.host.CreateItem(2148, 3), w.host.CreateItem(2148, 7)
	first.SetActionID(101)
	second.SetActionID(102)
	tile.InternalAddItem(first)
	tile.InternalAddItem(second)
	tile.InternalAddItem(w.host.CreateItem(1988, 1))

	w.mustCast(t, `
		local pos = {x = 100, y = 100, z = 7, stackpos = 99}
		assert(getTileItemById(pos, 103).itemid == 103)
		local item = getTileItemById(pos, 2148)
		assert(item.uid ~= 0 and item.itemid == 2148 and item.type == 7 and item.actionid == 102,
			string.format("first stack: uid=%d id=%d type=%d aid=%d", item.uid, item.itemid, item.type, item.actionid))
		assert(getThing(item.uid).actionid == 102)
		assert(getTileItemById(pos, 2148, -1).uid == item.uid)
		local selected = getTileItemById(pos, 65536 + 2148, 4294967299)
		assert(selected.itemid == 2148 and selected.type == 3 and selected.actionid == 101)
		local function empty(thing)
			assert(thing.uid == 0 and thing.itemid == 0 and thing.type == 0 and thing.actionid == 0)
		end
		empty(getTileItemById(pos, 2148, 0))
		empty(getTileItemById(pos, 2376))
		empty(getTileItemById({x = 99, y = 99, z = 7}, 103))

		local bag = getTileItemById(pos, 1988).uid
		assert(getContainerSize(bag) == 0 and getContainerCap(bag) == 20)
		assert(doAddContainerItemEx(bag, doCreateItemEx(2376)) == RETURNVALUE_NOERROR)
		assert(getContainerSize(bag) == 1 and getContainerCap(bag) == 20)
		empty(getTileItemById(pos, 2376))

		local light = getInstantSpellInfo("lIgHt")
		assert(light.name == "Light" and light.words == "utevo lux" and light.level == 8)
		assert(light.mlevel == 0 and light.mana == 20 and light.manapercent == 0)
		assert(getInstantSpellInfo("Conjure Arrow").words == "exevo con")
	`)

	w.loadSpells(t, `<spells><instant name="Fixture Percent Mana" words="fixture percent mana"
		lvl="15" maglv="2" mana="40" manapercent="25" selftarget="1" script="cdata"
		><![CDATA[return true]]></instant></spells>`)
	w.mustCast(t, `
		local spell = getInstantSpellInfo("Fixture Percent Mana")
		assert(spell.level == 15 and spell.mlevel == 2 and spell.mana == 40 and spell.manapercent == 25)
	`)

	if got := w.castBody(t, `
		assert(getContainerCap(doCreateItemEx(2376)) == false)
		assert(getContainerCap(0) == false)
		assert(getInstantSpellInfo("No Such Instant Spell") == false)
	`); got != enums.RET_NOERROR {
		t.Fatalf("controles retornaram %v: %s", got, w.log.String())
	}
	w.wantLog(t, "(luaGetContainerCap) Container not found", "(luaGetInstantSpellInfo) Spell not found")
}
