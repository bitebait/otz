// SPDX-License-Identifier: GPL-3.0-or-later

package script

import (
	"slices"
	"testing"

	"github.com/bitebait/otz/internal/enums"
	"github.com/bitebait/otz/internal/items"
	"github.com/bitebait/otz/internal/position"
	"github.com/bitebait/otz/internal/tools"
	"github.com/bitebait/otz/internal/world"
	lua "github.com/yuin/gopher-lua"
)

func TestMovementsRegistration(t *testing.T) {
	f := newFixture(t)
	sword, other := f.item(2400), f.item(2401)
	f.write("data/movements/scripts/s.lua", "function onStepIn(cid, item, position, lastPosition, fromPosition, toPosition, actor) return true end\nfunction onEquip(cid, item, slot, boolean) return true end\nfunction onDeEquip(cid, item, slot, boolean) return true end\n")
	f.write("data/movements/scripts/add.lua", "function onAddItem(moveItem, tileItem, position, cid) return true end\n")
	f.write("data/movements/movements.xml", `<movements>
	<movevent type="Equip" itemid="2400;2401" slot="left-hand" lvl="20" maglv="3" premium="1" event="script" value="s.lua">
		<vocation name="Knight"/>
		<vocation id="3" showInDescription="0"/>
	</movevent>
	<movevent type="DeEquip" itemid="2400" slot="left-hand" event="script" value="s.lua"/>
	<movevent type="StepIn" fromid="1500" toid="1502" uniqueid="55" actionid="7" pos="100,200,7;101,201,7" event="script" value="s.lua"/>
	<movevent type="StepIn" pos="1,2" event="script" value="s.lua"/>
	<movevent type="AddItem" tileitem="1" itemid="1600" event="script" value="add.lua"/>
	<movevent type="Equip" itemid="2400" slot="left-hand" event="script" value="s.lua"/>
	<movevent type="Equip" itemid="2400" slot="right-hand" event="script" value="s.lua"/>
	<movevent type="Bogus" itemid="1" event="script" value="s.lua"/>
	<movevent itemid="1" script="s.lua"/>
	<movevent type="StepIn" itemid="1700" event="function" value="onStepInField"/>
	<movevent type="Equip" itemid="1701" slot="weird" event="function" value="onEquipItem"/>
</movements>`)
	m := NewMoveEvents(f.d)
	if !m.LoadFromXml() {
		t.Fatalf("LoadFromXml:\n%s", f.log.String())
	}

	eq := m.ByItemID(2400, MoveEventEquip)
	if len(eq) != 2 {
		t.Fatalf("equip events for 2400: %d (want 2: left-hand and right-hand; repeated left-hand is a duplicate)", len(eq))
	}
	wantInfo := uint32(enums.WIELDINFO_LEVEL | enums.WIELDINFO_MAGLV | enums.WIELDINFO_PREMIUM | enums.WIELDINFO_VOCREQ)
	if e := eq[0]; e.Slot() != uint32(items.SlotpLeft) || e.ReqLevel() != 20 || e.ReqMagLevel() != 3 || !e.Premium() ||
		e.WieldInfo() != wantInfo || e.VocationString() != "knights" || !e.VocEquipMap()[4] || !e.VocEquipMap()[7] || !e.VocEquipMap()[3] {
		t.Errorf("equip event: slot=%d lvl=%d maglv=%d prem=%v wield=%d voc=%q map=%v", e.Slot(), e.ReqLevel(), e.ReqMagLevel(), e.Premium(), e.WieldInfo(), e.VocationString(), e.VocEquipMap())
	}
	if other.WieldInfo != wantInfo || other.MinReqLevel != 20 || other.MinReqMagicLevel != 3 || other.VocationString != "knights" {
		t.Errorf("ItemType 2401: wield=%d lvl=%d maglv=%d voc=%q", other.WieldInfo, other.MinReqLevel, other.MinReqMagicLevel, other.VocationString)
	}
	if sword.WieldInfo != 0 || sword.MinReqLevel != 0 || sword.VocationString != "" {
		t.Errorf("the next equip event should have cleared ItemType 2400: wield=%d lvl=%d voc=%q", sword.WieldInfo, sword.MinReqLevel, sword.VocationString)
	}
	if got := m.ByItemID(2400, MoveEventDeEquip); len(got) != 1 {
		t.Errorf("deequip for 2400: %d", len(got))
	}
	for id := int32(1500); id <= 1502; id++ {
		if got := m.ByItemID(id, MoveEventStepIn); len(got) != 1 {
			t.Errorf("stepin for %d: %d", id, len(got))
		}
	}
	if got := m.ByItemID(1600, MoveEventAddTileItem); len(got) != 1 {
		t.Errorf("tileitem=1 should select AddTileItem: %d", len(got))
	}
	if got := m.ByItemID(1700, MoveEventStepIn); len(got) != 1 {
		t.Errorf("function onStepInField: %d", len(got))
	} else if step, _, _ := got[0].Functions(); step != "onstepinfield" || got[0].IsScripted() {
		t.Errorf("native function: %q scripted=%v", step, got[0].IsScripted())
	}
	_, byItem, byAction, byUnique, byPos := m.Counts()
	if byAction != 1 || byUnique != 1 || byPos != 2 {
		t.Errorf("action=%d unique=%d pos=%d (item=%d)", byAction, byUnique, byPos, byItem)
	}
	f.wantLog(
		"[Warning - MoveEvents::addEvent] Duplicate move event found: 2400",
		"[Error - MoveEvent::configureMoveEvent] Unknown event type \"Bogus\"",
		"[Error - MoveEvent::configureMoveEvent] No event found.",
		"[Warning - MoveEvent::configureMoveEvent] Unknown slot type \"weird\"",
		"[Warning - BaseEvents::loadFromXml] Cannot configure an event",
	)
}

func TestStepInBufferItemUIDUnsigned(t *testing.T) {
	f := newFixture(t)
	f.write("data/movements/movements.xml", `<movements>
		<movevent type="StepIn" itemid="1" event="buffer"><![CDATA[
			stepInItemUID = item.uid
		]]></movevent>
	</movements>`)
	moves := NewMoveEvents(f.d)
	if !moves.LoadFromXml() {
		t.Fatalf("LoadFromXml: %s", f.log)
	}
	cat := new(items.Catalog)
	cat.ParseModItem(&tools.XMLNode{Name: "item"}, 20001) // The custom range creates item type 1 in the empty catalog.
	item := world.NewGame(cat, nil).CreateItem(1, 1)
	item.SetUniqueID(-1 << 31)
	tile := new(world.Tile)
	tile.InternalAddItem(item)
	creature := newFakePlayer(0x10000001, "Tester", tile.Position())
	moves.onCreatureMove(nil, creature, new(world.Creature), nil, tile, true)
	if got, want := moves.Interface().State().GetGlobal("stepInItemUID"), lua.LNumber(1<<31); got != want {
		t.Fatalf("StepIn item.uid = %v, want %v; Lua log: %s", got, want, f.log)
	}
}

func TestHooksTileItemObserverUpdatesMoveCache(t *testing.T) {
	w := newTestWorld(t)
	w.loadMoves(t, `<movements>
		<movevent type="StepIn" actionid="5100" script="cdata"><![CDATA[ error("fired StepIn") ]]></movevent>
	</movements>`)
	tile := w.host.Tile(testPos)
	item := w.host.CreateItem(1987, 1)
	tile.InternalAddItem(item)
	moves := w.m.MoveEvents
	var observer world.TileItemObserver = NewHooks(w.m)
	moves.scanTile(tile, MoveEventStepIn, nil, nil)
	if len(moves.lastCacheItems) != 0 {
		t.Fatal("the item has no event yet")
	}
	item.SetActionID(5100)
	observer.OnTileItemAdded(tile, item)
	if len(moves.lastCacheItems) != 1 || moves.lastCacheItems[0] != item {
		t.Fatalf("aid 5100 should enter the cache: %v", moves.lastCacheItems)
	}
	observer.OnTileItemRemoved(tile, item)
	if len(moves.lastCacheItems) != 0 {
		t.Fatalf("leaving should remove the cache entry: %v", moves.lastCacheItems)
	}
}

func (h *fakeHost) TileQueryAdd(pos position.Position, it *world.Item, c Creature, flags uint32) enums.ReturnValue {
	return h.tileQueryAdd(pos, it, c, flags)
}

func (h *fakeHost) MoveCreature(c Creature, dir position.Direction, flags uint32) enums.ReturnValue {
	return h.moveCreature(c, dir, flags)
}

func (h *fakeHost) TurnCreature(c Creature, dir position.Direction) {
	c.(*fakeUnit).dir = dir
}

func (h *fakeHost) RemoveConditions(c Creature, onlyPersistent bool) {
	h.removePersistent = append(h.removePersistent, onlyPersistent)
	clear(h.units[c.ID()].conds)
}

func (h *fakeHost) SetCreatureOutfit(c Creature, outfit enums.Outfit, durationMS int32) bool {
	h.outfitDuration = durationMS
	unit := h.units[c.ID()]
	unit.outfit = outfit
	unit.conds[[2]uint32{conditionOutfit, 0}] = true
	return true
}

func (w *testWorld) loadMoves(t *testing.T, xml string) {
	t.Helper()
	loadNodes(t, w, xml, func(n *tools.XMLNode) bool { return w.m.MoveEvents.ParseEventNode(n, "", false) })
}

func TestMoveTileCacheReentrantDispatch(t *testing.T) {
	w := newTestWorld(t)
	moves := w.m.MoveEvents
	w.loadMoves(t, `<movements>
		<movevent type="StepIn" itemid="2674;2675;2676" script="cdata"><![CDATA[ return true ]]></movevent>
	</movements>`)
	first := w.host.Tile(testPos)
	otherPos := position.New(testPos.X+1, testPos.Y, testPos.Z)
	w.tile(otherPos, 0)
	other := w.host.Tile(otherPos)
	skip, a, b, c := w.host.CreateItem(2674, 1), w.host.CreateItem(2674, 1),
		w.host.CreateItem(2675, 1), w.host.CreateItem(2676, 1)
	first.InternalAddItem(skip)
	first.InternalAddItem(a)
	first.InternalAddItem(b)
	other.InternalAddItem(c)
	var seen []*world.Item
	record := func(_ *MoveEvent, it *world.Item, _ AuditSelector) { seen = append(seen, it) }
	moves.scanTile(first, MoveEventStepIn, skip, record)
	if len(seen) != 2 || len(moves.lastCacheItems) != 3 {
		t.Fatalf("first dispatch %v, cache %v", seen, moves.lastCacheItems)
	}
	order := slices.Clone(seen)
	seen = nil
	moves.replayCache(MoveEventStepIn, skip, func(_ *MoveEvent, it *world.Item, _ AuditSelector) {
		seen = append(seen, it)
		if len(seen) == 1 {
			moves.scanTile(other, MoveEventStepIn, nil, record)
		}
	})
	if want := []*world.Item{order[0], c, order[1]}; !slices.Equal(seen, want) {
		t.Fatalf("reentrant order %v, want %v", seen, want)
	}
	if moves.lastCacheTile != other || !slices.Equal(moves.lastCacheItems, []*world.Item{c}) {
		t.Fatalf("inner tile cache: %v", moves.lastCacheItems)
	}
	for range 50 {
		moves.onRemoveTileItem(other, c)
		moves.onAddTileItem(other, c)
	}
	if len(moves.lastCacheItems) != 1 || moves.lastCacheItems[0] != c {
		t.Fatalf("cache after mutations: %v", moves.lastCacheItems)
	}

	w.host.g.Scripts = w.hooks
	seen = nil
	moves.scanTile(first, MoveEventStepIn, skip, func(_ *MoveEvent, it *world.Item, _ AuditSelector) {
		seen = append(seen, it)
		if it == order[0] && w.host.g.RemoveItem(order[1], -1) != enums.RET_NOERROR {
			t.Fatal("failed to remove the next item during dispatch")
		}
	})
	if !slices.Equal(seen, order[:1]) || order[1].Tile() != nil {
		t.Fatalf("dispatch after physical removal: %v, want %v", seen, order[:1])
	}
}

func TestMoveTileCacheStepInActionIDChange(t *testing.T) {
	w := newTestWorld(t)
	w.loadMoves(t, `<movements>
		<movevent type="StepIn" itemid="2674" script="cdata"><![CDATA[
			seen[#seen + 1] = "first"
			assert(doItemSetAttribute(getTileItemById(position, 2675).uid, "aid", 5101))
			return true
		]]></movevent>
		<movevent type="StepIn" actionid="5100" script="cdata"><![CDATA[ seen[#seen + 1] = "old" return true ]]></movevent>
		<movevent type="StepIn" actionid="5101" script="cdata"><![CDATA[ seen[#seen + 1] = "new" return true ]]></movevent>
	</movements>`)
	moves := w.m.MoveEvents
	setGlobalTable(t, moves.Interface(), "seen")
	tile := w.host.Tile(testPos)
	first, second := w.host.CreateItem(2674, 1), w.host.CreateItem(2675, 1)
	second.SetActionID(5100)
	tile.InternalAddItem(second)
	tile.InternalAddItem(first)
	if down := tile.DownItems(); !slices.Equal(down, []*world.Item{first, second}) || moves.lastCacheTile == tile {
		t.Fatalf("unexpected order or tile already cached: %v", down)
	}
	if got := w.hooks.OnCreatureMove(nil, new(world.Creature), nil, tile, true); got != 1 || second.ActionID() != 5101 {
		t.Fatalf("StepIn = %d, aid = %d, log = %q", got, second.ActionID(), w.log.String())
	}
	seen := moves.Interface().State().GetGlobal("seen").(*lua.LTable)
	if got, want := luaStrings(seen), []string{"first", "new"}; !slices.Equal(got, want) {
		t.Fatalf("StepIn events = %v, want %v", got, want)
	}
}

var (
	moveFrom = position.Position{X: 101, Y: 100, Z: 7}
	moveTo   = position.Position{X: 102, Y: 100, Z: 7}
)

func moveWorld(t *testing.T) (*testWorld, *world.Item) {
	t.Helper()
	w := newTestWorld(t)
	w.tile(moveFrom, 0)
	w.tile(moveTo, 0)
	w.p.groupID = 1
	sword := w.host.CreateItem(2376, 1)
	w.host.Tile(moveFrom).InternalAddItem(sword)
	return w, sword
}
