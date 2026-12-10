// SPDX-License-Identifier: GPL-3.0-or-later

package boot

import (
	"bytes"
	"database/sql"
	"fmt"
	"path/filepath"
	"syscall"
	"testing"
	"time"

	"github.com/bitebait/otz/internal/enums"
	"github.com/bitebait/otz/internal/position"
	"github.com/bitebait/otz/internal/testclient"
	"github.com/bitebait/otz/internal/world"
)

// Opening the access list grants a single edit. A reply consumes that edit, so replaying the reply cannot change the list again.
func TestHouseAccessListUpdatesEvictAndPersistSQLite860(t *testing.T) {
	w := startObservedGame(t, observedGameConfig{
		preBoot: func(t *testing.T, db *sql.DB) {
			execFixtureSQL(t, db,
				`INSERT INTO houses (id, world_id, owner, name) VALUES (1, 0, 11, 'Rhyves Flats 14')`,
				`INSERT INTO house_lists (house_id, world_id, listid, list) VALUES (1, 0, 256, 'Convidado')`)
		},
		place: func(s *Server) []gameTestCharacter {
			if !populateHouseTradeFixture(s) {
				return nil
			}
			return []gameTestCharacter{{voc: 4, level: 8, mana: 50, pos: tradeTestHouseTile}}
		},
	})
	alice := w.clients["Alice"]
	open := func(want string) uint32 {
		t.Helper()
		sendGameSpeech(t, alice, "aleta sio")
		ev, err := alice.WaitOp(0x97, 3*time.Second)
		if err != nil || ev.Value != 0 || ev.Text != want {
			t.Fatalf("list window: %+v, error %v, expected text %q", ev, err, want)
		}
		return ev.ID
	}

	id := open("Convidado")
	if err := alice.HouseList(0, id, "Visitante"); err != nil {
		t.Fatal(err)
	}
	if err := alice.HouseList(0, id, "Do not save"); err != nil {
		t.Fatal(err)
	}
	if next := open("Visitante"); next == id {
		t.Fatal("server reused window id")
	}

	var moved enums.ReturnValue
	w.onQueue(func(g *world.Game) {
		p := g.PlayerByName("Alice")
		moved = g.TeleportThing(&p.Creature, nil, tradeTestStreetTile, false, true)
	})
	if moved != enums.RET_NOERROR {
		t.Fatalf("Alice did not reach the street: %v", moved)
	}
	w.settle()
	start := len(alice.Hist)
	sendGameSpeech(t, alice, "aleta sio")
	if _, err := alice.Wait(func(ev testclient.Event) bool {
		return ev.Op == 0xB4 && ev.Text == "Sorry, not possible."
	}, 3*time.Second); err != nil {
		t.Fatalf("edition outside the house: %v", err)
	}
	w.settle()
	requireObservedMagicEffect(t, alice.Hist[start:], uint32(enums.MAGIC_EFFECT_POFF))
	rejectMatchingGameEvents(t, "edition outside the house", alice.Hist[start:], matchesGameOpcode(0x97))
}

const houseRentTestEpoch = 1700000000

const houseRentTestConfig = `
houseRentPeriod = 'daily'
housePriceAsRent = true
houseNeedPremium = false
houseCleanOld = 0
bankSystem = false
`

func TestHouseRentWarningsAndEvictionSQLite(t *testing.T) {
	dbFile := filepath.Join(t.TempDir(), "test.s3db")
	makeSQLite(t, refRoot(t), dbFile)
	db, err := sql.Open("sqlite", dbFile)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	seedAlice(t, db)
	execFixtureSQL(t, db,
		`INSERT INTO houses (id, owner, name, lastwarning) VALUES (1, 11, 'Rhyves Flats 14', 1700000000)`,
		`INSERT INTO house_lists (house_id, listid, list) VALUES (1, 256, 'Convidado')`)
	for _, day := range []struct {
		name                        string
		now, owner, warnings, stamp int64
	}{
		{"before warning", houseRentTestEpoch, 11, 0, houseRentTestEpoch},
		{"warning", houseRentTestEpoch + 86400, 11, 1, houseRentTestEpoch + 86400},
		{"eviction", houseRentTestEpoch + 172800, 0, 0, 0},
	} {
		if passed := t.Run(day.name, func(t *testing.T) {
			env := newReservedEnv(t, houseRentTestConfig+fmt.Sprintf("sqlFile = %q\n", dbFile))
			s, done := startRun(t, env)
			w := &observedGameFixture{t: t, gameSessionFixture: &gameSessionFixture{s: s}}
			var rent uint32
			w.onQueue(func(g *world.Game) {
				g.Now = func() int64 { return day.now * 1000 }
				rent = g.HouseByID(1).Rent()
				if day.owner == 0 {
					g.Map.TileAt(tradeTestHouseTile).InternalAddItem(g.CreateItem(2643, 1))
				}
			})
			s.handleSignal(syscall.SIGQUIT)
			select {
			case err := <-done:
				if err != nil {
					t.Fatal(err)
				}
			case <-time.After(5 * time.Second):
				t.Fatal("Run didn't stop after charging rent")
			}
			var owner, paid, warnings, stamp int64
			if err := db.QueryRow(`SELECT owner, paid, warnings, lastwarning FROM houses WHERE id=1 AND world_id=0`).Scan(&owner, &paid, &warnings, &stamp); err != nil {
				t.Fatal(err)
			}
			if rent == 0 || owner != day.owner || paid != 0 || warnings != day.warnings || stamp != day.stamp {
				t.Fatalf("rent=%d owner=%d paid=%d warnings=%d lastwarning=%d", rent, owner, paid, warnings, stamp)
			}
			var letter []byte
			err := db.QueryRow(`SELECT item.attributes FROM player_depotitems item
				JOIN player_depotitems locker ON item.player_id=locker.player_id AND item.pid=locker.sid
				WHERE item.player_id=11 AND item.itemtype=2598 AND locker.pid=2 AND locker.itemtype=2589`).Scan(&letter)
			if day.now == houseRentTestEpoch {
				if err != sql.ErrNoRows {
					t.Fatalf("rent warning letter before rent was due: %q (%v)", letter, err)
				}
				return
			}
			want := fmt.Sprintf("Warning!\nThe daily rent of %d gold for your house \"Rhyves Flats 14\" has to be paid. Have it within 1 days or you will lose your house.", rent)
			if err != nil || !bytes.Contains(letter, []byte(want)) {
				t.Fatalf("letter in the locker 2: %q (%v), expected text %q", letter, err, want)
			}
			if day.owner == 0 {
				var lists, boots int
				if err := db.QueryRow(`SELECT COUNT(*) FROM house_lists WHERE house_id=1 AND world_id=0`).Scan(&lists); err != nil {
					t.Fatal(err)
				}
				if err := db.QueryRow(`SELECT COUNT(*) FROM player_depotitems item JOIN player_depotitems locker
					ON item.player_id=locker.player_id AND item.pid=locker.sid
					WHERE item.player_id=11 AND item.itemtype=2643 AND locker.pid=2 AND locker.itemtype=2589`).Scan(&boots); err != nil {
					t.Fatal(err)
				}
				if lists != 0 || boots != 1 {
					t.Errorf("after eviction: lists=%d, boots on the locker 2=%d", lists, boots)
				}
			}
		}); !passed {
			return
		}
	}
}

func TestHouseAuctionsChargeAndAssignOwnerSQLite860(t *testing.T) {
	w := startObservedGame(t, observedGameConfig{
		config: houseRentTestConfig + "bankSystem = true\n",
		place: func(*Server) []gameTestCharacter {
			return []gameTestCharacter{{voc: 4, level: 8, pos: tradeTestStreetTile}}
		},
		seed: func(t *testing.T, db *sql.DB) {
			execFixtureSQL(t, db,
				`UPDATE players SET balance=100000 WHERE id=11`,
				`INSERT INTO houses (id, owner, name) VALUES (999, 0, 'Missing from the map')`,
				`INSERT INTO house_auctions (house_id, player_id, bid, endtime) VALUES (1, 11, 500, 1699999999), (999, 11, 500, 1699999999)`)
		},
	})
	w.onQueue(func(g *world.Game) {
		g.Now = func() int64 { return houseRentTestEpoch * 1000 }
		if err := w.s.Scripts.TalkActions.Interface().State().DoString(`assert(doUpdateHouseAuctions() == false)`); err != nil {
			t.Error(err)
			return
		}
		h := g.HouseByID(1)
		balance := g.PlayerByName("Alice").Balance()
		if h.Owner() != 11 || h.PaidUntil() != houseRentTestEpoch+86400 || balance != 100000-uint64(h.Rent())-500 {
			t.Errorf("Owner=%d parent=%d rental=%d balance=%d", h.Owner(), h.PaidUntil(), h.Rent(), balance)
		}
	})
	var auction, owner, paid int64
	if err := w.db.QueryRow(`SELECT COALESCE(SUM(house_id), 0) FROM house_auctions WHERE world_id=0`).Scan(&auction); err != nil {
		t.Fatal(err)
	}
	if err := w.db.QueryRow(`SELECT owner, paid FROM houses WHERE id=1 AND world_id=0`).Scan(&owner, &paid); err != nil {
		t.Fatal(err)
	}
	if auction != 999 || owner != 11 || paid != houseRentTestEpoch+86400 {
		t.Errorf("remaining auctions (sum)=%d, owner=%d, parent=%d", auction, owner, paid)
	}
}

func TestHouseCleanupMovesItemsToTownDepotSQLite860(t *testing.T) {
	var entry position.Position
	w := startObservedGame(t, observedGameConfig{
		preBoot: func(t *testing.T, db *sql.DB) {
			execFixtureSQL(t, db, `INSERT INTO houses (id, owner, name) VALUES (1, 11, 'Rhyves Flats 14')`)
		},
		place: func(s *Server) []gameTestCharacter {
			if !populateHouseTradeFixture(s) {
				return nil
			}
			g := s.Game
			h := g.HouseByID(1)
			entry = h.Entry()
			for _, tile := range h.Tiles() {
				if tile.Position().Z != tradeTestHouseTile.Z || tile.Position() == tradeTestHouseTile || tile.HasFlag(world.TILESTATE_BLOCKSOLID) {
					continue
				}
				return []gameTestCharacter{
					{voc: 4, level: 8, pos: tradeTestHouseTile},
					{id: 12, name: "Bob", voc: 4, level: 8, pos: tile.Position()},
				}
			}
			return nil
		},
		seed: func(t *testing.T, db *sql.DB) {
			execFixtureSQL(t, db, `UPDATE players SET group_id=6 WHERE id=12`)
		},
	})
	alice := w.clients["Alice"]
	start := len(alice.Hist)
	w.onQueue(func(g *world.Game) {
		bob := g.PlayerByName("Bob")
		if !bob.HasFlag(enums.PlayerFlag_CanEditHouses) {
			t.Error("Bob needs flag CanEditHouses")
			return
		}
		var chest *world.Item
		for id := 100; id < w.s.Items.Size() && id <= 65535; id++ {
			it := w.s.Items.Get(int32(id))
			if it.IsContainer() && !it.Pickupable && !it.IsDepot() && it.MaxItems >= 2 {
				chest = g.CreateItem(uint16(id), 1)
				break
			}
		}
		if chest == nil {
			t.Error("datapack without fixed container")
			return
		}
		chest.AddItem(g.CreateItem(2398, 1))
		chest.AddItem(g.CreateItem(2650, 1))
		tile := g.Map.TileAt(tradeTestHouseTile)
		tile.InternalAddItem(chest)
		tile.InternalAddItem(g.CreateItem(2643, 1))
		if err := w.s.Scripts.TalkActions.Interface().State().DoString(`assert(doCleanHouse(1))`); err != nil {
			t.Error(err)
			return
		}
		if chest.IsRemoved() || len(chest.Contents()) != 0 || bob.Position() != w.players["Bob"].pos {
			t.Errorf("chest removed=%v, children=%d, Bob=%v", chest.IsRemoved(), len(chest.Contents()), bob.Position())
		}
		g.SaveServerNow(false)
	})
	if _, err := alice.WaitOp(0x64, 3*time.Second); err != nil || alice.V.Pos != entry {
		t.Fatalf("Alice's teleport: position %v, entry %v, error %v", alice.V.Pos, entry, err)
	}
	w.settle()
	requireObservedMagicEffect(t, alice.Hist[start:], uint32(enums.MAGIC_EFFECT_POFF))
	requireObservedMagicEffect(t, alice.Hist[start:], uint32(enums.MAGIC_EFFECT_TELEPORT))
	var moved int
	if err := w.db.QueryRow(`SELECT COUNT(DISTINCT item.itemtype) FROM player_depotitems item
		JOIN player_depotitems locker ON item.player_id=locker.player_id AND item.pid=locker.sid
		WHERE item.player_id=11 AND item.itemtype IN (2398, 2643, 2650) AND locker.pid=2 AND locker.itemtype=2589`).Scan(&moved); err != nil {
		t.Fatal(err)
	}
	if moved != 3 {
		t.Errorf("city locker 2 received %d from 3 items", moved)
	}
}
