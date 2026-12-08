// SPDX-License-Identifier: GPL-3.0-or-later

package boot

import (
	"database/sql"
	"testing"
	"time"

	"github.com/bitebait/otz/internal/otb"
	"github.com/bitebait/otz/internal/position"
	"github.com/bitebait/otz/internal/testclient"
	"github.com/bitebait/otz/internal/tools"
	"github.com/bitebait/otz/internal/world"
)

// Track the letter over a real session, including recipient window updates
// before and after stamping.
func TestMailUpdatesOpenDepotLocker860(t *testing.T) {
	var mailbox, locker position.Position
	var letterAttrs []byte
	alice := levelEightKnight
	alice.items = [][3]int{{5, 2597, 1}}
	w := startObservedGame(t, observedGameConfig{
		place: placeObservedGameCharacters(alice, levelEightKnight, [][2]int32{{1, 0}, {-1, -1}}, func(s *Server, x, y, z int32) {
			mailbox, locker = gameTestPosition(x+1, y, z), gameTestPosition(x-1, y-1, z)
			s.Game.AddTown(2, "Porto", mailbox)
			s.Game.Map.GetTile(x+1, y, z).InternalAddItem(s.Game.CreateItem(2593, 1))
			box := s.Game.CreateItem(2589, 1)
			box.Attributes().SetInt("depotid", 2)
			s.Game.Map.GetTile(x-1, y-1, z).InternalAddItem(box)
			letter := s.Game.CreateItem(2597, 1)
			letter.Attributes().SetString("text", " Bob \n porto \nconteúdo")
			var attrs otb.PropWriteStream
			letter.SerializeAttr(&attrs)
			letterAttrs = attrs.Bytes()
		}),
		seed: func(t *testing.T, db *sql.DB) {
			t.Helper()
			if _, err := db.Exec(`UPDATE player_items SET attributes=? WHERE player_id=11 AND pid=5 AND itemtype=2597`, letterAttrs); err != nil {
				t.Fatal(err)
			}
		},
	})
	a, b := w.clients["Alice"], w.clients["Bob"]
	for id, want := range map[int32]uint16{2589: 3497, 2597: 3505, 2598: 3506} {
		if got := gameTestItemSprite(w.gameSessionFixture, id); got != want {
			t.Fatalf("sprite %d = %d, want %d", id, got, want)
		}
	}
	if err := b.UseAt(locker, 3497, 3); err != nil {
		t.Fatal(err)
	}
	if _, err := b.Wait(func(e testclient.Event) bool { return e.Op == 0x6E && e.CID == 3 }, 3*time.Second); err != nil {
		t.Fatal(err)
	}
	c := b.V.Containers[3]
	if c == nil || len(c.Items) != 1 || c.Items[0].ClientID != gameTestItemSprite(w.gameSessionFixture, 2594) {
		t.Fatalf("initial locker: %+v", c)
	}
	// Register events on the production login and mail VM.
	doc, err := tools.ParseXML("mail-events-fixture.xml", []byte(`<creaturescripts>
<event type="receivemail" name="MailRecv1" event="script"><![CDATA[function onReceiveMail(cid, sender, item, openBox)
 mailTrace = (mailTrace or "") .. "R1:" .. item.itemid .. ":" .. tostring(openBox) .. ";"; return false end]]></event>
<event type="receivemail" name="MailRecv2" event="script"><![CDATA[function onReceiveMail(cid, sender, item, openBox)
 mailTrace = mailTrace .. "R2:" .. item.itemid .. ":" .. tostring(openBox) .. ";"; return true end]]></event>
<event type="sendmail" name="MailSend1" event="script"><![CDATA[function onSendMail(cid, receiver, item, openBox)
 mailTrace = mailTrace .. "S1:" .. item.itemid .. ":" .. tostring(openBox) .. ";"; return true end]]></event>
<event type="sendmail" name="MailSend2" event="script"><![CDATA[function onSendMail(cid, receiver, item, openBox)
 mailTrace = mailTrace .. "S2:" .. item.itemid .. ":" .. tostring(openBox) .. ";"; return true end]]></event>
</creaturescripts>`))
	if err != nil {
		t.Fatal(err)
	}
	var fixtureErr string
	w.onQueue(func(g *world.Game) {
		for _, node := range doc.Root.Children {
			if node.Type == tools.ElementNode && !w.s.Scripts.CreatureEvents.ParseEventNode(node, "", false) {
				fixtureErr = "event was not loaded"
				return
			}
		}
		receiver, sender := g.PlayerByName("Bob"), g.PlayerByName("Alice")
		if receiver == nil || sender == nil {
			fixtureErr = "players are missing"
			return
		}
		for _, name := range []string{"MailRecv1", "MailRecv2"} {
			if !receiver.RegisterEvent(name) {
				fixtureErr = "registration failed: " + name
				return
			}
		}
		for _, name := range []string{"MailSend1", "MailSend2"} {
			if !sender.RegisterEvent(name) {
				fixtureErr = "registration failed: " + name
				return
			}
		}
	})
	if fixtureErr != "" {
		t.Fatal(fixtureErr)
	}
	w.settle()
	startA, startB := len(a.Hist), len(b.Hist)
	if err := a.ThrowFromSlot(5, mailbox, 1); err != nil {
		t.Fatal(err)
	}
	if _, err := b.Wait(func(e testclient.Event) bool {
		return e.Op == 0xB4 && e.Class == 25 && e.Text == "New mail has arrived."
	}, 3*time.Second); err != nil {
		t.Fatalf("Postal notice: %v", err)
	}
	w.onQueue(func(*world.Game) {
		fixtureErr = w.s.Scripts.CreatureEvents.Interface().State().GetGlobal("mailTrace").String()
	})
	if fixtureErr != "R1:2598:true;R2:2598:true;S1:2598:true;S2:2598:true;" {
		t.Fatalf("callbacks: %s", fixtureErr)
	}
	w.settle()
	for _, event := range a.Hist[startA:] {
		if event.Op == 0xB4 && event.Class == 26 {
			t.Fatalf("unexpected cancellation: %+v", event)
		}
	}
	requireGameEventSequence(t, "postal window", b.Hist[startB:],
		func(e testclient.Event) bool {
			return e.Op == 0x70 && e.CID == 3 && e.Item != nil && e.Item.ClientID == 3505
		},
		func(e testclient.Event) bool {
			return e.Op == 0x71 && e.CID == 3 && e.Slot == 0 && e.Item != nil && e.Item.ClientID == 3506
		},
		func(e testclient.Event) bool {
			return e.Op == 0xB4 && e.Class == 25 && e.Text == "New mail has arrived."
		})
	requireGameEventSequence(t, "tile postal", a.Hist[startA:],
		func(e testclient.Event) bool {
			return e.Op == 0x6A && e.Pos == mailbox && e.Thing != nil && e.Thing.Item != nil && e.Thing.Item.ClientID == 3505
		},
		func(e testclient.Event) bool { return e.Op == 0x6C && e.Pos == mailbox })
	if c = b.V.Containers[3]; c == nil || len(c.Items) != 2 || c.Items[0].ClientID != 3506 || c.Items[1].ClientID != gameTestItemSprite(w.gameSessionFixture, 2594) {
		t.Fatalf("final locker: %+v", c)
	}
}

// An invalid address leaves the accepted move in place and does not stamp the letter.
func TestMailRejectsInvalidAddress860(t *testing.T) {
	for _, tc := range []struct{ name, text, config string }{
		{"missing town", "Bob", ""},
		{"unknown town", "Bob\nNaoExiste", ""},
		{"town with carriage return", "Bob\nPorto\r", ""},
		{"unknown recipient", "Inexistente\nPorto", ""},
		{"disabled town", "Bob\nPorto", `mailboxDisabledTowns = "2,7"`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var mailbox position.Position
			var attrs []byte
			alice := levelEightKnight
			alice.items = [][3]int{{5, 2597, 1}}
			w := startObservedGame(t, observedGameConfig{
				config: "\n" + tc.config + "\n",
				place: placeObservedGameCharacters(alice, levelEightKnight, [][2]int32{{1, 0}}, func(s *Server, x, y, z int32) {
					mailbox = gameTestPosition(x+1, y, z)
					s.Game.AddTown(2, "Porto", mailbox)
					s.Game.Map.GetTile(x+1, y, z).InternalAddItem(s.Game.CreateItem(2593, 1))
					letter := s.Game.CreateItem(2597, 1)
					letter.Attributes().SetString("text", tc.text)
					var out otb.PropWriteStream
					letter.SerializeAttr(&out)
					attrs = out.Bytes()
				}),
				seed: func(t *testing.T, db *sql.DB) {
					t.Helper()
					if _, err := db.Exec(`UPDATE player_items SET attributes=? WHERE player_id=11 AND pid=5 AND itemtype=2597`, attrs); err != nil {
						t.Fatal(err)
					}
				},
			})
			a, b := w.clients["Alice"], w.clients["Bob"]
			startA, startB := len(a.Hist), len(b.Hist)
			if err := a.ThrowFromSlot(5, mailbox, 1); err != nil {
				t.Fatal(err)
			}
			if _, err := a.Wait(func(e testclient.Event) bool {
				return e.Op == 0x6A && e.Pos == mailbox && e.Thing != nil && e.Thing.Item != nil && e.Thing.Item.ClientID == 3505
			}, 3*time.Second); err != nil {
				t.Fatal(err)
			}
			w.onQueue(func(*world.Game) {})
			w.settle()
			if _, ok := a.V.FindItem(mailbox, 3505); !ok {
				t.Fatal("original letter did not remain in the tile")
			}
			for _, h := range [][]testclient.Event{a.Hist[startA:], b.Hist[startB:]} {
				for _, e := range h {
					if e.Op == 0xB4 && (e.Text == "New mail has arrived." || e.Class == byte(26)) {
						t.Fatalf("unexpected message: %+v", e)
					}
					if e.Op == 0x6C && e.Pos == mailbox {
						t.Fatal("card removed from the tile")
					}
				}
			}
		})
	}
}
