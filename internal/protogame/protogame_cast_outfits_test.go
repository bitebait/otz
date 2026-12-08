// SPDX-License-Identifier: GPL-3.0-or-later

package protogame

import (
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"testing"
	"time"

	"github.com/bitebait/otz/internal/datapack"
	"github.com/bitebait/otz/internal/enums"
	"github.com/bitebait/otz/internal/netmsg"
	"github.com/bitebait/otz/internal/position"
	"github.com/bitebait/otz/internal/testclient"
	"github.com/bitebait/otz/internal/tools"
	"github.com/bitebait/otz/internal/world"
)

func TestPutCreatureOutfit(t *testing.T) {
	const id = 0x10000001
	idb := []byte{0x01, 0x00, 0x00, 0x10}
	o := enums.Outfit{LookType: 128, LookHead: 1, LookBody: 2, LookLegs: 3, LookFeet: 4, LookAddons: 3}
	eq(t, "plain outfit", payload(func(m *netmsg.OutputMessage) {
		putCreatureOutfit(m, id, outfitView{Show: true, Outfit: o})
	}), join([]byte{0x8E}, idb, []byte{0x80, 0x00, 1, 2, 3, 4, 3})...)
	eq(t, "lookTypeEx", payload(func(m *netmsg.OutputMessage) {
		putCreatureOutfit(m, id, outfitView{Show: true, Outfit: enums.Outfit{LookTypeEx: 2160}, ExClient: 0x0BD7})
	}), join([]byte{0x8E}, idb, []byte{0x00, 0x00, 0xD7, 0x0B})...)
	eq(t, "invisible: four zero bytes", payload(func(m *netmsg.OutputMessage) {
		putCreatureOutfit(m, id, outfitView{Show: false, Outfit: o})
	}), join([]byte{0x8E}, idb, []byte{0, 0, 0, 0})...)
}

func TestSendCreatureOutfit(t *testing.T) {
	pos := position.Position{X: 100, Y: 200, Z: 7}
	h := loginHero(t, pos, 100, 100, 200, 200)
	oc, ok := h.client.(sessionUpdateSender)
	if !ok {
		t.Fatal("client without the methods of the batch 4a")
	}
	look := enums.Outfit{LookType: 267, LookHead: 10, LookBody: 20, LookLegs: 30, LookFeet: 40}
	want := join([]byte{0x8E}, h.id, []byte{0x0B, 0x01, 10, 20, 30, 40, 0})
	var me, far *world.Creature
	h.onQueue(func() {
		me = h.game.CreatureByID(h.pid)
		far = &world.Creature{}
		oc.SendCreatureOutfit(far, look)
		oc.SendCreatureOutfit(me, look)
	})
	eq(t, "visible: only the hero; a creature outside the window is omitted", h.c.readPayload(), want...)

	h.onQueue(func() {
		h.game.ApplyCondition(h.pid, world.ConditionSpec{Type: uint32(enums.ConditionInvisible), Ticks: 200000})
	})
	h.c.drainReady()
	var invisible bool
	h.onQueue(func() { invisible = me.IsInvisible() })
	if !invisible {
		t.Fatal("ApplyCondition(Invisible) did not leave the invisible creature")
	}
	h.onQueue(func() { oc.SendCreatureOutfit(me, look) })
	eq(t, "invisible: 0x8E + id + four zeros", h.c.readPayload(), join([]byte{0x8E}, h.id, []byte{0, 0, 0, 0})...)
}

func TestSendCreatureOutfitGhost(t *testing.T) {
	xml := filepath.Join(t.TempDir(), "groups.xml")
	// Bit 46 is PlayerFlag_CannotBeSeen. The test character uses group 0.
	if err := os.WriteFile(xml, []byte(`<groups><group id="0" name="Ghost" flags="70368744177664"/></groups>`), 0o600); err != nil {
		t.Fatal(err)
	}
	groups, _, err := datapack.LoadGroups(xml)
	if err != nil {
		t.Fatal(err)
	}
	look := enums.Outfit{LookType: 267, LookHead: 10, LookBody: 20, LookLegs: 30, LookFeet: 40}
	pos := position.Position{X: 100, Y: 200, Z: 7}
	for _, c := range []struct {
		name   string
		lua    string
		packet []byte
	}{
		{"effect on", "ghostModeInvisibleEffect = true\n", join([]byte{0x8E}, []byte{0, 0, 0, 0})},
		{"effect off", "ghostModeInvisibleEffect = false\n", join([]byte{0x8E}, []byte{0x0B, 0x01, 10, 20, 30, 40, 0})},
	} {
		t.Run(c.name, func(t *testing.T) {
			h := loginHeroWith(t, envOpts{lua: c.lua}, groups, pos, 100, 100, 200, 200)
			oc := h.client.(sessionUpdateSender)
			h.onQueue(func() { oc.SendCreatureOutfit(h.game.CreatureByID(h.pid), look) })
			want := join(c.packet[:1], h.id, c.packet[1:])
			eq(t, "0x8E of the ghost", h.c.readPayload(), want...)
		})
	}
}

// A known creature is reintroduced with its ID in the removed-ID field.
func TestSendCreatureEmblemKnownAndUnknown(t *testing.T) {
	h, pl := hero4b(t, time.Unix(1_700_000_100, 0))
	cr := &pl.Creature
	sess := h.client.(*Session)
	pos := position.Position{X: 100, Y: 200, Z: 7}
	pb := []byte{100, 0, 200, 0, 7}
	view := func() creatureView {
		var v creatureView
		h.onQueue(func() { v = sess.creatureView(cr) })
		return v
	}
	body := func(v creatureView, remove uint32) []byte {
		return payload(func(m *netmsg.OutputMessage) { putCreature(m, v, false, remove) })
	}

	h.onQueue(func() {
		if !sess.isKnown(cr.ID()) {
			t.Error("the hero should be listed as known after login")
		}
		h.client.SendCreatureEmblem(cr, pos, 1)
	})
	eq(t, "known", h.c.readPayload(), join([]byte{0x6C}, pb, []byte{1}, []byte{0x6A}, pb, []byte{1}, body(view(), cr.ID()))...)
	h.onQueue(func() {
		if !sess.isKnown(cr.ID()) || len(sess.known) != 1 {
			t.Errorf("known = %v: 0x6A with known=false should not change the list", sess.known)
		}
	})

	h.onQueue(func() {
		sess.known = nil
		h.client.SendCreatureEmblem(cr, pos, 2)
	})
	eq(t, "unknown", h.c.readPayload(), join([]byte{0x6A}, pb, []byte{2}, body(view(), 0))...)
	h.onQueue(func() {
		if !sess.isKnown(cr.ID()) {
			t.Error("AddTileCreature should register the creature as known")
		}
	})

	h.onQueue(func() { h.client.SendCreatureEmblem(cr, pos, 10) })
	h.c.expectNothing()
}

func TestPutCreatureEmblemByte(t *testing.T) {
	v := creatureView{ID: 0x10000001, Name: "A", Health: 100, MaxHealth: 100, Emblem: uint8(enums.EMBLEM_BLUE), Shield: 2, Skull: 1}
	unknown := payload(func(m *netmsg.OutputMessage) { putCreature(m, v, false, 0) })
	known := payload(func(m *netmsg.OutputMessage) { putCreature(m, v, true, 0) })
	// The emblem is the penultimate byte of an unknown-creature entry.
	if unknown[len(unknown)-2] != 3 || unknown[len(unknown)-3] != 2 || unknown[len(unknown)-4] != 1 {
		t.Errorf("unknown: skull/shield/emblem = % x", unknown[len(unknown)-5:])
	}
	if known[len(known)-2] != 2 || len(known) != len(unknown)-1-4-2-len("A") {
		t.Errorf("known: % x (%d bytes, unknown %d)", known[len(known)-4:], len(known), len(unknown))
	}
}

func TestGuildEmblemThroughWorld(t *testing.T) {
	h, pl := hero4b(t, time.Unix(1_700_000_100, 0))
	cr := &pl.Creature
	sess := h.client.(*Session)
	pb := []byte{100, 0, 200, 0, 7}
	frame := func(known bool, e enums.GuildEmblems) []byte {
		h.onQueue(func() {
			if !known {
				sess.known = nil
			}
			h.game.SetGuildEmblem(cr, e)
		})
		return h.c.readPayload()
	}
	var view creatureView
	getView := func() creatureView {
		h.onQueue(func() { view = sess.creatureView(cr) })
		return view
	}
	body := func(v creatureView, remove uint32) []byte {
		return payload(func(m *netmsg.OutputMessage) { putCreature(m, v, false, remove) })
	}

	got := frame(true, enums.EMBLEM_BLUE)
	if len(got) < 14 || got[0] != 0x6C || got[7] != 0x6A || string(got[1:6]) != string(pb) || string(got[8:13]) != string(pb) || got[6] != got[13] {
		t.Fatalf("known: % x", got)
	}
	v := getView()
	if v.Emblem != uint8(enums.EMBLEM_BLUE) {
		t.Fatalf("creatureView.Emblem = %d, expected 3 (Player.GuildEmblemFor)", v.Emblem)
	}
	eq(t, "known", got, join([]byte{0x6C}, pb, []byte{got[6]}, []byte{0x6A}, pb, []byte{got[6]}, body(v, cr.ID()))...)

	got = frame(false, enums.EMBLEM_GREEN)
	v = getView()
	if v.Emblem != uint8(enums.EMBLEM_GREEN) {
		t.Fatalf("creatureView.Emblem = %d, expected 1", v.Emblem)
	}
	eq(t, "unknown", got, join([]byte{0x6A}, pb, []byte{got[6]}, body(v, 0))...)
}

func TestCastViewerEntry(t *testing.T) {
	for _, tc := range []struct {
		name, message string
		want          []byte
		wantChannel   bool
	}{
		{"without channel", "Cast communication is turned off.", []byte{0x0A, 0x64, 0xAA}, false},
		{"with channel", "Cast communication is turned on.", []byte{0x0A, 0x64, 0xB2, 0xAA, 0xAA}, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			pos := position.Position{X: 100, Y: 200, Z: 7}
			h := loginHeroWith(t, envOpts{lua: "enableCast = true\nfreePremium = " + strconv.FormatBool(tc.wantChannel) + "\n"}, nil, pos, 100, 100, 200, 200)
			pinged := make(chan bool, 1)
			h.onQueue(func() {
				h.game.ConfigHolder = h.e.srv.d.Config
				h.game.PlayerByID(h.pid).SetCasting(true)
				h.e.cmds.onAuthenticateCast = h.game.AuthenticateCastFrom
				h.e.cmds.onLogin = h.game.Login
				h.e.cmds.onViewerPing = func(c world.SessionClient) {
					h.game.ViewerPing(c)
					pinged <- c == h.e.cmds.currentClient && c != h.client
				}
			})
			g, err := h.e.dialGame(testclient.GameParams{Character: "Hero", Timeout: 3 * time.Second})
			if err != nil {
				t.Fatal(err)
			}
			defer g.Close()
			events, err := g.Recv()
			if err != nil {
				t.Fatal(err)
			}
			var ops []byte
			var speeches []testclient.Event
			for _, event := range events {
				switch event.Op {
				case 0x0A, 0x64, 0xB2, 0xAA:
					ops = append(ops, event.Op)
				}
				if event.Op == 0xAA {
					speeches = append(speeches, event)
				}
			}
			if g.V.Self != h.pid || g.V.Pos != pos || !slices.Equal(ops, tc.want) {
				t.Fatalf("login of the spectator: pid %d position %v sequence %x", g.V.Self, g.V.Pos, ops)
			}
			last := speeches[len(speeches)-1]
			if last.Text != tc.message || last.Name != "Hero" || last.Class != 6 || last.ID == 0 {
				t.Fatalf("owner private speech: %+v", last)
			}
			if tc.wantChannel {
				joined := speeches[0]
				if g.V.Channels[100] != "Hero's Channel" || joined.Text != "Viewer 1 has joined the cast." ||
					joined.Class != 0x11 || joined.Channel != 100 || joined.Name != "" || joined.ID != 0 || joined.Level != 0 {
					t.Fatalf("window %v, announcement %+v", g.V.Channels, joined)
				}
			}
			h.onQueue(func() {
				h.e.cmds.currentClient.SendWorldLight(enums.LightInfo{Level: 90, Color: 0xD7})
			})
			light, err := g.Recv()
			if err != nil || len(light) != 1 || light[0].Op != 0x82 || light[0].Value != 90 || light[0].Color != 0xD7 {
				t.Fatalf("light of the spectator: %+v, %v", light, err)
			}
			if err := g.Raw(0x65); err != nil {
				t.Fatal(err)
			}
			walk, err := g.Recv()
			if err != nil || len(walk) != 1 || walk[0].Op != 0xB5 {
				t.Fatalf("walk on the cast: %+v, %v", walk, err)
			}
			if err := g.SayChannel(0x1234, "oi"); err != nil {
				t.Fatal(err)
			}
			if got := h.e.next(); got != `ViewerSay(true,4660,7,"oi")` {
				t.Fatalf("spectator speech: %s", got)
			}
			h.c.drainReady()
			if err := g.Raw(0x1E); err != nil {
				t.Fatal(err)
			}
			select {
			case ok := <-pinged:
				if !ok {
					t.Fatal("0x1E arrived with the identity of the owner")
				}
			case <-time.After(time.Second):
				t.Fatal("0x1E from the viewer did not arrive at the World")
			}
			h.c.expectNothing()
		})
	}
}

func TestCastTicketRevalidatedAfterPasswordChange(t *testing.T) {
	pos := position.Position{X: 100, Y: 200, Z: 7}
	h := loginHeroWith(t, envOpts{lua: "enableCast = true\n"}, nil, pos, 100, 100, 200, 200)
	h.onQueue(func() {
		h.game.ConfigHolder = h.e.srv.d.Config
		p := h.game.PlayerByID(h.pid)
		p.SetCasting(true)
		p.SetCastPassword("antes")
		h.e.cmds.onAuthenticateCast = func(name, password string, source tools.NameSource) (world.CastTicket, string) {
			ticket, failure := h.game.AuthenticateCastFrom(name, password, source)
			if failure == "" {
				h.e.q.Post(func() { p.SetCastPassword("depois") })
			}
			return ticket, failure
		}
		h.e.cmds.onLogin = h.game.Login
	})
	v := h.e.dial()
	v.readPayload()
	v.sendFirst(2, 860, false, "", "Hero", "antes")
	v.expectDisconnect(0x14, "Wrong password to protected cast.")
	if casts := h.game.CastList(); len(casts) != 1 || casts[0].Viewers != 0 {
		t.Fatalf("refused viewer stayed in the list: %+v", casts)
	}
}

func TestViewerStatementRetainsOwnerAndWireAlias(t *testing.T) {
	h := loginHero(t, position.Position{X: 100, Y: 200, Z: 7}, 100, 100, 200, 200)
	var want world.StatementEmission
	recorded := make(chan world.StatementEmission, 1)
	h.onQueue(func() {
		owner := h.game.PlayerByID(h.pid)
		want = world.StatementEmission{AuthorGUID: owner.GUID(), Name: "Viewer 1",
			Class: enums.SPEAK_CHANNEL_Y, Text: "oi"}
		h.e.cmds.onRecordStatement = func(_ world.SessionClient, _ uint32, emission world.StatementEmission) {
			recorded <- emission
		}
		h.client.SendViewerSay(owner, "Viewer 1", enums.SPEAK_CHANNEL_Y, "oi", 300)
	})
	eq(t, "spectator speech", h.c.readPayload(), join([]byte{0xAA, 1, 0, 0, 0, 8, 0}, []byte("Viewer 1"),
		[]byte{0, 0, 7, 44, 1, 2, 0, 'o', 'i'})...)
	select {
	case got := <-recorded:
		if want.AuthorGUID == 0 || got != want {
			t.Fatalf("metadata: %+v, expected %+v", got, want)
		}
	case <-time.After(time.Second):
		t.Fatal("speech of the missing spectator")
	}
}

func TestPutOutfitWindow(t *testing.T) {
	cur := outfitView{Show: true, Outfit: enums.Outfit{LookType: 128, LookHead: 1, LookBody: 2, LookLegs: 3, LookFeet: 4, LookAddons: 1}}
	def := enums.Outfit{LookType: 136, LookAddons: 2}
	curBytes := []byte{0x80, 0x00, 1, 2, 3, 4, 1}
	eq(t, "default", payload(func(m *netmsg.OutputMessage) { putOutfitWindow(m, cur, def, nil, false, true) }),
		append(append([]byte{0xC8}, curBytes...), 1, 0x88, 0x00, 11, 0, 'Y', 'o', 'u', 'r', ' ', 'o', 'u', 't', 'f', 'i', 't', 2)...)

	list := []OutfitEntry{{LookType: 128, Name: "Citizen", Addons: 3}, {LookType: 129, Name: "Hunter", Addons: 1}}
	want := func(a1, a2 byte) []byte {
		b := append([]byte{0xC8}, curBytes...)
		b = append(b, 2, 0x80, 0x00, 7, 0, 'C', 'i', 't', 'i', 'z', 'e', 'n', a1)
		return append(b, 0x81, 0x00, 6, 0, 'H', 'u', 'n', 't', 'e', 'r', a2)
	}
	eq(t, "outfit addons", payload(func(m *netmsg.OutputMessage) { putOutfitWindow(m, cur, def, list, false, true) }), want(3, 1)...)
	eq(t, "addons for premium only", payload(func(m *netmsg.OutputMessage) { putOutfitWindow(m, cur, def, list, false, false) }), want(0, 0)...)
	eq(t, "all addons", payload(func(m *netmsg.OutputMessage) { putOutfitWindow(m, cur, def, list, true, false) }), want(3, 3)...)

	many := make([]OutfitEntry, 30)
	for i := range many {
		many[i] = OutfitEntry{LookType: uint16(100 + i), Name: "x"}
	}
	got := payload(func(m *netmsg.OutputMessage) { putOutfitWindow(m, cur, def, many, false, true) })
	if got[1+len(curBytes)] != 25 {
		t.Fatalf("the list stops at 25: %d", got[1+len(curBytes)])
	}
}
