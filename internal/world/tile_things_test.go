// SPDX-License-Identifier: GPL-3.0-or-later

package world

import (
	"fmt"
	"strings"
	"testing"

	"github.com/bitebait/otz/internal/datapack"
	"github.com/bitebait/otz/internal/enums"
	"github.com/bitebait/otz/internal/items"
	"github.com/bitebait/otz/internal/otbm"
	"github.com/bitebait/otz/internal/position"
)

func TestItemStackIsPerViewer(t *testing.T) {
	s, cl := moveScenario(t)
	s.must(func() {
		g, p, b := s.g, s.pl("Alice"), s.pl("Bob")
		group := *b.group
		group.GhostAccess = p.GhostAccess() + 1
		b.group = &group
		b.addCondition(ConditionSpec{Type: conditionGamemaster, Ticks: -1})
		cl["Alice"].verbose = true
		mark := len(cl["Alice"].events())
		g.CreateItemAt(2677, 1, b.Position())
		g.CreateItemAt(2677, 1, b.Position())
		g.removeItemWithActor(&p.Creature, b.tile.TopDownItem(), -1)
		wantEvents(t, "visible stack", only(since(cl["Alice"], mark), "addtile:", "updtile:", "remtile"),
			[]string{"addtile:2677@112,105,7#1", "updtile:2677@112,105,7#1:2", "remtile@112,105,7#1"})
	})
}

func TestTopOrderLookupScansFromLastToFirst(t *testing.T) {
	s, _ := moveScenario(t)
	s.must(func() {
		g, alice := s.g, s.pl("Alice")
		var ids []uint16
		g.Items.ForEach(func(it *items.ItemType) {
			if len(ids) < 2 && it.ID >= 100 && it.AlwaysOnTopOrder == 2 && !it.HasHeight && !it.AllowPickupable && !it.IsGroundTile() {
				ids = append(ids, it.ID)
			}
		})
		if len(ids) < 2 {
			t.Skip("the catalog does not have two items of topOrder 2")
		}
		first, last := ids[0], ids[1]
		at := pos(111, 105, 7)
		a, b := placeItem(t, g, at, first), placeItem(t, g, at, last)
		tile := g.Map.TileAt(at)
		if top := tile.TopItems(); len(top) < 2 || top[len(top)-2] != a || top[len(top)-1] != b {
			t.Fatalf("fixture: the two items are at the top in the order they entered: %v", top)
		}
		name := func(it *Item) string {
			switch it {
			case nil:
				return "nenhum"
			case a:
				return "o primeiro do topo"
			case b:
				return "the last on top"
			}
			return "outro item"
		}
		if got := tile.itemByTopOrder(2); got != b {
			t.Errorf("itemByTopOrder (2) returns the last of the top: %s", name(got))
		}
		for _, tc := range []struct {
			name   string
			action func(*Item) bool
			want   *Item
		}{
			{"both have an action", func(it *Item) bool { return it == a || it == b }, b},
			{"only the last has an action", func(it *Item) bool { return it == b }, b},
			{"only the first has an action", func(it *Item) bool { return it == a }, b},
		} {
			s.scripts.hasAction = tc.action
			got, _ := g.internalGetThing(alice, at, 0, 0, stackposUseItem)
			if got != tc.want {
				t.Errorf("%s: STACKPOS_USEITEM chose %s, expected %s", tc.name, name(got), name(tc.want))
			}
		}
	})
}

func TestUpdateTileWhenMoreThanEightThingsRemain(t *testing.T) {
	s, cl := moveScenario(t)
	s.must(func() {
		g := s.g
		cl["Alice"].verbose = true
		plain := pick(t, g).plain
		count := func(at position.Position, n int) []*Item {
			var out []*Item
			for i := 0; i < n; i++ {
				out = append(out, placeItem(t, g, at, plain))
			}
			return out
		}
		over := pos(113, 106, 7)
		its := count(over, 9)
		am := len(cl["Alice"].events())
		g.internalRemoveItem(its[0], -1)
		wantEvents(t, "9 restantes", only(since(cl["Alice"], am), "remtile", "updtile"),
			[]string{"remtile@113,106,7#9", "updtile@113,106,7"})
		under := pos(113, 107, 7)
		its = count(under, 8)
		am = len(cl["Alice"].events())
		g.internalRemoveItem(its[0], -1)
		wantEvents(t, "8 restantes", only(since(cl["Alice"], am), "remtile", "updtile"), []string{"remtile@113,107,7#8"})
	})
}

func TestTrashHolderKeepsConstructorEffect(t *testing.T) {
	s, clients := moveScenario(t)
	s.must(func() {
		g, client := s.g, clients["Alice"]
		at := pos(111, 105, 7)
		placeHolder := func(id uint16) *Item {
			t.Helper()
			holder := mustItem(t, g, id, 1)
			if !g.addThing(nil, cyl{t: g.Map.TileAt(at)}, indexWhereever, holder) {
				t.Fatalf("%d Dumpster did not enter %v", id, at)
			}
			return holder
		}
		water := placeHolder(493)
		discard := func(want string) {
			t.Helper()
			mark := len(client.events())
			if item, result := g.CreateItemAt(2376, 1, at); result != CreateItemPlaced || item != nil {
				t.Fatalf("%v disposal: item=%v result=%v", at, item, result)
			}
			wantEvents(t, "efeito de descarte", only(since(client, mark), "effect:"), []string{want})
		}
		discard("effect:1@111,105,7")
		if got := g.TransformItem(water, 598, -1); got != water || got.ID != 598 {
			t.Fatalf("the transformation should preserve the instance and change the ID: %v", got)
		}
		discard("effect:1@111,105,7")

		at = pos(111, 106, 7)
		placeHolder(598)
		discard("effect:15@111,106,7")
	})
}

func TestMonsterFieldSelectionOrder(t *testing.T) {
	stock := realCatalog(t)
	var ids []uint16
	stock.ForEach(func(it *items.ItemType) {
		if len(ids) < 4 && it.ID >= 100 && it.IsMagicField() {
			ids = append(ids, it.ID)
		}
	})
	if len(ids) < 4 {
		t.Fatalf("The catalog has only %d fields", len(ids))
	}
	downFire, downEnergy, topFire, topEnergy := ids[0], ids[1], ids[2], ids[3]
	var xml strings.Builder
	for i, kind := range []string{"fire", "energy", "fire", "energy"} {
		fmt.Fprintf(&xml, `<item id="%d"><attribute key="field" value="%s"><attribute key="ticks" value="1000"/>`+
			`<attribute key="count" value="1"/><attribute key="start" value="1"/><attribute key="damage" value="10"/></attribute></item>`, ids[i], kind)
	}
	cat := houseDoorCatalog(t, xml.String())
	for _, id := range []uint16{topFire, topEnergy} {
		cat.Get(int32(id)).AlwaysOnTop, cat.Get(int32(id)).AlwaysOnTopOrder = true, 3
	}
	g := houseDoorGame(t, cat)
	ground := find(t, g, "ground", func(it *items.ItemType) bool { return it.IsGroundTile() && !it.BlockSolid })
	const walking = FLAG_PATHFINDING | FLAG_IGNOREFIELDDAMAGE
	for i, tc := range []struct {
		name    string
		load    []uint16
		want    uint16
		wantFor enums.CombatType
	}{
		{"dois de baixo: fogo e depois energia", []uint16{downFire, downEnergy}, downFire, enums.COMBAT_FIREDAMAGE},
		{"dois de baixo: energia e depois fogo", []uint16{downEnergy, downFire}, downEnergy, enums.COMBAT_ENERGYDAMAGE},
		{"dois de cima: fogo e depois energia", []uint16{topFire, topEnergy}, topEnergy, enums.COMBAT_ENERGYDAMAGE},
		{"dois de cima: energia e depois fogo", []uint16{topEnergy, topFire}, topFire, enums.COMBAT_FIREDAMAGE},
		{"baixo e cima", []uint16{downFire, topEnergy}, topEnergy, enums.COMBAT_ENERGYDAMAGE},
		{"cima e baixo", []uint16{topFire, downEnergy}, topFire, enums.COMBAT_FIREDAMAGE},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p := pos(100+uint16(i), 100, 7)
			specs := []otbm.ItemData{{ID: ground}}
			for _, id := range tc.load {
				specs = append(specs, otbm.ItemData{ID: id})
			}
			if err := g.LoadTile(p, 0, 0, specs); err != nil {
				t.Fatal(err)
			}
			tile := g.Map.TileAt(p)
			if f := tile.FieldItem(); f == nil || f.ID != tc.want {
				t.Errorf("getFieldItem=%v, expected the %d field", f, tc.want)
			}
			other := enums.COMBAT_FIREDAMAGE
			if tc.wantFor == enums.COMBAT_FIREDAMAGE {
				other = enums.COMBAT_ENERGYDAMAGE
			}
			immuneTo := func(combat enums.CombatType) *Creature {
				return g.newMonster(&datapack.MonsterType{Health: 20, HealthMax: 20, DamageImmunities: int32(combat)})
			}
			if rv := tile.queryAddCreature(immuneTo(tc.wantFor), walking); rv != enums.RET_NOERROR {
				t.Errorf("immune to field damage chosen: queryAdd=%d, expected %d", rv, enums.RET_NOERROR)
			}
			if rv := tile.queryAddCreature(immuneTo(other), walking); rv != enums.RET_NOTPOSSIBLE {
				t.Errorf("immune only to the other stacked field: queryAdd=%d, expected %d", rv, enums.RET_NOTPOSSIBLE)
			}
		})
	}
	t.Run("no field", func(t *testing.T) {
		p := pos(120, 100, 7)
		if err := g.LoadTile(p, 0, 0, []otbm.ItemData{{ID: ground}}); err != nil {
			t.Fatal(err)
		}
		tile := g.Map.TileAt(p)
		if tile.FieldItem() != nil || tile.queryAddCreature(g.newMonster(&datapack.MonsterType{Health: 20, HealthMax: 20}), walking) != enums.RET_NOERROR {
			t.Error("fieldless tile: null getFieldItem and free passage")
		}
	})
}

func TestTrashEffectFollowsHolder(t *testing.T) {
	catalog := houseDoorCatalog(t, `<item id="2376"><attribute key="type" value="trashholder"/><attribute key="effect" value="bluebubble"/><attribute key="moveable" value="1"/></item>`)
	s, clients := moveScenario(t)
	s.must(func() {
		g, client := s.g, clients["Alice"]
		g.Items = catalog
		start, end := pos(111, 105, 7), pos(111, 106, 7)
		holder := placeItem(t, g, start, 2376)
		item := mustItem(t, g, 2195, 1)
		moveResult := enums.RET_NOTPOSSIBLE
		s.scripts.onItemMove = func(_ *Creature, it *Item, tile *Tile, add bool) uint32 {
			if !add && it == item && tile.pos == start {
				moveResult = g.TeleportThing(nil, holder, end, false, false)
			}
			return 1
		}

		mark := len(client.events())
		var remainder uint32
		var stack *Item
		if rv := g.internalAddItem(cyl{t: g.Map.TileAt(start)}, item, indexWhereever, 0, &remainder, &stack); rv != enums.RET_NOERROR {
			t.Fatalf("addition to Trash Tile: %v", rv)
		}
		if moveResult != enums.RET_NOERROR || holder.Position() != end || !item.IsRemoved() {
			t.Fatalf("discard: removed=%t, movement=%v, trashholder at %v, destination %v", item.IsRemoved(), moveResult, holder.Position(), end)
		}
		wantEvents(t, "effect position after the removal callback", only(since(client, mark), "effect:"), []string{"effect:1@111,106,7"})
	})
}

func TestTileCountsAndQuery(t *testing.T) {
	g, _ := newTestGame(t)
	at := pos(100, 100, 7)
	empty := newTile(at, false, nil)
	if empty.House() != nil || empty.IsHouseTile() || empty.ThingCount() != 0 ||
		len(empty.Creatures())+len(empty.Items())+len(empty.TopItems())+len(empty.DownItems()) != 0 {
		t.Fatal("empty tile must have zero counts and missing house")
	}
	house := g.Houses.Get(7, true)
	tile := newTile(at, false, house)
	if tile.House() != house || !tile.IsHouseTile() || !tile.IsDynamic() {
		t.Fatal("a house tile must keep the house and both flags")
	}
	ground := mustItem(t, g, pick(t, g).ground, 0)
	topID := find(t, g, "item de cima", func(it *items.ItemType) bool {
		return it.AlwaysOnTop && !it.IsGroundTile() && it.Group == items.GroupNone && it.Type == items.TypeNone
	})
	top := mustItem(t, g, topID, 0)
	stack, sword := mustItem(t, g, 2148, 8), mustItem(t, g, 2376, 0)
	for _, it := range []*Item{ground, top, stack, sword} {
		tile.InternalAddItem(it)
	}
	first, second := &Creature{}, &Creature{}
	tile.addCreature(first)
	tile.addCreature(second)
	if len(tile.Creatures()) != 2 || len(tile.Items()) != 3 ||
		len(tile.TopItems()) != 1 || len(tile.DownItems()) != 2 || tile.ThingCount() != 6 {
		t.Fatalf("creatures=%d items=%d top=%d down=%d things=%d",
			len(tile.Creatures()), len(tile.Items()), len(tile.TopItems()), len(tile.DownItems()), tile.ThingCount())
	}
	for i, want := range []struct {
		it *Item
		c  *Creature
	}{{ground, nil}, {top, nil}, {nil, second}, {nil, first}, {sword, nil}, {stack, nil}, {nil, nil}} {
		if it, c := tile.GetThing(uint32(i)); it != want.it || c != want.c {
			t.Errorf("%d index out of order floor, top, creatures, bass", i)
		}
	}

	for _, flags := range []uint32{0, FLAG_NOLIMIT} {
		for _, tc := range []struct{ count, want uint32 }{{0, 1}, {1, 1}, {101, 101}, {^uint32(0), ^uint32(0)}} {
			got, ret := g.queryMaxCount(cyl{t: tile}, indexWhereever, stack, tc.count, flags)
			if got != tc.want || ret != enums.RET_NOERROR {
				t.Errorf("%d quantity, %d flags: (%d, %v), expected (%d, RET_NOERROR)", tc.count, flags, got, ret, tc.want)
			}
		}
	}
}
