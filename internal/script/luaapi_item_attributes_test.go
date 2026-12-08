// SPDX-License-Identifier: GPL-3.0-or-later

package script

import (
	"testing"

	"github.com/bitebait/otz/internal/world"
)

func TestItemBindings(t *testing.T) {
	w := newTestWorld(t)
	bag := w.host.CreateItem(1987, 1)
	w.host.Tile(testPos).InternalAddItem(bag)
	w.p.items = []*world.Item{bag}
	w.mustCast(t, `
		local here = {x=100, y=100, z=7}
		local bag = getPlayerSlotItem(cid, CONST_SLOT_BACKPACK)
		assert(bag.itemid == 1987 and getPlayerSlotItem(cid, CONST_SLOT_BACKPACK + 256).uid == 0)
		assert(getContainerSize(bag.uid) == 0 and getContainerItem(bag.uid, 0).uid == 0)
		local fruit = doCreateItemEx(2677, 2)
		assert(hasProperty(fruit, CONST_PROP_MOVEABLE) and not hasItemProperty(fruit, CONST_PROP_MOVEABLE + 256))
		assert(getItemWeight(fruit) > 0)
		assert(doItemSetAttribute(fruit, 'integer', '12') and getItemAttribute(fruit, 'integer') == 12)
		assert(doItemSetAttribute(fruit, 'real', 1.25) and getItemAttribute(fruit, 'real') == 1.25)
		assert(doItemSetAttribute(fruit, 'bool', true) and getItemAttribute(fruit, 'bool') == true)
		assert(doItemSetAttribute(fruit, 'text', 'hello') and getItemAttribute(fruit, 'text') == 'hello')
		assert(doItemSetAttribute(fruit, 'aid', -5) and getItemAttribute(fruit, 'aid') == -5)
		assert(doItemEraseAttribute(fruit, 'aid') and getItemAttribute(fruit, 'aid') == nil)
		assert(doAddContainerItemEx(bag.uid, fruit) == RETURNVALUE_NOERROR)
		assert(doAddContainerItemEx(bag.uid, fruit) == false)
		assert(getContainerSize(bag.uid) == 1 and getContainerItem(bag.uid, 0).uid == fruit)
		assert(getContainerItem(bag.uid, -1).uid == 0)
		assert(getPlayerItemById(cid, true, 65536 + 2677, 2).uid == fruit)
		assert(getPlayerItemById(cid, false, 2677).uid == 0)
		assert(getTileItemByType(here, ITEM_TYPE_CONTAINER).uid == bag.uid)
		assert(getTopCreature({x=1,y=1,z=7}).uid == 0)
	`)
}

func TestActionIDMoveCache(t *testing.T) {
	w := newTestWorld(t)
	w.loadMoves(t, `<movements>
		<movevent type="StepIn" actionid="5100" script="cdata"><![CDATA[ error("set attribute fired StepIn") ]]></movevent>
	</movements>`)
	tile := w.host.Tile(testPos)
	item := w.host.CreateItem(1987, 1)
	tile.InternalAddItem(item)
	w.p.items = []*world.Item{item}
	moves := w.m.MoveEvents
	moves.scanTile(tile, MoveEventStepIn, nil, nil)
	if len(moves.lastCacheItems) != 0 {
		t.Fatal("the backpack has no event yet")
	}
	w.mustCast(t, `assert(doItemSetAttribute(getPlayerSlotItem(cid, CONST_SLOT_BACKPACK).uid, "aid", 5100))`)
	if len(moves.lastCacheItems) != 1 || moves.lastCacheItems[0] != item {
		t.Fatalf("aid 5100 was not added to the cache: %v", moves.lastCacheItems)
	}
	w.mustCast(t, `assert(doItemSetAttribute(getPlayerSlotItem(cid, CONST_SLOT_BACKPACK).uid, "aid", 5101))`)
	if len(moves.lastCacheItems) != 0 {
		t.Fatalf("old aid was not removed from the cache: %v", moves.lastCacheItems)
	}
	w.mustCast(t, `
		local uid = getPlayerSlotItem(cid, CONST_SLOT_BACKPACK).uid
		assert(doItemSetAttribute(uid, "aid", 5100))
		assert(doItemEraseAttribute(uid, "aid"))
	`)
	if len(moves.lastCacheItems) != 1 || moves.lastCacheItems[0] != item || moves.hasTileEvent(item) {
		t.Fatalf("reset should keep the item in the cache without an event: %v", moves.lastCacheItems)
	}
}
