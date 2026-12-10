// SPDX-License-Identifier: GPL-3.0-or-later

package script

import (
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/bitebait/otz/internal/enums"
	"github.com/bitebait/otz/internal/persist"
	"github.com/bitebait/otz/internal/position"
	"github.com/bitebait/otz/internal/world"
	lua "github.com/yuin/gopher-lua"
)

func TestDeathCorpseAndDeathList(t *testing.T) {
	w, _ := deathWorld(t, "D1", "D2")
	w.writeCreatureXML(t, `<creaturescripts>
	<event type="death" name="D1" event="script"><![CDATA[function onDeath(cid, corpse, deathList)
		trace = (trace or "") .. "1" args = {cid, corpse.uid ~= 0, corpse.itemid, corpse.type, corpse.actionid}
		list = deathList
		inside = {isContainer(corpse.uid), getThing(corpse.uid).itemid, getThing(corpse.uid).uid == corpse.uid}
		return false end]]></event>
	<event type="death" name="D2" event="script"><![CDATA[function onDeath(cid, corpse, deathList) trace = trace .. "2" return true end]]></event>
</creaturescripts>`)
	state := w.m.CreatureEvents.Interface().State()
	corpse := w.host.CreateItem(3058, 1)
	list := []world.DeathEntry{{CreatureID: 0x10000002, Last: true}, {Name: "poison"}}
	if w.hooks.OnDeath(new(world.Creature), corpse, list) {
		t.Error("D1 should veto the corpse")
	}
	if got := state.GetGlobal("trace").String(); got != "12" {
		t.Errorf("trace = %q, want 12", got)
	}
	if got := globalTable(state, "args"); len(got) != 5 || got[0] != "268435457" || got[1] != "true" || got[2] != "3058" || got[3] != "0" || got[4] != "0" {
		t.Errorf("onDeath(cid, corpse, ...) = %v", got)
	}
	if got := globalTable(state, "inside"); !slices.Equal(got, []string{"true", "3058", "true"}) {
		t.Errorf("virtual corpse in the environment = %v", got)
	}
	if got := globalTable(state, "list"); !slices.Equal(got, []string{"268435458", "poison"}) {
		t.Errorf("deathList = %v", got)
	}
	if w.log.Len() != 0 {
		t.Errorf("log: %s", w.log.String())
	}

	w.writeCreatureXML(t, `<creaturescripts>
	<event type="death" name="D1" event="script"><![CDATA[function onDeath(cid, corpse, deathList)
		args = {corpse.uid, corpse.itemid, corpse.type, corpse.actionid} return true end]]></event>
</creaturescripts>`)
	state = w.m.CreatureEvents.Interface().State()
	if !w.hooks.OnDeath(new(world.Creature), nil, nil) {
		t.Error("D1 allows the event")
	}
	if got := globalTable(state, "args"); !slices.Equal(got, []string{"0", "0", "0", "0"}) {
		t.Errorf("without a corpse = %v", got)
	}

	w.writeCreatureXML(t, `<creaturescripts>
	<event type="death" name="D1" event="buffer"><![CDATA[ bufCorpse = corpse.itemid _result = false ]]></event>
</creaturescripts>`)
	state = w.m.CreatureEvents.Interface().State()
	if w.hooks.OnDeath(new(world.Creature), corpse, nil) || state.GetGlobal("bufCorpse").String() != "3058" {
		t.Errorf("buffer: expected veto, itemid %v, log %q", state.GetGlobal("bufCorpse"), w.log.String())
	}
	if w.hooks.OnDeath(nil, corpse, nil) == false {
		t.Error("missing victim should return true")
	}
}

func TestConvHouseInfoInt32(t *testing.T) {
	w, _ := moveWorld(t)
	p := position.Position{X: 120, Y: 100, Z: 7}
	if err := w.host.g.LoadTile(p, 0, 9, nil); err != nil {
		t.Fatal(err)
	}
	h := w.host.g.Houses.Get(9, false)
	h.SetStatic(world.HouseStatic{Name: "House Nine", Entry: p, Rent: 0x80000000, Price: 3000000000, TownID: 0xFFFFFFFF, Size: 7})
	h.ApplyState(persist.HouseState{ID: 9, Owner: 0x80000001, Warnings: 0xFFFFFFFE, LastWarning: 1<<31 + 5, PaidUntil: 1<<32 + 9})
	w.mustCast(t, `
		local info = getHouseInfo(9)
		assert(info.id == 9 and info.size == 7)
		assert(info.owner == -2147483647 and info.rent == -2147483648 and info.price == -1294967296 and info.town == -1)
		assert(info.warnings == -2 and info.lastWarning == -2147483643 and info.paidUntil == 9)
		assert(getHouseFromPos({x = 120, y = 100, z = 7}) == 9)   -- pushnumber(uint32_t) preserves the full value
	`)
}

func TestGetTownTemplePositionReturnsPositionOrFalse(t *testing.T) {
	w := newTestWorld(t)
	w.host.temples = map[uint32]position.Position{2: {X: 32369, Y: 32241, Z: 7}}
	w.mustCast(t, `
		local p = getTownTemplePosition(2)
		assert(p.x == 32369 and p.y == 32241 and p.z == 7 and p.stackpos == 255)
		assert(getTownTemplePosition(2, false).x == p.x)
		assert(getTownTemplePosition("2", true).y == p.y)
		assert(getTownTemplePosition(2, nil).stackpos == p.stackpos)
		assert(getTownTemplePosition(9) == false)
		assert(getTownTemplePosition(9, true) == false)
	`)
}

func TestHouseInfoAndAccessListLookups(t *testing.T) {
	w, _ := moveWorld(t)
	in1, in2 := position.Position{X: 110, Y: 100, Z: 7}, position.Position{X: 111, Y: 100, Z: 7}
	for _, p := range []position.Position{in1, in2} {
		if err := w.host.g.LoadTile(p, 0, 7, nil); err != nil {
			t.Fatal(err)
		}
	}
	h := w.host.g.Houses.Get(7, false)
	h.SetStatic(world.HouseStatic{Name: "House Seven", Entry: position.Position{X: 109, Y: 100, Z: 7}, Rent: 50, Price: 5000, TownID: 3, Size: 2, Guild: true})
	h.AddDoor(position.Position{X: 109, Y: 100, Z: 7}, 3)
	h.AddBed(position.Position{X: 112, Y: 100, Z: 7})
	h.ApplyState(persist.HouseState{ID: 7, Owner: 100, Warnings: 2, LastWarning: 1700000100, PaidUntil: 1700000200})
	h.SetAccessList(0x100, "# Guests\nVisitor", noLookup{})
	h.SetAccessList(0x101, "", noLookup{})
	h.SetAccessList(3, "Porta Tres", noLookup{})
	w.assemble(t, "")
	w.mustCast(t, `
		assert(getHouseFromPos({x = 110, y = 100, z = 7}) == 7)
		assert(getHouseFromPos({x = 101, y = 100, z = 7}) == false)                -- A tile without a house returns false without logging
		local info = getHouseInfo(7)
		assert(info.id == 7 and info.name == "House Seven" and info.owner == 100 and info.rent == 50 and info.price == 5000)
		assert(info.town == 3 and info.paidUntil == 1700000200 and info.warnings == 2 and info.lastWarning == 1700000100 and info.size == 2)
		assert(info.guildHall == false and info.entry.x == 109 and info.entry.y == 100 and info.entry.z == 7 and info.entry.stackpos == 0)
		assert(#info.doors == 1 and info.doors[1].x == 109 and info.doors[1].stackpos == 0)
		assert(#info.beds == 1 and info.beds[1].x == 112)
		assert(#info.tiles == 2 and info.tiles[1].x == 110 and info.tiles[2].x == 111 and info.tiles[1].stackpos == 0)
		assert(getHouseInfo(99, false) == false)                                    -- Suppresses logging with displayError disabled
		assert(getHouseOwner(7) == 100)                                             -- Datapack wrapper
		assert(getHouseAccessList(7, 0x100) == "# Guests\nVisitor")             -- Preserves original casing
		assert(getHouseAccessList(7, 0x101) == "")                                  -- An existing empty list returns an empty string
		assert(getHouseAccessList(7, 3) == "Porta Tres")
	`)
	if w.log.Len() != 0 {
		t.Errorf("log: %s", w.log.String())
	}
	if got := w.castBody(t, `
		assert(getHouseInfo(99) == false)
		assert(getHouseInfo(99, true) == false)
		assert(getHouseAccessList(99, 0x100) == nil)
		assert(getHouseFromPos({x = 1, y = 1, z = 1}) == false)
	`); got != enums.RET_NOERROR || strings.Count(w.log.String(), "House not found") != 3 || strings.Count(w.log.String(), "Tile not found") != 1 {
		t.Errorf("errors: %v, log %s", got, w.log.String())
	}
	w.mustCast(t, `assert(getHouseAccessList(7, 0x200) == nil)`)
}

func TestPlayerFunctions(t *testing.T) {
	w := newTestWorld(t)
	if got := w.castBody(t, `
		assert(isPlayerPzLocked(cid) == false)
		assert(doPlayerSendDefaultCancel(cid, RETURNVALUE_NOTPOSSIBLE) and doPlayerSendCancel(cid, "Sorry, not possible."))
		assert(isPlayerPzLocked(987654) == false)
		assert(not doPlayerSendDefaultCancel(987654, 1) and not doPlayerSendCancel(987654, "x"))
	`); got != enums.RET_NOERROR ||
		!strings.Contains(w.log.String(), "Player not found when requesting player info #26") || strings.Count(w.log.String(), "Player not found") != 3 {
		t.Fatalf("player functions: %v, log: %s", got, w.log.String())
	}
	if !slices.Equal(w.p.cancelCodes, []enums.ReturnValue{enums.RET_NOTPOSSIBLE}) || !slices.Equal(w.p.cancels, []string{"Sorry, not possible."}) {
		t.Errorf("cancels: %v %v", w.p.cancelCodes, w.p.cancels)
	}
	w.p.pzLocked = true
	w.mustCast(t, `assert(isPlayerPzLocked(cid) == true)`)
}

func TestPositionInputWidths(t *testing.T) {
	w := newTestWorld(t)
	w.tile(position.Position{X: 100, Y: 100, Z: 0}, 0)
	w.mustCast(t, `
		local p = {x = "65636.875", y = -65436.875, z = true, stackpos = "65535.875"}
		assert(getTileThingByPos(p) == getTileThingByPos({x = 100, y = 100, z = 0, stackpos = -1}))
		assert(getTileThingByPos(p) == 1)
		p.z, p.stackpos = 7, 65536.875
		assert(getThingFromPos(p).itemid == 103)
	`)
}

func TestGetThingFromPos(t *testing.T) {
	w := newTestWorld(t)
	w.itemTiles(t)
	if got := w.castBody(t, `
		local at = function(x, stack) return getThingFromPos({x = x, y = 100, z = 7, stackpos = stack}) end
		local top = at(101, 255)       -- 255 selects the top creature or the top down item if movable
		assert(top.itemid == 2376 and top.uid >= 70000 and top.type == 0 and top.actionid == 0)
		assert(at(101, 1).itemid == 2376 and at(101, 0).itemid == 103)   -- __getThing(index): ground and item
		assert(at(101, 253).uid == 0 and at(101, 253).itemid == 0)      -- 253: no creature
		assert(at(101, 254).itemid == 0)                                 -- 254: no magic field
		assert(at(101, 40).uid == 0 and at(101, -1).uid == 0)            -- Index outside the tile stack
		assert(at(102, 254).itemid == 1492)                              -- 254: magic field
		assert(at(102, 255).itemid == 0)                                 -- The field is immovable
		assert(getThingFromPos({x = 9, y = 9, z = 7, stackpos = 0}).uid == 0)  -- Missing tile returns an empty thing and logs an error
		assert(getThingFromPos({x = 9, y = 9, z = 7, stackpos = 0}, false).uid == 0) -- No diagnostic
	`); got != enums.RET_NOERROR || strings.Count(w.log.String(), "Tile not found") != 1 {
		t.Fatalf("getThingFromPos: %v, log: %s", got, w.log.String())
	}
	if got := w.castBody(t, `assert(getThingFromPos({x = 9, y = 9, z = 7, stackpos = 0}, true).uid == 0)`); got != enums.RET_NOERROR ||
		strings.Count(w.log.String(), "Tile not found") != 1 {
		t.Fatalf("displayError true: %v, log: %s", got, w.log.String())
	}
}

func TestDoTransformRemoveDecay(t *testing.T) {
	w := newTestWorld(t)
	swordPos, _, sword, _ := w.itemTiles(t)
	_ = swordPos
	if got := w.castBody(t, `
		local uid = getThingFromPos({x = 101, y = 100, z = 7, stackpos = 255}).uid
		assert(doTransformItem(uid, 2377))                       -- Count defaults to -1
		assert(doTransformItem(uid, 2376, 7))
		assert(doTransformItem(uid, 2268, 250))                  -- Stackable count is capped at 100
		assert(doTransformItem(uid, 2376, 150))                  -- Nonstackable count is uncapped
		assert(not doTransformItem(987654, 2377))                -- Unknown UID
		assert(doRemoveItem(uid) and doRemoveItem(uid, 3))
		assert(not doRemoveItem(987654, 1))
		assert(doDecayItem(uid) and not doDecayItem(987654))
	`); got != enums.RET_NOERROR || strings.Count(w.log.String(), "Item not found") != 3 {
		t.Fatalf("transform/remove/decay: %v, log: %s", got, w.log.String())
	}
	if want := []transformCall{{sword, 2377, -1}, {sword, 2376, 7}, {sword, 2268, 100}, {sword, 2376, 150}}; !reflect.DeepEqual(w.host.transforms, want) {
		t.Errorf("transformations: %+v", w.host.transforms)
	}
	if want := []removalCall{{sword, -1}, {sword, 3}}; !reflect.DeepEqual(w.host.removals, want) || !slices.Equal(w.host.decays, []*world.Item{sword}) {
		t.Errorf("removals %+v, decay events %v", w.host.removals, w.host.decays)
	}
}

func TestDoTransformItemInheritsUID(t *testing.T) {
	w := newTestWorld(t)
	swordPos, _, sword, _ := w.itemTiles(t)
	tile := w.host.Tile(swordPos)
	var replacement *world.Item
	w.host.transformHook = func(old *world.Item, id uint16, count int32) *world.Item {
		replacement = w.host.CreateItem(id, 1)
		tile.InternalAddItem(replacement)
		w.host.g.RemoveItem(old, -1)
		return replacement
	}
	if got := w.castBody(t, `
		local uid = getThingFromPos({x = 101, y = 100, z = 7, stackpos = 255}).uid
		assert(doTransformItem(uid, 2377))
		assert(doRemoveItem(uid))      -- The UID now identifies the replacement item
	`); got != enums.RET_NOERROR || w.log.Len() != 0 {
		t.Fatalf("inherited UID: %v, log: %s", got, w.log.String())
	}
	if !sword.IsRemoved() || len(w.host.removals) != 1 || w.host.removals[0].item != replacement || replacement == nil {
		t.Errorf("doRemoveItem should target the new item: %+v", w.host.removals)
	}
}

func TestDoTeleportThingNumberArguments(t *testing.T) {
	w := newTestWorld(t)
	_, _, sword, _ := w.itemTiles(t)
	dest := position.New(103, 101, 7)
	if got := w.castBody(t, `
		local pos = {x = 103, y = 101, z = 7}
		assert(doTeleportThing(cid, pos))                    -- pushMove and fullTeleport default to true
		assert(doTeleportThing(cid, pos, false))             -- false
		assert(doTeleportThing(cid, pos, true))              -- popNumber(true) = 1
		assert(doTeleportThing(cid, pos, 1))
		assert(doTeleportThing(cid, pos, 0, 1))
		assert(doTeleportThing(cid, pos, 1, 0))
		assert(doTeleportThing(cid, pos, true, true))        -- Both booleans convert to 1
		assert(doTeleportThing(cid, pos, 1, false))
		assert(doTeleportThing(cid, pos, 2.5, -1))           -- Nonzero values are true
		assert(doTeleportThing(getThingFromPos({x = 101, y = 100, z = 7, stackpos = 255}).uid, pos))
		assert(not doTeleportThing(987654, pos))
	`); got != enums.RET_NOERROR || strings.Count(w.log.String(), "Thing not found") != 1 {
		t.Fatalf("doTeleportThing: %v, log: %s", got, w.log.String())
	}
	cid := w.p.id
	want := []teleportCall{
		{cid, nil, dest, true, true}, {cid, nil, dest, false, true}, {cid, nil, dest, true, true},
		{cid, nil, dest, true, true}, {cid, nil, dest, false, true}, {cid, nil, dest, true, false},
		{cid, nil, dest, true, true}, {cid, nil, dest, true, false}, {cid, nil, dest, true, true},
		{0, sword, dest, true, true},
	}
	if !reflect.DeepEqual(w.host.teleports, want) {
		for i := range w.host.teleports {
			if i >= len(want) || w.host.teleports[i] != want[i] {
				t.Errorf("call %d: %+v, want %+v", i, w.host.teleports[i], want[min(i, len(want)-1)])
			}
		}
		t.Fatalf("teleports: %d, want %d", len(w.host.teleports), len(want))
	}
}

func TestGetItemInfo(t *testing.T) {
	w := newTestWorld(t)
	w.mustCast(t, `
		local boots = getItemInfo(2195)
		assert(boots.name == "boots of haste" and boots.abilities.speed == 40 and boots.pickupable and boots.movable)
		assert(boots.slotPosition ~= nil and boots.weight > 0 and boots.type == 0 and boots.group == 0)
		local ring = getItemInfo(2169)
		assert(ring.transformEquipTo == 2206 and getItemInfo(2206).transformDeEquipTo == 2169)
		assert(getItemInfo(2206).decayTo == 0 and getItemInfo(2206).decayTime == 600)
		local door = getItemInfo(1213)
		assert(door.levelDoor == 0 and door.usable == false and door.alwaysOnTop == false and getItemInfo(1214).alwaysOnTop == true)
		assert(#door.floorChange == 9 and door.floorChange[1] == false and door.transformUseTo.male == 0)
		assert(getItemInfo(1492).type == 6 and getItemInfo(1492).blockPathing == true) -- TYPE_MAGICFIELD and FLAG_BLOCK_PATHFIND
		assert(getItemInfo(2268).stackable and getItemInfo(2268).runeSpellName == "adori gran mort")
		assert(getItemInfo(65000) == false)
		assert(getItemLevelDoor(1213) == 0)                       -- Required by doors.lua
	`)
}

func TestConvCreateItemWideID(t *testing.T) {
	w, _ := moveWorld(t)
	w.host.createItem = func(id uint16, count uint32, pos position.Position) (*world.Item, world.CreateItemResult) {
		if len(w.host.createCalls) > 5 {
			return nil, world.CreateItemAddRefused
		}
		return nil, world.CreateItemPlaced
	}
	if got := w.castBody(t, `
		assert(doCreateItem(65536 + 2160, 3, {x = 101, y = 100, z = 7}) == nil)   -- Merging returns nil
		assert(doCreateItem(65536 + 2160, {x = 101, y = 100, z = 7}) == nil)
		assert(doCreateItem(65536 + 2160, 0, {x = 101, y = 100, z = 7}) == nil)
		assert(doCreateItem(65536 + 2160, 2147483648, {x = 101, y = 100, z = 7}) == nil) -- itemCount = INT_MIN
		assert(doCreateItem(65536 + 2160, -1, {x = 101, y = 100, z = 7}) == nil) -- itemCount = -1
		assert(doCreateItem(2147483648 + 2160, 1, {x = 1, y = 1, z = 1}) == false)  -- Missing tile
	`); got != enums.RET_NOERROR || strings.Count(w.log.String(), "Tile not found") != 1 {
		t.Fatalf("%v, log %s", got, w.log.String())
	}
	var want []createCall
	for _, n := range []int{3, 1, 1} {
		for i := 0; i < n; i++ {
			want = append(want, createCall{2160, 1, moveFrom})
		}
	}
	if !slices.Equal(w.host.createCalls, want) {
		t.Errorf("CreateItemAt = %+v", w.host.createCalls)
	}
}

func TestGetThingByUIDAndTileStackPosition(t *testing.T) {
	w, _ := moveWorld(t)
	w.host.add(&fakeUnit{id: 0x40000001, name: "Rat", pos: moveFrom, monster: true})
	bag := w.host.CreateItem(1987, 1)
	w.host.Tile(moveFrom).InternalAddItem(bag)
	w.mustCast(t, `
		local player = getThing(cid)
		assert(player.uid == cid and player.itemid == 1 and player.type == 1 and player.actionid == 1)  -- Player GUID
		local monster = getThing(0x40000001)
		assert(monster.itemid == 1 and monster.type == 2 and monster.actionid == 0)
		-- The source tile starts with the ground, then items. Index -1 returns the count.
		local from = {x = 101, y = 100, z = 7, stackpos = -1}
		assert(getTileThingByPos(from) == 3)
		from.stackpos = 0
		local ground = getTileThingByPos(from)
		assert(ground.itemid == 103 and ground.uid >= 70000)
		from.stackpos = 1
		local first = getTileThingByPos(from)
		from.stackpos = 2
		local second = getTileThingByPos(from)
		assert((first.itemid == 2376 and second.itemid == 1987) or (first.itemid == 1987 and second.itemid == 2376))
		assert(first.uid ~= 0 and getThing(first.uid).itemid == first.itemid)
		from.stackpos = 9
		local none = getTileThingByPos(from)                                           -- An invalid index returns zeros without logging
		assert(none.uid == 0 and none.itemid == 0 and none.type == 0 and none.actionid == 0)
		-- Missing tile
		assert(getTileThingByPos({x = 1, y = 1, z = 1, stackpos = -1}) == -1)
		assert(getTileThingByPos({x = 1, y = 1, z = 1, stackpos = 0}).uid == 0)
	`)
	if got := w.castBody(t, `
		local nothing = getThing(0x10000099)
		assert(nothing.uid == 0 and nothing.itemid == 0 and nothing.type == 0 and nothing.actionid == 0)
		assert(getThing(1234).uid == 0)
	`); got != enums.RET_NOERROR || strings.Count(w.log.String(), "Thing not found") != 2 {
		t.Errorf("getThing with a missing UID: %v, log %s", got, w.log.String())
	}
}

func TestIsContainerAndMovableForItemsAndCreatures(t *testing.T) {
	w, _ := moveWorld(t)
	w.host.add(&fakeUnit{id: 0x40000001, name: "Statue", pos: moveFrom, monster: true, notPushable: true})
	var fixed uint16
	for id := uint16(100); id < 3000 && fixed == 0; id++ {
		if it := w.d.Items.Element(uint32(id)); it != nil && !it.Moveable && !it.Stackable {
			fixed = id
		}
	}
	if fixed == 0 {
		t.Fatal("no immovable item found in the catalog")
	}
	w.assemble(t, "fixedID = "+itoa(int(fixed)))
	w.mustCast(t, `
		local bag, sword, fixed = doCreateItemEx(1987), doCreateItemEx(2376), doCreateItemEx(fixedID)
		assert(isContainer(bag) == true and isContainer(sword) == false and isContainer(cid) == false)
		assert(isMovable(sword) == true and isMovable(bag) == true and isMovable(fixed) == false)
		assert(isMoveable(sword) == true and isMoveable(fixed) == false)
		assert(isMovable(cid) == true and isMovable(0x40000001) == false)           -- Creature mobility uses pushable
		assert(isContainer(0x10000099) == false and isMovable(0x10000099) == false)  -- Missing thing returns false without logging
	`)
}

func TestDoCreateItem(t *testing.T) {
	w := newTestWorld(t)
	made := w.host.CreateItem(2677, 3)
	w.host.Tile(testPos).InternalAddItem(made)
	results := map[string]struct {
		last   *world.Item
		result world.CreateItemResult
	}{
		"placed":  {made, world.CreateItemPlaced},
		"merged":  {nil, world.CreateItemPlaced},
		"tile":    {nil, world.CreateItemMissingTile},
		"unknown": {nil, world.CreateItemUnknownItem},
		"refused": {nil, world.CreateItemAddRefused},
	}
	w.host.createItem = func(id uint16, count uint32, pos position.Position) (*world.Item, world.CreateItemResult) {
		return results[[]string{"placed", "merged", "tile", "unknown", "refused"}[pos.X-1]].last,
			results[[]string{"placed", "merged", "tile", "unknown", "refused"}[pos.X-1]].result
	}
	if got := w.castBody(t, `
		local uid = doCreateItem(2677, 3, {x = 1, y = 5, z = 7})        -- Returns the UID of the last item created
		assert(type(uid) == "number" and uid >= 70000)
		assert(doCreateItem(2677, {x = 2, y = 5, z = 7}) == nil)       -- Merged into a stack and returned nil. Count defaults to 1.
		assert(doCreateItem(2677, 3, {x = 3, y = 5, z = 7}) == false)   -- Missing tile
		assert(doCreateItem(65535, 1, {x = 4, y = 5, z = 7}) == false)  -- Unknown item
		assert(doCreateItem(2677, 1, {x = 5, y = 5, z = 7}) == false)   -- Rejected without logging
	`); got != enums.RET_NOERROR || strings.Count(w.log.String(), "Tile not found") != 1 || strings.Count(w.log.String(), "Item not found") != 1 {
		t.Fatalf("doCreateItem: %v, log: %s", got, w.log.String())
	}
	want := []createCall{
		{2677, 3, position.New(1, 5, 7)}, {2677, 1, position.New(2, 5, 7)}, {2677, 3, position.New(3, 5, 7)},
		{65535, 1, position.New(4, 5, 7)}, {2677, 1, position.New(5, 5, 7)},
	}
	if !slices.Equal(w.host.createCalls, want) {
		t.Errorf("CreateItemAt: %+v", w.host.createCalls)
	}
}

func TestDoCreateItemEx(t *testing.T) {
	w := newTestWorld(t)
	var uid lua.LValue
	if got := w.castBody(t, `
		local uid = doCreateItemEx(2677, 120)                  -- Stackable count is capped at 100
		assert(type(uid) == "number" and uid >= 70000)
		assert(isContainer(uid) == false and getThing(uid).itemid == 2677 and getThing(uid).type == 100)
		assert(doDecayItem(uid))
		local zero = doCreateItemEx(2677)                      -- A missing count passes 0 and lets the type choose the subtype
		assert(type(zero) == "number" and zero ~= uid)
		assert(doCreateItemEx(99999) == false)                 -- Unknown item
		tempUID = uid
	`); got != enums.RET_NOERROR || strings.Count(w.log.String(), "Item not found") != 1 {
		t.Fatalf("doCreateItemEx: %v, log: %s", got, w.log.String())
	}
	if items := w.host.decays; len(items) != 1 || items[0].IsRemoved() || items[0].HasParent() {
		t.Fatal("doDecayItem should receive the item created with a virtual parent")
	}
	uid = w.global("tempUID")
	_ = uid
	if got := w.castBody(t, `assert(getThing(tempUID).uid == 0)`); got != enums.RET_NOERROR || !strings.Contains(w.log.String(), "Thing not found") {
		t.Fatalf("temporary UID after the event: %v, log: %s", got, w.log.String())
	}
}

func TestDoRelocatePassesFlagsAndRequiresTiles(t *testing.T) {
	w, _ := moveWorld(t)
	w.mustCast(t, `
		assert(doRelocate({x = 101, y = 100, z = 7}, {x = 102, y = 100, z = 7}))
		assert(doRelocate({x = 101, y = 100, z = 7}, {x = 102, y = 100, z = 7}, false))
		assert(doRelocate({x = 101, y = 100, z = 7}, {x = 102, y = 100, z = 7}, true, false))
		assert(doRelocate({x = 101, y = 100, z = 7}, {x = 101, y = 100, z = 7}))
	`)
	want := []relocation{{moveFrom, moveTo, true, true}, {moveFrom, moveTo, false, true}, {moveFrom, moveTo, true, false}, {moveFrom, moveFrom, true, true}}
	if !slices.Equal(w.host.relocations, want) {
		t.Errorf("Relocate = %+v", w.host.relocations)
	}
	w.host.relocations = nil
	if got := w.castBody(t, `
		assert(doRelocate({x = 1, y = 1, z = 1}, {x = 102, y = 100, z = 7}) == false)
		assert(doRelocate({x = 101, y = 100, z = 7}, {x = 1, y = 1, z = 1}) == false)
	`); got != enums.RET_NOERROR || strings.Count(w.log.String(), "Tile not found") != 2 || len(w.host.relocations) != 0 {
		t.Errorf("missing tile: %v, log %s, %+v", got, w.log.String(), w.host.relocations)
	}
}

func TestPopNumberToBoolKeepsInt64(t *testing.T) {
	w := newTestWorld(t)
	if got := w.castBody(t, `
		assert(doTeleportThing(cid, {x = 103, y = 101, z = 7}, 4294967296, 4294967296))
		assert(getThingFromPos({x = 9, y = 9, z = 7, stackpos = 0}, 4294967296).uid == 0)  -- displayError is true
	`); got != enums.RET_NOERROR || strings.Count(w.log.String(), "Tile not found") != 1 {
		t.Fatalf("2^32: %v, log: %s", got, w.log.String())
	}
	if len(w.host.teleports) != 1 || !w.host.teleports[0].pushMove || !w.host.teleports[0].fullTeleport {
		t.Errorf("teleport with 2^32: %+v", w.host.teleports)
	}
}
