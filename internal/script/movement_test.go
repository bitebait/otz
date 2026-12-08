// SPDX-License-Identifier: GPL-3.0-or-later

package script

import (
	"fmt"
	"reflect"
	"slices"
	"testing"

	"github.com/bitebait/otz/internal/enums"
	"github.com/bitebait/otz/internal/otbm"
	"github.com/bitebait/otz/internal/position"
	"github.com/bitebait/otz/internal/tools"
	"github.com/bitebait/otz/internal/world"
	lua "github.com/yuin/gopher-lua"
)

func TestSwimmingDatapack(t *testing.T) {
	w := newTestWorld(t)
	w.loadMoves(t, `<movements>
		<movevent type="StepIn" itemid="7943-7954" event="script" value="`+w.d.DataDir+`movements/scripts/swimming.lua"/>
	</movements>`)
	border := position.New(testPos.X+4, testPos.Y, testPos.Z)
	water := position.New(border.X, border.Y-2, border.Z)
	w.p.pos = border
	if err := w.host.g.LoadTile(border, 0, 0, []otbm.ItemData{{ID: 7943}}); err != nil {
		t.Fatal(err)
	}
	w.tile(water, 0)
	tile := w.host.Tile(border)
	creature := new(world.Creature)
	w.host.wrapped = map[*world.Creature]*fakeUnit{creature: w.p}
	queries, exits := 0, 0
	w.host.tileQueryAdd = func(pos position.Position, it *world.Item, c Creature, flags uint32) enums.ReturnValue {
		queries++
		if pos != water || it != nil || c != w.p || flags != 4 {
			t.Fatalf("swim query: pos=%v creature=%v item=%v flags=%d", pos, c, it, flags)
		}
		return enums.RET_NOERROR
	}
	w.host.moveCreature = func(c Creature, dir position.Direction, flags uint32) enums.ReturnValue {
		exits++
		if c != w.p || dir != position.SOUTH || flags != world.FLAG_NOLIMIT {
			t.Fatalf("leaving the water: creature=%v direction=%d flags=%d", c, dir, flags)
		}
		return enums.RET_NOERROR
	}
	step := func() {
		t.Helper()
		w.log.Reset()
		if got := w.hooks.OnCreatureMove(nil, creature, nil, tile, true); got != 1 || w.log.Len() != 0 {
			t.Fatalf("swimming.lua returned %d:\n%s", got, w.log.String())
		}
	}

	w.p.conds[[2]uint32{conditionParalyze, 0}] = true
	step()
	if queries != 1 || len(w.host.teleports) != 1 || w.host.teleports[0].to != water ||
		len(w.host.removePersistent) != 1 || !w.host.removePersistent[0] || w.p.HasCondition(conditionParalyze, 0) ||
		!w.p.HasCondition(conditionOutfit, 0) || w.p.outfit.LookType != 267 || w.host.outfitDuration != -1 {
		t.Fatalf("entering the water: lookups=%d teleport=%v conditions=%v outfit=%+v duration=%d",
			queries, w.host.teleports, w.p.conds, w.p.outfit, w.host.outfitDuration)
	}

	step()
	if exits != 1 || queries != 1 || len(w.host.teleports) != 1 || w.p.HasCondition(conditionOutfit, 0) ||
		len(w.host.removals4) != 1 || w.host.removals4[0].typ != conditionOutfit {
		t.Fatalf("leaving the water: departures=%d lookups=%d conditions=%v removals=%v", exits, queries, w.p.conds, w.host.removals4)
	}
}

func TestMovementCallFunction(t *testing.T) {
	w := newTestWorld(t)
	moves := w.m.MoveEvents
	vm := moves.Interface()
	if !vm.LoadBuffer(`assert(callFunction() == false)`) {
		t.Fatalf("callFunction without an event: %s", w.log)
	}
	w.wantLog(t, "(luaCallFunction) MoveEvent not set!")
	if !w.m.Actions.Interface().LoadBuffer(`assert(callFunction == nil)`) {
		t.Fatal("callFunction should exist only in the Movements interface")
	}
	w.log.Reset()
	loadNodes(t, w, `<movements>
		<movevent type="Equip" fromid="2400" toid="2401" slot="head" lvl="20" script="cdata"><![CDATA[
			nested()
			return callFunction(cid, item.uid, slot, boolean)
		]]></movevent>
		<movevent type="AddItem" itemid="2376" script="cdata"><![CDATA[ return true ]]></movevent>
		<movevent type="DeEquip" itemid="2401" slot="head" event="buffer"><![CDATA[
			_result = callFunction(cid, item.uid, slot, -1)
		]]></movevent>
		<movevent type="StepIn" itemid="1492" script="cdata"><![CDATA[
			return callFunction(cid, item.uid)
		]]></movevent>
		<movevent type="AddItem" itemid="1492" event="buffer"><![CDATA[
			_result = callFunction(moveItem.uid)
		]]></movevent>
		<movevent type="RemoveItem" itemid="1492" script="cdata"><![CDATA[
			return callFunction(moveItem.uid)
		]]></movevent>
	</movements>`, func(node *tools.XMLNode) bool { return moves.ParseEventNode(node, "", true) })
	nestedItem := w.host.CreateItem(2376, 1)
	vm.State().SetGlobal("nested", vm.State().NewFunction(func(*lua.LState) int {
		moves.onItemMove(nil, nestedItem, w.host.Tile(testPos), true)
		return 0
	}))
	item := w.host.CreateItem(2401, 1)
	w.host.Tile(testPos).InternalAddItem(item)
	if !w.hooks.OnPlayerEquip(nil, item, world.SLOT_HEAD, true) ||
		!w.hooks.OnPlayerDeEquip(nil, item, world.SLOT_HEAD, false) {
		t.Fatalf("equip/deequip through Lua: %s", w.log)
	}
	calls := w.host.equips
	if len(calls) != 2 || calls[0].deequip || !calls[1].deequip || calls[0].req.Level != 20 {
		t.Fatalf("equip/deequip calls: %+v", calls)
	}
	for _, call := range calls {
		if call.pid != w.p.id || call.item != item || call.slot != world.SLOT_HEAD || !call.flag {
			t.Fatalf("callFunction arguments: %+v", call)
		}
	}
	w.host.refuseEquip = true
	if w.hooks.OnPlayerEquip(nil, item, world.SLOT_HEAD, true) {
		t.Fatal("callFunction ignored World's rejection")
	}

	tile := w.host.Tile(testPos)
	field := w.host.CreateItem(1492, 1)
	tile.InternalAddItem(field)
	moves.onAddTileItem(tile, field)
	p := new(world.Creature)
	w.host.wrapped = map[*world.Creature]*fakeUnit{p: w.p}
	if w.hooks.OnCreatureMove(nil, p, nil, tile, true) != 1 ||
		len(w.host.steps) != 1 || w.host.steps[0] != (stepCall{w.p.id, field, true}) {
		t.Fatalf("StepInField through Lua: %+v, %s", w.host.steps, w.log)
	}
	if w.hooks.OnItemMove(nil, field, tile, true) != 1 || w.log.Len() != 0 {
		t.Fatalf("AddItemField through Lua: %s", w.log)
	}
	if moves.lastScriptEvent != nil || !vm.LoadBuffer(`assert(callFunction(1234) == false)`) {
		t.Fatalf("callFunction outside an event: %s", w.log)
	}
	w.wantLog(t, "(luaCallFunction) MoveEvent not set!")
	w.log.Reset()
	if w.hooks.OnItemMove(nil, field, tile, false) != 0 {
		t.Fatal("RemoveItem accepted callFunction")
	}
	w.wantLog(t, "(luaCallFunction) callFunction not available for current event.")
	if !moves.Reload() || moves.lastScriptEvent != nil || !vm.LoadBuffer(`assert(callFunction() == false)`) {
		t.Fatalf("reload left the previous event accessible: %s", w.log)
	}
}

func TestStepEventsDispatch(t *testing.T) {
	w := newTestWorld(t)
	fromPos, toPos := testPos, position.New(testPos.X+1, testPos.Y, testPos.Z)
	w.tile(toPos, 0)
	from, to := w.host.Tile(fromPos), w.host.Tile(toPos)
	from.Ground().SetUniqueID(5501)
	from.Ground().Attributes().SetInt("aid", 5502)

	actor, creature := &world.Creature{}, &world.Creature{}
	wrappedActor := w.host.add(newFakePlayer(0x10000002, "Actor", toPos))
	w.host.wrapped = map[*world.Creature]*fakeUnit{actor: wrappedActor, creature: w.p}
	w.p.pos = toPos

	m := w.m.MoveEvents
	m.clear()
	L := m.Interface().State()
	type step struct {
		name                            string
		item, uid, actionID, cid, actor uint32
		positions                       [4]position.Position
	}
	var steps []step
	L.SetGlobal("recordStep", L.NewFunction(func(L *lua.LState) int {
		if L.GetTop() != 8 {
			t.Errorf("recordStep received %d arguments", L.GetTop())
			return 0
		}
		thing := L.CheckTable(3)
		call := step{
			name: L.CheckString(1), cid: uint32(L.CheckInt(2)), actor: uint32(L.CheckInt(8)),
			item:     uint32(lua.LVAsNumber(thing.RawGetString("itemid"))),
			uid:      uint32(lua.LVAsNumber(thing.RawGetString("uid"))),
			actionID: uint32(lua.LVAsNumber(thing.RawGetString("actionid"))),
		}
		for i := range call.positions {
			pos, stackpos := readPosition(L, L.CheckTable(i+4))
			if stackpos != 0 {
				t.Errorf("stackpos for %s = %d", call.name, stackpos)
			}
			call.positions[i] = pos
		}
		steps = append(steps, call)
		if call.name == "out-pos" && call.actor != 0 {
			from.InternalAddItem(w.host.CreateItem(2674, 1))
		}
		return 0
	}))

	node := func(kind, selector, key, mode, body string) string {
		return fmt.Sprintf(`<movevent type="%s" %s="%s" event="%s"><![CDATA[%s]]></movevent>`,
			kind, selector, key, mode, body)
	}
	args := "cid, item, position, lastPosition, fromPosition, toPosition, actor"
	record := func(label string) string { return fmt.Sprintf("recordStep(%q, %s)", label, args) }
	xml := "<movements>" +
		node("stepout", "pos", "100,100,7", "script", record("out-pos")+"; return false") +
		node("stepout", "uniqueid", "5501", "script", record("out-uid")+"; return true") +
		node("stepout", "actionid", "5502", "script", record("shadow-action")+"; return true") +
		node("stepout", "itemid", "103", "script", record("shadow-id")+"; return true") +
		node("stepout", "itemid", "2674", "buffer", record("out-new")+"; assert(getThingPosition(item.uid).x == 100); _result = true") +
		node("stepin", "pos", "101,100,7", "script", record("in-pos")+"; return true") +
		node("stepin", "itemid", "103", "script", record("in-ground")+"; return true") +
		"</movements>"
	doc, err := tools.ParseXML("steps.xml", []byte(xml))
	if err != nil {
		t.Fatal(err)
	}
	for _, n := range doc.Root.Children {
		if !m.ParseEventNode(n, "", false) {
			t.Fatal(w.log.String())
		}
	}

	if got := w.hooks.OnCreatureMove(actor, creature, from, to, false); got != 0 {
		t.Fatalf("StepOut aggregated %d", got)
	}
	if got := w.hooks.OnCreatureMove(actor, creature, from, to, true); got != 1 {
		t.Fatalf("StepIn aggregated %d", got)
	}
	want := []struct {
		name string
		item uint32
		pos  position.Position
	}{
		{"out-pos", 0, position.Position{}}, {"out-uid", 103, fromPos}, {"out-new", 2674, fromPos},
		{"in-pos", 0, position.Position{}}, {"in-ground", 103, toPos},
	}
	if len(steps) != len(want) {
		t.Fatalf("dispatch: %+v, log: %s", steps, w.log.String())
	}
	for i, step := range steps {
		if step.name != want[i].name || step.item != want[i].item || step.cid != w.p.id || step.actor != wrappedActor.id ||
			step.positions != [4]position.Position{want[i].pos, creature.LastPosition(), fromPos, toPos} {
			t.Errorf("step %d: %+v", i, step)
		}
	}
	if steps[0].uid != 0 || steps[0].actionID != 0 || steps[1].uid != 5501 || steps[1].actionID != 5502 ||
		steps[2].uid == 0 || len(from.Items()) != 1 || w.p.Position() != toPos || w.log.Len() != 0 {
		t.Fatalf("UIDs and mutation: %+v, log: %s", steps, w.log.String())
	}

	steps = nil
	w.hooks.OnCreatureMove(nil, creature, nil, to, true)
	w.hooks.OnCreatureMove(nil, creature, from, nil, false)
	if len(steps) != 5 || steps[0].actor != 0 || steps[2].actor != 0 ||
		steps[0].positions[2] != (position.Position{}) || steps[2].positions[3] != (position.Position{}) {
		t.Fatalf("placement and removal: %+v", steps)
	}

	field, err := tools.ParseXML("field.xml", []byte(`<movevent type="stepin" itemid="2674" event="function" value="onStepInField"/>`))
	if err != nil || !m.ParseEventNode(field.Root, "", false) {
		t.Fatal("field handler registration", err)
	}
	to.InternalAddItem(w.host.CreateItem(2674, 1))
	if got := w.hooks.OnCreatureMove(nil, creature, from, to, true); got != 0 || len(w.host.steps) != 0 || w.log.Len() != 0 {
		t.Fatalf("non-field item: return %d, steps %v, log %s", got, w.host.steps, w.log.String())
	}
}

func TestHasEquipEvent(t *testing.T) {
	w := newTestWorld(t)
	boots := w.host.CreateItem(2195, 1)
	sword := w.host.CreateItem(2376, 1)
	if boots == nil || sword == nil {
		t.Fatal("test items")
	}
	if !w.hooks.HasEquipEvent(boots) {
		t.Error("boots of haste should have both events")
	}
	if w.hooks.HasEquipEvent(sword) || w.hooks.HasEquipEvent(nil) {
		t.Error("sword should have no equip event")
	}
	register := func(xml string) {
		t.Helper()
		w.loadXML(t, xml, func() {}, func(n *tools.XMLNode) {
			if n.Type == tools.ElementNode && !w.m.MoveEvents.ParseEventNode(n, "", false) {
				t.Fatalf("move event did not load: %s", w.log.String())
			}
		})
	}
	ring := w.host.CreateItem(2400, 1)
	register(`<movements><movevent type="Equip" itemid="2400" slot="feet" event="function" value="onEquipItem"/></movements>`)
	if w.hooks.HasEquipEvent(ring) {
		t.Error("Equip only: hasEquipEvent should be false")
	}
	register(`<movements><movevent type="DeEquip" itemid="2400" slot="feet" event="function" value="onDeEquipItem"/></movements>`)
	if !w.hooks.HasEquipEvent(ring) {
		t.Error("Equip and DeEquip: hasEquipEvent should be true")
	}
}

func TestEquipEvents(t *testing.T) {
	w := newTestWorld(t)
	boots := w.host.CreateItem(2195, 1)

	if !w.hooks.OnPlayerEquip(nil, boots, world.SLOT_FEET, false) || !w.hooks.OnPlayerDeEquip(nil, boots, world.SLOT_FEET, true) {
		t.Fatal("equip and deequip should succeed")
	}
	eq := w.host.equips
	if len(eq) != 2 || eq[0].deequip || eq[0].pid != w.p.id || eq[0].item != boots || eq[0].slot != world.SLOT_FEET || eq[0].flag ||
		eq[0].req.Level != 0 || len(eq[0].req.Vocations) != 0 ||
		!eq[1].deequip || eq[1].pid != w.p.id || eq[1].item != boots || eq[1].slot != world.SLOT_FEET || !eq[1].flag {
		t.Fatalf("calls to World: %+v", w.host.equips)
	}
	w.host.equips = nil
	if !w.hooks.OnPlayerEquip(nil, boots, world.SLOT_HEAD, false) || !w.hooks.OnPlayerEquip(nil, w.host.CreateItem(2376, 1), world.SLOT_FEET, false) ||
		len(w.host.equips) != 0 {
		t.Errorf("no event in the slot: %+v", w.host.equips)
	}
	w.host.refuseEquip = true
	if w.hooks.OnPlayerEquip(nil, boots, world.SLOT_FEET, true) {
		t.Error("rejected EquipItem should return false")
	}
	w.host.refuseEquip = false

	w.host.equips = nil
	w.hooks.OnPlayerEquip(nil, w.host.CreateItem(9932, 1), world.SLOT_FEET, true)
	w.hooks.OnPlayerEquip(nil, w.host.CreateItem(11114, 1), world.SLOT_FEET, false)
	if got := w.host.equips[0].req; got.Level != 130 || got.MagLevel != 0 || got.Premium || len(got.Vocations) != 0 {
		t.Errorf("9932: %+v", got)
	}
	if got := w.host.equips[1].req; got.Level != 70 || !reflect.DeepEqual(got.Vocations, map[int32]bool{3: true, 4: true, 7: true, 8: true}) {
		t.Errorf("11114: %+v", got)
	}

	setGlobalTable(t, w.m.MoveEvents.Interface(), "seen")
	w.loadMoves(t, `<movements>
		<movevent type="Equip" itemid="2400" slot="head" script="cdata"><![CDATA[ seen[#seen + 1] = {"equip", cid, item.itemid, slot, boolean} return false ]]></movevent>
		<movevent type="DeEquip" itemid="2400" slot="head" script="cdata"><![CDATA[ seen[#seen + 1] = {"deequip", cid, item.itemid, slot, boolean} return true ]]></movevent>
		<movevent type="Equip" itemid="2401" slot="ring" event="buffer"><![CDATA[ seen[#seen + 1] = {"buffer", cid, item.itemid, slot, boolean} _result = false ]]></movevent>
	</movements>`)
	helmet, ring := w.host.CreateItem(2400, 1), w.host.CreateItem(2401, 1)
	for _, it := range []*world.Item{helmet, ring} {
		w.host.Tile(testPos).InternalAddItem(it)
	}
	if w.hooks.OnPlayerEquip(nil, helmet, world.SLOT_HEAD, true) || !w.hooks.OnPlayerDeEquip(nil, helmet, world.SLOT_HEAD, false) ||
		w.hooks.OnPlayerEquip(nil, ring, world.SLOT_RING, false) {
		t.Fatalf("script return values; log: %s", w.log.String())
	}
	seen := w.m.MoveEvents.Interface().State().GetGlobal("seen").(*lua.LTable)
	want := [][]lua.LValue{
		{lua.LString("equip"), lua.LNumber(w.p.id), lua.LNumber(2400), lua.LNumber(world.SLOT_HEAD), lua.LTrue},
		{lua.LString("deequip"), lua.LNumber(w.p.id), lua.LNumber(2400), lua.LNumber(world.SLOT_HEAD), lua.LFalse},
		{lua.LString("buffer"), lua.LNumber(w.p.id), lua.LNumber(2401), lua.LNumber(world.SLOT_RING), lua.LFalse},
	}
	if seen.Len() != len(want) {
		t.Fatalf("script calls: %d, log: %s", seen.Len(), w.log.String())
	}
	for i, row := range want {
		got := seen.RawGetInt(i + 1).(*lua.LTable)
		for j, v := range row {
			if got.RawGetInt(j+1) != v {
				t.Errorf("call %d, argument %d: %v, want %v", i, j+1, got.RawGetInt(j+1), v)
			}
		}
	}
	if len(w.host.equips) != 2 {
		t.Errorf("scripted event should not call World: %+v", w.host.equips)
	}
}

func TestStepInFieldNative(t *testing.T) {
	w := newTestWorld(t)
	from, to := position.New(testPos.X, testPos.Y, testPos.Z), position.New(testPos.X+1, testPos.Y, testPos.Z)
	w.tile(to, 0)
	field := w.host.CreateItem(1492, 1)
	w.host.Tile(to).InternalAddItem(field)
	w.host.Tile(from)
	player, monster := new(world.Creature), new(world.Creature)
	rat := newFakePlayer(0x40000001, "Rat", to)
	rat.isPlayer, rat.monster = false, true
	w.host.add(rat)
	w.host.wrapped = map[*world.Creature]*fakeUnit{player: w.p, monster: rat}

	for _, c := range []struct {
		creature *world.Creature
		unit     *fakeUnit
		purpose  bool
	}{{player, w.p, true}, {monster, rat, false}} {
		w.host.steps = nil
		if got := w.hooks.OnCreatureMove(nil, c.creature, w.host.Tile(from), w.host.Tile(to), true); got != 1 || w.log.Len() != 0 {
			t.Fatalf("step for %s: return %d, log %s", c.unit.name, got, w.log.String())
		}
		if len(w.host.steps) != 1 || w.host.steps[0] != (stepCall{c.unit.id, field, c.purpose}) {
			t.Errorf("StepInField for %s: %+v", c.unit.name, w.host.steps)
		}
	}
}

func TestItemMoveEvents(t *testing.T) {
	w := newTestWorld(t)
	tilePos := position.New(testPos.X+3, testPos.Y, testPos.Z)
	w.tile(tilePos, 0)
	tile := w.host.Tile(tilePos)
	holder, moved, field := w.host.CreateItem(2674, 1), w.host.CreateItem(2400, 1), w.host.CreateItem(1492, 1)
	for _, it := range []*world.Item{holder, moved, field} {
		tile.InternalAddItem(it)
	}
	setGlobalTable(t, w.m.MoveEvents.Interface(), "seen")
	w.loadMoves(t, `<movements>
		<movevent type="AddItem" pos="`+posAttr(tilePos)+`" script="cdata"><![CDATA[ seen[#seen + 1] = {"pos", moveItem.itemid, tileItem.itemid, position.x, cid} return true ]]></movevent>
		<movevent type="AddItem" itemid="2400" script="cdata"><![CDATA[ seen[#seen + 1] = {"item", moveItem.itemid, tileItem.itemid, position.y, cid} return true ]]></movevent>
		<movevent type="AddItem" itemid="2674" tileitem="1" script="cdata"><![CDATA[ seen[#seen + 1] = {"tile", moveItem.itemid, tileItem.itemid, position.z, cid} return RETURN_TILE ]]></movevent>
		<movevent type="RemoveItem" itemid="2400" event="buffer"><![CDATA[ seen[#seen + 1] = {"remove", moveItem.itemid, tileItem.itemid, position.x, cid} _result = true ]]></movevent>
		<movevent type="AddItem" itemid="2403" event="function" value="onAddField"/>
	</movements>`)
	L := w.m.MoveEvents.Interface().State()
	L.SetGlobal("RETURN_TILE", lua.LTrue)

	if got := w.hooks.OnItemMove(nil, moved, tile, true); got != 1 || w.log.Len() != 0 {
		t.Fatalf("OnItemMove: %d, log %s", got, w.log.String())
	}
	rows := func() [][]string {
		var out [][]string
		seen := L.GetGlobal("seen").(*lua.LTable)
		for i := 1; i <= seen.Len(); i++ {
			row := seen.RawGetInt(i).(*lua.LTable)
			var cells []string
			for j := 1; j <= row.Len(); j++ {
				cells = append(cells, row.RawGetInt(j).String())
			}
			out = append(out, cells)
		}
		return out
	}
	x, y, z := itoa(int(tilePos.X)), itoa(int(tilePos.Y)), itoa(int(tilePos.Z))
	want := [][]string{{"pos", "2400", "0", x, "0"}, {"item", "2400", "0", y, "0"}, {"tile", "2400", "2674", z, "0"}}
	if got := rows(); !reflect.DeepEqual(got, want) {
		t.Errorf("AddItem:\n got  %v\n want %v", got, want)
	}
	L.SetGlobal("RETURN_TILE", lua.LFalse)
	if got := w.hooks.OnItemMove(nil, moved, tile, true); got != 0 {
		t.Errorf("aggregate with one false result: %d", got)
	}
	setGlobalTable(t, w.m.MoveEvents.Interface(), "seen")
	if got := w.hooks.OnItemMove(nil, moved, tile, false); got != 1 || !reflect.DeepEqual(rows(), [][]string{{"remove", "2400", "0", x, "0"}}) {
		t.Errorf("RemoveItem: %d, %v, log %s", got, rows(), w.log.String())
	}

	L.SetGlobal("RETURN_TILE", lua.LTrue)
	w.host.steps = nil
	if got := w.hooks.OnItemMove(nil, field, tile, true); got != 1 || len(w.host.steps) != 0 {
		t.Errorf("onAddField for a field: %d, %v, log %s", got, w.host.steps, w.log.String())
	}
	notField := w.host.CreateItem(2403, 1)
	tile.InternalAddItem(notField)
	if got := w.hooks.OnItemMove(nil, notField, tile, true); got != 0 {
		t.Errorf("onAddField for a non-field item: %d", got)
	}
}

func TestMoveEventTileCache(t *testing.T) {
	w := newTestWorld(t)
	tilePos := position.New(testPos.X+4, testPos.Y, testPos.Z)
	w.tile(tilePos, 0)
	tile := w.host.Tile(tilePos)
	a, b := w.host.CreateItem(2674, 1), w.host.CreateItem(2675, 1)
	tile.InternalAddItem(a)
	tile.InternalAddItem(b)
	setGlobalTable(t, w.m.MoveEvents.Interface(), "seen")
	w.loadMoves(t, `<movements>
		<movevent type="AddItem" itemid="2674" tileitem="1" script="cdata"><![CDATA[ seen[#seen + 1] = tileItem.itemid return true ]]></movevent>
		<movevent type="AddItem" itemid="2675" tileitem="1" script="cdata"><![CDATA[ seen[#seen + 1] = tileItem.itemid return true ]]></movevent>
		<movevent type="AddItem" itemid="2676" tileitem="1" script="cdata"><![CDATA[ seen[#seen + 1] = tileItem.itemid return true ]]></movevent>
		<movevent type="StepIn" itemid="2677" script="cdata"><![CDATA[ seen[#seen + 1] = "step" .. item.itemid return true ]]></movevent>
	</movements>`)
	L := w.m.MoveEvents.Interface().State()
	fired := func() []string {
		t.Helper()
		out := luaStrings(L.GetGlobal("seen").(*lua.LTable))
		setGlobalTable(t, w.m.MoveEvents.Interface(), "seen")
		return out
	}
	moved := w.host.CreateItem(2400, 1)
	tileOrder := func() []string {
		var ids []string
		for i := 0; i < int(tile.ThingCount()); i++ {
			if it := stepItemAt(tile, i); it != nil && it != moved && w.m.MoveEvents.hasTileEvent(it) {
				ids = append(ids, itoa(int(it.ID)))
			}
		}
		return ids
	}

	w.hooks.OnItemMove(nil, moved, tile, true)
	cold := fired()
	if want := tileOrder(); !slices.Equal(cold, want) || len(cold) != 2 || w.host.Tile(tilePos) != w.m.MoveEvents.lastCacheTile {
		t.Fatalf("cold scan: %v, tile order %v", cold, want)
	}

	c := w.host.CreateItem(2676, 1)
	tile.InternalAddItem(c)
	w.hooks.OnItemMove(nil, c, tile, true)
	if got := fired(); !slices.Equal(got, cold) {
		t.Errorf("entering item should not trigger its own tile event: %v", got)
	}
	fresh := tileOrder()
	if slices.Equal(fresh, append(slices.Clone(cold), "2676")) {
		t.Fatalf("test does not distinguish the cache from a fresh scan: %v", fresh)
	}
	w.hooks.OnItemMove(nil, moved, tile, true)
	if got, want := fired(), append(slices.Clone(cold), "2676"); !slices.Equal(got, want) {
		t.Errorf("warm cache should preserve cache order:\n got  %v\n want %v (fresh scan would give %v)", got, want, fresh)
	}

	w.hooks.OnItemMove(nil, a, tile, false)
	fired()
	w.hooks.OnItemMove(nil, moved, tile, true)
	if got, want := fired(), []string{"2675", "2676"}; !slices.Equal(got, want) {
		t.Errorf("after removing 2674: %v, want %v", got, want)
	}

	d := w.host.CreateItem(2677, 1)
	tile.InternalAddItem(d)
	w.hooks.OnItemMove(nil, d, tile, true)
	fired()
	creature := new(world.Creature)
	w.host.wrapped = map[*world.Creature]*fakeUnit{creature: w.p}
	if got := w.hooks.OnCreatureMove(nil, creature, nil, tile, true); got != 1 || !slices.Equal(fired(), []string{"step2677"}) {
		t.Errorf("StepIn from the cache")
	}

	other := position.New(testPos.X+5, testPos.Y, testPos.Z)
	w.tile(other, 0)
	w.hooks.OnItemMove(nil, moved, w.host.Tile(other), true)
	if w.m.MoveEvents.lastCacheTile != w.host.Tile(other) {
		t.Fatal("the cache should belong to the other tile")
	}
	fired()
	w.hooks.OnItemMove(nil, moved, tile, true)
	if got, want := fired(), slices.DeleteFunc(tileOrder(), func(id string) bool { return id == "2677" }); !slices.Equal(got, want) {
		t.Errorf("fresh scan: %v, want %v", got, want)
	}

	w.m.MoveEvents.clear()
	if w.m.MoveEvents.lastCacheTile != nil || len(w.m.MoveEvents.lastCacheItems) != 0 {
		t.Error("clear did not empty the cache")
	}
}

func TestMovementActionIDZeroFallback(t *testing.T) {
	f := newFixture(t)
	f.write("data/movements/movements.xml", `<movements>
		<movevent type="StepIn" itemid="2400" event="function" value="onStepInField"/>
		<movevent type="StepIn" fromaid="7;0" toaid="7;1" event="function" value="onStepInField"/>
	</movements>`)
	m := NewMoveEvents(f.d)
	if !m.LoadFromXml() {
		t.Fatalf("LoadFromXml: %s", f.log)
	}

	const eventType = MoveEventStepIn
	if m.actionIDMap[0].first(eventType) == nil {
		t.Fatal("the second range should register the aid=0 key")
	}

	item := &world.Item{ID: 2400}
	item.SetActionID(0)
	if got, key := m.findStepItemEvent(item, eventType); got == nil || got != m.itemIDMap[2400].first(eventType) || key != (AuditSelector{Kind: "itemid", ID: 2400}) {
		t.Errorf("aid=0 should select itemid=2400, selected %s=%d", key.Kind, key.ID)
	}

	item.SetActionID(1)
	if got, key := m.findStepItemEvent(item, eventType); got == nil || got != m.actionIDMap[1].first(eventType) || key != (AuditSelector{Kind: "actionid", ID: 1}) {
		t.Errorf("aid=1 should select actionid=1, selected %s=%d", key.Kind, key.ID)
	}
}

func TestMovementUniqueIDZeroFallback(t *testing.T) {
	f := newFixture(t)
	f.write("data/movements/movements.xml", `<movements>
		<movevent type="StepIn" itemid="2400" event="function" value="onStepInField"/>
		<movevent type="StepIn" fromaid="8;0" toaid="8;1" event="function" value="onStepInField"/>
		<movevent type="StepIn" fromuid="7;0" touid="7;1" event="function" value="onStepInField"/>
	</movements>`)
	m := NewMoveEvents(f.d)
	if !m.LoadFromXml() {
		t.Fatalf("LoadFromXml: %s", f.log)
	}

	const eventType = MoveEventStepIn
	if m.uniqueIDMap[0].first(eventType) == nil || m.actionIDMap[0].first(eventType) == nil {
		t.Fatal("ranges should register uid=0 and aid=0")
	}

	for _, tc := range []struct {
		name     string
		uid, aid int32
		key      AuditSelector
		event    *MoveEvent
	}{
		{"UID zero cai no AID", 0, 1, AuditSelector{Kind: "actionid", ID: 1}, m.actionIDMap[1].first(eventType)},
		{"UID e AID zero caem no item", 0, 0, AuditSelector{Kind: "itemid", ID: 2400}, m.itemIDMap[2400].first(eventType)},
		{"UID registrado tem prioridade", 7, 1, AuditSelector{Kind: "uniqueid", ID: 7}, m.uniqueIDMap[7].first(eventType)},
		{"UID without an event falls back to AID", 99, 1, AuditSelector{Kind: "actionid", ID: 1}, m.actionIDMap[1].first(eventType)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			item := &world.Item{ID: 2400}
			item.Attributes().SetInt("uid", tc.uid)
			item.SetActionID(tc.aid)
			got, key := m.findStepItemEvent(item, eventType)
			if got == nil || got != tc.event || key != tc.key {
				t.Errorf("uid=%d aid=%d selected %s=%d, want %s=%d", tc.uid, tc.aid, key.Kind, key.ID, tc.key.Kind, tc.key.ID)
			}
		})
	}
}
