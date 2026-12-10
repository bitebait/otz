// SPDX-License-Identifier: GPL-3.0-or-later

package script

import (
	"strconv"
	"strings"
	"testing"

	"github.com/bitebait/otz/internal/position"
	"github.com/bitebait/otz/internal/world"
	lua "github.com/yuin/gopher-lua"
)

func TestLuaPositionsAndTiles(t *testing.T) {
	w := newTestWorld(t)
	w.tile(position.Position{X: 105, Y: 100, Z: 7}, world.TILESTATE_PROTECTIONZONE|world.TILESTATE_NOLOGOUT)
	got := w.run(t, `
		_p = getThingPosition(0x10000001)
		_x, _y, _z, _sp = _p.x, _p.y, _p.z, _p.stackpos
		_t = getTileInfo({x = 105, y = 100, z = 7})
		_prot, _nolog, _house, _things, _items, _crea, _gid = _t.protection, _t.nologout, _t.house, _t.things, _t.items, _t.creatures, _t.itemid
		_gu = _t.uid
		_gtype, _gaction = _t.type, _t.actionid
		_none = getTileInfo({x = 1, y = 1, z = 1})
		_nopos = getThingPosition(12345)
		doSendMagicEffect({x = 1, y = 2, z = 3}, 7)
		doSendMagicEffect({x = 4, y = 5, z = 6}, 9, 0x10000001)
	`)
	in := w.m.CreatureEvents.Interface()
	for k, v := range map[string]float64{"_x": 100, "_y": 100, "_z": 7, "_sp": 1, "_things": 1, "_items": 0, "_crea": 0, "_gid": 103, "_gtype": 0, "_gaction": 0, "_gu": firstLocalUID} {
		if g := in.GlobalDouble(k, -1); g != v {
			t.Errorf("%s = %v, want %v", k, g, v)
		}
	}
	if !in.GlobalBool("_prot", false) || !in.GlobalBool("_nolog", false) || in.GlobalBool("_house", true) {
		t.Error("tile flags")
	}
	if in.GlobalBool("_none", true) || in.GlobalBool("_nopos", true) {
		t.Error("nonexistent tile and thing should return false")
	}
	for _, line := range []string{"(luaGetTileInfo) Tile not found\n", "(luaGetThingPosition) Thing not found\n"} {
		if !strings.Contains(got, line) {
			t.Errorf("log missing %q:\n%s", line, got)
		}
	}
	if len(w.host.effects) != 2 || w.host.effects[0].to != nil || w.host.effects[1].to == nil ||
		w.host.effects[0].pos != (position.Position{X: 1, Y: 2, Z: 3}) || w.host.effects[1].effect != 9 {
		t.Errorf("effects = %+v", w.host.effects)
	}
}

func TestLuaAddItem(t *testing.T) {
	w := newTestWorld(t)
	got := w.run(t, `
		_u1 = doPlayerAddItem(0x10000001, 2148, 250)
		_u2 = doPlayerAddItem(0x10000001, 2160, 3, false, 10)
		_bad = doPlayerAddItem(0x10000001, 2148, 1, true, 11)
		_none = doPlayerAddItem(0x10000001, 60000, 1)
		_np = doPlayerAddItem(0x10000099, 2148, 1)
		_bag = doPlayerAddItem(0x10000001, 1987, 1)
		_a = doAddContainerItem(_bag, 2674)
		_b = doAddContainerItem(_bag, 2148, 120)
		_nc = doAddContainerItem(_u2, 2674)
		_nf = doAddContainerItem(5, 2674)
	`)
	var counts []string
	for _, a := range w.host.added {
		counts = append(counts, strconv.Itoa(int(a.id))+"x"+strconv.Itoa(int(a.count))+"/"+strconv.Itoa(int(a.slot))+"/"+strconv.FormatBool(a.drop))
	}
	want := "2148x100/0/true 2148x100/0/true 2148x50/0/true 2160x1/10/false 2160x1/10/false 2160x1/10/false 1987x1/0/true"
	if strings.Join(counts, " ") != want {
		t.Errorf("AddPlayerItem = %v\nwant        %s", counts, want)
	}
	in := w.m.CreatureEvents.Interface()
	if in.GlobalDouble("_u1", 0) < firstLocalUID || in.GlobalDouble("_u2", 0) < firstLocalUID {
		t.Errorf("uids = %v %v", in.GlobalDouble("_u1", 0), in.GlobalDouble("_u2", 0))
	}
	for _, k := range []string{"_bad", "_none", "_np", "_nf"} {
		if in.GlobalBool(k, true) {
			t.Errorf("%s should be false", k)
		}
	}
	bag := w.p.items[len(w.p.items)-1]
	if c := bag.Contents(); len(c) != 3 || c[0].ID != 2674 || c[1].ID != 2148 || c[1].ItemCount() != 100 || c[2].ItemCount() != 20 {
		t.Errorf("backpack contents = %+v", c)
	}
	for _, line := range []string{
		"(luaDoPlayerAddItem) Invalid slot.\n", "(luaDoPlayerAddItem) Item not found\n", "(luaDoPlayerAddItem) Player not found\n",
		"(luaDoAddContainerItem) Container not found\n",
	} {
		if !strings.Contains(got, line) {
			t.Errorf("log missing %q:\n%s", line, got)
		}
	}
}

func TestUniqueThings(t *testing.T) {
	w := newTestWorld(t)
	tile := w.host.g.Map.TileAt(testPos)
	item := w.host.g.CreateItem(1987, 1)
	tile.InternalAddItem(item)
	item.Attributes().SetInt("uid", 5000)
	w.hooks.AddUniqueThing(item)

	w.run(t, `_p = getThingPosition(5000) _x = _p.x`)
	if w.m.CreatureEvents.Interface().GlobalDouble("_x", 0) != 100 {
		t.Error("the item with a uniqueid should resolve in every environment")
	}

	dup := w.host.g.CreateItem(1987, 1)
	dup.Attributes().SetInt("uid", 5000)
	w.hooks.AddUniqueThing(dup)
	if !strings.Contains(w.log.String(), "Duplicate uniqueId 5000\n") {
		t.Errorf("log = %q", w.log.String())
	}
	w.log.Reset()
	dup.Attributes().SetInt("aid", 2000)
	w.hooks.AddUniqueThing(dup)
	if w.log.Len() != 0 {
		t.Errorf("actionid 2000 did not emit a warning: %q", w.log.String())
	}

	w.hooks.RemoveUniqueThing(item)
	if got := w.run(t, `_p = getThingPosition(5000)`); !strings.Contains(got, "(luaGetThingPosition) Thing not found\n") {
		t.Errorf("log = %q", got)
	}
}

func TestAddItemCountMinusOne(t *testing.T) {
	w := newTestWorld(t)
	w.run(t, `
		_bag = doPlayerAddItem(0x10000001, 1987, 1)
		_a = doPlayerAddItem(0x10000001, 2160, -1, true, 1)
		_b = doAddContainerItem(_bag, 2400, -1)
		_c = doAddContainerItem(_bag, 2400, 0)
	`)
	in := w.m.CreatureEvents.Interface()
	if in.GlobalString("_a", "<nil>") != "<nil>" || in.GlobalString("_b", "<nil>") != "<nil>" {
		t.Errorf("count -1 should return nil: a=%q b=%q", in.GlobalString("_a", "<nil>"), in.GlobalString("_b", "<nil>"))
	}
	if len(w.host.added) != 1 || w.host.added[0].id != 1987 {
		t.Errorf("created items = %+v", w.host.added)
	}
	if c := w.p.items[0].Contents(); len(c) != 1 || c[0].ID != 2400 {
		t.Errorf("backpack = %d items", len(c))
	}
}

func TestPushThingCreatureTypes(t *testing.T) {
	w := newTestWorld(t)
	npc := w.host.add(&fakeUnit{id: 0x80000001, name: "Npc", conds: map[[2]uint32]bool{}})
	mon := w.host.add(&fakeUnit{id: 0x40000001, name: "Rat", monster: true, conds: map[[2]uint32]bool{}})
	L := w.m.CreatureEvents.Interface().State()
	for _, c := range []struct {
		u        *fakeUnit
		typ, aid float64
	}{{w.p, 1, float64(w.p.guid)}, {mon, 2, 0}, {npc, 3, 0}} {
		tbl := pushThing(L, creatureThing(c.u), nil, 0)
		got := func(k string) float64 { return float64(L.GetField(tbl, k).(lua.LNumber)) }
		if got("uid") != float64(int32(c.u.id)) || got("itemid") != 1 || got("type") != c.typ || got("actionid") != c.aid {
			t.Errorf("%s: uid=%v itemid=%v type=%v actionid=%v", c.u.name, got("uid"), got("itemid"), got("type"), got("actionid"))
		}
	}
}

func TestThingPositionStackposAndOwner(t *testing.T) {
	w := newTestWorld(t)
	w.run(t, `
		_bag = doPlayerAddItem(0x10000001, 1987, 1)
		_apple = doAddContainerItem(_bag, 2674)
		_pb = getThingPosition(_bag)
		_pa = getThingPosition(_apple)
		_bx, _bsp = _pb.x, _pb.stackpos
		_ax, _asp = _pa.x, _pa.stackpos
	`)
	in := w.m.CreatureEvents.Interface()
	if in.GlobalDouble("_bx", 0) != 100 || in.GlobalDouble("_bsp", -1) != 1 {
		t.Errorf("backpack on the tile: x=%v stackpos=%v", in.GlobalDouble("_bx", 0), in.GlobalDouble("_bsp", -1))
	}
	if in.GlobalDouble("_ax", 0) != 100 || in.GlobalDouble("_asp", 0) != -1 {
		t.Errorf("item in a container: x=%v stackpos=%v (want 100 and -1)", in.GlobalDouble("_ax", 0), in.GlobalDouble("_asp", 0))
	}

	w.mustCast(t, `
		local uid = doCreateItemEx(2674)
		local p = getThingPosition(uid)
		assert(p.x == 65535 and p.y == 65535 and p.z == 65535 and p.stackpos == 0,
			string.format("item virtual: x=%d y=%d z=%d stackpos=%d", p.x, p.y, p.z, p.stackpos))
	`)
}

func TestConvThingUIDIsInt32(t *testing.T) {
	w := newTestWorld(t)
	w.host.add(&fakeUnit{id: 0x80000001, name: "Npc", pos: moveFrom})
	w.p.guid = 0x80000005
	w.mustCast(t, `
		local npc = getThing(0x80000001)
		assert(npc.uid == -2147483647 and npc.itemid == 1 and npc.type == 3 and npc.actionid == 0)
		assert(getCreatureName(npc.uid) == "Npc")                    -- popNumber(-2147483647) recovers the original ID
		local me = getThing(cid)
		assert(me.uid == cid and me.type == 1 and me.actionid == -2147483643)   -- GUID 0x80000005 as int32_t
		assert(getThing(0x10000001).uid == 268435457)
	`)
}

func TestConvPositionStackpos(t *testing.T) {
	w := newTestWorld(t)
	L := w.m.Spells.Interface().State()
	for _, tc := range []struct {
		name  string
		pos   position.Position
		stack int64
		want  float64
	}{
		{name: "zero stack position", pos: testPos},
		{name: "last cached stack position", pos: testPos, stack: 255, want: 255},
		{name: "missing stack position", pos: testPos, stack: int64(noStackPos), want: -1},
		{name: "negative stack position", pos: testPos, stack: -1, want: -1},
		{name: "stack position narrows to signed int32", pos: testPos, stack: 2147483648, want: -2147483648},
		{name: "coordinates at cache ceiling", pos: position.New(255, 255, 255), stack: 256, want: 256},
		{name: "coordinates above cache ceiling", pos: position.New(256, 256, 256), stack: -2, want: -2},
	} {
		t.Run(tc.name, func(t *testing.T) {
			table := pushPosition(L, tc.pos, tc.stack).(*lua.LTable)
			if got := float64(table.RawGetString("stackpos").(lua.LNumber)); got != tc.want {
				t.Errorf("pushPosition(stackpos %d) = %v, want %v", tc.stack, got, tc.want)
			}
			for _, field := range []luaTableField{
				{"x", lua.LNumber(tc.pos.X)},
				{"y", lua.LNumber(tc.pos.Y)},
				{"z", lua.LNumber(tc.pos.Z)},
			} {
				if got := table.RawGetString(string(field.key)); got != field.value {
					t.Errorf("pushPosition field %s = %v, want %v", field.key, got, field.value)
				}
			}
		})
	}
	if got := streamPosition("p", testPos, -1); !strings.Contains(got, "stackpos = 4294967295\n") {
		t.Errorf("streamPosition(-1) = %q", got)
	}
	if got := streamPosition("p", testPos, 255); !strings.Contains(got, "stackpos = 255\n") {
		t.Errorf("streamPosition(255) = %q", got)
	}
}
