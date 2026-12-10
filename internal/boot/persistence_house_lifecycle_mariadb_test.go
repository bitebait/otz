// SPDX-License-Identifier: GPL-3.0-or-later

package boot

import (
	"bytes"
	"database/sql"
	"fmt"
	"testing"
	"time"

	"github.com/bitebait/otz/internal/enums"
	"github.com/bitebait/otz/internal/position"
	"github.com/bitebait/otz/internal/testclient"
	"github.com/bitebait/otz/internal/world"
)

func loginDepotCharacter(w *observedGameFixture, name string, id int, pos position.Position) *testclient.Game {
	w.t.Helper()
	if _, err := w.db.Exec("UPDATE players SET level=8,posx=?,posy=?,posz=? WHERE id=?", pos.X, pos.Y, pos.Z, id); err != nil {
		w.t.Fatal(err)
	}
	w.players[name] = gameTestCharacter{pos: pos}
	return w.login(name)
}

func TestHouseRentWarningsAndEvictionMariaDB(t *testing.T) {
	d, config := openDepotTestMariaDB(t)
	execFixtureSQL(t, d,
		"INSERT INTO houses (id, owner, name, lastwarning) VALUES (1, 11, 'Rhyves Flats 14', 1700000000)",
		"INSERT INTO house_lists (house_id, listid, list) VALUES (1, 256, 'Convidado')")
	for _, day := range []struct {
		name                        string
		now, owner, warnings, stamp int64
	}{
		{"antes_do_aviso", houseRentTestEpoch, 11, 0, houseRentTestEpoch},
		{"aviso", houseRentTestEpoch + 86400, 11, 1, houseRentTestEpoch + 86400},
		{"despejo", houseRentTestEpoch + 172800, 0, 0, 0},
	} {
		if !t.Run(day.name, func(t *testing.T) {
			w := startDepotPersistenceServer(t, d, config+houseRentTestConfig)
			var rent uint32
			w.onQueue(func(g *world.Game) {
				g.Now = func() int64 { return day.now * 1000 }
				rent = g.HouseByID(1).Rent()
				if day.owner == 0 {
					g.Map.TileAt(tradeTestHouseTile).InternalAddItem(g.CreateItem(2643, 1))
				}
			})
			w.stop()

			var owner, paid, warnings, stamp int64
			if err := d.QueryRow("SELECT owner, paid, warnings, lastwarning FROM houses WHERE id=1 AND world_id=0").Scan(&owner, &paid, &warnings, &stamp); err != nil {
				t.Fatal(err)
			}
			if rent == 0 || owner != day.owner || paid != 0 || warnings != day.warnings || stamp != day.stamp {
				t.Fatalf("rent=%d owner=%d paid=%d warnings=%d lastwarning=%d", rent, owner, paid, warnings, stamp)
			}
			var letter []byte
			err := d.QueryRow("SELECT item.attributes" + secondLockerItemsSQL + " AND item.itemtype=2598").Scan(&letter)
			if day.now == houseRentTestEpoch {
				if err != sql.ErrNoRows {
					t.Fatalf("letter before notice: %q (%v)", letter, err)
				}
				return
			}
			want := fmt.Sprintf("Warning!\nThe daily rent of %d gold for your house \"Rhyves Flats 14\" has to be paid. Have it within 1 days or you will lose your house.", rent)
			if err != nil || !bytes.Contains(letter, []byte(want)) {
				t.Fatalf("letter in the locker 2: %q (%v), expected text %q", letter, err, want)
			}
			if day.owner == 0 {
				var lists, boots int
				if err := d.QueryRow("SELECT COUNT(*) FROM house_lists WHERE house_id=1 AND world_id=0").Scan(&lists); err != nil {
					t.Fatal(err)
				}
				if err := d.QueryRow("SELECT COUNT(*)" + secondLockerItemsSQL + " AND item.itemtype=2643").Scan(&boots); err != nil {
					t.Fatal(err)
				}
				if lists != 0 || boots != 1 {
					t.Errorf("after eviction: lists=%d, boots on the locker 2=%d", lists, boots)
				}
			}
		}) {
			return
		}
	}
}

func TestHouseAuctionsChargeAndAssignOwnerMariaDB(t *testing.T) {
	d, config := openDepotTestMariaDB(t)
	w := startDepotPersistenceServer(t, d, config+houseRentTestConfig+"bankSystem = true\n")
	execFixtureSQL(t, d,
		"UPDATE players SET balance=100000 WHERE id=11",
		"INSERT INTO houses (id, owner, name) VALUES (999, 0, 'Missing from the map')",
		"INSERT INTO house_auctions (house_id, player_id, bid, endtime) VALUES (1, 11, 500, 1699999999), (999, 11, 500, 1699999999)")
	loginDepotCharacter(w, "Alice", 11, tradeTestStreetTile)
	w.settle()
	var wantBalance uint64
	w.onQueue(func(g *world.Game) {
		g.Now = func() int64 { return houseRentTestEpoch * 1000 }
		if err := w.s.Scripts.TalkActions.Interface().State().DoString("assert(doUpdateHouseAuctions() == false)"); err != nil {
			t.Error(err)
			return
		}
		h := g.HouseByID(1)
		wantBalance = 100000 - uint64(h.Rent()) - 500
		if balance := g.PlayerByName("Alice").Balance(); h.Owner() != 11 || h.PaidUntil() != houseRentTestEpoch+86400 || balance != wantBalance {
			t.Errorf("Owner=%d parent=%d rental=%d balance=%d", h.Owner(), h.PaidUntil(), h.Rent(), balance)
		}
	})
	var auction, owner, paid int64
	var balance uint64
	if err := d.QueryRow("SELECT house_id FROM house_auctions WHERE world_id=0").Scan(&auction); err != nil {
		t.Fatal(err)
	}
	var count int
	if err := d.QueryRow("SELECT COUNT(*) FROM house_auctions WHERE world_id=0").Scan(&count); err != nil {
		t.Fatal(err)
	}
	if err := d.QueryRow("SELECT owner, paid FROM houses WHERE id=1 AND world_id=0").Scan(&owner, &paid); err != nil {
		t.Fatal(err)
	}
	if err := d.QueryRow("SELECT balance FROM players WHERE id=11").Scan(&balance); err != nil {
		t.Fatal(err)
	}
	if count != 1 || auction != 999 || owner != 11 || paid != houseRentTestEpoch+86400 || balance != wantBalance {
		t.Errorf("auctions=%d id=%d owner=%d paid=%d balance=%d, expected %d", count, auction, owner, paid, balance, wantBalance)
	}
}

func TestHouseCleanupMovesItemsToTownDepotMariaDB(t *testing.T) {
	d, config := openDepotTestMariaDB(t)
	seedHouseTradeCharacters(t, d, map[int]string{101: "Bob"})
	execFixtureSQL(t, d,
		"INSERT INTO houses (id, owner, name) VALUES (1, 11, 'Rhyves Flats 14')",
		"UPDATE players SET group_id=6 WHERE id=101")
	w := startDepotPersistenceServer(t, d, config)
	var entry, bobPos position.Position
	w.onQueue(func(g *world.Game) {
		if !populateHouseTradeFixture(w.s) {
			t.Error("unexpected house tile")
			return
		}
		h := g.HouseByID(1)
		entry = h.Entry()
		for _, tile := range h.Tiles() {
			pos := tile.Position()
			if pos.Z == tradeTestHouseTile.Z && pos != tradeTestHouseTile && !tile.HasFlag(world.TILESTATE_BLOCKSOLID) {
				bobPos = pos
				return
			}
		}
	})
	if bobPos == (position.Position{}) {
		t.Fatal("no tile accessible for Bob in the house")
	}
	alice := loginDepotCharacter(w, "Alice", 11, tradeTestHouseTile)
	loginDepotCharacter(w, "Bob", 101, bobPos)
	w.settle()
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
		if err := w.s.Scripts.TalkActions.Interface().State().DoString("assert(doCleanHouse(1))"); err != nil {
			t.Error(err)
			return
		}
		if chest.IsRemoved() || len(chest.Contents()) != 0 || bob.Position() != bobPos {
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
	var count int
	if err := d.QueryRow("SELECT COUNT(DISTINCT item.itemtype)" + secondLockerItemsSQL + " AND item.itemtype IN (2398, 2643, 2650)").Scan(&count); err != nil {
		t.Fatal(err)
	}
	if count != 3 {
		t.Errorf("city locker 2 received %d from 3 items", count)
	}
}

func TestHouseAccessListUpdatesEvictAndPersistMariaDB(t *testing.T) {
	d, config := openDepotTestMariaDB(t)
	execFixtureSQL(t, d,
		"INSERT INTO houses (id, owner, name) VALUES (1, 11, 'Rhyves Flats 14')",
		"INSERT INTO house_lists (house_id, listid, list) VALUES (1, 256, 'Convidado')")
	w := startDepotPersistenceServer(t, d, config)
	w.onQueue(func(*world.Game) {
		if !populateHouseTradeFixture(w.s) {
			t.Error("unexpected house tile")
		}
	})
	alice := loginDepotCharacter(w, "Alice", 11, tradeTestHouseTile)
	w.settle()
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

	w.onQueue(func(g *world.Game) { g.SaveServerNow(false) })
	var list string
	if err := d.QueryRow("SELECT list FROM house_lists WHERE house_id=1 AND world_id=0 AND listid=256").Scan(&list); err != nil || list != "Visitante" {
		t.Fatalf("Recorded list: %q (%v)", list, err)
	}
}

const logoutSaveStorageKey, logoutSaveStorageValue = 30002, "73"

const logoutSaveRejectedMessage = "logout storage save rejected"

type logoutSaveAttempt struct {
	preSave bool
	saved   bool
}
