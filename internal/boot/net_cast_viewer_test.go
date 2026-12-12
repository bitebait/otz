// SPDX-License-Identifier: GPL-3.0-or-later

package boot

import (
	"fmt"
	"net"
	"testing"
	"time"

	"github.com/bitebait/otz/internal/enums"
	"github.com/bitebait/otz/internal/testclient"
	"github.com/bitebait/otz/internal/world"
)

func TestCastViewerJoinsViewersChannel860(t *testing.T) {
	w := startObservedGame(t, observedGameConfig{config: "enableCast=true\nfreePremium=true\ncastChatIntervalMs=1\n", noAmbientSpawns: true, login: []string{"Alice", "Bob"}, place: func(s *Server) []gameTestCharacter {
		p := placeObservedGameCharacters(levelEightKnight, levelEightKnight, nil, nil)(s)
		if len(p) != 2 {
			return nil
		}
		used := map[[3]int32]bool{}
		for _, p := range p {
			used[[3]int32{int32(p.pos.X), int32(p.pos.Y), int32(p.pos.Z)}] = true
		}
		clean := unoccupiedCombatTile(s)
		for i := 0; i < 200; i++ {
			x, y, z, ok := findCombatFixtureTile(s, func(x, y, z int32) bool { return !used[[3]int32{x, y, z}] && clean(x, y, z) })
			if !ok {
				return nil
			}
			used[[3]int32{x, y, z}] = true
			p = append(p, gameTestCharacter{id: 1000 + i, name: fmt.Sprintf("Filler%d", i), voc: 4, level: 8, mana: 50, pos: gameTestPosition(x, y, z)})
		}
		return p
	}})
	// Reservations use local fake clients; owner, viewer and observer use 8.60 sockets.
	for i := 0; i < 200; i++ {
		i := i
		client := &evClient{}
		w.onQueue(func(g *world.Game) {
			g.Login(world.LoginRequest{Name: fmt.Sprintf("Filler%d", i), AccountID: uint32(22 + i), Version: 860, IP: 0x0100007f}, client)
		})
		waitUntil(t, "login response", func() bool { return client.has("accept:") || client.has("disconnect") })
		w.onQueue(func(g *world.Game) {
			if client.own != 0 {
				g.PlayerCreatePrivateChannel(client.own)
			}
		})
		if client.own == 0 || !client.has(fmt.Sprintf("createprivate:%d", 100+i)) {
			t.Fatalf("reservation %d id=%d events=%v", i, client.own, client.events())
		}
	}
	owner := w.clients["Alice"]
	w.onQueue(func(g *world.Game) { g.PlayerByName("Alice").SetCasting(true) })
	e, err := owner.WaitOp(0xB2, 3*time.Second)
	if err != nil || e.Channel != 300 || e.Name != "Alice's Channel" {
		t.Fatalf("owner channel: %+v %v", e, err)
	}
	dial := func() *testclient.Game {
		t.Helper()
		c, err := testclient.DialGame(net.JoinHostPort("127.0.0.1", fmt.Sprint(w.port)), testclient.GameParams{Character: "Alice", Timeout: 4 * time.Second, Items: func(cid uint16) testclient.ItemKind {
			it := w.s.Items.ByClientID(int32(cid))
			return testclient.ItemKind{HasCount: it.Stackable || it.IsSplash() || it.IsFluidContainer(), Ground: it.IsGroundTile(), OnTop: it.AlwaysOnTop}
		}})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = c.Close() })
		return c
	}
	first := dial()
	if _, err := first.Wait(func(e testclient.Event) bool { return e.Op == 0xAA && e.Text == "Cast communication is turned on." }, 4*time.Second); err != nil {
		t.Fatal(err)
	}
	w.settle()
	outside := len(w.clients["Bob"].Hist)
	viewer := dial()
	if _, err := viewer.Wait(func(e testclient.Event) bool { return e.Op == 0xAA && e.Text == "Cast communication is turned on." }, 4*time.Second); err != nil {
		t.Fatalf("viewer: %v %s", err, formatGameEventHistory(viewer.Hist))
	}
	// Cast speech carries a 16-bit channel ID, so a channel above 255 must survive serialization unchanged.
	requireGameEventSequence(t, "entered channel 300", viewer.Hist, func(e testclient.Event) bool { return e.Op == 0x64 }, func(e testclient.Event) bool { return e.Op == 0xB2 && e.Channel == 300 && e.Name == "Alice's Channel" }, func(e testclient.Event) bool {
		return e.Op == 0xAA && e.Channel == 300 && e.Class == 0x0D && e.Name == "" && e.ID == 0 && e.Level == 0 && e.Text == "Viewer 2 has joined the cast."
	}, func(e testclient.Event) bool {
		return e.Op == 0xAA && e.Class == 0x06 && e.Text == "Cast communication is turned on."
	})
	joined := func(e testclient.Event) bool {
		return e.Op == 0xAA && e.Channel == 300 && e.Text == "Viewer 2 has joined the cast."
	}
	for label, c := range map[string]*testclient.Game{"owner": owner, "previous viewer": first} {
		if _, err := c.Wait(joined, 3*time.Second); err != nil {
			t.Fatalf("%s without an announcement: %v", label, err)
		}
	}
	if err := viewer.SayChannel(300, "cast channel 300"); err != nil {
		t.Fatal(err)
	}
	said := func(e testclient.Event) bool {
		return e.Op == 0xAA && e.Channel == 300 && e.Name == "Viewer 2" && e.Text == "cast channel 300"
	}
	for label, c := range map[string]*testclient.Game{"owner": owner, "previous viewer": first, "viewer": viewer} {
		if _, err := c.Wait(said, 3*time.Second); err != nil {
			t.Fatalf("%s without speech: %v; %s", label, err, formatGameEventHistory(c.Hist))
		}
	}

	for _, tc := range []struct {
		name   string
		group  uint32
		text   string
		class  byte
		author string
	}{
		{name: "without permission", group: 1, text: "red without permission", class: 0x07, author: "Alice"},
		{name: "with permission", group: 6, text: "red with permission", class: 0x11, author: ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			w.onQueue(func(g *world.Game) { g.PlayerByName("Alice").SetGroup(tc.group) })
			if err := owner.SayAs(enums.SPEAK_CHANNEL_RA, "", 300, tc.text); err != nil {
				t.Fatal(err)
			}
			for label, c := range map[string]*testclient.Game{"owner": owner, "previous viewer": first, "viewer": viewer} {
				event, err := c.Wait(func(e testclient.Event) bool { return e.Op == 0xAA && e.Text == tc.text }, 3*time.Second)
				if err != nil || event.Channel != 300 || event.Class != tc.class || event.Name != tc.author {
					t.Fatalf("%s speech: %+v %v", label, event, err)
				}
			}
		})
	}
	w.onQueue(func(g *world.Game) { g.PlayerByName("Alice").SetGroup(1) })

	waitNotice := func(c *testclient.Game, text string) {
		t.Helper()
		event, err := c.Wait(func(e testclient.Event) bool { return e.Op == 0xAA && e.Text == text }, 3*time.Second)
		if err != nil || event.Channel != 300 || event.Class != 0x0D || event.Name != "" || event.ID != 0 || event.Level != 0 {
			t.Fatalf("notice %q: %+v %v; %s", text, event, err, formatGameEventHistory(c.Hist))
		}
	}
	const renamed = "Viewer 1's new name is: Watcher"
	const departed = "Watcher has left the cast."
	if err := first.SayChannel(300, "/nick Watcher"); err != nil {
		t.Fatal(err)
	}
	waitNotice(owner, renamed)
	waitNotice(first, renamed)
	waitNotice(viewer, renamed)

	firstBeforeLogout := len(first.Hist)
	if err := first.Logout(); err != nil {
		t.Fatal(err)
	}
	if err := first.ExpectClosed(3 * time.Second); err != nil {
		t.Fatal(err)
	}
	waitNotice(owner, departed)
	waitNotice(viewer, departed)
	rejectMatchingGameEvents(t, "departed viewer", first.Hist[firstBeforeLogout:], func(e testclient.Event) bool {
		return e.Op == 0xAA && e.Text == departed
	})
	w.syncClient(w.clients["Bob"])
	rejectMatchingGameEvents(t, "outside the channel", w.clients["Bob"].Hist[outside:], func(e testclient.Event) bool {
		return e.Op == 0xAA && (e.Text == "Viewer 2 has joined the cast." || e.Text == "cast channel 300" || e.Text == renamed || e.Text == departed)
	})
}

// Read admission before the new viewer requests a channel.
func TestCastViewerEntryHonorsChannelAvailability860(t *testing.T) {
	for _, channel := range []bool{false, true} {
		t.Run(fmt.Sprintf("channel=%t", channel), func(t *testing.T) {
			w := startObservedGame(t, observedGameConfig{config: fmt.Sprintf("enableCast=true\nfreePremium=%t\n", channel), noAmbientSpawns: true, place: placeObservedGameCharacters(levelEightKnight, levelEightKnight, nil, nil)})
			owner := w.clients["Alice"]
			w.onQueue(func(g *world.Game) { g.PlayerByName("Alice").SetCasting(true) })
			var channelID uint16
			if channel {
				if err := owner.CreatePrivateChannel(); err != nil {
					t.Fatal(err)
				}
				e, err := owner.WaitOp(0xB2, 3*time.Second)
				if err != nil {
					t.Fatal(err)
				}
				channelID = e.Channel
			}
			dial := func() *testclient.Game {
				t.Helper()
				c, err := testclient.DialGame(net.JoinHostPort("127.0.0.1", fmt.Sprint(w.port)), testclient.GameParams{Character: "Alice", Timeout: 3 * time.Second, Items: func(cid uint16) testclient.ItemKind {
					it := w.s.Items.ByClientID(int32(cid))
					return testclient.ItemKind{HasCount: it.Stackable || it.IsSplash() || it.IsFluidContainer(), Ground: it.IsGroundTile(), OnTop: it.AlwaysOnTop}
				}})
				if err != nil {
					t.Fatal(err)
				}
				t.Cleanup(func() { _ = c.Close() })
				return c
			}
			var first *testclient.Game
			if channel {
				first = dial()
				if _, err := first.Wait(func(e testclient.Event) bool { return e.Op == 0xAA && e.Text == "Cast communication is turned on." }, 4*time.Second); err != nil {
					t.Fatal(err)
				}
			}
			w.settle()
			ownerStart, outsiderStart := len(owner.Hist), len(w.clients["Bob"].Hist)
			viewer := dial()
			want := "Cast communication is turned off."
			if channel {
				want = "Cast communication is turned on."
			}
			if _, err := viewer.Wait(func(e testclient.Event) bool { return e.Op == 0xAA && e.Text == want }, 4*time.Second); err != nil {
				t.Fatalf("entry: %v; %s", err, formatGameEventHistory(viewer.Hist))
			}
			var mapAt, windowAt, joinAt, privateAt = -1, -1, -1, -1
			for i, e := range viewer.Hist {
				switch {
				case e.Op == 0x64:
					mapAt = i
				case e.Op == 0xB2:
					windowAt = i
					if e.Channel != channelID || e.Name != "Alice's Channel" {
						t.Errorf("channel=%d want %d", e.Channel, channelID)
					}
				case e.Op == 0xAA && e.Text == "Viewer 2 has joined the cast.":
					joinAt = i
					if e.Channel != channelID || e.Class != 0x0D || e.Name != "" || e.ID != 0 || e.Level != 0 {
						t.Errorf("announcement: %+v", e)
					}
				case e.Op == 0xAA && e.Text == want:
					privateAt = i
				}
			}
			if mapAt < 0 || privateAt <= mapAt {
				t.Fatalf("map/speech outside of order: %s", formatGameEventHistory(viewer.Hist))
			}
			if channel && !(mapAt < windowAt && windowAt < joinAt && joinAt < privateAt) {
				t.Fatalf("order channel: %s", formatGameEventHistory(viewer.Hist))
			}
			if channel {
				predicate := func(e testclient.Event) bool { return e.Op == 0xAA && e.Text == "Viewer 2 has joined the cast." }
				for label, c := range map[string]*testclient.Game{"owner": owner, "previous viewer": first} {
					if _, err := c.Wait(predicate, 3*time.Second); err != nil {
						t.Fatalf("%s without an announcement: %v", label, err)
					}
				}
			}
			w.settle()
			rejectMatchingGameEvents(t, "outside the channel", w.clients["Bob"].Hist[outsiderStart:], func(e testclient.Event) bool { return e.Op == 0xAA && e.Text == "Viewer 2 has joined the cast." })
			if !channel {
				rejectMatchingGameEvents(t, "no announcement to the owner", owner.Hist[ownerStart:], func(e testclient.Event) bool { return e.Op == 0xAA && e.Text == "Viewer 1 has joined the cast." })
			}
			if !channel && (windowAt >= 0 || joinAt >= 0) {
				t.Fatalf("unexpected channel: %s", formatGameEventHistory(viewer.Hist))
			}
		})
	}
}
