// SPDX-License-Identifier: GPL-3.0-or-later

package protogame

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/bitebait/otz/internal/enums"
	"github.com/bitebait/otz/internal/items"
	"github.com/bitebait/otz/internal/netmsg"
	"github.com/bitebait/otz/internal/otbm"
	"github.com/bitebait/otz/internal/position"
	"github.com/bitebait/otz/internal/world"
)

func TestUpdateTileAndUnknownOpcodes(t *testing.T) {
	e, c := acceptedEnv(t, false)
	c.sendOp(0xC9, 1, 0, 2, 0, 7)
	e.none()
	botPath := filepath.Join(e.logs, "bots", "Hero.log")
	if err := os.MkdirAll(filepath.Dir(botPath), 0o755); err != nil {
		t.Fatal(err)
	}
	// The earlier speech line keeps the legacy item date. Log lines use the padded clock.
	const speech = "[3/1/2024 4:5:6] Hero: hello\n"
	if err := os.WriteFile(botPath, []byte(speech), 0o644); err != nil {
		t.Fatal(err)
	}
	e.now = time.Date(2024, time.January, 3, 4, 5, 6, 0, time.UTC)
	c.sendOp(0x01)
	e.none()
	c.sendOp(0x1E)
	if got := e.next(); got != "Ping(5)" {
		t.Fatalf("got %s", got)
	}
	if got := e.post.take(); len(got) != 1 || got[0] != "post" {
		t.Fatalf("with the option disabled, expected only the task of the ping: %v", got)
	}
	adm, err := os.ReadFile(filepath.Join(e.logs, "admin.log"))
	if err != nil {
		t.Fatal(err)
	}
	const wantAdmin = "[03/01/2024 04:05:06] (Notice - void ProtocolGame::parsePacket(NetworkMessage&)) PLAYER: Hero sent unknown byte: 0x01"
	// The newline on both sides rejects a prefix and a last line that was not terminated.
	if !strings.Contains("\n"+string(adm), "\n"+wantAdmin+"\n") {
		t.Fatalf("admin.log = %q", adm)
	}
	if strings.Contains(string(adm), "sent unknown byte: 0x01\n\n") || strings.Contains(string(adm), "unknown byte: 0x1\n") {
		t.Fatalf("admin.log = %q", adm)
	}
	bot, err := os.ReadFile(botPath)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(bot), "Received byte 0x01") || strings.Count(string(bot), "Received byte") != 1 {
		t.Fatalf("bots/Hero.log = %q", bot)
	}
	body := string(bot)
	if !strings.HasPrefix(body, speech) {
		t.Fatalf("speech record lost: %q", body)
	}
	extra := strings.TrimPrefix(body, speech)
	if extra != "[03/01/2024 04:05:06] Received byte 0x01\n" {
		t.Fatalf("bots/Hero.log record = %q", extra)
	}
	if strings.Count(extra, "\n") != 1 || !strings.HasSuffix(extra, "\n") ||
		strings.Count(extra, "[") != 1 || strings.Count(extra, "Received byte 0x01") != 1 ||
		strings.Contains(extra, "Received byte 0x1\n") {
		t.Fatalf("bots/Hero.log record = %q", extra)
	}
}

func TestSendUpdateTile(t *testing.T) {
	pos := position.Position{X: 100, Y: 200, Z: 7}
	h := loginHero(t, pos, 100, 101, 200, 200)
	tc, ok := h.client.(sessionUpdateSender)
	if !ok {
		t.Fatal("client without the methods of the batch 4a")
	}
	east := position.Position{X: 101, Y: 200, Z: 7}
	h.onQueue(func() {
		tc.SendUpdateTile(h.game.Map.TileAt(east), east)
		tc.SendUpdateTile(nil, position.Position{X: 105, Y: 203, Z: 7})
		far := position.Position{X: 140, Y: 200, Z: 7}
		tc.SendUpdateTile(nil, far)
		tc.SendUpdateTile(h.game.Map.TileAt(east), far)
	})
	eq(t, "frame", h.c.readPayload(), join(
		[]byte{0x69, 101, 0, 200, 0, 7}, cid(h.ground), []byte{0x00, 0xFF},
		[]byte{0x69, 105, 0, 203, 0, 7, 0x01, 0xFF},
	)...)
}

func TestTileItemPacketsStackposLimit(t *testing.T) {
	_, game, _, _, down := newMapSession(t)
	it := game.CreateItem(down.ID, 1)
	pos := position.Position{X: 100, Y: 200, Z: 7}
	p := []byte{100, 0, 200, 0, 7}
	for _, c := range []struct {
		name string
		put  func(m *netmsg.OutputMessage, stack uint32)
		want []byte
	}{
		{"0x6A", func(m *netmsg.OutputMessage, st uint32) { putAddTileItem(m, pos, st, it) }, join([]byte{0x6A}, p, []byte{9}, cid(down))},
		{"0x6B", func(m *netmsg.OutputMessage, st uint32) { putUpdateTileItem(m, pos, st, it) }, join([]byte{0x6B}, p, []byte{9}, cid(down))},
		{"0x6C", func(m *netmsg.OutputMessage, st uint32) { putRemoveTileItem(m, pos, st) }, join([]byte{0x6C}, p, []byte{9})},
	} {
		eq(t, c.name+" stackpos 9", payload(func(m *netmsg.OutputMessage) { c.put(m, 9) }), c.want...)
		eq(t, c.name+" stackpos 10", payload(func(m *netmsg.OutputMessage) { c.put(m, 10) }))
		eq(t, c.name+" stackpos 255", payload(func(m *netmsg.OutputMessage) { c.put(m, 255) }))
	}
}

func TestGameClientMapStatusAndQuestUpdates(t *testing.T) {
	pos := position.Position{X: 100, Y: 200, Z: 7}
	h := loginHero(t, pos, 100, 100, 200, 200)
	h.onQueue(func() {
		cl := h.client.(*Session)
		cl.SendCreatureShield(h.game.CreatureByID(h.pid))
		cl.SendCreatureImpassable(h.game.CreatureByID(h.pid))
		cl.SendVIP(0xFEDCBA98, "Bob", false)
		cl.SendVIPLogIn(0xFEDCBA98)
		cl.SendVIPLogOut(0xFEDCBA98)
		cl.SendTutorial(0xF2)
		cl.SendMapMarker(pos, 0x83, "X")
		cl.SendQuestLog([]world.QuestEntry{{ID: 0x8765, Name: "A", Complete: true}})
		cl.SendQuestLine(0x8765, []world.QuestMission{{Name: "B", Description: "C"}})
	})
	want := join([]byte{0x91}, h.id, []byte{0, 0x92}, h.id, []byte{0},
		[]byte{0xD2, 0x98, 0xBA, 0xDC, 0xFE, 3, 0, 'B', 'o', 'b', 0},
		[]byte{0xD3, 0x98, 0xBA, 0xDC, 0xFE, 0xD4, 0x98, 0xBA, 0xDC, 0xFE},
		[]byte{0xDC, 0xF2, 0xDD, 100, 0, 200, 0, 7, 0x83, 1, 0, 'X'},
		[]byte{0xF0, 1, 0, 0x65, 0x87, 1, 0, 'A', 1, 0xF1, 0x65, 0x87, 1, 1, 0, 'B', 1, 0, 'C'})
	eq(t, "shield, collision, VIP, tutorial, marker and quests", h.c.readPayload(), want...)
}

const refItems = "../../reference/3777/data/items"

var (
	catOnce sync.Once
	catVal  *items.Catalog
	catErr  error
)

func realCatalog(t testing.TB) *items.Catalog {
	t.Helper()
	if _, err := os.Stat(filepath.Join(refItems, "items.otb")); err != nil {
		t.Skip("reference/missing 3777")
	}
	catOnce.Do(func() {
		catVal, _, catErr = items.Load(filepath.Join(refItems, "items.otb"), filepath.Join(refItems, "items.xml"),
			items.Options{SkipItemsVersion: true})
	})
	if catErr != nil {
		t.Fatal(catErr)
	}
	return catVal
}

func pickTypes(t testing.TB, cat *items.Catalog) (ground, top, down *items.ItemType) {
	t.Helper()
	cat.ForEach(func(it *items.ItemType) {
		if it.ID < 100 || it.Stackable || it.IsSplash() || it.IsFluidContainer() || it.ClientID == 0 {
			return
		}
		switch {
		case ground == nil && it.IsGroundTile() && !it.BlockSolid:
			ground = it
		case top == nil && it.AlwaysOnTop && !it.IsGroundTile():
			top = it
		case down == nil && !it.AlwaysOnTop && !it.IsGroundTile() && it.Moveable && it.Group == items.GroupNone:
			down = it
		}
	})
	if ground == nil || top == nil || down == nil {
		t.Fatal("the catalog does not have the types of item that the test needs")
	}
	return
}

func cid(it *items.ItemType) []byte { return []byte{byte(it.ClientID), byte(it.ClientID >> 8)} }

func join(parts ...[]byte) []byte { return bytes.Join(parts, nil) }

func loadFlat(t *testing.T, g *world.Game, ground *items.ItemType, x0, x1, y0, y1, z uint16) {
	t.Helper()
	for x := x0; x <= x1; x++ {
		for y := y0; y <= y1; y++ {
			if err := g.LoadTile(position.Position{X: x, Y: y, Z: z}, 0, 0, []otbm.ItemData{{ID: ground.ID}}); err != nil {
				t.Fatal(err)
			}
		}
	}
}

func newMapSession(t *testing.T) (*Session, *world.Game, *items.ItemType, *items.ItemType, *items.ItemType) {
	t.Helper()
	cat := realCatalog(t)
	ground, top, down := pickTypes(t, cat)
	g := world.NewGame(cat, nil)
	return &Session{d: &Deps{Game: g}}, g, ground, top, down
}

func TestMapDescriptionRuns(t *testing.T) {
	s, g, ground, _, _ := newMapSession(t)
	for _, p := range []position.Position{{X: 100, Y: 200, Z: 7}, {X: 101, Y: 201, Z: 7}} {
		if err := g.LoadTile(p, 0, 0, []otbm.ItemData{{ID: ground.ID}}); err != nil {
			t.Fatal(err)
		}
	}
	m := netmsg.GetOutputMessage()
	defer m.Release()
	s.putMapDescription(m, 100, 200, 7, 2, 2)
	// Floor 7 has two gaps. Floors 6 through 0 add 28 trailing empty tiles.
	want := join(cid(ground), []byte{0x02, 0xFF}, cid(ground), []byte{0x1C, 0xFF})
	if !bytes.Equal(m.Payload(), want) {
		t.Fatalf("\n got % x\nwant % x", m.Payload(), want)
	}

	m2 := netmsg.GetOutputMessage()
	defer m2.Release()
	g2 := world.NewGame(realCatalog(t), nil)
	if err := g2.LoadTile(position.Position{X: 100, Y: 200, Z: 9}, 0, 0, []otbm.ItemData{{ID: ground.ID}}); err != nil {
		t.Fatal(err)
	}
	s2 := &Session{d: &Deps{Game: g2}}
	s2.putMapDescription(m2, 100, 200, 9, 1, 1)
	// A skip count starts at -1, so two empty tiles before the first entry encode as 1.
	want2 := join([]byte{0x01, 0xFF}, cid(ground), []byte{0x02, 0xFF})
	if !bytes.Equal(m2.Payload(), want2) {
		t.Fatalf("basement\n got % x\nwant % x", m2.Payload(), want2)
	}
}

func TestMapFloorWrapsCoordinates(t *testing.T) {
	s, g, ground, _, _ := newMapSession(t)
	if err := g.LoadTile(position.Position{X: 1, Y: 200, Z: 7}, 0, 0, []otbm.ItemData{{ID: ground.ID}}); err != nil {
		t.Fatal(err)
	}
	want := []byte{0x67, 0, 0, 0xFF}
	for _, tc := range []struct{ x, y, offset int32 }{
		{1, 200, 0},
		{65537, 200, 0},
		{1, 200 - 65536, 0},
		{65535, 198, 2},
	} {
		m := netmsg.GetOutputMessage()
		skip := int32(-1)
		s.putFloorDescription(m, tc.x, tc.y, 7, 1, 1, tc.offset, &skip)
		s.finishFloor(m, skip)
		if got := m.Payload(); !bytes.Equal(got, want) {
			t.Errorf("floor at (%d, %d) with offset %d = %x, want %x", tc.x, tc.y, tc.offset, got, want)
		}
		m.Release()
	}
}

// A full skip run emits FF FF and resets the counter to -1.
func TestMapDescriptionLongRun(t *testing.T) {
	s, g, ground, _, _ := newMapSession(t)
	_ = g
	m := netmsg.GetOutputMessage()
	defer m.Release()
	s.putMapDescription(m, 100, 200, 7, 18, 14)
	var want []byte
	skip := -1
	for i := 0; i < 2016; i++ {
		skip++
		if skip == 0xFF {
			want = append(want, 0xFF, 0xFF)
			skip = -1
		}
	}
	if skip >= 0 {
		want = append(want, byte(skip), 0xFF)
	}
	if !bytes.Equal(m.Payload(), want) {
		t.Fatalf("\n got % x\nwant % x", m.Payload(), want)
	}
	_ = ground
}

func TestTileDescriptionOrderAndCap(t *testing.T) {
	s, g, ground, top, down := newMapSession(t)
	specs := []otbm.ItemData{{ID: ground.ID}, {ID: top.ID}}
	for i := 0; i < 12; i++ {
		specs = append(specs, otbm.ItemData{ID: down.ID})
	}
	pos := position.Position{X: 100, Y: 100, Z: 7}
	if err := g.LoadTile(pos, 0, 0, specs); err != nil {
		t.Fatal(err)
	}
	tile := g.Map.TileAt(pos)
	m := netmsg.GetOutputMessage()
	defer m.Release()
	s.putTileDescription(m, tile)

	want := cid(ground)
	for _, it := range tile.TopItems() {
		want = append(want, cid(it.Type())...)
	}
	if len(tile.TopItems()) != 1 || len(tile.DownItems()) != 12 {
		t.Fatalf("tile with %d items of top and %d low of", len(tile.TopItems()), len(tile.DownItems()))
	}
	for _, it := range tile.DownItems()[:8] {
		want = append(want, cid(it.Type())...)
	}
	if !bytes.Equal(m.Payload(), want) {
		t.Fatalf("\n got % x\nwant % x", m.Payload(), want)
	}
	s.putTileDescription(netmsg.GetOutputMessage(), nil)
}

func TestSelfMoveBytes(t *testing.T) {
	s, g, ground, _, _ := newMapSession(t)
	loadFlat(t, g, ground, 80, 130, 80, 130, 7)
	pos5 := func(x, y uint16, z byte) []byte { return []byte{byte(x), byte(x >> 8), byte(y), byte(y >> 8), z} }
	old := position.Position{X: 100, Y: 100, Z: 7}

	m := netmsg.GetOutputMessage()
	s.putSelfMove(m, position.Position{X: 101, Y: 100, Z: 7}, position.Position{X: 101, Y: 100, Z: 7}, old, 1, false)
	col := cid(ground)
	for i := 1; i < 14; i++ {
		col = append(col, 0x00, 0xFF)
		col = append(col, cid(ground)...)
	}
	col = append(col, 0x62, 0xFF)
	want := join([]byte{0x6D}, pos5(100, 100, 7), []byte{0x01}, pos5(101, 100, 7), []byte{0x66}, col)
	if !bytes.Equal(m.Payload(), want) {
		t.Fatalf("east\n got % x\nwant % x", m.Payload(), want)
	}
	m.Release()

	m = netmsg.GetOutputMessage()
	s.putSelfMove(m, position.Position{X: 100, Y: 99, Z: 7}, position.Position{X: 100, Y: 99, Z: 7}, old, 0, false)
	row := cid(ground)
	for i := 1; i < 18; i++ {
		row = append(row, 0x00, 0xFF)
		row = append(row, cid(ground)...)
	}
	row = append(row, 0x7E, 0xFF)
	want = join([]byte{0x6D}, pos5(100, 100, 7), []byte{0x00}, pos5(100, 99, 7), []byte{0x65}, row)
	if !bytes.Equal(m.Payload(), want) {
		t.Fatalf("north\n got % x\nwant % x", m.Payload(), want)
	}
	m.Release()

	m = netmsg.GetOutputMessage()
	dst := position.Position{X: 100, Y: 100, Z: 7}
	s.putSelfMove(m, dst, dst, position.Position{X: 90, Y: 90, Z: 7}, 2, true)
	p := m.Payload()
	head := join([]byte{0x6C}, pos5(90, 90, 7), []byte{0x02, 0x64}, pos5(100, 100, 7))
	if !bytes.HasPrefix(p, head) {
		t.Fatalf("teleport\n got % x\nwant % x...", p[:len(head)], head)
	}
	// 18 × 14 tiles on floor 7, each separated by 00 FF.
	if got := bytes.Count(p[len(head):], cid(ground)); got < 252 {
		t.Fatalf("the map of the teleport has %d tiles, expected 252", got)
	}
	m.Release()

	// An invalid stack position refreshes the map without a removal opcode.
	m = netmsg.GetOutputMessage()
	s.putSelfMove(m, dst, dst, old, 10, false)
	if p := m.Payload(); len(p) == 0 || p[0] != 0x64 {
		t.Fatalf("stackpos 10: % x", p[:min(len(p), 8)])
	}
	m.Release()

	// Descending from 7 to 8 uses removal in place of movement, followed by 0xBF.
	m = netmsg.GetOutputMessage()
	s.putSelfMove(m, position.Position{X: 100, Y: 100, Z: 8}, position.Position{X: 100, Y: 100, Z: 8}, old, 1, false)
	p = m.Payload()
	if !bytes.HasPrefix(p, join([]byte{0x6C}, pos5(100, 100, 7), []byte{0x01, 0xBF})) {
		t.Fatalf("7 → 8\n got % x", p[:min(len(p), 12)])
	}
	m.Release()

	// Ascending from 8 to 7 uses movement followed by 0xBE.
	m = netmsg.GetOutputMessage()
	s.putSelfMove(m, old, position.Position{X: 100, Y: 100, Z: 7}, position.Position{X: 100, Y: 100, Z: 8}, 1, false)
	p = m.Payload()
	if !bytes.HasPrefix(p, join([]byte{0x6D}, pos5(100, 100, 8), []byte{0x01}, pos5(100, 100, 7), []byte{0xBE})) {
		t.Fatalf("8 → 7\n got % x", p[:min(len(p), 18)])
	}
	m.Release()
}

func TestCheckKnown(t *testing.T) {
	s := &Session{d: &Deps{Game: world.NewGame(nil, nil)}}
	for id := uint32(1); id <= 250; id++ {
		if known, removed := s.checkKnown(id); known || removed != 0 {
			t.Fatalf("id %d: known=%v removed=%d", id, known, removed)
		}
	}
	if known, _ := s.checkKnown(1); !known {
		t.Fatal("the id 1 was already known")
	}
	if s.known[len(s.known)-1] != 1 || s.known[0] != 2 {
		t.Fatalf("id 1 should have gone to the end: %v...%v", s.known[:2], s.known[len(s.known)-2:])
	}
	known, removed := s.checkKnown(251)
	if known || removed != 2 {
		t.Fatalf("251: known=%v removed=%d", known, removed)
	}
	if len(s.known) != 250 || s.known[0] != 3 || s.known[249] != 251 {
		t.Fatalf("list = %d ids, %d..%d", len(s.known), s.known[0], s.known[len(s.known)-1])
	}
}

func newGameFor(t *testing.T, cat *items.Catalog) *world.Game { return world.NewGame(cat, nil) }

func TestPutCreature(t *testing.T) {
	v := creatureView{
		ID: 0x10000001, Name: "Bob", Health: 50, MaxHealth: 100, Direction: 2,
		Outfit:     outfitView{Show: true, Outfit: enums.Outfit{LookType: 128, LookHead: 1, LookBody: 2, LookLegs: 3, LookFeet: 4, LookAddons: 3}},
		LightLevel: 7, LightColor: 0xD7, StepSpeed: 220, Skull: 1, Shield: 2, Emblem: 3, Blocking: true,
	}
	eq(t, "unknown", payload(func(m *netmsg.OutputMessage) { putCreature(m, v, false, 0xABCD) }),
		0x61, 0x00, 0xCD, 0xAB, 0x00, 0x00, 0x01, 0x00, 0x00, 0x10, 0x03, 0x00, 'B', 'o', 'b',
		0x32, 0x02, 0x80, 0x00, 1, 2, 3, 4, 3, 0x07, 0xD7, 0xDC, 0x00, 0x01, 0x02, 0x03, 0x01)
	eq(t, "known", payload(func(m *netmsg.OutputMessage) { putCreature(m, v, true, 0) }),
		0x62, 0x00, 0x01, 0x00, 0x00, 0x10,
		0x32, 0x02, 0x80, 0x00, 1, 2, 3, 4, 3, 0x07, 0xD7, 0xDC, 0x00, 0x01, 0x02, 0x01)
	h := v
	h.HideName, h.HideHealth, h.Outfit.Show = true, true, false
	eq(t, "hidden", payload(func(m *netmsg.OutputMessage) { putCreature(m, h, false, 0) }),
		0x61, 0x00, 0, 0, 0, 0, 0x01, 0x00, 0x00, 0x10, 0x00, 0x00,
		0x00, 0x02, 0, 0, 0, 0, 0x07, 0xD7, 0xDC, 0x00, 0x01, 0x02, 0x03, 0x01)
	ex := v
	ex.Outfit = outfitView{Show: true, Outfit: enums.Outfit{LookTypeEx: 2160}, ExClient: 0x0BD7}
	eq(t, "lookTypeEx", payload(func(m *netmsg.OutputMessage) { putOutfit(m, ex.Outfit) }), 0x00, 0x00, 0xD7, 0x0B)
	eq(t, "without outfit", payload(func(m *netmsg.OutputMessage) { putOutfit(m, outfitView{Show: true}) }), 0x00, 0x00, 0x00, 0x00)
}

func TestViewCanSee(t *testing.T) {
	my := position.Position{X: 100, Y: 100, Z: 7}
	at := func(x, y, z uint16) position.Position { return position.Position{X: x, Y: y, Z: z} }
	for _, c := range []struct {
		my, pos position.Position
		want    bool
	}{
		{my, at(92, 94, 7), true}, {my, at(91, 94, 7), false}, {my, at(92, 93, 7), false},
		{my, at(109, 107, 7), true}, {my, at(110, 107, 7), false}, {my, at(109, 108, 7), false},
		{my, at(100, 100, 8), false},
		{my, at(101, 101, 0), true},
		{my, at(92, 94, 0), false}, // The tilted viewport starts at X = 99.
		{my, at(99, 101, 0), true}, // On floor 0 the minimum offsets put X at 99 and Y at 101.
		{my, at(99, 100, 0), false},
		{at(100, 100, 10), at(100, 100, 12), true},
		{at(100, 100, 10), at(100, 100, 13), false},
		{at(100, 100, 10), at(100, 100, 8), true},
		{at(100, 100, 10), at(100, 100, 7), false},
	} {
		if got := viewCanSee(c.my, c.pos); got != c.want {
			t.Errorf("viewCanSee(%v, %v) = %v", c.my, c.pos, got)
		}
	}
}
