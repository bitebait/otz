// SPDX-License-Identifier: GPL-3.0-or-later

package boot

import (
	"database/sql"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/bitebait/otz/internal/enums"
	"github.com/bitebait/otz/internal/position"
	"github.com/bitebait/otz/internal/testclient"
	"github.com/bitebait/otz/internal/world"
)

// Level 8 Alice says "alana res" at house 95's door with 100000 gold in
// crystal coins in her backpack. The sale records the owner with no rent paid;
// a second purchase is refused. Check the debit across all three coin types.
func TestHousePurchaseChargesBuyerAndPersistsOwnerSQLite860(t *testing.T) {
	alice := levelEightKnight
	alice.items = [][3]int{{int(world.SLOT_BACKPACK), 1988, 1}}
	w := startObservedGame(t, observedGameConfig{
		place: placeAliceAt(alice, position.Position{X: 425, Y: 192, Z: 6}),
		seed: func(t *testing.T, d *sql.DB) {
			// Backpack sid 101 holds ten crystal coins (2160), totaling 100000 gold.
			execFixtureSQL(t, d, `INSERT INTO player_items (player_id, sid, pid, itemtype, count, attributes) VALUES (11, 300, 101, 2160, 10, X'')`)
		},
	})
	a := w.clients["Alice"]
	if err := a.Turn(position.NORTH); err != nil {
		t.Fatal(err)
	}

	w.settle()
	var pos position.Position
	var direction position.Direction
	var doors []position.Position
	var price uint32
	var beforeMoney uint32
	w.onQueue(func(g *world.Game) {
		p := g.PlayerByName("Alice")
		pos, direction = p.Position(), p.Direction()
		h := g.HouseByID(95)
		doors, price = h.DoorPositions(), h.Price()
		if price != uint32(len(h.Tiles()))*1000 {
			t.Errorf("price=%d for %d tiles", price, len(h.Tiles()))
		}
		tl := g.Map.TileAt(position.Position{X: 425, Y: 191, Z: 6})
		for _, it := range tl.Items() {
			t.Logf("Tile door: item=%d doorID=%d isDoor=%v", it.ID, it.DoorID(), it.Type().IsDoor())
		}
		beforeMoney = p.ItemCount(2160, -1)*10000 + p.ItemCount(2152, -1)*100 + p.ItemCount(2148, -1)
	})
	t.Logf("position=%v direction=%v doors=%v price=%d gold=%d", pos, direction, doors, price, beforeMoney)
	if pos != (position.Position{X: 425, Y: 192, Z: 6}) || direction != position.NORTH || len(doors) != 1 || doors[0] != (position.Position{X: 425, Y: 191, Z: 6}) || beforeMoney != 100000 {
		t.Fatal("mass, direction or door do not match the scenario")
	}
	const fixedTime int64 = 1700000000
	w.onQueue(func(g *world.Game) { g.Now = func() int64 { return fixedTime * 1000 } })
	startBuy := len(a.Hist)
	sendGameSpeech(t, a, "alana res")
	if _, err := a.Wait(func(e testclient.Event) bool {
		return e.Op == 0xB4 && e.Text == "You have successfully bought this house, remember to leave money at bank or depot of this town for rent."
	}, 3*time.Second); err != nil {
		t.Fatalf("purchase: %v; events: %s", err, formatGameEventHistory(a.Hist))
	}
	w.settle()

	var afterMoney uint32
	w.onQueue(func(g *world.Game) {
		p := g.PlayerByName("Alice")
		afterMoney = p.ItemCount(2160, -1)*10000 + p.ItemCount(2152, -1)*100 + p.ItemCount(2148, -1)
	})
	if afterMoney != beforeMoney-price {
		t.Errorf("gold after purchase = %d, want %d", afterMoney, beforeMoney-price)
	}
	var owner, paid, lastWarning int64
	if err := w.db.QueryRow(`SELECT owner, paid, lastwarning FROM houses WHERE id=95 AND world_id=0`).Scan(&owner, &paid, &lastWarning); err != nil {
		t.Fatal(err)
	}
	if owner != 11 {
		t.Fatalf("Owner of box 95 = %d, want 11 (Alice)", owner)
	}
	if paid != 0 {
		t.Fatalf("paid = %d, want 0", paid)
	}
	if lastWarning != fixedTime {
		t.Fatalf("Lastwarning = %d, want %d", lastWarning, fixedTime)
	}
	requireObservedMagicEffect(t, a.Hist[startBuy:], uint32(enums.MAGIC_EFFECT_WRAPS_BLUE))
	if _, err := a.Wait(func(e testclient.Event) bool { return e.Op == 0xAA && e.Text == "alana res" }, time.Second); err != nil {
		// Check history too because speech may arrive before the message.
		found := false
		for _, e := range a.Hist[startBuy:] {
			if e.Op == 0xAA && e.Text == "alana res" {
				found = true
			}
		}
		if !found {
			t.Errorf("talks about the absent purchase: %s", formatGameEventHistory(a.Hist[startBuy:]))
		}
	}

	// The second purchase fails because she already owns a house.
	start := len(a.Hist)
	sendGameSpeech(t, a, "alana res")
	if _, err := a.Wait(func(e testclient.Event) bool {
		return e.Op == 0xB4 && e.Text == "You already rent another house."
	}, 3*time.Second); err != nil {
		t.Fatalf("Second purchase: %v", err)
	}
	w.settle()
	requireObservedMagicEffect(t, a.Hist[start:], uint32(enums.MAGIC_EFFECT_POFF))
	rejectMatchingGameEvents(t, "second purchase without new purchase", a.Hist[start:], func(e testclient.Event) bool {
		return e.Op == 0xB4 && e.Text == "You have successfully bought this house, remember to leave money at bank or depot of this town for rent."
	})
}

func TestHousePurchaseRefusalsSQLite860(t *testing.T) {
	cases := []struct {
		name, config, want string
		at                 position.Position
		free               bool
		seedDepotGold      bool
	}{
		{"door without ID", "", "You have to be looking at door of flat you would like to purchase.", position.Position{X: 167, Y: 360, Z: 6}, false, false},
		{"gold in the depot", "", "You do not have enough money.", position.Position{X: 425, Y: 192, Z: 6}, false, true},
		{"without premium", "freePremium = false\nhouseNeedPremium = true\n", "You need a premium account.", position.Position{X: 425, Y: 192, Z: 6}, true, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			w := startObservedGame(t, observedGameConfig{
				config: tc.config,
				place:  placeAliceAt(levelEightKnight, tc.at),
				seed: func(t *testing.T, db *sql.DB) {
					if tc.free {
						execFixtureSQL(t, db, `UPDATE accounts SET premdays=0 WHERE id=10`)
					}
					if tc.seedDepotGold {
						execFixtureSQL(t, db, `INSERT INTO player_depotitems (player_id,sid,pid,itemtype,count,attributes) VALUES (11,101,2,2589,1,X''), (11,102,101,2594,1,X''), (11,103,102,2160,10,X'')`)
					}
				},
			})
			a := w.clients["Alice"]
			if tc.seedDepotGold {
				var n uint32
				var ok bool
				w.onQueue(func(g *world.Game) { n, ok = g.PlayerDepotItems(g.PlayerByName("Alice"), 2) })
				if !ok || n != 2 {
					t.Fatalf("depot loaded: n=%d ok=%v, want 2 items", n, ok)
				}
			}
			if err := a.Turn(position.NORTH); err != nil {
				t.Fatal(err)
			}
			sendGameSpeech(t, a, "alana res")
			if _, err := a.Wait(func(e testclient.Event) bool { return e.Op == 0xB4 && e.Text == tc.want }, 3*time.Second); err != nil {
				t.Fatalf("refusal %q: %v; events: %s", tc.want, err, formatGameEventHistory(a.Hist))
			}
		})
	}
}

// House purchase flow on a disposable MariaDB fixture.
func TestHousePurchaseChargesBuyerAndPersistsOwnerMariaDB860(t *testing.T) {
	fixture := openMySQLTestDatabase(t, "TFS3777_K1_MYSQL", "tfs_k1_fixture")
	db := fixture.db
	seedAlice(t, db)
	env := newReservedEnv(t, combatTestConfig+fixture.config)
	s, done := startRun(t, env)
	t.Cleanup(func() {
		s.Shutdown()
		select {
		case e := <-done:
			if e != nil {
				t.Error(e)
			}
		case <-time.After(10 * time.Second):
			t.Error("server did not stop")
		}
	})
	exec := func(q string, args ...any) {
		t.Helper()
		if _, err := db.Exec(q, args...); err != nil {
			t.Fatal(err)
		}
	}
	exec("UPDATE players SET level=8,posx=425,posy=192,posz=6 WHERE id=11")
	exec("INSERT INTO player_items (player_id,sid,pid,itemtype,count,attributes) VALUES (11,101,3,1988,1,X''),(11,300,101,2160,10,X'')")
	w := &observedGameFixture{t: t, players: map[string]gameTestCharacter{}}
	w.gameSessionFixture = &gameSessionFixture{s: s, db: db, port: env.ports[1], clients: map[string]*testclient.Game{}}
	w.onQueue(func(g *world.Game) { g.Now = func() int64 { return 1700000000000 } })
	a := w.login("Alice")
	w.settle()
	if err := a.Turn(position.NORTH); err != nil {
		t.Fatal(err)
	}
	w.settle()
	var money, price uint32
	w.onQueue(func(g *world.Game) {
		p := g.PlayerByName("Alice")
		money = p.ItemCount(2160, -1)*10000 + p.ItemCount(2152, -1)*100 + p.ItemCount(2148, -1)
		price = g.HouseByID(95).Price()
	})
	if money != 100000 || price != 21000 {
		t.Fatalf("mass: money=%d price=%d", money, price)
	}
	start := len(a.Hist)
	sendGameSpeech(t, a, "alana res")
	if _, err := a.Wait(func(e testclient.Event) bool {
		return e.Op == 0xB4 && strings.HasPrefix(e.Text, "You have successfully bought this house,")
	}, 3*time.Second); err != nil {
		t.Fatalf("purchase: %v %s", err, formatGameEventHistory(a.Hist))
	}
	w.settle()
	requireObservedMagicEffect(t, a.Hist[start:], uint32(enums.MAGIC_EFFECT_WRAPS_BLUE))
	foundSpeech := false
	for _, e := range a.Hist[start:] {
		if e.Op == 0xAA && e.Text == "alana res" && e.Class == 1 {
			foundSpeech = true
		}
	}
	if !foundSpeech {
		t.Errorf("talks about the absent purchase: %s", formatGameEventHistory(a.Hist[start:]))
	}
	w.onQueue(func(g *world.Game) {
		p := g.PlayerByName("Alice")
		money = p.ItemCount(2160, -1)*10000 + p.ItemCount(2152, -1)*100 + p.ItemCount(2148, -1)
	})
	var owner, paid, warning int64
	if err := db.QueryRow("SELECT owner,paid,lastwarning FROM houses WHERE id=95 AND world_id=0").Scan(&owner, &paid, &warning); err != nil {
		t.Fatal(err)
	}
	if money != 79000 || owner != 11 || paid != 0 || warning != 1700000000 {
		t.Fatalf("purchase: money=%d owner=%d paid=%d warning=%d", money, owner, paid, warning)
	}
	start = len(a.Hist)
	sendGameSpeech(t, a, "alana res")
	if _, err := a.Wait(func(e testclient.Event) bool { return e.Op == 0xB4 && e.Text == "You already rent another house." }, 3*time.Second); err != nil {
		t.Fatalf("Second purchase: %v %s", err, formatGameEventHistory(a.Hist))
	}
	w.settle()
	requireObservedMagicEffect(t, a.Hist[start:], uint32(enums.MAGIC_EFFECT_POFF))
}

func TestHousePurchaseRefusalsMariaDB860(t *testing.T) {
	fixture := openMySQLTestDatabase(t, "TFS3777_K1_MYSQL", "tfs_k1_fixture")
	db := fixture.db
	variant := os.Getenv("TFS3777_K1_VARIANT")
	if variant != "depot" && variant != "premium" {
		t.Fatal("variant must be depot or premium")
	}
	seedAlice(t, db)
	exec := func(q string, args ...any) {
		t.Helper()
		if _, e := db.Exec(q, args...); e != nil {
			t.Fatal(e)
		}
	}
	exec("UPDATE players SET level=8,posx=425,posy=192,posz=6 WHERE id=11")
	config := ""
	want := "You do not have enough money."
	if variant == "depot" {
		exec("INSERT INTO player_depotitems (player_id,sid,pid,itemtype,count,attributes) VALUES (11,101,2,2589,1,X''),(11,102,101,2594,1,X''),(11,103,102,2160,10,X'')")
	} else {
		exec("UPDATE accounts SET premdays=0 WHERE id=10")
		config = "\nfreePremium = false\nhouseNeedPremium = true\n"
		want = "You need a premium account."
	}
	env := newReservedEnv(t, combatTestConfig+fixture.config+config)
	s, done := startRun(t, env)
	t.Cleanup(func() {
		s.Shutdown()
		select {
		case e := <-done:
			if e != nil {
				t.Error(e)
			}
		case <-time.After(10 * time.Second):
			t.Error("server did not stop")
		}
	})
	w := &observedGameFixture{t: t, players: map[string]gameTestCharacter{}}
	w.gameSessionFixture = &gameSessionFixture{s: s, db: db, port: env.ports[1], clients: map[string]*testclient.Game{}}
	a := w.login("Alice")
	w.settle()
	if variant == "depot" {
		var n uint32
		var ok bool
		w.onQueue(func(g *world.Game) { n, ok = g.PlayerDepotItems(g.PlayerByName("Alice"), 2) })
		if !ok || n != 2 {
			t.Fatalf("loaded depot=%d ok=%v", n, ok)
		}
	}
	if err := a.Turn(position.NORTH); err != nil {
		t.Fatal(err)
	}
	w.settle()
	start := len(a.Hist)
	sendGameSpeech(t, a, "alana res")
	if _, err := a.Wait(func(e testclient.Event) bool { return e.Op == 0xB4 && e.Text == want }, 3*time.Second); err != nil {
		t.Fatalf("refusal %s: %v %s", variant, err, formatGameEventHistory(a.Hist))
	}
	w.settle()
	requireObservedMagicEffect(t, a.Hist[start:], uint32(enums.MAGIC_EFFECT_POFF))
	var owner int64
	if err := db.QueryRow("SELECT owner FROM houses WHERE id=95 AND world_id=0").Scan(&owner); err != nil || owner != 0 {
		t.Fatalf("owner=%d error=%v", owner, err)
	}
}
