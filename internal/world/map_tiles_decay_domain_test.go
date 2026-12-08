// SPDX-License-Identifier: GPL-3.0-or-later

package world

import (
	"errors"
	"fmt"
	"math"
	"slices"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/bitebait/otz/internal/enums"
	"github.com/bitebait/otz/internal/items"
	"github.com/bitebait/otz/internal/otbm"
	"github.com/bitebait/otz/internal/position"
)

func TestItemDecayLifecycle(t *testing.T) {
	for _, tc := range []struct {
		name  string
		check func(t *testing.T, e *stateEnv)
	}{
		{"continues after placement", func(t *testing.T, e *stateEnv) {
			g := e.s.g
			torch := mustItem(t, g, 2051, 1)
			torch.SetVirtualParent()
			if torch.IsRemoved() || torch.HasParent() {
				t.Error("the virtual torch must be alive and out of the world")
				return
			}
			g.StartDecay(torch)
			g.cleanup()
			g.addEvent(time.Second, g.checkDecay)
			e.vs.advance(17_000)
			if torch.Decaying() != DECAYING_TRUE || torch.Duration() != 164_000 {
				t.Errorf("decay before placement: status=%d duration=%d ms", torch.Decaying(), torch.Duration())
				return
			}
			cell := pos(111, 105, 7)
			if rv, placed := g.TileAddItem(cell, torch); rv != enums.RET_NOERROR || !placed {
				t.Errorf("torch placement: %v, %v", rv, placed)
				return
			}
			e.vs.advance(162_999)
			if torch.ID != 2051 {
				t.Errorf("torch changed before 180 s: %d", torch.ID)
			}
			e.vs.advance(1)
			if torch.ID != 2053 || torch.Tile() != g.Map.TileAt(cell) {
				t.Errorf("torch at 180 s: id=%d position=%v", torch.ID, torch.Position())
			}
		}},
		{"expires without placement", func(t *testing.T, e *stateEnv) {
			g := e.s.g
			torch := mustItem(t, g, 2051, 1) // decayTo=2053
			field := mustItem(t, g, 1497, 1) // decayTo=0
			for _, item := range []*Item{torch, field} {
				item.SetVirtualParent()
				item.SetDuration(1_000)
				g.StartDecay(item)
			}
			g.cleanup()
			g.addEvent(time.Second, g.checkDecay)
			e.vs.advance(2_000)
			if torch.ID != 2051 || field.ID != 1497 {
				t.Errorf("maturity changed the type of virtual items: %d and %d", torch.ID, field.ID)
			}
			for _, item := range []*Item{torch, field} {
				if item.HasParent() || item.IsRemoved() || item.Duration() != 0 {
					t.Errorf("virtual item %d after win: parent=%v removed=%v duration=%d ms", item.ID, item.HasParent(), item.IsRemoved(), item.Duration())
				}
				if item.Decaying() != DECAYING_FALSE || item.ext.decayRefs != 0 {
					t.Errorf("virtual item %d after win: decay=%d references=%d", item.ID, item.Decaying(), item.ext.decayRefs)
				}
			}
			if e.logHas("decay: could not remove item") {
				t.Error("the maturity of a virtual item tried to remove it from the world")
			}
			cell := pos(111, 105, 7)
			if rv, placed := g.TileAddItem(cell, torch); rv != enums.RET_NOERROR || !placed {
				t.Errorf("torch placement expired: %v, %v", rv, placed)
				return
			}
			g.StartDecay(torch)
			if torch.ID != 2053 || torch.Tile() != g.Map.TileAt(cell) {
				t.Errorf("decay restart after placement: id=%d position=%v", torch.ID, torch.Position())
			}
		}},
		{"removed item does not enter decay", func(t *testing.T, e *stateEnv) {
			g := e.s.g
			torch := mustItem(t, g, 2051, 1)
			torch.SetVirtualParent()
			if rv, placed := g.TileAddItem(pos(111, 105, 7), torch); rv != enums.RET_NOERROR || !placed {
				t.Errorf("torch placement: %v, %v", rv, placed)
				return
			}
			if rv := g.RemoveItem(torch, -1); rv != enums.RET_NOERROR {
				t.Errorf("torch removal: %v", rv)
				return
			}
			g.StartDecay(torch)
			if !torch.IsRemoved() || torch.Decaying() != DECAYING_FALSE || len(g.toDecayItems) != 0 {
				t.Errorf("item removed: removed=%v status=%d queue=%d", torch.IsRemoved(), torch.Decaying(), len(g.toDecayItems))
			}
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			e := stateScenario(t, "", time.Unix(0, 0))
			e.s.must(func() { tc.check(t, e) })
		})
	}
}

func TestDecayBucketWithSignedDuration(t *testing.T) {
	for _, tc := range []struct {
		duration int32
		bucket   int
	}{
		{-1, 1},
		{-5_000, 12},
		{math.MinInt32, 6},
	} {
		t.Run(fmt.Sprint(tc.duration), func(t *testing.T) {
			g, _ := newTestGame(t)
			at := pos(100, 100, 7)
			tile := newTile(at, true, nil)
			g.SetTile(at.X, at.Y, at.Z, tile)
			torch := mustItem(t, g, 2051, 1)
			tile.InternalAddItem(torch)
			torch.SetDuration(1_000)
			g.StartDecay(torch)
			torch.SetDuration(tc.duration)
			g.cleanup()
			if !slices.Contains(g.decayItems[tc.bucket], torch) {
				t.Fatalf("missing torch in bucket %d", tc.bucket)
			}
			for range tc.bucket - 1 {
				g.checkDecay()
			}
			if torch.ID != 2051 {
				t.Fatalf("torch changed before bucket %d: id=%d", tc.bucket, torch.ID)
			}
			g.checkDecay()
			if torch.ID != 2053 || torch.Duration() != 120_000 || torch.ext.decayRefs != 1 {
				t.Errorf("decay in bucket %d: id=%d duration=%d ms references=%d", tc.bucket, torch.ID, torch.Duration(), torch.ext.decayRefs)
			}
		})
	}
}

// fireFieldCombat mirrors the fire field Lua spell without a damage formula.
// See spells.xml:7.
func fireFieldCombat() *Combat {
	p := NewCombatParams()
	p.Type = enums.COMBAT_FIREDAMAGE
	p.Impact = uint8(enums.MAGIC_EFFECT_HITBY_FIRE)
	p.Distance = uint8(enums.SHOOT_EFFECT_FIRE)
	p.CreateItem = itemFireField
	return &Combat{Params: p}
}

// stepHook registers the native field-entry hook normally installed by Lua.
func stepHook(s *scenario) {
	g := s.g
	// Adding a field triggers the field-entry hook for every creature on the tile.
	s.scripts.onItemMove = func(actor *Creature, it *Item, tile *Tile, add bool) uint32 {
		if add && it.IsMagicField() {
			for _, c := range append([]*Creature(nil), tile.Creatures()...) {
				g.StepInField(c.id, it, true)
			}
		}
		return 1
	}
	s.scripts.onMove = func(actor, c *Creature, from, to *Tile, stepping bool) uint32 {
		if stepping && to != nil && c != nil {
			if f := to.FieldItem(); f != nil {
				g.StepInField(c.id, f, c.player != nil)
			}
		}
		return 1
	}
}

func lastOf(ev []string) string {
	if len(ev) == 0 {
		return ""
	}
	return ev[len(ev)-1]
}

func (c *Creature) findCondition(kind uint32) *activeCondition {
	for _, a := range c.conditions {
		if a.Type == kind {
			return a
		}
	}
	return nil
}

// poisonArrowCombat mirrors the Lua poison arrow spell.
func poisonArrowCombat() *Combat {
	p := NewCombatParams()
	p.Type = enums.COMBAT_EARTHDAMAGE
	p.BlockedByArmor = true
	p.Distance = uint8(enums.SHOOT_EFFECT_POISONARROW)
	damages := make([]items.DamageInterval, 10)
	for i := range damages {
		damages[i] = items.DamageInterval{Interval: 2000, Value: -1}
	}
	p.Conditions = []ConditionSpec{{Type: conditionPoison, ID: enums.CONDITIONID_COMBAT, Delayed: true, Ticks: 20000,
		Damage: &DamageSpec{List: damages}}}
	return &Combat{Params: p, Formula: CombatFormula{Type: FORMULA_SKILL, MinA: 1, MaxA: 1}}
}

type fakeValueCB struct {
	formula uint8
	args    [][]float64
	r1, r2  float64
	ok      bool
}

func (f *fakeValueCB) Formula() uint8 { return f.formula }
func (f *fakeValueCB) Call(_ *Player, a []float64) (float64, float64, bool) {
	f.args = append(f.args, append([]float64(nil), a...))
	return f.r1, f.r2, f.ok
}

type recCB struct{ log *[]string }

func (r recCB) OnTile(c *Creature, p position.Position) {
	*r.log = append(*r.log, fmt.Sprintf("tile:%d,%d", p.X, p.Y))
}
func (r recCB) OnTarget(c, t *Creature) { *r.log = append(*r.log, "alvo:"+t.name) }

type tileCallbackFunc func(*Creature, position.Position)

func (f tileCallbackFunc) OnTile(caster *Creature, pos position.Position) { f(caster, pos) }

func TestLoadTileGroundAndStaticVsDynamic(t *testing.T) {
	g, lb := newTestGame(t)
	id := pick(t, g)
	solid := find(t, g, "blocks", func(it *items.ItemType) bool {
		return it.BlockSolid && it.Group == items.GroupNone && it.Type == items.TypeNone && !it.AlwaysOnTop
	})
	wall := g.Items.Get(int32(solid))
	_ = wall

	if err := g.LoadTile(pos(100, 100, 7), 0, 0, []otbm.ItemData{{ID: id.ground}, {ID: id.plain}}); err != nil {
		t.Fatal(err)
	}
	tl := g.Map.TileAt(pos(100, 100, 7))
	if tl == nil || !tl.IsDynamic() || tl.Ground() == nil || tl.Ground().ID != id.ground || len(tl.Items()) != 1 {
		t.Fatalf("tile = %+v", tl)
	}
	if !tl.Ground().IsLoadedFromMap() || !tl.Items()[0].IsLoadedFromMap() {
		t.Error("the loaded items from the map are marked")
	}

	if err := g.LoadTile(pos(101, 100, 7), 0, 0, []otbm.ItemData{{ID: id.ground}, {ID: solid}}); err != nil {
		t.Fatal(err)
	}
	if tl := g.Map.TileAt(pos(101, 100, 7)); tl == nil || tl.IsDynamic() {
		t.Errorf("with blocking item the tile is static: %+v", tl)
	}
	if err := g.LoadTile(pos(102, 100, 7), 0, 0, []otbm.ItemData{{ID: id.ground}, {ID: id.plain}, {ID: id.plain}}); err != nil {
		t.Fatal(err)
	}
	if tl := g.Map.TileAt(pos(102, 100, 7)); tl == nil || len(tl.Items()) != 2 || tl.Ground() == nil {
		t.Error("two items after ground")
	}
	if err := g.LoadTile(pos(103, 100, 7), 0, 0, []otbm.ItemData{{ID: id.ground}}); err != nil {
		t.Fatal(err)
	}
	if tl := g.Map.TileAt(pos(103, 100, 7)); tl == nil || !tl.IsDynamic() || tl.Ground() == nil || len(tl.Items()) != 0 {
		t.Error("tile with only ground")
	}
	blockGround := find(t, g, "blocking ground", func(it *items.ItemType) bool { return it.IsGroundTile() && it.BlockSolid })
	g.LoadTile(pos(104, 100, 7), 0, 0, []otbm.ItemData{{ID: blockGround}})
	if tl := g.Map.TileAt(pos(104, 100, 7)); tl == nil || tl.IsDynamic() {
		t.Error("blocking ground gives static tile")
	}
	g.LoadTile(pos(105, 100, 7), 0, 0, nil)
	if tl := g.Map.TileAt(pos(105, 100, 7)); tl == nil || tl.IsDynamic() || tl.Ground() != nil || len(tl.Items()) != 0 {
		t.Error("empty tile")
	}
	g.LoadTile(pos(106, 100, 7), 0, 0, []otbm.ItemData{{ID: id.ground}, {ID: id.plain}, {ID: blockGround}})
	if tl := g.Map.TileAt(pos(106, 100, 7)); tl == nil || tl.Ground() == nil || tl.Ground().ID != id.ground || len(tl.Items()) != 1 {
		t.Error("the second ground after an item is ignored")
	}
	g.LoadTile(pos(107, 100, 7), 0, 0, []otbm.ItemData{{ID: id.plain}, {ID: id.ground}})
	if tl := g.Map.TileAt(pos(107, 100, 7)); tl == nil || tl.IsDynamic() || tl.Ground() == nil || len(tl.Items()) != 1 {
		t.Error("item before the ground: static tile with the ground in the ground slot")
	}
	if len(lb.lines()) != 0 {
		t.Errorf("unexpected log: %q", lb.lines())
	}
}

func TestLoadTileFlagMask(t *testing.T) {
	g, _ := newTestGame(t)
	id := pick(t, g)
	cases := []struct {
		name string
		in   uint32
		want TileFlags
	}{
		{"pz", uint32(TILESTATE_PROTECTIONZONE), TILESTATE_PROTECTIONZONE},
		{"optional", uint32(TILESTATE_OPTIONALZONE), TILESTATE_OPTIONALZONE},
		{"hardcore", uint32(TILESTATE_HARDCOREZONE), TILESTATE_HARDCOREZONE},
		{"nologout + pz", uint32(TILESTATE_NOLOGOUT | TILESTATE_PROTECTIONZONE), TILESTATE_NOLOGOUT | TILESTATE_PROTECTIONZONE},
		{"refresh", uint32(TILESTATE_REFRESH), TILESTATE_REFRESH},
		{"lixo", uint32(TILESTATE_HOUSE | TILESTATE_TELEPORT | TILESTATE_BLOCKSOLID | TILESTATE_TRASHED | TILESTATE_FLOORCHANGE), 0},
	}
	for i, c := range cases {
		p := pos(uint16(200+i), 1, 7)
		if err := g.LoadTile(p, c.in, 0, []otbm.ItemData{{ID: id.ground}}); err != nil {
			t.Fatal(err)
		}
		if got := g.Map.TileAt(p).Flags() &^ TILESTATE_DYNAMIC_TILE; got != c.want {
			t.Errorf("%s: flags = %b, expected %b", c.name, got, c.want)
		}
	}
}

func TestLoadTileErrors(t *testing.T) {
	g, _ := newTestGame(t)
	id := pick(t, g)
	var ie *otbm.ItemError
	err := g.LoadTile(pos(10, 20, 7), 0, 0, []otbm.ItemData{{ID: id.ground}, {ID: 60000}})
	if err == nil || err.Error() != "Failed to create item." || errors.As(err, &ie) {
		t.Errorf("err = %v", err)
	}
	if g.Map.TileAt(pos(10, 20, 7)) != nil {
		t.Error("with error the tile is not saved")
	}
	dep := find(t, g, "deprecated", func(it *items.ItemType) bool { return it.Group == items.GroupDeprecated })
	if err := g.LoadTile(pos(10, 24, 7), 0, 0, []otbm.ItemData{{ID: dep}}); err == nil || err.Error() != "Failed to create item." {
		t.Errorf("err = %v", err)
	}
	err = g.LoadTile(pos(10, 21, 7), 0, 0, []otbm.ItemData{{ID: id.plain, Props: []byte{uint8(ATTR_NAME), 9, 0, 'x'}}})
	if !errors.As(err, &ie) || ie.ID != id.plain {
		t.Errorf("err = %v", err)
	}
	for _, child := range []otbm.ItemData{{ID: 60000}, {ID: id.plain, Props: []byte{uint8(ATTR_ATTACK), 1}}} {
		err = g.LoadTile(pos(10, 22, 7), 0, 0, []otbm.ItemData{{ID: id.container, Children: []otbm.ItemData{child}}})
		if !errors.As(err, &ie) || ie.ID != id.container {
			t.Errorf("err = %v, expected *ItemError for container %d", err, id.container)
		}
	}
	if err := g.LoadTile(pos(10, 25, 7), 0, 77, []otbm.ItemData{{ID: 60000}}); err == nil || g.Houses.Get(77, false) != nil {
		t.Error("house 77 should not exist after the error")
	}
}

func TestLoadTileContainerChildren(t *testing.T) {
	g, _ := newTestGame(t)
	id := pick(t, g)
	spec := otbm.ItemData{ID: id.container, Children: []otbm.ItemData{
		{ID: id.stack, Props: []byte{uint8(ATTR_COUNT), 20}},
		{ID: id.container, Children: []otbm.ItemData{{ID: id.plain, Props: (&blob{}).u8(uint8(ATTR_ACTION_ID)).u16(77).bytes()}}},
	}}
	if err := g.LoadTile(pos(50, 50, 7), 0, 0, []otbm.ItemData{{ID: id.ground}, spec}); err != nil {
		t.Fatal(err)
	}
	box := g.Map.TileAt(pos(50, 50, 7)).Items()[0]
	if len(box.Contents()) != 2 {
		t.Fatalf("content = %d", len(box.Contents()))
	}
	coins, inner := box.Contents()[0], box.Contents()[1]
	if coins.ItemCount() != 20 || inner.Contents()[0].ActionID() != 77 {
		t.Error("attributes of children")
	}
	want := float64(box.Type().Weight) + coins.Weight() + float64(inner.Type().Weight) + inner.Contents()[0].Weight()
	if got := box.Weight(); got < want-1e-6 || got > want+1e-6 {
		t.Errorf("weight = %v, expected %v", got, want)
	}
	if coins.IsRemoved() {
		t.Error("container child in a tile is not removed")
	}
}

func TestLoadTileHouseTiles(t *testing.T) {
	g, lb := newTestGame(t)
	id := pick(t, g)
	immovable := find(t, g, "immobile", func(it *items.ItemType) bool {
		return !it.Moveable && it.Group == items.GroupNone && it.Type == items.TypeNone && !it.IsGroundTile()
	})
	if err := g.LoadTile(pos(300, 300, 7), uint32(TILESTATE_REFRESH), 1500, []otbm.ItemData{
		{ID: immovable}, {ID: id.ground},
	}); err != nil {
		t.Fatal(err)
	}
	h := g.Houses.Get(1500, false)
	if h == nil || len(h.Tiles()) != 1 {
		t.Fatal("house 1500 should exist with one tile")
	}
	tl := g.Map.TileAt(pos(300, 300, 7))
	if tl != h.Tiles()[0] || tl.House() != h {
		t.Error("the tile belongs to the house")
	}
	for _, f := range []TileFlags{TILESTATE_HOUSE, TILESTATE_PROTECTIONZONE, TILESTATE_DYNAMIC_TILE, TILESTATE_REFRESH} {
		if !tl.HasFlag(f) {
			t.Errorf("%b flag missing in %b", f, tl.Flags())
		}
	}
	if tl.Ground() == nil || tl.Ground().ID != id.ground || len(tl.Items()) != 1 || tl.Items()[0].ID != immovable {
		t.Errorf("house Tile items: ground %v, list %v", tl.Ground(), tl.Items())
	}
	if !tl.Ground().IsLoadedFromMap() || !tl.Items()[0].IsLoadedFromMap() {
		t.Error("loadedFromMap on Home items")
	}
	if len(lb.lines()) != 0 {
		t.Errorf("unexpected log: %q", lb.lines())
	}
	g.LoadTile(pos(301, 300, 7), 0, 1500, []otbm.ItemData{{ID: id.ground}})
	if len(h.Tiles()) != 2 || g.Houses.Len() != 1 {
		t.Error("the house accumulates tiles")
	}
}

func TestLoadTileDecayAndLoadedFromMap(t *testing.T) {
	g, _ := newTestGame(t)
	sc := &fakeScripts{}
	g.Scripts = sc
	id := pick(t, g)
	props := (&blob{}).u8(uint8(ATTR_UNIQUE_ID)).u16(4000).bytes()
	err := g.LoadTile(pos(60, 60, 7), 0, 0, []otbm.ItemData{
		{ID: id.ground},
		{ID: id.decays},
		{ID: id.decays, Props: props},
	})
	if err != nil {
		t.Fatal(err)
	}
	tl := g.Map.TileAt(pos(60, 60, 7))
	var decaying, pinned *Item
	for _, it := range tl.Items() {
		if it.UniqueID() == 4000 {
			pinned = it
		} else {
			decaying = it
		}
	}
	if decaying == nil || pinned == nil {
		t.Fatal("items not found")
	}
	if decaying.Decaying() != DECAYING_TRUE || pinned.Decaying() != DECAYING_TRUE || len(g.ToDecayItems()) != 2 {
		t.Errorf("decaying=%d/%d, list=%d", decaying.Decaying(), pinned.Decaying(), len(g.ToDecayItems()))
	}
	if !decaying.CanDecay() || pinned.CanDecay() {
		t.Error("after loading, the item with uid can no longer decay (canDecay)")
	}
	if !decaying.IsLoadedFromMap() || !pinned.IsLoadedFromMap() {
		t.Error("loadedFromMap")
	}
	if len(sc.added) != 1 || sc.added[0] != pinned {
		t.Errorf("AddUniqueThing = %d calls", len(sc.added))
	}
	decayGround := find(t, g, "ground that decays", func(it *items.ItemType) bool { return it.IsGroundTile() && it.DecayTime > 0 && it.DecayTo >= 0 })
	g.LoadTile(pos(61, 60, 7), 0, 0, []otbm.ItemData{{ID: decayGround}})
	gr := g.Map.TileAt(pos(61, 60, 7)).Ground()
	if gr.Decaying() != DECAYING_TRUE || !gr.IsLoadedFromMap() {
		t.Error("ground that decays")
	}
}

func TestLoadTileStartsNestedDecay(t *testing.T) {
	g, _ := newTestGame(t)
	id := pick(t, g)
	at := pos(60, 60, 7)
	specs := []otbm.ItemData{{ID: id.ground}, {ID: id.container, Children: []otbm.ItemData{
		{ID: id.decays},
		{ID: id.container, Children: []otbm.ItemData{{ID: id.decays}, {ID: id.plain}}},
	}}}
	if err := g.LoadTile(at, 0, 0, specs); err != nil {
		t.Fatal(err)
	}
	items := g.Map.TileAt(at).Items()[0].Contents()
	want := []*Item{items[0], items[1].Contents()[0]}
	if got := g.ToDecayItems(); !slices.Equal(got, want) {
		t.Fatalf("decay = %v, want %v", got, want)
	}
	for _, item := range want {
		if item.Decaying() != DECAYING_TRUE || item.IsLoadedFromMap() {
			t.Errorf("child status: Decay=%v, loaded=%v", item.Decaying(), item.IsLoadedFromMap())
		}
	}
}

func TestLoadTileZeroCountBecomesOne(t *testing.T) {
	g, _ := newTestGame(t)
	id := pick(t, g)
	if err := g.LoadTile(pos(70, 70, 7), 0, 0, []otbm.ItemData{{ID: id.ground},
		{ID: id.stack, Props: []byte{uint8(ATTR_COUNT), 0}}}); err != nil {
		t.Fatal(err)
	}
	if n := g.Map.TileAt(pos(70, 70, 7)).Items()[0].ItemCount(); n != 1 {
		t.Errorf("count = %d", n)
	}
}

func TestLoadTileInvalidZ(t *testing.T) {
	g, lb := newTestGame(t)
	id := pick(t, g)
	if err := g.LoadTile(pos(1, 1, 16), 0, 0, []otbm.ItemData{{ID: id.ground}}); err != nil {
		t.Fatal(err)
	}
	if g.Map.TileCount() != 0 {
		t.Error("invalid z does not save the tile")
	}
	if l := lb.lines(); len(l) != 1 || !strings.Contains(l[0], "Attempt to set tile on invalid Z coordinate - 16!") {
		t.Errorf("log = %q", l)
	}
}

// See items.xml:2318-2346,1992-2220.

func ringScenario(t *testing.T) (*scenario, map[string]*recClient) {
	s, cl := moveScenario(t)
	for _, id := range []uint16{2214, 2216, 2165, 2202} {
		s.scripts.equipItems[id] = true
	}
	return s, cl
}

func (c *Creature) removeConditions2(kind uint32, id enums.ConditionId) {
	for i := len(c.conditions) - 1; i >= 0; i-- {
		if a := c.conditions[i]; a.Type == kind && a.ID == id {
			c.endCondition(i)
		}
	}
}

func hangScenario(t *testing.T) (*scenario, map[string]*recClient, int) {
	s, cl := moveScenario(t)
	return s, cl, 0
}

func (g *Game) teleportForTest(p *Player, to position.Position) {
	g.internalTeleport(&p.Creature, nil, to, true, FLAG_NOLIMIT, true)
}

func TestStateCleanMapWholeList(t *testing.T) {
	cfg := "storeTrash = false\ncleanProtectedZones = true\n"
	e := stateScenario(t, cfg, time.Date(2026, 11, 23, 6, 0, 0, 0, time.UTC))
	s := e.s
	s.must(func() {
		g := s.g
		a, pz, house := pos(100, 100, 7), pos(101, 100, 7), pos(102, 100, 7)
		g.Map.TileAt(pz).SetFlag(TILESTATE_PROTECTIONZONE)
		g.Map.TileAt(house).SetFlag(TILESTATE_HOUSE)
		first := swordAt(t, g, a)
		fromMap := swordAt(t, g, a)
		fromMap.SetLoadedFromMap(true)
		prot := swordAt(t, g, a)
		prot.attrs.SetBool("scriptprotected", true)
		last := swordAt(t, g, a)
		inPZ, inHouse := swordAt(t, g, pz), swordAt(t, g, house)
		e.order = nil
		n := g.CleanMap()
		if n != 3 {
			t.Errorf("CleanMap = %d, expected 3 (two from tile A and one from the protection zone)", n)
		}
		if !first.IsRemoved() || !last.IsRemoved() || fromMap.IsRemoved() || prot.IsRemoved() {
			t.Error("tile A should lose only the furniture that did not come from the map and are not scriptprotected")
		}
		if !inPZ.IsRemoved() || inHouse.IsRemoved() {
			t.Error("cleanProtectedZones skips house tiles and cleans the protection zone")
		}
		e.wantOrder(t, "states", "state:4", "state:3")
		if !e.logHas("> CLEAN: Removed 3 items from 2 tiles in 0 seconds.") {
			t.Errorf("log: %q", e.logs.lines())
		}
		g.Config = testConfig(t, combatCfg+"storeTrash = false\ncleanProtectedZones = false\n")
		pz2, house2 := swordAt(t, g, pz), swordAt(t, g, house)
		_ = inHouse
		if n := g.CleanMap(); n != 2 || pz2.IsRemoved() || !house2.IsRemoved() || !inHouse.IsRemoved() {
			t.Errorf("without cleanProtectedZones: n=%d, pz2 removed=%v, house removed=%v", n, pz2.IsRemoved(), house2.IsRemoved())
		}
	})
}

func TestStateCleanMapStoreTrash(t *testing.T) {
	e := stateScenario(t, "storeTrash = true\ncleanProtectedZones = false\n", time.Date(2026, 11, 23, 6, 0, 0, 0, time.UTC))
	s := e.s
	s.must(func() {
		g := s.g
		a, b, c := pos(100, 100, 7), pos(101, 100, 7), pos(103, 100, 7)
		ia, ib, ic := swordAt(t, g, a), swordAt(t, g, b), swordAt(t, g, c)
		g.Map.TileAt(b).SetFlag(TILESTATE_PROTECTIONZONE)
		for _, p := range []position.Position{a, b} {
			g.Map.TileAt(p).SetFlag(TILESTATE_TRASHED)
		}
		g.trashTiles = []position.Position{a, b, pos(150, 150, 7)}
		if n := g.CleanMap(); n != 1 {
			t.Errorf("CleanMap = %d expected 1", n)
		}
		if !ia.IsRemoved() || ib.IsRemoved() || ic.IsRemoved() {
			t.Error("only the tile on the list, outside the protection zone, is cleaned")
		}
		if g.Map.TileAt(a).HasFlag(TILESTATE_TRASHED) || g.Map.TileAt(b).HasFlag(TILESTATE_TRASHED) || len(g.trashTiles) != 0 {
			t.Error("the TRASHED flag and the list should be cleared")
		}
		if !e.logHas("> CLEAN: Removed 1 item from 1 tile (3 were marked) in 0 seconds.") {
			t.Errorf("log: %q", e.logs.lines())
		}
	})
}

func TestRefreshMap(t *testing.T) {
	for _, tc := range []struct {
		name  string
		check func(t *testing.T, s *scenario)
	}{
		{"replaces all down items", func(t *testing.T, s *scenario) {
			g := s.g
			tile := g.Map.TileAt(pos(105, 105, 7))
			id := pick(t, g)
			for range 2 {
				var remainder uint32
				var stack *Item
				item := mustItem(t, g, id.plain, 1)
				if ret := g.internalAddItem(cyl{t: tile}, item, indexWhereever, FLAG_NOLIMIT, &remainder, &stack); ret != enums.RET_NOERROR {
					t.Fatalf("fixture placement: %v", ret)
				}
			}
			first, second := tile.DownItems()[0], tile.DownItems()[1]
			original := mustItem(t, g, id.stack, 27)
			g.addRefreshTile(tile, &RefreshBlock{List: []*Item{original}})
			g.RefreshMap()
			items := tile.DownItems()
			if len(items) != 1 || !first.IsRemoved() || !second.IsRemoved() || items[0] == original || items[0].ID != original.ID || items[0].ItemCount() != 27 {
				t.Errorf("refresh must replace all the bottom items with a copy of 27 units: %+v", items)
			}
		}},
		{"reaches tiles after 250", func(t *testing.T, s *scenario) {
			g := s.g
			g.RefreshMap()
			original := mustItem(t, g, s.ids.plain, 1)
			for i := range 251 {
				tile := g.Map.TileAt(pos(90+uint16(i/20), 95+uint16(i%20), 7))
				g.addRefreshTile(tile, &RefreshBlock{List: []*Item{original}})
			}
			g.RefreshMap()
			for i, tile := range g.refreshOrder {
				if len(tile.DownItems()) != 1 {
					t.Errorf("tile %d without restored item", i)
				}
			}
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := newScenario(t, "")
			s.must(func() { tc.check(t, s) })
		})
	}
}

type castUpdatesClient struct {
	*recClient
	name    string
	updates *[]string
	onHP    func()
}

func (c *castUpdatesClient) SendStats()  { *c.updates = append(*c.updates, c.name+":stats") }
func (c *castUpdatesClient) SendSkills() { *c.updates = append(*c.updates, c.name+":skills") }
func (c *castUpdatesClient) SendCreatureHealth(target *Creature) {
	*c.updates = append(*c.updates, c.name+":health:"+target.Name())
	if c.onHP != nil {
		c.onHP()
	}
}
func (c *castUpdatesClient) SendCreatureSquare(target *Creature, _ uint8) {
	*c.updates = append(*c.updates, c.name+":square:"+target.Name())
}

type npcDisappearHooks struct {
	*recScripts
	disappear func(*NPC, *Creature)
}

func (h npcDisappearHooks) OnNPCDisappear(n *NPC, c *Creature) { h.disappear(n, c) }

// walk returns the tiles reached by following the directions from the start.
func walk(from position.Position, dirs []position.Direction) []position.Position {
	var out []position.Position
	at := from
	for _, d := range dirs {
		at = nextPosition(d, at)
		out = append(out, at)
	}
	return out
}

const realMap = "../../reference/3777/data/world/forgotten.otbm"

type teeSink struct {
	next                         otbm.TileSink
	cat                          *items.Catalog
	tiles, houseTiles, itemCount int
	extraGrounds                 int
	houses                       map[uint32]int
}

func (s *teeSink) Tile(pos position.Position, flags uint32, isHouse bool, houseID uint32, list []otbm.ItemData) error {
	s.tiles++
	if isHouse {
		s.houseTiles++
		s.houses[houseID]++
	}
	grounds := 0
	var walk func([]otbm.ItemData)
	walk = func(l []otbm.ItemData) {
		for i := range l {
			s.itemCount++
			walk(l[i].Children)
		}
	}
	walk(list)
	for _, d := range list {
		if s.cat.Get(int32(d.ID)).IsGroundTile() {
			grounds++
		}
	}
	if grounds > 1 {
		s.extraGrounds += grounds - 1
	}
	return s.next.Tile(pos, flags, isHouse, houseID, list)
}
func (s *teeSink) Town(id uint32, name string, temple position.Position) error {
	return s.next.Town(id, name, temple)
}
func (s *teeSink) Waypoint(name string, pos position.Position) error {
	return s.next.Waypoint(name, pos)
}

func countItems(g *Game, visit func(*Tile)) (n int) {
	var rec func(*Item)
	rec = func(it *Item) {
		n++
		for _, c := range it.Contents() {
			rec(c)
		}
	}
	for z := int32(0); z < MapMaxLayers; z++ {
		for y := int32(0); y < 1100; y++ {
			for x := int32(0); x < 1100; x++ {
				tl := g.Map.GetTile(x, y, z)
				if tl == nil {
					continue
				}
				visit(tl)
				if tl.Ground() != nil {
					rec(tl.Ground())
				}
				for _, it := range tl.Items() {
					rec(it)
				}
			}
		}
	}
	return n
}

func TestRealMapThroughMapSink(t *testing.T) {
	g, lb := newTestGame(t)
	tee := &teeSink{next: g.MapSink(), cat: g.Items, houses: map[uint32]int{}}
	hdr, err := otbm.Load(realMap, g.Items, tee)
	if err != nil {
		t.Fatal(err)
	}
	g.SetMapHeader(hdr)

	const wantTiles, wantHouseTiles, wantHouses = 392372, 3570, 110
	if g.Map.TileCount() != wantTiles || tee.tiles != wantTiles {
		t.Errorf("tiles in the world = %d, delivered = %d, expected %d", g.Map.TileCount(), tee.tiles, wantTiles)
	}
	if g.Houses.Len() != wantHouses || len(tee.houses) != wantHouses {
		t.Errorf("boxes = %d, expected %d", g.Houses.Len(), wantHouses)
	}
	houseTiles := 0
	for _, id := range g.Houses.IDs() {
		h := g.Houses.Get(id, false)
		if len(h.Tiles()) != tee.houses[id] {
			t.Errorf("home %d: %d tiles in the world, %d delivered", id, len(h.Tiles()), tee.houses[id])
		}
		houseTiles += len(h.Tiles())
	}
	if houseTiles != wantHouseTiles {
		t.Errorf("house tiles = %d, expected %d", houseTiles, wantHouseTiles)
	}

	var towns []string
	g.Towns.Each(func(tw *Town) {
		towns = append(towns, fmt.Sprintf("%d %s %d,%d,%d", tw.ID(), tw.Name(), tw.Position().X, tw.Position().Y, tw.Position().Z))
	})
	want := "1 Trekolt 95,117,7|2 Rhyves 159,387,6|3 Varak 242,429,12|4 Jorvik 496,172,7|5 Saund 240,566,7"
	if strings.Join(towns, "|") != want {
		t.Errorf("towns = %v", towns)
	}
	if w := g.Map.Waypoints.ByName("Hello"); g.Map.Waypoints.Len() != 1 || w == nil || w.Pos != pos(1000, 1000, 7) {
		t.Errorf("waypoints = %v", g.Map.Waypoints.Names())
	}

	if g.Map.Width != 1000 || g.Map.Height != 1000 || len(g.Map.Descriptions) != 2 ||
		g.Map.Descriptions[1] != "The Forgotten Server" ||
		!strings.HasSuffix(g.Map.SpawnFile, "forgotten-spawn.xml") || !strings.HasSuffix(g.Map.HouseFile, "forgotten-house.xml") {
		t.Errorf("header: %+v", g.Map)
	}

	var static, dynamic, houseFlagged, zoneFlagged, refresh int
	bad := 0
	total := countItems(g, func(tl *Tile) {
		if tl.IsDynamic() {
			dynamic++
		} else {
			static++
		}
		if tl.IsDynamic() && !tl.IsHouseTile() && (tl.Ground() == nil || tl.Ground().IsBlocking()) {
			bad++
		}
		if tl.IsHouseTile() {
			houseFlagged++
			if !tl.HasFlag(TILESTATE_PROTECTIONZONE) || !tl.IsDynamic() || tl.House() == nil {
				bad++
			}
		}
		if tl.HasFlag(TILESTATE_PROTECTIONZONE) {
			zoneFlagged++
		}
		if tl.HasFlag(TILESTATE_REFRESH) {
			refresh++
		}
		if tl.Ground() != nil && !tl.Ground().IsGroundTile() {
			bad++
		}
		for _, it := range tl.Items() {
			if it.IsRemoved() || it.Tile() != tl || !it.IsLoadedFromMap() {
				bad++
			}
		}
		for i, it := range tl.DownItems() {
			if it.IsAlwaysOnTop() {
				_ = i
				bad++
			}
		}
	})
	if bad != 0 {
		t.Errorf("%d tile invariant violations", bad)
	}
	if houseFlagged != wantHouseTiles {
		t.Errorf("tiles with TILESTATE_HOUSE = %d", houseFlagged)
	}
	if total != tee.itemCount-tee.extraGrounds {
		t.Errorf("items in the world = %d; delivered %d, 2nd ground ignored %d", total, tee.itemCount, tee.extraGrounds)
	}
	t.Logf("tiles=%d (static %d, dynamic %d), houses=%d, items=%d (deliveries %d, 2nd ground %d), zones PZ=%d, refresh=%d, decay=%d, immediate decay=%d, log notices=%d",
		g.Map.TileCount(), static, dynamic, g.Houses.Len(), total, tee.itemCount, tee.extraGrounds,
		zoneFlagged, refresh, len(g.ToDecayItems()), len(g.DeferredDecay()), len(lb.lines()))
}

func TestCreateItemAgreesWithCatalogCreateID(t *testing.T) {
	g, _ := newTestGame(t)
	checked, remapped := 0, 0
	for id := 0; id <= g.Items.Size()+10; id++ {
		final, ok := g.Items.CreateID(uint16(id))
		it := g.CreateItem(uint16(id), 0)
		if ok != (it != nil) {
			t.Fatalf("id %d: CreateID ok=%v, CreateItem nil=%v", id, ok, it == nil)
		}
		if !ok {
			continue
		}
		checked++
		if it.ID != final {
			t.Fatalf("id %d: CreateID=%d, CreateItem=%d", id, final, it.ID)
		}
		if final != uint16(id) {
			remapped++
		}
		again := g.CreateItem(final, 0)
		if again == nil || again.ID != final || again.kind != it.kind {
			t.Fatalf("id %d (final %d): second creation differs (%v)", id, final, again)
		}
	}
	t.Logf("%d IDs accepted, %d replaced", checked, remapped)
	if remapped == 0 {
		t.Error("no change of id on the datapack?")
	}
}

func pos(x, y, z uint16) position.Position { return position.New(x, y, z) }

func TestTileInternalAddOrdering(t *testing.T) {
	g, _ := newTestGame(t)
	ground := mustItem(t, g, find(t, g, "ground", func(it *items.ItemType) bool { return it.IsGroundTile() && !it.BlockSolid }), 0)
	ground2 := mustItem(t, g, find(t, g, "other ground", func(it *items.ItemType) bool { return it.IsGroundTile() && it.ID > ground.ID }), 0)

	byOrder := map[int32]uint16{}
	g.Items.ForEach(func(it *items.ItemType) {
		if it.ID < 100 || it.Group != items.GroupNone || !it.AlwaysOnTop || it.Type != items.TypeNone {
			return
		}
		if _, ok := byOrder[it.AlwaysOnTopOrder]; !ok {
			byOrder[it.AlwaysOnTopOrder] = it.ID
		}
	})
	var orders []int32
	for o := range byOrder {
		orders = append(orders, o)
	}
	sort.Slice(orders, func(i, j int) bool { return orders[i] < orders[j] })
	if len(orders) < 3 {
		t.Skip("the datapack does not have 3 distinct alwaysOnTop values")
	}
	topIDs := [3]uint16{byOrder[orders[0]], byOrder[orders[1]], byOrder[orders[2]]}
	down := func(skip int) uint16 {
		return find(t, g, "bottom item", func(it *items.ItemType) bool {
			return it.Group == items.GroupNone && it.Type == items.TypeNone && !it.AlwaysOnTop && !it.IsGroundTile() && int(it.ID) > skip
		})
	}
	d1 := down(0)
	d2 := down(int(d1))
	d3 := down(int(d2))

	tile := newTile(pos(100, 100, 7), true, nil)
	order := []uint16{topIDs[2], d1, topIDs[0], d2, topIDs[1], d3}
	for _, id := range order {
		tile.InternalAddItem(mustItem(t, g, id, 0))
	}
	tile.InternalAddItem(ground)
	tile.InternalAddItem(ground2)

	if tile.Ground() != ground {
		t.Error("the first ground stays; the second is ignored")
	}
	if ground2.tile != nil {
		t.Error("the ignored ground item was assigned a parent tile")
	}
	var got []string
	for _, it := range tile.Items() {
		got = append(got, fmt.Sprint(it.ID))
	}
	want := []string{fmt.Sprint(d3), fmt.Sprint(d2), fmt.Sprint(d1),
		fmt.Sprint(topIDs[0]), fmt.Sprint(topIDs[1]), fmt.Sprint(topIDs[2])}
	if strings.Join(got, ",") != strings.Join(want, ",") {
		t.Errorf("items = %v, expected %v", got, want)
	}
	if len(tile.DownItems()) != 3 || len(tile.TopItems()) != 3 {
		t.Errorf("tracks: %d from below, %d from above", len(tile.DownItems()), len(tile.TopItems()))
	}
	if tile.ThingCount() != 7 {
		t.Errorf("ThingCount = %d, expected 7 (ground + 6)", tile.ThingCount())
	}
	same := mustItem(t, g, topIDs[1], 0)
	tile.InternalAddItem(same)
	idx := -1
	for i, it := range tile.Items() {
		if it == same {
			idx = i
		}
	}
	if idx != 5 {
		t.Errorf("item of the same order was in position %d, expected 5", idx)
	}
}

func TestTileFlagsFromItems(t *testing.T) {
	g, _ := newTestGame(t)
	id := pick(t, g)
	tile := newTile(pos(1, 1, 7), true, nil)
	if !tile.IsDynamic() || tile.IsHouseTile() || tile.Flags() != TILESTATE_DYNAMIC_TILE {
		t.Errorf("initial flags = %b", tile.Flags())
	}
	st := newTile(pos(1, 1, 7), false, nil)
	if st.IsDynamic() || st.Flags() != 0 {
		t.Error("static tile does not have DYNAMIC")
	}

	for _, c := range []struct {
		name string
		id   uint16
		flag TileFlags
	}{
		{"teleport", id.teleport, TILESTATE_TELEPORT},
		{"magic field", id.magicField, TILESTATE_MAGICFIELD},
		{"mailbox", id.mailbox, TILESTATE_MAILBOX},
		{"trash holder", id.trash, TILESTATE_TRASHHOLDER},
		{"bed", id.bed, TILESTATE_BED},
		{"depot", id.depot, TILESTATE_DEPOT},
	} {
		tl := newTile(pos(1, 1, 7), true, nil)
		tl.InternalAddItem(mustItem(t, g, c.id, 0))
		if !tl.HasFlag(c.flag) {
			t.Errorf("%s: flag missing %b (has %b)", c.name, c.flag, tl.Flags())
		}
	}

	checked := 0
	for i, bit := range floorChangeFlags {
		var fid uint16
		g.Items.ForEach(func(it *items.ItemType) {
			if fid == 0 && it.ID >= 100 && it.FloorChange[i] {
				fid = it.ID
			}
		})
		if fid == 0 {
			continue
		}
		checked++
		tl := newTile(pos(1, 1, 7), true, nil)
		tl.InternalAddItem(mustItem(t, g, fid, 0))
		if !tl.HasFlag(TILESTATE_FLOORCHANGE) || !tl.HasFlag(bit) {
			t.Errorf("floorchange %d (item %d): flags = %b", i, fid, tl.Flags())
		}
	}
	if checked < 5 {
		t.Errorf("only %d float directions checked", checked)
	}

	solid := find(t, g, "blocks", func(it *items.ItemType) bool {
		return it.BlockSolid && !it.Moveable && it.Group == items.GroupNone && it.Type == items.TypeNone
	})
	tl := newTile(pos(1, 1, 7), true, nil)
	tl.InternalAddItem(mustItem(t, g, solid, 0))
	if !tl.HasFlag(TILESTATE_BLOCKSOLID) || !tl.HasFlag(TILESTATE_IMMOVABLEBLOCKSOLID) {
		t.Errorf("real estate solid: flags = %b", tl.Flags())
	}
	if tl.HasFlag(TILESTATE_BLOCKSOLID | TILESTATE_TELEPORT) {
		t.Error("HasFlag with two bits requires both")
	}
	tl.ResetFlag(TILESTATE_BLOCKSOLID)
	if tl.HasFlag(TILESTATE_BLOCKSOLID) {
		t.Error("ResetFlag")
	}
}

func TestTileItemLimit(t *testing.T) {
	g, _ := newTestGame(t)
	id := pick(t, g)
	tile := newTile(pos(1, 1, 7), true, nil)
	tile.items = make([]*Item, maxTileItems)
	extra := mustItem(t, g, id.plain, 0)
	tile.InternalAddItem(extra)
	if len(tile.items) != maxTileItems || tile.ThingCount() != 0 {
		t.Error("with 0xFFFF items the tile no longer accepts")
	}
}

func TestMapSetGetAndErrors(t *testing.T) {
	g, lb := newTestGame(t)
	tile := newTile(pos(100, 203, 7), true, nil)
	g.SetTile(100, 203, 7, tile)
	if g.Map.TileAt(pos(100, 203, 7)) != tile || g.Map.GetTile(100, 203, 7) != tile || g.Map.TileCount() != 1 {
		t.Fatal("SetTile/GetTile")
	}
	for _, c := range [][3]int32{{99, 203, 7}, {100, 203, 6}, {-1, 5, 7}, {0x10000, 5, 7}, {5, -1, 7}, {5, 0x10000, 7}, {5, 5, -1}, {5, 5, 16}} {
		if g.Map.GetTile(c[0], c[1], c[2]) != nil {
			t.Errorf("GetTile(%v) should be nil", c)
		}
	}
	last := newTile(pos(65535, 65535, 15), false, nil)
	g.SetTile(65535, 65535, 15, last)
	if g.Map.GetTile(65535, 65535, 15) != last {
		t.Error("tile in the corner of the map")
	}
	other := newTile(pos(101, 203, 7), false, nil)
	g.SetTile(101, 203, 7, other)
	if g.Map.GetTile(101, 203, 7) != other || g.Map.GetTile(100, 203, 7) != tile {
		t.Error("neighboring tiles")
	}

	dup := newTile(pos(100, 203, 7), false, nil)
	dup.SetFlag(TILESTATE_REFRESH)
	g.SetTile(100, 203, 7, dup)
	if g.Map.GetTile(100, 203, 7) != tile || g.Map.TileCount() != 3 {
		t.Error("repeated tile does not replace the existing")
	}
	if len(g.RefreshTiles()) != 0 || len(g.refreshOrder) != 0 {
		t.Error("rejected tile was registered for refresh")
	}
	g.SetTile(5, 5, 16, newTile(pos(5, 5, 16), false, nil))
	lines := lb.lines()
	wantDup := "[Error - Map::setTile] Tile already exists - pos 4/3/7"
	wantZ := "[Error - Map::setTile]: Attempt to set tile on invalid Z coordinate - 16!"
	if len(lines) != 2 || lines[0] != wantDup || lines[1] != wantZ {
		t.Errorf("log = %q\nexpected [%q %q]", lines, wantDup, wantZ)
	}
}

func TestMapRefreshTileRegistersClones(t *testing.T) {
	g, _ := newTestGame(t)
	g.Now = func() int64 { return 123456 }
	id := pick(t, g)
	tile := newTile(pos(10, 10, 7), true, nil)
	a := mustItem(t, g, id.plain, 0)
	a.attrs.SetString("k", "v")
	tile.InternalAddItem(a)
	tile.InternalAddItem(mustItem(t, g, id.ground, 0))
	tile.SetFlag(TILESTATE_REFRESH)
	g.SetTile(10, 10, 7, tile)

	rb := g.RefreshTiles()[tile]
	if rb == nil || rb.LastRefresh != 123456 || len(rb.List) != 1 {
		t.Fatalf("refresh = %+v", rb)
	}
	if rb.List[0] == a || rb.List[0].ID != a.ID {
		t.Error("the refresh stores copies of the bottom items without the ground")
	}
	if v, _ := rb.List[0].attrs.String("k"); v != "v" {
		t.Error("copy takes attributes")
	}
	g.SetTile(11, 10, 7, newTile(pos(11, 10, 7), true, nil))
	if len(g.RefreshTiles()) != 1 {
		t.Error("only the tile with TILESTATE_REFRESH should be queued")
	}
}

func TestTownsAndWaypoints(t *testing.T) {
	g, _ := newTestGame(t)
	g.AddTown(2, "Thais", pos(32369, 32241, 7))
	g.AddTown(1, "Carlin", pos(32360, 31782, 7))
	g.AddTown(2, "Thais Renamed", pos(1, 2, 3))
	if g.Towns.Len() != 2 {
		t.Fatalf("towns = %d", g.Towns.Len())
	}
	if tw := g.Towns.ByID(2); tw == nil || tw.Name() != "Thais Renamed" || tw.Position() != pos(1, 2, 3) || tw.ID() != 2 {
		t.Errorf("town 2 = %+v", tw)
	}
	if g.Towns.ByID(9) != nil || g.Towns.ByName("Nowhere") != nil {
		t.Error("unknown town should not be found")
	}
	if tw := g.Towns.ByName("cArLiN"); tw == nil || tw.ID() != 1 {
		t.Error("ByName ignores capitals (strcasecmp)")
	}
	var ids []uint32
	g.Towns.Each(func(tw *Town) { ids = append(ids, tw.ID()) })
	if len(ids) != 2 || ids[0] != 1 || ids[1] != 2 {
		t.Errorf("order of each = %v (std::map: per id)", ids)
	}
	if !g.Towns.Add(7, NewTown(7)) || g.Towns.Add(7, NewTown(7)) {
		t.Error("Towns.Add should return false for a duplicate ID")
	}
	g.AddTown(5, "Dup", pos(1, 1, 1))
	g.AddTown(4, "dup\x00sufixo", pos(2, 2, 2))
	if g.Towns.ByName("DUP").ID() != 4 {
		t.Error("ByName compares up to the first NUL and returns the first one by id")
	}

	g.AddWaypoint("temple", pos(1, 2, 3))
	g.AddWaypoint("Temple", pos(4, 5, 6))
	g.AddWaypoint("temple", pos(7, 8, 9))
	if g.Map.Waypoints.Len() != 2 {
		t.Errorf("waypoints = %d", g.Map.Waypoints.Len())
	}
	if w := g.Map.Waypoints.ByName("temple"); w == nil || w.Pos != pos(7, 8, 9) {
		t.Errorf("waypoint = %+v", w)
	}
	if g.Map.Waypoints.ByName("TEMPLE") != nil {
		t.Error("waypoint name sets capitals")
	}
	if n := g.Map.Waypoints.Names(); len(n) != 2 || n[0] != "Temple" || n[1] != "temple" {
		t.Errorf("Names = %v", n)
	}
}

func TestHouses(t *testing.T) {
	g, _ := newTestGame(t)
	if g.Houses.Get(5, false) != nil {
		t.Error("without add, non-existent house is nil")
	}
	h := g.Houses.Get(5, true)
	if h == nil || h.ID() != 5 || g.Houses.Get(5, false) != h || g.Houses.Get(5, true) != h {
		t.Error("Get with add creates once")
	}
	g.Houses.Get(2, true)
	if ids := g.Houses.IDs(); len(ids) != 2 || ids[0] != 2 || ids[1] != 5 {
		t.Errorf("IDs = %v", ids)
	}
	tile := newTile(pos(1, 1, 7), true, h)
	h.AddTile(tile)
	if !tile.HasFlag(TILESTATE_PROTECTIONZONE) || !tile.IsHouseTile() || tile.House() != h || len(h.Tiles()) != 1 {
		t.Errorf("house tile: flags=%b", tile.Flags())
	}
}
