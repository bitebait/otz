// SPDX-License-Identifier: GPL-3.0-or-later

package script

import (
	"testing"

	"github.com/bitebait/otz/internal/enums"
	"github.com/bitebait/otz/internal/position"
	"github.com/bitebait/otz/internal/world"
)

func (h *worldItemHost) WorldLight() enums.LightInfo {
	return enums.LightInfo{Level: 0x100, Color: 0xD7}
}

func (h *worldItemHost) WorldCreatureCount(kind uint32) uint32 {
	h.creatureKinds = append(h.creatureKinds, kind)
	return [4]uint32{3, 8, 5, 0xffffffff}[kind]
}

func (h *worldItemHost) CreateItem(id, amount uint16) *world.Item {
	h.creates = append(h.creates, id)
	it := h.fakeHost.CreateItem(id, amount)
	if it != nil && id == 2148 {
		h.raidItems[it] = true
	}
	return it
}

func (h *worldItemHost) AddTeleport(tile *world.Tile, teleport *world.Item, destination position.Position) (enums.ReturnValue, bool) {
	h.teleports = append(h.teleports, itemTeleportCall{teleport.ID, tile.Position(), destination})
	if h.teleportRet == enums.RET_NOERROR && h.teleportParent {
		tile.InternalAddItem(teleport)
	}
	return h.teleportRet, h.teleportParent
}

func (h *worldItemHost) AddContainerItem(container, item *world.Item) (enums.ReturnValue, bool) {
	ret, parent := h.fakeHost.AddContainerItem(container, item)
	if parent {
		h.parents[item] = container
	}
	return ret, parent
}

func (h *worldItemHost) ItemParent(it *world.Item) *world.Item { return h.parents[it] }

func (h *worldItemHost) ItemRaidUnref(it *world.Item) bool {
	if !h.raidItems[it] {
		return false
	}
	delete(h.raidItems, it)
	h.raidReleases++
	return true
}

func (h *worldItemHost) SearchString(from, to position.Position, fromIsCreature, toIsCreature bool) string {
	h.searches = append(h.searches, searchCall{from, to, fromIsCreature, toIsCreature})
	return "is above "
}

func (u *fakeUnit) SlotItem(slot uint32) *world.Item {
	if slot == uint32(world.SLOT_BACKPACK) && len(u.items) != 0 {
		return u.items[0]
	}
	return nil
}

func (h *fakeHost) ItemHasProperty(it *world.Item, prop world.ItemProperty) bool {
	return h.g.ItemHasProperty(it, prop)
}

func (h *fakeHost) PlayerItemByID(p Player, id uint16, deep bool, subType int32) *world.Item {
	bag := p.SlotItem(uint32(world.SLOT_BACKPACK))
	if deep && bag != nil {
		for _, item := range bag.Contents() {
			if item.ID == id && (subType == -1 || int32(item.SubType()) == subType) {
				return item
			}
		}
	}
	return nil
}

func posAttr(p position.Position) string {
	return itoa(int(p.X)) + "," + itoa(int(p.Y)) + "," + itoa(int(p.Z))
}

func (w *testWorld) itemTiles(t *testing.T) (swordPos, fieldPos position.Position, sword, field *world.Item) {
	t.Helper()
	swordPos, fieldPos = position.New(101, 100, 7), position.New(102, 100, 7)
	w.tile(swordPos, 0)
	w.tile(fieldPos, 0)
	sword, field = w.host.CreateItem(2376, 1), w.host.CreateItem(1492, 1)
	w.host.Tile(swordPos).InternalAddItem(sword)
	w.host.Tile(fieldPos).InternalAddItem(field)
	return
}

func TestDoTransformItemPreservesGlobalUID(t *testing.T) {
	w := newTestWorld(t)
	swordPos, _, sword, _ := w.itemTiles(t)
	const uid = 5100
	sword.SetUniqueID(uid)
	w.d.addUniqueThing(sword)
	w.host.transformHook = func(old *world.Item, id uint16, count int32) *world.Item {
		if w.host.g.RemoveItem(old, -1) != enums.RET_NOERROR {
			t.Fatal("removal of the old item")
		}
		replacement := w.host.CreateItem(id, 1)
		replacement.SetUniqueID(uid)
		w.host.Tile(swordPos).InternalAddItem(replacement)
		return replacement
	}
	w.mustCast(t, `assert(doTransformItem(5100, 2377))`)
	w.mustCast(t, `assert(getThing(5100).itemid == 2377)`)
	if it := w.d.runtime().globalMap[uid]; it == nil || it == sword || it.UniqueID() != uid {
		t.Fatalf("UID global: %v", it)
	}
}
