// SPDX-License-Identifier: GPL-3.0-or-later

package world

import (
	"bytes"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/bitebait/otz/internal/datapack"
	"github.com/bitebait/otz/internal/enums"
	"github.com/bitebait/otz/internal/items"
	"github.com/bitebait/otz/internal/otb"
	"github.com/bitebait/otz/internal/otbm"
	"github.com/bitebait/otz/internal/position"
)

// Select item IDs by catalog properties.
type ids struct {
	plain, stack, charged, fluid, splash, container, depot, teleport, door, bed, magicField,
	ground, mailbox, trash, decays uint16
}

func pick(t testing.TB, g *Game) ids {
	t.Helper()
	plain := func(it *items.ItemType) bool {
		return it.Group == items.GroupNone && it.Type == items.TypeNone && !it.Stackable && it.Charges == 0 &&
			it.DecayTime == 0 && it.Moveable && it.ID != 0
	}
	return ids{
		plain: find(t, g, "common item", plain),
		stack: find(t, g, "stackable", func(it *items.ItemType) bool { return it.Stackable && it.Charges == 0 && it.Group == items.GroupNone }),
		charged: find(t, g, "with loads", func(it *items.ItemType) bool {
			return it.Charges > 0 && !it.Stackable && it.Group == items.GroupNone && it.Type == items.TypeNone
		}),
		fluid:  find(t, g, "fluid", func(it *items.ItemType) bool { return it.IsFluidContainer() }),
		splash: find(t, g, "splash", func(it *items.ItemType) bool { return it.IsSplash() }),
		container: find(t, g, "container", func(it *items.ItemType) bool {
			return it.IsContainer() && !it.IsDepot() && !it.IsTeleport() && !it.IsDoor() && !it.IsMailbox() && !it.IsTrashHolder() && !it.IsBed() && !it.IsMagicField()
		}),
		depot:      find(t, g, "depot", func(it *items.ItemType) bool { return it.IsDepot() }),
		teleport:   find(t, g, "teleport", func(it *items.ItemType) bool { return it.IsTeleport() }),
		door:       find(t, g, "door", func(it *items.ItemType) bool { return it.IsDoor() }),
		bed:        find(t, g, "bed", func(it *items.ItemType) bool { return it.IsBed() }),
		magicField: find(t, g, "magic field", func(it *items.ItemType) bool { return it.IsMagicField() }),
		ground:     find(t, g, "ground", func(it *items.ItemType) bool { return it.IsGroundTile() && !it.BlockSolid }),
		mailbox:    find(t, g, "mailbox", func(it *items.ItemType) bool { return it.IsMailbox() }),
		trash:      find(t, g, "wastebin", func(it *items.ItemType) bool { return it.IsTrashHolder() }),
		decays: find(t, g, "decays", func(it *items.ItemType) bool {
			return it.DecayTime > 0 && it.DecayTo >= 0 && it.Group == items.GroupNone
		}),
	}
}

func mustItem(t *testing.T, g *Game, id uint16, amount uint16) *Item {
	t.Helper()
	it := g.CreateItem(id, amount)
	if it == nil {
		t.Fatalf("CreateItem(%d) = nil", id)
	}
	return it
}

func TestCreateItemClassesAndDefaults(t *testing.T) {
	g, _ := newTestGame(t)
	id := pick(t, g)

	for _, c := range []struct {
		name string
		id   uint16
		kind itemKind
	}{
		{"depot", id.depot, kindDepot}, {"container", id.container, kindContainer},
		{"teleport", id.teleport, kindTeleport}, {"magic field", id.magicField, kindMagicField},
		{"door", id.door, kindDoor}, {"trash holder", id.trash, kindTrashHolder},
		{"mailbox", id.mailbox, kindMailbox}, {"bed", id.bed, kindBed}, {"plain item", id.plain, kindItem},
	} {
		if it := mustItem(t, g, c.id, 0); it.kind != c.kind || it.ID != c.id {
			t.Errorf("%s: kind=%d id=%d", c.name, it.kind, it.ID)
		}
	}
	if !mustItem(t, g, id.depot, 0).IsContainer() || !mustItem(t, g, id.depot, 0).IsDepot() {
		t.Error("Depot is also Container")
	}

	if it := mustItem(t, g, id.plain, 0); it.ItemCount() != 1 {
		t.Errorf("standard count = %d", it.ItemCount())
	}
	if it := mustItem(t, g, id.stack, 37); it.ItemCount() != 37 {
		t.Errorf("stackable 37 = %d", it.ItemCount())
	}
	ct := g.Items.Get(int32(id.charged))
	if it := mustItem(t, g, id.charged, 0); uint32(it.Charges()) != ct.Charges || uint32(it.SubType()) != ct.Charges {
		t.Errorf("standard loads = %d (type %d)", it.Charges(), ct.Charges)
	}
	if it := mustItem(t, g, id.charged, 3); it.Charges() != 3 {
		t.Errorf("loads 3 = %d", it.Charges())
	}
	if it := mustItem(t, g, id.fluid, 5); it.FluidType() != 5 || it.SubType() != 5 {
		t.Errorf("fluid = %d", it.FluidType())
	}
	if it := mustItem(t, g, id.splash, 6); it.FluidType() != 6 {
		t.Errorf("splash = %d", it.FluidType())
	}
	dt := g.Items.Get(int32(id.decays))
	if it := mustItem(t, g, id.decays, 0); it.Duration() != int32(dt.DecayTime*1000) || it.DefaultDuration() != dt.DecayTime*1000 {
		t.Errorf("duration = %d, expected %d", it.Duration(), dt.DecayTime*1000)
	}
	if it := mustItem(t, g, id.plain, 0); it.attrs.HasInt("duration") {
		t.Error("item without decayTime has no duration")
	}
}

func TestCreateItemRejectsAndRemaps(t *testing.T) {
	g, _ := newTestGame(t)
	if g.CreateItem(0, 0) != nil {
		t.Error("id 0 must give nil")
	}
	if g.CreateItem(60000, 0) != nil {
		t.Error("unknown id should give nil")
	}
	dep := find(t, g, "deprecated", func(it *items.ItemType) bool { return it.Group == items.GroupDeprecated })
	if g.CreateItem(dep, 0) != nil {
		t.Error("obsolete group should give nil")
	}
	checked := 0
	for _, c := range []struct{ from, to uint16 }{
		{2210, 2207}, {2212, 2209}, {2215, 2213}, {2216, 2214}, {2202, 2165}, {2206, 2169}, {2640, 6132}, {6301, 6300},
	} {
		src := g.Items.Get(int32(c.from))
		if src.ID != c.from || src.Group == items.GroupDeprecated || src.IsContainer() || src.IsDepot() ||
			src.IsTeleport() || src.IsMagicField() || src.IsDoor() || src.IsTrashHolder() || src.IsMailbox() || src.IsBed() {
			continue
		}
		if it := g.CreateItem(c.from, 0); it == nil || it.ID != c.to {
			t.Errorf("CreateItem(%d) should create item %d, got %v", c.from, c.to, it)
		}
		checked++
	}
	if checked == 0 {
		t.Error("no id exchange could be checked on this datapack")
	}
	t.Logf("%d exchange of id conferred", checked)
}

func TestSubTypeAndCountTruncation(t *testing.T) {
	g, _ := newTestGame(t)
	id := pick(t, g)
	it := mustItem(t, g, id.stack, 0)
	it.SetItemCount(300)
	if it.ItemCount() != 44 {
		t.Errorf("300 should truncate to 44, got %d", it.ItemCount())
	}
	it.SetSubType(7)
	if it.ItemCount() != 7 {
		t.Errorf("SetSubType stackable changes count, came %d", it.ItemCount())
	}
	ch := mustItem(t, g, id.charged, 0)
	ch.SetSubType(9)
	if ch.Charges() != 9 || ch.SubType() != 9 {
		t.Error("SetSubType in item with loads changes loads")
	}
	ch.attrs.SetInt("charges", -4)
	if ch.Charges() != 0 {
		t.Error("negative charges should count as 0")
	}
}

func TestUnserializeAttrScalarAttributes(t *testing.T) {
	g, _ := newTestGame(t)
	sc := &fakeScripts{}
	g.Scripts = sc
	id := pick(t, g)
	it := mustItem(t, g, id.plain, 0)

	b := (&blob{}).
		u8(uint8(ATTR_ACTION_ID)).u16(1000).
		u8(uint8(ATTR_UNIQUE_ID)).u16(2000).
		u8(uint8(ATTR_NAME)).str("Magic Sword").
		u8(uint8(ATTR_PLURALNAME)).str("Magic Swords").
		u8(uint8(ATTR_ARTICLE)).str("an").
		u8(uint8(ATTR_ATTACK)).u32(30).
		u8(uint8(ATTR_EXTRAATTACK)).u32(2).
		u8(uint8(ATTR_DEFENSE)).u32(20).
		u8(uint8(ATTR_EXTRADEFENSE)).u32(1).
		u8(uint8(ATTR_ARMOR)).u32(7).
		u8(uint8(ATTR_ATTACKSPEED)).u32(1500).
		u8(uint8(ATTR_HITCHANCE)).u32(0xFFFFFFFF).
		u8(uint8(ATTR_SCRIPTPROTECTED), 1).
		u8(uint8(ATTR_DUALWIELD), 0).
		u8(uint8(ATTR_TEXT)).str("hello").
		u8(uint8(ATTR_WRITTENDATE)).u32(1234567890).
		u8(uint8(ATTR_WRITTENBY)).str("Gamemaster").
		u8(uint8(ATTR_DESC)).str("a test sword").
		u8(uint8(ATTR_DURATION)).u32(5000).
		u8(uint8(ATTR_DECAYING_STATE), 1).
		u8(uint8(ATTR_END)).u8(99, 99).
		bytes()
	if !it.UnserializeAttr(ps(b)) {
		t.Fatal("UnserializeAttr failed")
	}
	ints := map[string]int32{"aid": 1000, "uid": 2000, "attack": 30, "extraattack": 2, "defense": 20,
		"extradefense": 1, "armor": 7, "attackspeed": 1500, "hitchance": -1, "date": 1234567890,
		"duration": 5000, "decaying": int32(DECAYING_PENDING)}
	for k, want := range ints {
		if v, ok := it.attrs.Int(k); !ok || v != want {
			t.Errorf("%s = %d %v, expected %d", k, v, ok, want)
		}
	}
	strs := map[string]string{"name": "Magic Sword", "pluralname": "Magic Swords", "article": "an",
		"text": "hello", "writer": "Gamemaster", "description": "a test sword"}
	for k, want := range strs {
		if v, ok := it.attrs.String(k); !ok || v != want {
			t.Errorf("%s = %q %v, expected %q", k, v, ok, want)
		}
	}
	if v, ok := it.attrs.Bool("scriptprotected"); !ok || !v {
		t.Error("scriptprotected")
	}
	if v, ok := it.attrs.Bool("dualwield"); !ok || v {
		t.Error("dualwield must exist and be false")
	}
	if it.ActionID() != 1000 || it.UniqueID() != 2000 {
		t.Error("ActionID/UniqueID")
	}
	if len(sc.added) != 1 || sc.added[0] != it {
		t.Errorf("AddUniqueThing called %d times", len(sc.added))
	}
	it2 := mustItem(t, g, id.plain, 0)
	if !it2.UnserializeAttr(ps([]byte{uint8(ATTR_DECAYING_STATE), 0})) || it2.attrs.HasInt("decaying") {
		t.Error("ATTR_DECAYING_STATE=0 does not define decaying")
	}
}

func TestUnserializeAttrCounts(t *testing.T) {
	g, _ := newTestGame(t)
	id := pick(t, g)
	charged := mustItem(t, g, id.charged, 0)
	for _, tc := range []struct {
		name string
		item *Item
		data []byte
		get  func(*Item) uint16
		want uint16
	}{
		{"stack count", mustItem(t, g, id.stack, 0), []byte{uint8(ATTR_COUNT), 25}, (*Item).ItemCount, 25},
		{"fluid subtype", mustItem(t, g, id.fluid, 0), []byte{uint8(ATTR_COUNT), 4}, (*Item).FluidType, 4},
		{"rune charges", charged, []byte{uint8(ATTR_RUNE_CHARGES), 8}, (*Item).Charges, 8},
		{"charges", charged, (&blob{}).u8(uint8(ATTR_CHARGES)).u16(300).bytes(), (*Item).Charges, 300},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if !tc.item.UnserializeAttr(ps(tc.data)) || tc.get(tc.item) != tc.want {
				t.Errorf("decoded value = %d, want %d", tc.get(tc.item), tc.want)
			}
		})
	}
}

func TestUnserializeAttrMapAttribute(t *testing.T) {
	g, _ := newTestGame(t)
	sc := &fakeScripts{}
	g.Scripts = sc
	id := pick(t, g)
	it := mustItem(t, g, id.plain, 0)
	it.SetDecaying(DECAYING_TRUE)
	b := (&blob{}).u8(uint8(ATTR_ATTRIBUTE_MAP)).u16(2).
		str("uid").u8(2).u32(777).
		str("note").u8(1).longStr("x").
		bytes()
	if !it.UnserializeAttr(ps(b)) {
		t.Fatal("failed")
	}
	if it.UniqueID() != 777 || len(sc.added) != 1 {
		t.Errorf("uid=%d, records=%d (the uid of the map is also registered)", it.UniqueID(), len(sc.added))
	}
	if it.Decaying() != DECAYING_PENDING {
		t.Errorf("decaying = %d, expected PENDING", it.Decaying())
	}
	it2 := mustItem(t, g, id.plain, 0)
	it2.attrs.SetInt("uid", 5)
	n := len(sc.added)
	it2.UnserializeAttr(ps((&blob{}).u8(uint8(ATTR_ATTRIBUTE_MAP)).u16(1).str("uid").u8(2).u32(6).bytes()))
	if len(sc.added) != n {
		t.Error("pre-existing uid should not re-register")
	}
	if mustItem(t, g, id.plain, 0).UnserializeAttr(ps((&blob{}).u8(uint8(ATTR_ATTRIBUTE_MAP)).u16(1).str("k").u8(2).u8(1).bytes())) {
		t.Error("truncated map must fail")
	}
}

func TestUnserializeAttrErrors(t *testing.T) {
	g, _ := newTestGame(t)
	id := pick(t, g)
	short := map[AttrType][]byte{
		ATTR_COUNT: {}, ATTR_ACTION_ID: {1}, ATTR_UNIQUE_ID: {1}, ATTR_NAME: {5, 0, 'a'},
		ATTR_PLURALNAME: {}, ATTR_ARTICLE: {9}, ATTR_ATTACK: {1, 2, 3}, ATTR_EXTRAATTACK: {},
		ATTR_DEFENSE: {1}, ATTR_EXTRADEFENSE: {1}, ATTR_ARMOR: {1}, ATTR_ATTACKSPEED: {1},
		ATTR_HITCHANCE: {1}, ATTR_SHOOTRANGE: {1}, ATTR_SCRIPTPROTECTED: {}, ATTR_DUALWIELD: {}, ATTR_TEXT: {2, 0, 'a'},
		ATTR_WRITTENDATE: {1}, ATTR_WRITTENBY: {1}, ATTR_DESC: {1}, ATTR_RUNE_CHARGES: {},
		ATTR_CHARGES: {1}, ATTR_DURATION: {1}, ATTR_DECAYING_STATE: {}, ATTR_DEPOT_ID: {1},
		ATTR_HOUSEDOORID: {}, ATTR_TELE_DEST: {1, 2, 3, 4}, ATTR_SLEEPERGUID: {1}, ATTR_SLEEPSTART: {1},
	}
	for attr, tail := range short {
		b := append([]byte{uint8(attr)}, tail...)
		if mustItem(t, g, id.plain, 0).UnserializeAttr(ps(b)) {
			t.Errorf("truncated attribute %d should fail", attr)
		}
	}
	for _, a := range []AttrType{1, 2, ATTR_TILE_FLAGS, ATTR_ITEM, 11, 13, 24, 29, 32, 44, 100, 127, 129, 255} {
		if mustItem(t, g, id.plain, 0).UnserializeAttr(ps([]byte{uint8(a), 0, 0, 0, 0, 0, 0})) {
			t.Errorf("%d attribute should fail", a)
		}
	}
	if mustItem(t, g, id.plain, 0).UnserializeAttr(ps((&blob{}).u8(uint8(ATTR_CONTAINER_ITEMS)).u32(2).bytes())) {
		t.Error("CONTAINER_ITEMS in common item must fail")
	}
	if !mustItem(t, g, id.plain, 0).UnserializeAttr(ps(nil)) || !mustItem(t, g, id.plain, 0).UnserializeAttr(ps([]byte{0})) {
		t.Error("empty buffer and ATTR_END must give true")
	}
}

func TestUnserializeAttrDerivedClasses(t *testing.T) {
	g, _ := newTestGame(t)
	id := pick(t, g)

	c := mustItem(t, g, id.container, 0)
	b := (&blob{}).u8(uint8(ATTR_ACTION_ID)).u16(9).u8(uint8(ATTR_CONTAINER_ITEMS)).u32(3).u8(uint8(ATTR_ACTION_ID)).u16(55).bytes()
	if !c.UnserializeAttr(ps(b)) || c.SerializationCount() != 3 || c.ActionID() != 9 {
		t.Errorf("container: count=%d Aid=%d (which comes after CONTAINER_ITEMS is not read)", c.SerializationCount(), c.ActionID())
	}
	if c.UnserializeAttr(ps([]byte{uint8(ATTR_CONTAINER_ITEMS), 1})) {
		t.Error("truncated CONTAINER_ITEMS should fail")
	}

	d := mustItem(t, g, id.depot, 0)
	if !d.UnserializeAttr(ps((&blob{}).u8(uint8(ATTR_DEPOT_ID)).u16(4).bytes())) {
		t.Fatal("depot")
	}
	if v, ok := d.attrs.Int("depotid"); !ok || v != 4 {
		t.Errorf("depotid = %d %v", v, ok)
	}
	if !d.UnserializeAttr(ps((&blob{}).u8(uint8(ATTR_CONTAINER_ITEMS)).u32(1).bytes())) || d.SerializationCount() != 1 {
		t.Errorf("depot should read the item count, received %d", d.SerializationCount())
	}

	tp := mustItem(t, g, id.teleport, 0)
	if !tp.UnserializeAttr(ps((&blob{}).u8(uint8(ATTR_TELE_DEST)).u16(32369).u16(32241).u8(7).bytes())) {
		t.Fatal("teleport")
	}
	if tp.Destination() != position.New(32369, 32241, 7) {
		t.Errorf("destination = %v", tp.Destination())
	}
	pl := mustItem(t, g, id.plain, 0)
	if !pl.UnserializeAttr(ps((&blob{}).u8(uint8(ATTR_TELE_DEST)).u16(1).u16(2).u8(3).bytes())) || pl.Destination() != (position.Position{}) {
		t.Error("Common item TELE_DEST is read only")
	}

	dr := mustItem(t, g, id.door, 0)
	if !dr.UnserializeAttr(ps([]byte{uint8(ATTR_HOUSEDOORID), 12})) || dr.DoorID() != 12 {
		t.Errorf("doorId = %d", dr.DoorID())
	}

	g.PlayerNameByGUID = func(guid uint32) (string, bool) {
		if guid == 42 {
			return "Mary", true
		}
		return "", false
	}
	bd := mustItem(t, g, id.bed, 0)
	if !bd.UnserializeAttr(ps((&blob{}).u8(uint8(ATTR_SLEEPERGUID)).u32(42).u8(uint8(ATTR_SLEEPSTART)).u32(1700000000).bytes())) {
		t.Fatal("bed")
	}
	if bd.Sleeper() != 42 || g.bedSleepers[42] != bd {
		t.Errorf("sleeper = %d", bd.Sleeper())
	}
	if v, _ := bd.attrs.String("description"); v != "Mary is sleeping there." {
		t.Errorf("description = %q", v)
	}
	if v, _ := bd.attrs.Int("sleepstart"); v != 1700000000 {
		t.Errorf("sleepstart = %d", v)
	}
	bd2 := mustItem(t, g, id.bed, 0)
	bd2.UnserializeAttr(ps((&blob{}).u8(uint8(ATTR_SLEEPERGUID)).u32(7).bytes()))
	if bd2.Sleeper() != 7 || bd2.specialDescription() != "Nobody is sleeping there." || g.bedSleepers[7] != nil {
		t.Error("unknown guide")
	}
	bd3 := mustItem(t, g, id.bed, 0)
	if !bd3.UnserializeAttr(ps((&blob{}).u8(uint8(ATTR_SLEEPERGUID)).u32(0).bytes())) ||
		bd3.Sleeper() != 0 || bd3.specialDescription() != "Nobody is sleeping there." || len(g.bedSleepers) != 1 {
		t.Error("GUID zero should leave the bed sleepless")
	}
}

func TestSerializeAttrExactBytes(t *testing.T) {
	g, _ := newTestGame(t)
	id := pick(t, g)

	s := mustItem(t, g, id.stack, 5)
	s.attrs.SetInt("aid", 1000)
	var w otb.PropWriteStream
	s.SerializeAttr(&w)
	want := (&blob{}).u8(uint8(ATTR_COUNT), 5).u8(uint8(ATTR_ATTRIBUTE_MAP)).u16(1).str("aid").u8(2).u32(1000).bytes()
	if !bytes.Equal(w.Bytes(), want) {
		t.Errorf("stack =\n%x\nexpected\n%x", w.Bytes(), want)
	}

	var w0 otb.PropWriteStream
	mustItem(t, g, id.plain, 0).SerializeAttr(&w0)
	if w0.Len() != 0 {
		t.Errorf("item without attributes = %x", w0.Bytes())
	}

	var wf otb.PropWriteStream
	mustItem(t, g, id.fluid, 3).SerializeAttr(&wf)
	if !bytes.Equal(wf.Bytes(), (&blob{}).u8(uint8(ATTR_COUNT), 3).u8(uint8(ATTR_ATTRIBUTE_MAP)).u16(1).str("fluidtype").u8(2).u32(3).bytes()) {
		t.Errorf("fluid = %x", wf.Bytes())
	}

	tp := mustItem(t, g, id.teleport, 0)
	tp.ext.dest = position.New(100, 200, 7)
	var wt otb.PropWriteStream
	tp.SerializeAttr(&wt)
	if !bytes.Equal(wt.Bytes(), (&blob{}).u8(uint8(ATTR_TELE_DEST)).u16(100).u16(200).u8(7).bytes()) {
		t.Errorf("teleport = %x", wt.Bytes())
	}
}

func TestAttrRoundTripAcrossClasses(t *testing.T) {
	g, _ := newTestGame(t)
	id := pick(t, g)
	for _, c := range []uint16{id.plain, id.stack, id.fluid, id.charged, id.teleport} {
		a := mustItem(t, g, c, 0)
		a.attrs.SetString("text", "olá")
		a.attrs.SetInt("aid", 4242)
		a.attrs.SetFloat("f", float32(math.Pi))
		a.attrs.SetBool("b", true)
		if a.IsTeleport() {
			a.ext.dest = position.New(1, 2, 3)
		}
		var w otb.PropWriteStream
		a.SerializeAttr(&w)

		b := mustItem(t, g, c, 0)
		b.attrs = ItemAttributes{}
		if !b.UnserializeAttr(ps(w.Bytes())) {
			t.Fatalf("id %d: reading failed", c)
		}
		var w2 otb.PropWriteStream
		b.SerializeAttr(&w2)
		if !bytes.Equal(w.Bytes(), w2.Bytes()) {
			t.Errorf("id %d: round trip differs\n%x\n%x", c, w.Bytes(), w2.Bytes())
		}
		if b.IsTeleport() && b.Destination() != a.Destination() {
			t.Errorf("destination %v != %v", b.Destination(), a.Destination())
		}
	}
}

func TestHasPropertyAndDecayRules(t *testing.T) {
	g, _ := newTestGame(t)
	id := pick(t, g)
	it := mustItem(t, g, id.plain, 0)
	typ := it.Type()
	if it.HasProperty(MOVEABLE) != typ.Moveable {
		t.Error("MOVEABLE off the map = type")
	}
	it.SetLoadedFromMap(true)
	it.attrs.SetInt("uid", 9)
	if it.HasProperty(MOVEABLE) {
		t.Error("map item with uid is not moveable")
	}
	if it.HasProperty(IMMOVABLEBLOCKSOLID) != typ.BlockSolid {
		t.Error("IMMOVABLEBLOCKSOLID depends on whether the item type blocks movement")
	}
	d := mustItem(t, g, id.decays, 0)
	if d.CanDecay() {
		t.Error("item removed (no parent) does not decay")
	}
	tile := newTile(position.New(1, 1, 7), true, nil)
	tile.InternalAddItem(d)
	if !d.CanDecay() {
		t.Error("a tile item with decayTime and decayTo should decay")
	}
	d.SetLoadedFromMap(true)
	d.attrs.SetInt("uid", 1)
	if d.CanDecay() {
		t.Error("map item with uid does not decay")
	}
}

func TestCloneAndWeight(t *testing.T) {
	g, _ := newTestGame(t)
	id := pick(t, g)
	a := mustItem(t, g, id.stack, 12)
	a.attrs.SetString("k", "v")
	c := a.Clone()
	if c == a || c.ID != a.ID || c.ItemCount() != 12 {
		t.Errorf("clone: %+v", c)
	}
	if v, _ := c.attrs.String("k"); v != "v" {
		t.Error("clone without attributes")
	}
	c.attrs.SetString("k", "w")
	if v, _ := a.attrs.String("k"); v != "v" {
		t.Error("clone shares attributes")
	}

	typ := a.Type()
	if got, want := a.Weight(), float64(typ.Weight*float32(12)); got != want {
		t.Errorf("stackable weight = %v, expected %v", got, want)
	}
	box := mustItem(t, g, id.container, 0)
	inner := mustItem(t, g, id.container, 0)
	box.AddItem(inner)
	box.updateItemWeight(inner.Weight())
	leaf := mustItem(t, g, id.stack, 10)
	inner.AddItem(leaf)
	inner.updateItemWeight(leaf.Weight())
	if got, want := box.Weight(), float64(box.Type().Weight)+float64(inner.Type().Weight)+leaf.Weight(); math.Abs(got-want) > 1e-9 {
		t.Errorf("container weight = %v, expected %v", got, want)
	}
	if leaf.parentContainer() != inner || inner.parentContainer() != box || !leaf.IsRemoved() {
		t.Error("parents of container items (and removed: no tile)")
	}
	tile := newTile(position.New(1, 1, 7), true, nil)
	tile.InternalAddItem(box)
	if leaf.IsRemoved() || leaf.Tile() != tile {
		t.Error("item inside container in a tile is not removed")
	}
}

func TestUnserializeMapAllTypes(t *testing.T) {
	var a ItemAttributes
	b := (&blob{}).u16(4).
		str("name").u8(1).longStr("sword of testing").
		str("attack").u8(2).u32(0xFFFFFFFE).
		str("weight").u8(3).u32(math.Float32bits(12.5)).
		str("scriptprotected").u8(4, 1).
		bytes()
	if !a.UnserializeMap(ps(b)) {
		t.Fatal("UnserializeMap failed")
	}
	if v, ok := a.String("name"); !ok || v != "sword of testing" {
		t.Errorf("name = %q %v", v, ok)
	}
	if v, ok := a.Int("attack"); !ok || v != -2 {
		t.Errorf("attack = %d %v", v, ok)
	}
	if v, ok := a.Float("weight"); !ok || v != 12.5 {
		t.Errorf("weight = %v %v", v, ok)
	}
	if v, ok := a.Bool("scriptprotected"); !ok || !v {
		t.Errorf("scriptprotected = %v %v", v, ok)
	}
	if a.HasInt("name") || a.HasString("attack") {
		t.Error("wrong kind can't be read")
	}
	if a.Len() != 4 {
		t.Errorf("Len = %d", a.Len())
	}
}

func TestUnserializeMapQuirks(t *testing.T) {
	var a ItemAttributes
	if !a.UnserializeMap(ps(nil)) || a.m != nil {
		t.Error("empty buffer must give true without creating the map")
	}
	if !a.UnserializeMap(ps([]byte{0x01})) || a.m != nil {
		t.Error("1 byte (without the whole count) also")
	}
	if !a.UnserializeMap(ps((&blob{}).u16(0).bytes())) || a.m == nil || a.Len() != 0 {
		t.Error("count 0 creates empty map")
	}
	var u ItemAttributes
	b := (&blob{}).u16(1).str("none").u8(uint8(attrNone)).bytes()
	if !u.UnserializeMap(ps(b)) || u.Len() != 1 {
		t.Fatal("explicit NONE type should be accepted")
	}
	if v, ok := u.m["none"]; !ok || v.kind != attrNone {
		t.Errorf("NONE attribute expected, came %+v %v", v, ok)
	}
	if u.HasInt("none") || u.HasString("none") || u.HasFloat("none") || u.HasBool("none") {
		t.Error("NONE'S NOT OF ANY KIND")
	}
	for name, bad := range map[string]*blob{
		"missing type": (&blob{}).u16(1).str("truncated"),
		"invalid type": (&blob{}).u16(1).str("unknown").u8(9),
	} {
		var m ItemAttributes
		if m.UnserializeMap(ps(bad.bytes())) || m.Len() != 0 {
			t.Errorf("%s: map accepted or entered attribute", name)
		}
	}
	for name, trunc := range map[string][]byte{
		"key":         (&blob{}).u16(1).u8(5, 0, 'a').bytes(),
		"int":         (&blob{}).u16(1).str("a").u8(2, 1, 2).bytes(),
		"string":      (&blob{}).u16(1).str("a").u8(1).u32(10).u8('x').bytes(),
		"float":       (&blob{}).u16(1).str("a").u8(3, 0).bytes(),
		"bool":        (&blob{}).u16(1).str("a").u8(4).bytes(),
		"second item": (&blob{}).u16(2).str("a").u8(4, 1).bytes(),
	} {
		var x ItemAttributes
		if x.UnserializeMap(ps(trunc)) {
			t.Errorf("truncated %s should fail", name)
		}
	}
}

func TestItemDescriptionReadablePunctuation(t *testing.T) {
	g, _ := newTestGame(t)
	item := mustItem(t, g, pick(t, g).plain, 0)
	item.attrs.SetString("name", "notice")
	typ := items.ItemType{Name: "notice", AllowDistRead: true}
	for _, tc := range []struct {
		name, text, want string
		distance         int32
	}{
		{"no text", "", "notice.\nNothing is written on it.", 1},
		{"no punctuation", "Keep out", "notice.\nYou read: Keep out.", 4},
		{"question mark", "Anyone here?", "notice.\nYou read: Anyone here?", 4},
		{"exclamation mark", "Keep out!", "notice.\nYou read: Keep out!", 4},
		{"period", "The end.", "notice.\nYou read: The end.", 4},
		{"too far", "Keep out!", "notice.\nYou are too far away to read it.", 5},
	} {
		t.Run(tc.name, func(t *testing.T) {
			item.attrs.SetString("text", tc.text)
			if got := g.itemDescription(&typ, tc.distance, item, -1, false); got != tc.want {
				t.Errorf("description = %q, want %q", got, tc.want)
			}
		})
	}
}

func TestItemDescriptionPreservesLineBreakForEmptyPlayerName(t *testing.T) {
	g, _ := newTestGame(t)
	item := mustItem(t, g, pick(t, g).plain, 0)
	item.setParentPlayer(&Player{})
	item.attrs.SetString("name", "notice")
	item.attrs.SetString("description", "|PLAYERNAME|")
	typ := items.ItemType{Name: "notice"}

	if got, want := g.itemDescription(&typ, 1, item, -1, false), "notice.\n"; got != want {
		t.Errorf("description = %q, want %q", got, want)
	}
}

func TestSerializeMapBytesAndOrder(t *testing.T) {
	var a ItemAttributes
	a.SetInt("zeta", 1)
	a.SetString("alpha", "hi")
	a.SetBool("beta", true)
	a.SetFloat("gamma", 1)
	var w otb.PropWriteStream
	a.SerializeMap(&w)
	want := (&blob{}).u16(4).
		str("alpha").u8(1).longStr("hi").
		str("beta").u8(4, 1).
		str("gamma").u8(3).u32(math.Float32bits(1)).
		str("zeta").u8(2).u32(1).
		bytes()
	if !bytes.Equal(w.Bytes(), want) {
		t.Errorf("blob =\n%x\nexpected\n%x", w.Bytes(), want)
	}
	var b ItemAttributes
	if !b.UnserializeMap(ps(w.Bytes())) || b.Len() != 4 {
		t.Fatal("round trip failed")
	}
	var w2 otb.PropWriteStream
	b.SerializeMap(&w2)
	if !bytes.Equal(w.Bytes(), w2.Bytes()) {
		t.Error("serialization is not stable")
	}
	var n ItemAttributes
	n.set("k", attribute{})
	var wn otb.PropWriteStream
	n.SerializeMap(&wn)
	if !bytes.Equal(wn.Bytes(), (&blob{}).u16(1).str("k").u8(0).bytes()) {
		t.Errorf("NONE = %x", wn.Bytes())
	}
}

func TestAttributesCloneIsIndependent(t *testing.T) {
	var a ItemAttributes
	a.SetInt("k", 1)
	c := a.clone()
	c.SetInt("k", 2)
	if v, _ := a.Int("k"); v != 1 {
		t.Error("clone shares the map")
	}
	var empty ItemAttributes
	if e := empty.clone(); e.m != nil {
		t.Error("empty clone should run out of map")
	}
	a.Erase("k")
	a.Erase("naoexiste")
	if a.Len() != 0 {
		t.Error("Erase")
	}
}

var _ = items.GroupNone

func syntheticOutfits(t *testing.T, requirement string) *datapack.Outfits {
	t.Helper()
	xml := `<?xml version="1.0"?><outfits><outfit id="1"><list gender="1" lookType="128" addons="0" requirement="` + requirement + `">` +
		`<absorb percentFire="10"/><reflect percentFire="50" chanceFire="100"/></list></outfit></outfits>`
	path := filepath.Join(t.TempDir(), "outfits.xml")
	if err := os.WriteFile(path, []byte(xml), 0o600); err != nil {
		t.Fatal(err)
	}
	o, _, err := datapack.LoadOutfits(path)
	if err != nil {
		t.Fatal(err)
	}
	return o
}

func TestStateTextWindowOnUse(t *testing.T) {
	e := stateScenario(t, "", time.Date(2026, 11, 23, 6, 0, 0, 0, time.UTC))
	s := e.s
	s.must(func() {
		g := s.g
		alice := g.PlayerByName("Alice")
		letter := placeItem(t, g, pos(111, 105, 7), 2597)
		letter.attrs.SetString("text", "oi")
		mark := len(e.cl["Alice"].events())
		if rv := g.internalUseItem(alice, pos(111, 105, 7), 0, letter, 0); rv != enums.RET_NOERROR {
			t.Fatalf("use card: %v", rv)
		}
		if got := only(since(e.cl["Alice"], mark), "textwin:"); fmt.Sprint(got) != "[textwin:1:2597:512:true:oi]" {
			t.Errorf("0x96 of the recordable card (conv: maxTextLen 512 u16): %v", got)
		}
		if w, id, max := alice.getWriteItem(); w != letter || id != 1 || max != 512 {
			t.Errorf("writeItem %v id=%d max=%d", w == letter, id, max)
		}
		stamped := placeItem(t, g, pos(111, 105, 7), 2598)
		mark = len(e.cl["Alice"].events())
		if rv := g.internalUseItem(alice, pos(111, 105, 7), 0, stamped, 0); rv != enums.RET_NOERROR {
			t.Fatalf("use stamped card: %v", rv)
		}
		if got := only(since(e.cl["Alice"], mark), "textwin:"); fmt.Sprint(got) != "[textwin:2:2598:0:false:]" {
			t.Errorf("0x96 only readable card: %v", got)
		}
		if w, id, max := alice.getWriteItem(); w != nil || id != 2 || max != 0 {
			t.Errorf("setWriteItem(NULL) climbs the counter and clears the item: %v id=%d max=%d", w != nil, id, max)
		}
		sword := placeItem(t, g, pos(111, 105, 7), 2376)
		if rv := g.internalUseItem(alice, pos(111, 105, 7), 0, sword, 0); rv != enums.RET_CANNOTUSETHISOBJECT {
			t.Errorf("textless item: %v", rv)
		}
		if _, id, _ := alice.getWriteItem(); id != 2 {
			t.Errorf("item without text does not touch the counter: %d", id)
		}
	})
}

func TestStateWriteItemSixSteps(t *testing.T) {
	e := stateScenario(t, "", time.Date(2026, 11, 23, 6, 0, 0, 0, time.UTC))
	s := e.s
	s.must(func() {
		g := s.g
		alice, bob := g.PlayerByName("Alice"), g.PlayerByName("Bob")
		letter := mustItem(t, g, 2597, 1)
		if rv, _ := g.AddPlayerItem(alice, letter, false, SLOT_LEFT); rv != enums.RET_NOERROR {
			t.Fatalf("card in hand: %v", rv)
		}
		open := func(it *Item) uint32 {
			g.internalUseItem(alice, alice.Position(), 0, it, 0)
			_, id, _ := alice.getWriteItem()
			return id
		}
		cancels := func(mark int) []string { return only(since(e.cl["Alice"], mark), "cancel:") }
		id := open(letter)
		e.h.calls, e.order = nil, nil
		mark := len(e.cl["Alice"].events())

		g.PlayerWriteItem(alice.id, id+1, "x")
		g.PlayerWriteItem(alice.id, id, strings.Repeat("a", 513))
		if len(cancels(mark)) != 0 || len(e.h.calls) != 0 || letter.text() != "" {
			t.Errorf("step 1: %v %v %q", cancels(mark), e.h.calls, letter.text())
		}
		if rv := g.internalTeleport(&bob.Creature, nil, pos(111, 105, 7), true, 0, true); rv != enums.RET_NOERROR {
			t.Fatalf("Bob next to Alice (range 1×1 passes; only the bar owner): %v", rv)
		}
		bob.setWriteItem(letter, 512)
		_, bid, _ := bob.getWriteItem()
		bmark := len(e.cl["Bob"].events())
		g.PlayerWriteItem(bob.id, bid, "roubo")
		far := placeItem(t, g, pos(114, 105, 7), 2597)
		alice.setWriteItem(far, 512)
		_, fid, _ := alice.getWriteItem()
		g.PlayerWriteItem(alice.id, fid, "longe")
		gone := placeItem(t, g, pos(111, 105, 7), 2597)
		alice.setWriteItem(gone, 512)
		_, gid, _ := alice.getWriteItem()
		g.internalRemoveItem(gone, -1)
		g.PlayerWriteItem(alice.id, gid, "sumiu")
		if !e.cl["Bob"].has("cancel:Sorry, not possible.") || len(only(since(e.cl["Bob"], bmark), "cancel:")) != 1 ||
			len(cancels(mark)) != 2 || len(e.h.calls) != 0 || letter.text() != "" || far.text() != "" {
			t.Errorf("step 2: bob=%v alice=%v calls=%v", only(since(e.cl["Bob"], bmark), "cancel:"), cancels(mark), e.h.calls)
		}
		alice.setWriteItem(nil, 0)
		_, nid, _ := alice.getWriteItem()
		mark = len(e.cl["Alice"].events())
		g.PlayerWriteItem(alice.id, nid, "")
		if len(cancels(mark)) != 1 {
			t.Errorf("item nulo: %v", cancels(mark))
		}

		id = open(letter)
		e.h.calls, e.order = nil, nil
		e.h.textEdit = func(*Player, *Item, string) bool { return false }
		g.PlayerWriteItem(alice.id, id, "novo")
		if letter.text() != "" || fmt.Sprint(e.h.calls) != "[textedit:Alice:2597:novo]" {
			t.Errorf("step 3: %q %v", letter.text(), e.h.calls)
		}
		if w, wid, _ := alice.getWriteItem(); w != letter || wid != id {
			t.Error("textedit denied lets writeItem as it is")
		}
		e.wantOrder(t, "denied", "write:checked")
		e.h.textEdit = nil

		e.cl["Alice"].verbose = false
		var sawWriteItem bool
		g.trace = func(step string) {
			e.order = append(e.order, step)
			if step == "write:transform" {
				w, _, _ := alice.getWriteItem()
				sawWriteItem = w != nil
			}
		}
		e.vs.now = utcMs(2026, 11, 23, 6, 0, 10)
		g.PlayerWriteItem(alice.id, id, "Fulano\nThais")
		if letter.text() != "Fulano\nThais" || letter.writer() != "Alice" || int64(letter.date()) != utcMs(2026, 11, 23, 6, 0, 10)/1000 {
			t.Errorf("step 4: text=%q writer=%q date=%d", letter.text(), letter.writer(), letter.date())
		}
		if w, wid, max := alice.getWriteItem(); w != nil || wid != id+1 || max != 0 {
			t.Errorf("step 6: writeItem %v id=%d (expected %d)", w != nil, wid, id+1)
		}
		if !sawWriteItem {
			t.Error("transformItem (step 5) runs before setWriteItem(NULL) (step 6)")
		}
		e.wantOrder(t, "saved", "write:checked", "write:textedit", "write:stored", "write:transform")
		id = open(letter)
		e.vs.now = utcMs(2026, 11, 23, 6, 5, 0)
		g.PlayerWriteItem(alice.id, id, "Fulano\nThais")
		if int64(letter.date()) != utcMs(2026, 11, 23, 6, 0, 10)/1000 || letter.writer() != "Alice" {
			t.Errorf("equal text did not re-record: date %d", letter.date())
		}
		id = open(letter)
		g.PlayerWriteItem(alice.id, id, "Outro")
		if letter.text() != "Outro" || int64(letter.date()) != utcMs(2026, 11, 23, 6, 5, 0)/1000 {
			t.Errorf("new text: %q %d", letter.text(), letter.date())
		}
		id = open(letter)
		g.PlayerWriteItem(alice.id, id, "")
		if letter.text() != "" || letter.writer() != "" || letter.date() != 0 {
			t.Errorf("empty text deletes all: %q %q %d", letter.text(), letter.writer(), letter.date())
		}
		paper := mustItem(t, g, 1947, 1)
		g.AddPlayerItem(alice, paper, false, SLOT_RIGHT)
		id = open(paper)
		g.PlayerWriteItem(alice.id, id, "escrito")
		if now := alice.inventory[SLOT_RIGHT]; now == nil || now.ID != 1954 || now.text() != "escrito" {
			t.Errorf("writeOnceItemId: %v", now)
		}
	})
}

// Loading blocking ground creates a static tile with an empty item list.
func TestCreaturesRejectBlockingGroundWithoutItems(t *testing.T) {
	for _, tc := range []struct {
		name          string
		isNPC         bool
		waterX        uint16
		clearPosition position.Position
	}{
		{"player", false, 160, pos(161, 100, 7)},
		{"NPC", true, 162, pos(106, 105, 7)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var s *scenario
			var def *datapack.NpcType
			if tc.isNPC {
				s = newScenario(t, "")
				def = loadCommerceNPC(t)
			} else {
				s, _ = combatScenario(t, "", cfx{"Alice", pos(110, 105, 7), 4})
			}
			s.must(func() {
				g := s.g
				const water = uint16(4608)
				var creature *Creature
				if tc.isNPC {
					g.NPCLoader = func(string, string) (*datapack.NpcType, error) { return def, nil }
					npcID, _ := g.CreateNPC(def.Key(), pos(105, 105, 7))
					creature = g.CreatureByID(npcID)
					if creature == nil || creature.npc == nil {
						t.Fatal("missing NPC")
					}
				} else {
					creature = &s.pl("Alice").Creature
					if !g.Items.Get(int32(water)).BlockSolid || !g.Items.Get(int32(water)).IsGroundTile() {
						t.Fatal("4608 must be blocking ground")
					}
				}

				waterPosition := pos(tc.waterX, 100, 7)
				if err := g.LoadTile(waterPosition, 0, 0, []otbm.ItemData{{ID: water}}); err != nil {
					t.Fatal(err)
				}
				sea := g.Map.TileAt(waterPosition)
				if sea.IsDynamic() || len(sea.items) != 0 || !sea.HasFlag(TILESTATE_BLOCKSOLID) {
					t.Fatalf("water tile must be static, empty and BLOCKSOLID: dynamic=%v items=%d", sea.IsDynamic(), len(sea.items))
				}
				for _, flags := range []uint32{0, FLAG_IGNOREBLOCKITEM, FLAG_PATHFINDING} {
					if rv := sea.queryAddCreature(creature, flags); rv != enums.RET_NOTPOSSIBLE {
						t.Errorf("water entry (flags %d): queryAdd=%d, want %d", flags, rv, enums.RET_NOTPOSSIBLE)
					}
				}
				if !tc.isNPC {
					if err := g.LoadTile(tc.clearPosition, 0, 0, []otbm.ItemData{{ID: s.ids.ground}}); err != nil {
						t.Fatal(err)
					}
				}
				if rv := g.Map.TileAt(tc.clearPosition).queryAddCreature(creature, 0); rv != enums.RET_NOERROR {
					t.Errorf("clear ground: queryAdd=%d, want %d", rv, enums.RET_NOERROR)
				}
			})
		})
	}
}

const useCfg = "timeBetweenActions = 500\ntimeBetweenExActions = 1000\n"

func wireActions(s *scenario) {
	g := s.g
	s.scripts.hasAction = func(it *Item) bool {
		switch it.ID {
		case 1213, 1214, 1945, 1946:
			return true
		}
		return false
	}
	s.scripts.useItem = func(p *Player, it *Item, pos position.PositionEx, cid uint32) bool {
		switch it.ID {
		case 1213:
			g.TransformItem(it, 1214, -1)
		case 1214:
			g.TransformItem(it, 1213, -1)
		case 1945:
			g.StartDecay(g.TransformItem(it, 1946, -1))
		case 1946:
			g.StartDecay(g.TransformItem(it, 1945, -1))
		default:
			return false
		}
		return true
	}
	s.scripts.equipItems = map[uint16]bool{2195: true, 2169: true, 2206: true}
	s.scripts.onEquip = func(p *Player, it *Item, slot Slot, check bool) bool {
		if !s.scripts.equipItems[it.ID] {
			return true
		}
		return g.EquipItem(p.id, it, slot, check, WieldReq{Vocations: map[int32]bool{}})
	}
	s.scripts.onDeEquip = func(p *Player, it *Item, slot Slot, removal bool) bool {
		if !s.scripts.equipItems[it.ID] {
			return true
		}
		return g.DeEquipItem(p.id, it, slot, removal)
	}
}

func placeItem(t *testing.T, g *Game, at position.Position, id uint16) *Item {
	t.Helper()
	it := mustItem(t, g, id, 0)
	g.Map.TileAt(at).InternalAddItem(it)
	return it
}

func SlotOf(g *Game, it *Item) Slot {
	w := Slot(it.Type().WieldPosition)
	if w == SLOT_HAND || w == 0 {
		return SLOT_RING
	}
	return w
}
