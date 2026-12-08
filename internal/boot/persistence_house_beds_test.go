// SPDX-License-Identifier: GPL-3.0-or-later

package boot

import (
	"database/sql"
	"testing"
	"time"

	"github.com/bitebait/otz/internal/enums"
	"github.com/bitebait/otz/internal/position"
	"github.com/bitebait/otz/internal/testclient"
	"github.com/bitebait/otz/internal/world"
)

// Save and restart the server before waking to verify that the bed state survives restart.
func TestHouseBedStateSurvivesRestart860(t *testing.T) {
	t.Run("binary", func(t *testing.T) { checkBedSleepKickAndRelog860(t, "true") })
	t.Run("relational", func(t *testing.T) { checkBedSleepKickAndRelog860(t, "false") })
}

func checkBedSleepKickAndRelog860(t *testing.T, houseStorage string) {
	testHouseBedKickAndRelog(t, houseStorage, houseStorage == "")
}

func testHouseBedKickAndRelog(t *testing.T, houseStorage string, wallClock bool) {
	t.Helper()
	const timeout = 3 * time.Second
	const (
		freeLeft, freeRight     = 2489, 2490 // 1756, 1757 in the OTB
		asleepLeft, asleepRight = 2501, 2502 // 1768, 1769 in the OTB
	)
	left, right := gameTestPosition(419, 186, 6), gameTestPosition(420, 186, 6)
	alice, beto := levelEightKnight, levelEightKnight
	alice.id, alice.name, alice.pos = 11, "Alice", gameTestPosition(419, 187, 6)
	beto.id, beto.name, beto.pos = 21, "Beto", gameTestPosition(420, 187, 6)
	cfg := "\nhouseRentPeriod = 'never'\nbedsRequirePremium = true\n"
	if houseStorage != "" {
		cfg += "useHouseDataStorage = " + houseStorage + "\n"
	}
	w := startObservedGame(t, observedGameConfig{
		config:          cfg,
		manualTime:      !wallClock,
		noAmbientSpawns: true,
		preBoot: func(t *testing.T, db *sql.DB) {
			// The guest list resolves names while the house loads.
			execFixtureSQL(t, db,
				`INSERT INTO accounts (id, name, password, premdays, group_id) VALUES (21, 'beto', 'pw', 0, 1)`,
				`INSERT INTO players (id, name, world_id, group_id, account_id, town_id, conditions, rank_id) VALUES (21, 'Beto', 0, 1, 21, 1, X'', 0)`,
				`INSERT INTO houses (id, world_id, owner, name) VALUES (96, 0, 11, 'Snowcapped Street 3')`,
				`INSERT INTO house_lists (house_id, world_id, listid, list) VALUES (96, 0, 256, 'Beto')`)
		},
		place: func(*Server) []gameTestCharacter { return []gameTestCharacter{alice, beto} },
		seed: func(t *testing.T, db *sql.DB) {
			execFixtureSQL(t, db, `UPDATE players SET sex = 1, soul = 50 WHERE id = 11`)
		},
	})
	owner, observer := w.clients[alice.name], w.clients[beto.name]
	stackOf := func(c *testclient.Game, pos position.Position, sprite uint16) int {
		t.Helper()
		for i, thing := range c.V.Tiles[pos] {
			if thing.Item != nil && thing.Item.ClientID == sprite {
				return i
			}
		}
		t.Fatalf("sprite %d absent in %v: %+v", sprite, pos, c.V.Tiles[pos])
		return -1
	}
	update := func(pos position.Position, sprite uint16) func(testclient.Event) bool {
		return func(e testclient.Event) bool {
			return e.Op == 0x6B && e.Pos == pos && e.Thing != nil && e.Thing.Item != nil && e.Thing.Item.ClientID == sprite
		}
	}
	if owner.V.Stats.Soul != 50 {
		t.Fatalf("initial soul = %d, expected 50", owner.V.Stats.Soul)
	}
	stack := stackOf(owner, left, freeLeft)
	stackOf(observer, right, freeRight)
	beforeSleep := len(observer.Hist)
	started := time.Now()
	if err := owner.UseItem(left, freeLeft, int8(stack), 0); err != nil {
		t.Fatal(err)
	}
	if !wallClock {
		w.syncClient(owner)
		w.onQueue(func(*world.Game) { w.events.advance(49) })
		w.syncClient(owner)
		w.onQueue(func(*world.Game) { w.events.advance(1) })
	}
	if err := owner.ExpectClosed(timeout); err != nil {
		t.Fatalf("disconnect on entering bed: %v", err)
	}
	if elapsed := time.Since(started); wallClock && elapsed < 50*time.Millisecond {
		t.Fatalf("kick after %v, before 50 ms", elapsed)
	}
	if _, err := observer.Wait(func(e testclient.Event) bool {
		return e.Op == 0x6C && e.Pos == left && e.ID == owner.V.Self
	}, timeout); err != nil {
		t.Fatalf("Bed removal: %v\n%s", err, formatGameEventHistory(observer.Hist[beforeSleep:]))
	}
	requireGameEventSequence(t, "sleeping", observer.Hist[beforeSleep:], update(left, asleepLeft), update(right, asleepRight),
		func(e testclient.Event) bool { return e.Op == 0x6D && e.Old == alice.pos && e.Pos == left },
		matchesCombatImpactAt(left, uint32(enums.MAGIC_EFFECT_SLEEP)))
	stackOf(observer, left, asleepLeft)
	stackOf(observer, right, asleepRight)

	advanceSleep := func() {
		w.onQueue(func(g *world.Game) {
			delta := (15*time.Minute + time.Second).Milliseconds()
			if wallClock {
				w.offset.Add(delta)
			} else {
				w.events.now += delta
			}
			g.PlayerReceivePing(observer.V.Self)
		})
	}
	checkWake := func(mark, wantUpdates int) {
		t.Helper()
		// The channel request reply marks the end of login packets for the observer.
		if err := observer.RequestChannels(); err != nil {
			t.Fatal(err)
		}
		if _, err := observer.WaitOp(0xAB, timeout); err != nil {
			t.Fatal(err)
		}
		counts := [2]int{}
		for _, e := range observer.Hist[mark:] {
			if update(left, freeLeft)(e) {
				counts[0]++
			}
			if update(right, freeRight)(e) {
				counts[1]++
			}
		}
		if counts != [2]int{wantUpdates, wantUpdates} {
			t.Fatalf("free bed updates = %v, expected %d by half\n%s", counts, wantUpdates, formatGameEventHistory(observer.Hist[mark:]))
		}
		stackOf(observer, left, freeLeft)
		stackOf(observer, right, freeRight)
	}

	// Kick saves the bed position. Login requires a free adjacent PZ tile for a solid bed
	// A kick saves the bed position. On login a solid bed requires a free adjacent protection-zone tile.
	w.onQueue(func(*world.Game) {})
	var saved position.Position
	if err := w.db.QueryRow("SELECT posx, posy, posz FROM players WHERE id=?", alice.id).Scan(&saved.X, &saved.Y, &saved.Z); err != nil {
		t.Fatal(err)
	}
	if saved != left {
		t.Fatalf("position recorded by kick = %v, expected bed %v", saved, left)
	}
	delete(w.players, alice.name)
	if houseStorage == "" {
		advanceSleep()
	} else {
		w.onQueue(func(g *world.Game) { g.SaveServerNow(false) })
		checkPersistedHouseBeds(t, w.db, houseStorage == "true", left, right)
		w.stop()
		if t.Failed() {
			return
		}

		// Reuse config and SQLite with a freshly loaded map and World.
		env := restartTestEnv(t, w.s.opts)
		s, done := startRun(t, env)
		t.Cleanup(func() {
			s.Shutdown()
			select {
			case err := <-done:
				if err != nil {
					t.Error(err)
				}
			case <-time.After(10 * time.Second):
				t.Error("server restarted did not stop")
			}
		})
		w.s = s
		w.port = env.ports[1]
		clear(w.clients)
		w.offset.Add(int64((15*time.Minute + time.Second) / time.Millisecond))
		w.onQueue(func(g *world.Game) {
			g.Now = func() int64 { return time.Now().UnixMilli() + w.offset.Load() }
			h := g.HouseByID(96)
			if h == nil || h.Owner() != uint32(alice.id) || h.Name() != "Snowcapped Street 3" {
				t.Error("Box 96 or owner of the house absent after restart")
				return
			}
			for _, at := range []position.Position{left, right} {
				tile := g.Map.TileAt(at)
				if tile == nil || tile.House() != h {
					t.Errorf("Half at %v outside the house 96", at)
					continue
				}
				var sleeper uint32
				for _, it := range tile.Items() {
					if it.IsBed() {
						sleeper = it.Sleeper()
						break
					}
				}
				if sleeper != uint32(alice.id) {
					t.Errorf("GUID of half in %v = %d, expected %d", at, sleeper, alice.id)
				}
			}
		})
		observer = w.login(beto.name)
		stackOf(observer, left, asleepLeft)
		stackOf(observer, right, asleepRight)
	}
	mark := len(observer.Hist)
	owner = w.login(alice.name)
	loginPos := owner.V.Pos
	if loginPos == left || !position.AreInRange3(1, 1, 0, left, loginPos) {
		t.Fatalf("solid bed relog = %v, expected a neighbor of %v", loginPos, left)
	}
	w.onQueue(func(g *world.Game) {
		tile := g.Map.TileAt(loginPos)
		if tile == nil || !tile.HasFlag(world.TILESTATE_PROTECTIONZONE) {
			t.Errorf("relog out of bed PZ: %v", loginPos)
		}
	})
	if _, err := owner.Wait(func(e testclient.Event) bool {
		return e.Op == 0xA0 && e.Stats != nil && e.Stats.Soul == 51
	}, timeout); err != nil {
		t.Fatalf("soul after awakening: %v\n%s", err, formatGameEventHistory(owner.Hist))
	}
	checkWake(mark, 1)
	if err := owner.Logout(); err != nil {
		t.Fatal(err)
	}
	if err := owner.ExpectClosed(timeout); err != nil {
		t.Fatal(err)
	}
	w.settle()
	advanceSleep()
	mark = len(observer.Hist)
	alice.pos = loginPos
	w.players[alice.name] = alice
	owner = w.login(alice.name)
	w.settle()
	if got := owner.V.Stats.Soul; got != 51 {
		t.Fatalf("soul in the second relog = %d, expected 51", got)
	}
	checkWake(mark, 0)
}

func checkPersistedHouseBeds(t *testing.T, db *sql.DB, binary bool, left, right position.Position) {
	t.Helper()
	if binary {
		var size int
		if err := db.QueryRow(`SELECT length(data) FROM house_data WHERE house_id=96 AND world_id=0`).Scan(&size); err != nil || size == 0 {
			t.Fatalf("binary house save 96: %d bytes, error %v", size, err)
		}
		return
	}
	for _, half := range []struct {
		at position.Position
		id int
	}{{left, 1768}, {right, 1769}} {
		var count int
		err := db.QueryRow(`SELECT COUNT(*) FROM tiles t JOIN tile_items i ON i.tile_id=t.id AND i.world_id=t.world_id
			WHERE t.world_id=0 AND t.house_id=96 AND t.x=? AND t.y=? AND t.z=? AND i.itemtype=?`,
			half.at.X, half.at.Y, half.at.Z, half.id).Scan(&count)
		if err != nil || count != 1 {
			t.Fatalf("half relational save %d in %v: %d records, error %v", half.id, half.at, count, err)
		}
	}
}
