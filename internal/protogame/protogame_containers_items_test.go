// SPDX-License-Identifier: GPL-3.0-or-later

package protogame

import (
	"os"
	"path/filepath"
	"strconv"
	"testing"
	"testing/synctest"
	"time"

	"github.com/bitebait/otz/internal/dispatch"
	"github.com/bitebait/otz/internal/enums"
	"github.com/bitebait/otz/internal/items"
	"github.com/bitebait/otz/internal/netmsg"
	"github.com/bitebait/otz/internal/position"
	"github.com/bitebait/otz/internal/testclient"
	"github.com/bitebait/otz/internal/world"
)

func TestSendContainerInstanceCapacity(t *testing.T) {
	const lockerID = 2589
	xml := filepath.Join(t.TempDir(), "items.xml")
	if err := os.WriteFile(xml, []byte(`<items><item id="2589" name="custom locker">
		<attribute key="type" value="depot"/>
		<attribute key="containerSize" value="7"/>
	</item></items>`), 0600); err != nil {
		t.Fatal(err)
	}
	pos := position.Position{X: 100, Y: 200, Z: 7}
	h := loginHero(t, pos, 100, 100, 200, 200)
	catalog, _, err := items.Load(filepath.Join(refItems, "items.otb"), xml, items.Options{
		SkipItemsVersion: true, RandomizationPath: filepath.Join(refItems, "randomization.xml"),
	})
	if err != nil {
		t.Fatal(err)
	}
	if typ := catalog.Get(lockerID); !typ.IsDepot() || typ.MaxItems != 7 || typ.ClientID == 0 {
		t.Fatalf("custom catalog of the locker: type depot %t, limit %d, sprite %d", typ.IsDepot(), typ.MaxItems, typ.ClientID)
	}
	locker := world.NewGame(catalog, nil).CreateItem(lockerID, 1)

	var transformOK bool
	var ret enums.ReturnValue
	var added bool
	const amuletID, zeroID = 2198, 10015
	h.onQueue(func() {
		bag := h.game.CreateItem(1987, 1)
		parent := h.game.CreateItem(1988, 1)
		parent.AddItem(bag)
		for i := 0; i < 8; i++ {
			if ret, added := h.game.AddContainerItem(bag, h.game.CreateItem(amuletID, 1)); ret != enums.RET_NOERROR || !added {
				t.Errorf("insertion %d into the bag: return %v, inserted %t", i+1, ret, added)
			}
		}
		h.client.SendContainer(0, locker, false)
		h.client.SendContainer(1, bag, true)
		changed := h.game.TransformItem(bag, 1988, -1)
		transformOK = changed == bag && bag.ID == 1988
		if !transformOK {
			return
		}
		ret, added = h.game.AddContainerItem(bag, h.game.CreateItem(amuletID, 1))
		h.client.SendContainer(2, bag, true)
		h.client.SendContainer(3, h.game.CreateItem(1988, 1), false)
		// When the maximum size is zero, the capacity sent is the item count plus one.
		zero := h.game.CreateItem(zeroID, 1)
		h.client.SendContainer(4, zero, false)
		zero.AddItem(h.game.CreateItem(amuletID, 1))
		h.client.SendContainer(5, zero, false)
	})
	if !transformOK {
		t.Fatal("1987 → 1988 should transform the same instance")
	}
	if ret != enums.RET_CONTAINERNOTENOUGHROOM || added {
		t.Errorf("ninth insertion: return %v, inserted %t", ret, added)
	}

	name := func(s string) []byte { return append(le16(len(s)), s...) }
	bag, backpack := h.game.Items.Get(1987), h.game.Items.Get(1988)
	zero, amulet := h.game.Items.Get(zeroID), h.game.Items.Get(amuletID)
	var contents []byte
	for i := 0; i < 8; i++ {
		contents = append(contents, cid(amulet)...)
	}
	eq(t, "0x6E: locker, bag, transformed backpack and new backpack", h.c.readPayload(), join(
		[]byte{0x6E, 0}, cid(catalog.Get(lockerID)), name("custom locker"), []byte{30, 0, 0},
		[]byte{0x6E, 1}, cid(bag), name("bag"), []byte{8, 1, 8}, contents,
		[]byte{0x6E, 2}, cid(backpack), name("backpack"), []byte{8, 1, 8}, contents,
		[]byte{0x6E, 3}, cid(backpack), name("backpack"), []byte{20, 0, 0},
		[]byte{0x6E, 4}, cid(zero), name(zero.Name), []byte{1, 0, 0},
		[]byte{0x6E, 5}, cid(zero), name(zero.Name), []byte{2, 0, 1}, cid(amulet),
	)...)
}

// Item-use tasks expire while waiting for the dispatcher.
func TestUseItemTasksExpireQuietly(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		e, c := acceptedEnv(t, false)
		started, release := make(chan struct{}), make(chan struct{})
		e.q.Post(func() { close(started); <-release })
		<-started
		pos := []byte{100, 0, 200, 0, 7}
		c.sendOp(append(append([]byte{0x82}, pos...), 0x6B, 0x05, 2, 0)...)
		c.sendOp(append(append(append([]byte{0x83}, pos...), 0x6B, 0x05, 2), append(pos, 0x6B, 0x05, 1)...)...)
		c.sendOp(append(append([]byte{0x84}, pos...), 0x6B, 0x05, 2, 0x78, 0x56, 0x34, 0x12)...)
		time.Sleep(dispatch.TaskExpiration + 500*time.Millisecond)
		close(release)
		c.sendOp(0x1E)
		if got := e.next(); got != "Ping(5)" {
			t.Fatalf("got %s, expected only the ping (the expired uses are discarded)", got)
		}
		e.none()
	})
}

func TestPutItemReal(t *testing.T) {
	cat := realCatalog(t)
	g := newGameFor(t, cat)

	var stack, fluid *items.ItemType
	cat.ForEach(func(it *items.ItemType) {
		switch {
		case stack == nil && it.Stackable && it.ClientID != 0 && it.ID >= 100:
			stack = it
		case fluid == nil && it.IsFluidContainer() && it.ClientID != 0 && it.ID >= 100:
			fluid = it
		}
	})
	if stack == nil || fluid == nil {
		t.Fatal("the catalog has no stackable and fluid")
	}

	si := g.CreateItem(stack.ID, 5)
	eq(t, "stackable", payload(func(m *netmsg.OutputMessage) { putItem(m, si) }), byte(stack.ClientID), byte(stack.ClientID>>8), 5)

	fi := g.CreateItem(fluid.ID, 0)
	fi.SetFluidType(2)
	eq(t, "fluid", payload(func(m *netmsg.OutputMessage) { putItem(m, fi) }), byte(fluid.ClientID), byte(fluid.ClientID>>8), 0x05)

	pos := position.Position{X: 100, Y: 200, Z: 7}
	head := []byte{0x00, 0x64, 0x00, 0xC8, 0x00, 0x07, 0x03}
	eq(t, "AddTileItem", payload(func(m *netmsg.OutputMessage) { putAddTileItem(m, pos, 3, si) }),
		append(append([]byte{0x6A}, head[1:]...), byte(stack.ClientID), byte(stack.ClientID>>8), 5)...)
	eq(t, "UpdateTileItem", payload(func(m *netmsg.OutputMessage) { putUpdateTileItem(m, pos, 3, si) }),
		append(append([]byte{0x6B}, head[1:]...), byte(stack.ClientID), byte(stack.ClientID>>8), 5)...)
	eq(t, "AddTileItem stackpos 10", payload(func(m *netmsg.OutputMessage) { putAddTileItem(m, pos, 10, si) }))
	eq(t, "inventory", payload(func(m *netmsg.OutputMessage) { putInventoryItem(m, 4, si) }),
		0x78, 0x04, byte(stack.ClientID), byte(stack.ClientID>>8), 5)
}

func bagType(t *testing.T) *items.ItemType {
	t.Helper()
	var bag *items.ItemType
	realCatalog(t).ForEach(func(it *items.ItemType) {
		if bag == nil && it.ID >= 100 && it.IsContainer() && it.ClientID != 0 && it.MaxItems >= 8 && it.MaxItems < 200 {
			bag = it
		}
	})
	if bag == nil {
		t.Fatal("the catalog has no container")
	}
	return bag
}

func TestContainerPackets(t *testing.T) {
	bag := bagType(t)
	pos := position.Position{X: 100, Y: 200, Z: 7}
	h := loginHero(t, pos, 100, 100, 200, 200)
	cc, ok := h.client.(sessionUpdateSender)
	if !ok {
		t.Fatal("client without the methods of the batch 4a")
	}
	var stackable *items.ItemType
	realCatalog(t).ForEach(func(it *items.ItemType) {
		if stackable == nil && it.Stackable && it.ClientID != 0 && it.ID >= 100 {
			stackable = it
		}
	})
	h.onQueue(func() {
		b := h.game.CreateItem(bag.ID, 1)
		b.AddItem(h.game.CreateItem(h.down.ID, 1))
		b.AddItem(h.game.CreateItem(stackable.ID, 5))
		nm := h.game.CreateItem(bag.ID, 1)
		nm.Attributes().SetString("name", "meu saco")
		emptyName := h.game.CreateItem(bag.ID, 1)
		emptyName.Attributes().SetString("name", "")
		cc.SendContainer(3, b, false)
		cc.SendContainer(15, nm, true)
		cc.SendContainer(4, emptyName, false)
		cc.SendCloseContainer(3)
		cc.SendAddContainerItem(3, h.game.CreateItem(stackable.ID, 7))
		cc.SendUpdateContainerItem(3, 1, h.game.CreateItem(stackable.ID, 9))
		cc.SendRemoveContainerItem(3, 0)
	})
	name := func(s string) []byte { return append(le16(len(s)), s...) }
	eq(t, "frame", h.c.readPayload(), join(
		[]byte{0x6E, 3}, cid(bag), name(bag.Name), []byte{byte(bag.MaxItems), 0, 2}, cid(h.down), cid(stackable), []byte{5},
		[]byte{0x6E, 15}, cid(bag), name("meu saco"), []byte{byte(bag.MaxItems), 1, 0},
		[]byte{0x6E, 4}, cid(bag), name(""), []byte{byte(bag.MaxItems), 0, 0},
		[]byte{0x6F, 3},
		[]byte{0x70, 3}, cid(stackable), []byte{7},
		[]byte{0x71, 3, 1}, cid(stackable), []byte{9},
		[]byte{0x72, 3, 0},
	)...)
}

// The item count is capped at 255. Container capacity is narrowed to a byte.
func TestPutContainerLimits(t *testing.T) {
	_, game, _, _, down := newMapSession(t)
	var list []*world.Item
	for i := 0; i < 300; i++ {
		list = append(list, game.CreateItem(down.ID, 1))
	}
	got := payload(func(m *netmsg.OutputMessage) {
		putContainer(m, 0, containerView{ClientID: 0x0102, Name: "x", Capacity: 300, HasParent: true, Items: list})
	})
	head := []byte{0x6E, 0, 0x02, 0x01, 1, 0, 'x', 44, 1, 255} // 300 = 0x12C → 0x2C = 44.
	if len(got) != len(head)+255*2 || string(got[:len(head)]) != string(head) {
		t.Fatalf("header % x, size %d; expected % x and %d", got[:min(len(got), len(head))], len(got), head, len(head)+510)
	}
}

func TestParseThrow(t *testing.T) {
	cat := func(parts ...[]byte) []byte { return join(parts...) }
	pos := func(x, y uint16, z byte) []byte { return []byte{byte(x), byte(x >> 8), byte(y), byte(y >> 8), z} }
	cases := []struct {
		name string
		pkt  []byte
		want string
	}{
		{"map to map", cat([]byte{0x78}, pos(100, 200, 7), le16(3079), []byte{1}, pos(101, 200, 7), []byte{1}),
			"MoveThing(5,100/200/7,3079,1,101/200/7,1)"},
		{"stackpos 255 becomes -1, count 100", cat([]byte{0x78}, pos(100, 200, 7), le16(2639), []byte{0xFF}, pos(100, 201, 7), []byte{100}),
			"MoveThing(5,100/200/7,2639,-1,100/201/7,100)"},
		{"boots to slot (65535, 8, 0)", cat([]byte{0x78}, pos(100, 200, 7), le16(3079), []byte{1}, pos(0xFFFF, 8, 0), []byte{1}),
			"MoveThing(5,100/200/7,3079,1,65535/8/0,1)"},
		{"special origin: inventory sprite (65535, 0, 0)", cat([]byte{0x78}, pos(0xFFFF, 0, 0), le16(3079), []byte{0}, pos(101, 200, 7), []byte{1}),
			"MoveThing(5,65535/0/0,3079,0,101/200/7,1)"},
		{"open window (y&0x40, z = index)", cat([]byte{0x78}, pos(0xFFFF, 0x43, 2), le16(3079), []byte{2}, pos(101, 200, 7), []byte{1}),
			"MoveThing(5,65535/67/2,3079,2,101/200/7,1)"},
	}
	e, c := acceptedEnv(t, false)
	for _, k := range cases {
		c.sendOp(k.pkt...)
		if got := e.next(); got != k.want {
			t.Errorf("%s: %s, expected %s", k.name, got, k.want)
		}
		if got := e.post.take(); len(got) != 1 || got[0] != "post" {
			t.Errorf("%s: posted task %v, expected [post]", k.name, got)
		}
	}
	e.none()

	// Identical source and destination positions produce no command or response.
	c.sendOp(cat([]byte{0x78}, pos(100, 200, 7), le16(3079), []byte{1}, pos(100, 200, 7), []byte{1})...)
	c.sendOp(cat([]byte{0x78}, pos(0xFFFF, 8, 0), le16(3079), []byte{0}, pos(0xFFFF, 8, 0), []byte{1})...)
	c.expectNothing()
	e.none()
	if got := e.post.take(); len(got) != 0 {
		t.Errorf("same positions posted %v", got)
	}
	c.sendOp(0x1E)
	if got := e.next(); got != "Ping(5)" {
		t.Fatalf("got %s", got)
	}
}

func TestParseThrowTruncated(t *testing.T) {
	full := join([]byte{0x78, 100, 0, 200, 0, 7}, le16(3079), []byte{1, 101, 0, 200, 0, 7, 1})
	for n := 1; n < len(full); n++ {
		t.Run(string(rune('a'+n)), func(t *testing.T) {
			e, c := acceptedEnv(t, false)
			c.sendOp(full[:n]...)
			c.expectClosed()
			if got := e.next(); got != "Detached(5)" {
				t.Fatalf("got %s", got)
			}
			e.none()
		})
	}
}

// World receives the raw container window index, including 16 and above.
func TestUseItemWindowIndexPassthrough(t *testing.T) {
	e, c := acceptedEnv(t, false)
	for _, idx := range []byte{0, 3, 15, 16, 255} {
		c.sendOp(join([]byte{0x82, 0xFF, 0xFF, 3, 0, 0}, le16(1988), []byte{0, idx})...)
		want := "UseItem(5,65535/3/0,0," + strconv.Itoa(int(idx)) + ",1988,false)"
		if got := e.next(); got != want {
			t.Errorf("index %d: %s, expected %s", idx, got, want)
		}
	}
	e.none()
}

func TestTestclientThrowHelpersReachCommands(t *testing.T) {
	e, g := acceptedTestclient(t)

	tile := position.Position{X: 100, Y: 200, Z: 7}
	east := position.Position{X: 101, Y: 200, Z: 7}
	g.V.Tiles[tile] = []testclient.Thing{{Item: &testclient.Item{ClientID: 1209}}, {Item: &testclient.Item{ClientID: 3079}}}
	g.V.Inventory[6] = &testclient.Item{ClientID: 2376}
	g.V.Containers[3] = &testclient.Container{ID: 3, Items: []testclient.Item{{ClientID: 2854}, {ClientID: 3447}}}

	for _, c := range []struct {
		name string
		send func() error
		want string
	}{
		{"0x78 tile → slot 8", func() error { return g.Throw(tile, 3079, 1, testclient.InventoryPos(8), 1) },
			"MoveThing(5,100/200/7,3079,1,65535/8/0,1)"},
		{"0x78 stackpos -1, 100 units", func() error { return g.Throw(tile, 2639, -1, east, 100) },
			"MoveThing(5,100/200/7,2639,-1,101/200/7,100)"},
		{"0x78 window 3, index 1 to tile", func() error { return g.Throw(testclient.ContainerPos(3, 1), 3447, 1, tile, 2) },
			"MoveThing(5,65535/67/1,3447,1,100/200/7,2)"},
		{"ThrowFromTile (stackpos 1 from the View)", func() error { return g.ThrowFromTile(tile, 3079, testclient.InventoryPos(8), 1) },
			"MoveThing(5,100/200/7,3079,1,65535/8/0,1)"},
		{"ThrowFromSlot 6 → tile", func() error { return g.ThrowFromSlot(6, east, 1) },
			"MoveThing(5,65535/6/0,2376,0,101/200/7,1)"},
		{"ThrowFromContainer 3/1 → slot 10", func() error { return g.ThrowFromContainer(3, 1, testclient.InventoryPos(10), 5) },
			"MoveThing(5,65535/67/1,3447,1,65535/10/0,5)"},
		{"0x82 with window 15", func() error { return g.UseItem(tile, 2854, 2, 15) },
			"UseItem(5,100/200/7,2,15,2854,false)"},
		{"UseAt with window 2 (View stackpos)", func() error { return g.UseAt(tile, 3079, 2) },
			"UseItem(5,100/200/7,1,2,3079,false)"},
	} {
		if err := c.send(); err != nil {
			t.Fatalf("%s: %v", c.name, err)
		}
		if got := e.next(); got != c.want {
			t.Errorf("%s: %s, expected %s", c.name, got, c.want)
		}
		if got := e.post.take(); len(got) != 1 || got[0] != "post" {
			t.Errorf("%s: posted task %v, expected [post]", c.name, got)
		}
	}
	if err := g.Throw(tile, 3079, 1, tile, 1); err != nil {
		t.Fatal(err)
	}
	e.none()
}

// A writable text window advertises maxLen. A read-only window advertises the text length.
func TestPutTextWindow(t *testing.T) {
	// Distinct wall-clock fields in the process zone. The expected text is fixed,
	// so a padded or reordered date cannot follow the production formatter.
	wall := time.Date(2031, 8, 27, 15, 4, 9, 0, time.Local)
	const wantWhen = "27/8/2031 15:4:9"
	eq(t, "writable: maxLen, writer and date", payload(func(m *netmsg.OutputMessage) {
		putTextWindow(m, textWindowView{WindowTextID: 7, ClientID: 0x0A2D, MaxLen: 512, CanWrite: true,
			Text: "Dear Bob", Writer: "Ana", Date: wall.Unix()})
	}), join([]byte{0x96}, le32(7), le16(0x0A2D), le16(512), lstr("Dear Bob"), lstr("Ana"), lstr(wantWhen))...)
	eq(t, "read-only: text length, without writer or date", payload(func(m *netmsg.OutputMessage) {
		putTextWindow(m, textWindowView{WindowTextID: 0xFFFFFFFF, ClientID: 1, MaxLen: 512, CanWrite: false, Text: "abc"})
	}), join([]byte{0x96}, le32(0xFFFFFFFF), le16(1), le16(3), lstr("abc"), lstr(""), lstr(""))...)
	eq(t, "a negative date is omitted (writtenDate > 0)", payload(func(m *netmsg.OutputMessage) {
		putTextWindow(m, textWindowView{ClientID: 1, Text: "", Date: -5})
	}), join([]byte{0x96}, le32(0), le16(1), le16(0), lstr(""), lstr(""), lstr(""))...)
	got := payload(func(m *netmsg.OutputMessage) {
		putTextWindow(m, textWindowView{ClientID: 1, Text: "abc\x00resto"})
	})
	eq(t, "window prefix follows the NUL from PutString", got,
		join([]byte{0x96}, le32(0), le16(1), le16(3), lstr("abc"), lstr(""), lstr(""))...)
}

func TestPutTextWindowRawAndHouse(t *testing.T) {
	eq(t, "0x96 from doShowTextDialog", payload(func(m *netmsg.OutputMessage) { putTextWindowRaw(m, 9, 0x0BD7, "commands") }),
		join([]byte{0x96}, le32(9), le16(0x0BD7), le16(8), lstr("commands"), lstr(""), lstr(""))...)
	eq(t, "0x97 house window", payload(func(m *netmsg.OutputMessage) { putHouseWindow(m, 0x01020304, "Visitante") }),
		join([]byte{0x97, 0}, le32(0x01020304), lstr("Visitante"))...)
}

func TestSendTextWindowThroughSession(t *testing.T) {
	h, _ := hero4b(t, time.Unix(1_700_000_100, 0))
	var cid uint16
	h.onQueue(func() { cid = h.game.Items.Get(int32(h.ground.ID)).ClientID })
	h.onQueue(func() { h.client.SendTextWindowRaw(9, h.ground.ID, "commands") })
	eq(t, "Raw: clientId from the catalog", h.c.readPayload(), join(
		[]byte{0x96}, le32(9), le16(int(cid)), le16(8), lstr("commands"), lstr(""), lstr(""))...)
	h.onQueue(func() { h.client.SendHouseWindow(77, "Ana\nBob") })
	eq(t, "house", h.c.readPayload(), join([]byte{0x97, 0}, le32(77), lstr("Ana\nBob"))...)
	h.onQueue(func() {
		it := h.game.CreateItem(h.ground.ID, 1)
		h.client.SendTextWindow(5, it, 512, true)
	})
	eq(t, "item without text", h.c.readPayload(), join(
		[]byte{0x96}, le32(5), le16(int(cid)), le16(512), lstr(""), lstr(""), lstr(""))...)
}

func TestPutItemRaw(t *testing.T) {
	eq(t, "plain", payload(func(m *netmsg.OutputMessage) { putItemRaw(m, 0x0102, false, false, 77) }), 0x02, 0x01)
	eq(t, "stackable: count", payload(func(m *netmsg.OutputMessage) { putItemRaw(m, 0x0BD7, true, false, 5) }), 0xD7, 0x0B, 5)
	// fluidMap[subtype % 8] = {0x00, 0x01, 0x05, 0x03, 0x06, 0x08, 0x09, 0x02}.
	for sub, want := range map[uint16]byte{0: 0x00, 1: 0x01, 2: 0x05, 3: 0x03, 4: 0x06, 5: 0x08, 6: 0x09, 7: 0x02, 8: 0x00, 11: 0x03} {
		eq(t, "fluid", payload(func(m *netmsg.OutputMessage) { putItemRaw(m, 0x0100, false, true, sub) }), 0x00, 0x01, want)
	}
}

func TestTestclientUseHelpersReachCommands(t *testing.T) {
	e, g := acceptedTestclient(t)

	door := position.Position{X: 100, Y: 200, Z: 7}
	for _, c := range []struct {
		name string
		send func() error
		want string
	}{
		{"0x82 door, stackpos 1", func() error { return g.UseItem(door, 1209, 1, 0) },
			"UseItem(5,100/200/7,1,0,1209,false)"},
		{"0x82 stackpos -1, index 3", func() error { return g.UseItem(door, 1209, -1, 3) },
			"UseItem(5,100/200/7,-1,3,1209,false)"},
		{"0x82 inventory", func() error { return g.UseItem(testclient.InventoryPos(6), 2376, 0, 0) },
			"UseItem(5,65535/6/0,0,0,2376,false)"},
		{"0x82 hotkey", func() error { return g.UseItem(testclient.HotkeyPos, 2273, 0, 0) },
			"UseItem(5,65535/0/0,0,0,2273,true)"},
		{"0x83 inventory rune on the tile", func() error {
			return g.UseItemEx(testclient.InventoryPos(6), 2268, 0, door, 0x0451, -1)
		}, "UseItemEx(5,65535/6/0,0,2268,100/200/7,-1,1105,false)"},
		{"0x83 hotkey", func() error { return g.UseItemEx(testclient.HotkeyPos, 2268, 0, door, 0, 0) },
			"UseItemEx(5,65535/0/0,0,2268,100/200/7,0,0,true)"},
		{"0x84 battle window", func() error {
			return g.UseBattleWindow(testclient.InventoryPos(6), 2268, 0, 0x10000002)
		}, "UseBattleWindow(5,65535/6/0,0,268435458,2268,false)"},
		{"0x84 hotkey", func() error { return g.UseBattleWindow(testclient.HotkeyPos, 2268, 0, 0x10000002) },
			"UseBattleWindow(5,65535/0/0,0,268435458,2268,true)"},
	} {
		if err := c.send(); err != nil {
			t.Fatalf("%s: %v", c.name, err)
		}
		if got := e.next(); got != c.want {
			t.Errorf("%s: %s, expected %s", c.name, got, c.want)
		}
		if got := e.post.take(); len(got) != 1 || got[0] != "post" {
			t.Errorf("%s: posted task %v, expected [post]", c.name, got)
		}
	}
	e.none()
}
