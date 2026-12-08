// SPDX-License-Identifier: GPL-3.0-or-later

package world

import (
	"context"
	"errors"
	"fmt"
	"testing"

	"github.com/bitebait/otz/internal/db"
	"github.com/bitebait/otz/internal/db/dbtest"
	"github.com/bitebait/otz/internal/enums"
	"github.com/bitebait/otz/internal/persist"
)

var errCrash = errors.New("injected process crash")

// crashAt kills the process model at one statement of the batch transaction, or right after its commit.
// A dead process runs no later statement, so retries and later saves fail too.
type crashAt struct {
	fail   int // 1-based statement to die at; 0 only counts
	commit bool
	seen   int
	dead   bool
}

type crashSource struct {
	db.ContextSource
	c *crashAt
}

func (s crashSource) BeginContext(ctx context.Context) (db.Tx, error) {
	if s.c.dead {
		return nil, errCrash
	}
	tx, err := s.ContextSource.BeginContext(ctx)
	if err != nil {
		return nil, err
	}
	return &crashTx{Tx: tx, c: s.c}, nil
}

type crashTx struct {
	db.Tx
	c *crashAt
}

func (t *crashTx) hit() error {
	t.c.seen++
	if t.c.fail == t.c.seen {
		t.c.dead = true
	}
	if t.c.dead {
		_ = t.Tx.Rollback()
		return errCrash
	}
	return nil
}

func (t *crashTx) Query(q string) error {
	if err := t.hit(); err != nil {
		return err
	}
	return t.Tx.Query(q)
}

func (t *crashTx) StoreQuery(q string, args ...any) (db.Result, error) {
	if err := t.hit(); err != nil {
		return nil, err
	}
	return t.Tx.StoreQuery(q, args...)
}

func (t *crashTx) Exec(q string, args ...any) (db.ExecResult, error) {
	if err := t.hit(); err != nil {
		return nil, err
	}
	return t.Tx.Exec(q, args...)
}

func (t *crashTx) Commit() error {
	if t.c.dead {
		return errCrash
	}
	if err := t.Tx.Commit(); err != nil {
		return err
	}
	if t.c.commit {
		t.c.dead = true
		return errCrash
	}
	return nil
}

func (t *crashTx) Rollback() error {
	if t.c.dead {
		return nil
	}
	return t.Tx.Rollback()
}

// coinRows is what a restart would read: money by table and owner, the house owner, the bed and its sleeper.
type coinRows struct{ tile, inventory, depot, alice, bob, owner, bedBytes, carolSoul int64 }

func (c coinRows) total() int64 { return c.tile + c.inventory + c.depot }

const moneyValue = "count * CASE itemtype WHEN 2148 THEN 1 WHEN 2152 THEN 100 WHEN 2160 THEN 10000 ELSE 0 END"

func storedCoins(t *testing.T, d db.DB) coinRows {
	t.Helper()
	sum := func(table, where string) int64 {
		return dbtest.Count(t, d, "SELECT COALESCE(SUM("+moneyValue+"), 0) AS n FROM "+table+" WHERE "+where)
	}
	return coinRows{
		tile: sum("tile_items", "1 = 1"), inventory: sum("player_items", "1 = 1"), depot: sum("player_depotitems", "1 = 1"),
		alice: sum("player_items", "player_id = 1"), bob: sum("player_items", "player_id = 2"),
		owner:     dbtest.Count(t, d, "SELECT owner AS n FROM houses WHERE id = 1"),
		bedBytes:  dbtest.Count(t, d, "SELECT COALESCE(MAX(LENGTH(attributes)), 0) AS n FROM tile_items WHERE itemtype = 1756"),
		carolSoul: dbtest.Count(t, d, "SELECT soul AS n FROM players WHERE id = 3"),
	}
}

// crashScenario builds a fixture over a crashing SQLite writer, runs the action and
// returns what a restart would read back. It runs on one scenario per call.
type crashScenario func(t *testing.T, c *crashAt) (d db.DB, want int64, settled func(coinRows) bool)

// sweepCrashes dies before each statement of the action and after its commit.
// Every point must leave the stored money at exactly want (0 lost, 0 duplicated; a negative want skips that sum)
// and in a place that a restart can explain.
func sweepCrashes(t *testing.T, run crashScenario) {
	t.Helper()
	count := &crashAt{}
	d, want, settled := run(t, count)
	done := storedCoins(t, d)
	if want >= 0 && done.total() != want || !settled(done) {
		t.Fatalf("uncrashed run: %+v, want total %d", done, want)
	}
	if count.seen == 0 {
		t.Fatal("the action reached no statement")
	}
	points := []crashAt{{commit: true}}
	for k := 1; k <= count.seen; k++ {
		points = append(points, crashAt{fail: k})
	}
	for _, p := range points {
		name := fmt.Sprintf("before-statement-%d", p.fail)
		if p.commit {
			name = "after-commit"
		}
		t.Run(name, func(t *testing.T) {
			c := p
			d, want, settled := run(t, &c)
			got := storedCoins(t, d)
			if lost, dup := want-got.total(), got.total()-want; want >= 0 && (lost > 0 || dup > 0) {
				t.Errorf("stored %+v: lost %d, duplicated %d", got, max(lost, 0), max(dup, 0))
			}
			if !settled(got) {
				t.Errorf("stored %+v is not a state either side of the commit", got)
			}
			// A probe that never moves anything proves nothing.
			if p.commit && got != done {
				t.Errorf("after the commit stored %+v, the uncrashed run stored %+v", got, done)
			}
			if p.fail == 1 && got == done {
				t.Errorf("a crash before the first statement stored the finished state %+v", got)
			}
		})
	}
}

func crashStore(t *testing.T, c *crashAt, tileBased bool) (db.Source, testStore, persist.WorldSaveStore) {
	t.Helper()
	d, store := newSQLiteWorldFixtureStore(t)
	dbtest.AddPlayer(t, d, dbtest.Player{ID: 2, AccountID: 10, Name: "Bob", Vocation: 4})
	execWorldFixtureSQL(t, d, "INSERT INTO houses (id, owner, name) VALUES (1, 0, 'House')")
	writer := persist.NewWorldSaveWriter(crashSource{ContextSource: d.(db.ContextSource), c: c}, persist.Config{TileBasedHouseStorage: tileBased})
	return d, store, writer
}

// A house that returns to the state: its items go to the owner's depot.
func crashOwnerClear(t *testing.T, c *crashAt) (db.DB, int64, func(coinRows) bool) {
	s, _, _, h, _ := newHouseScenario(t, "useHouseDataStorage = false\n")
	d, store, writer := crashStore(t, c, false)
	execWorldFixtureSQL(t, d, "UPDATE houses SET owner = 1 WHERE id = 1")
	s.must(func() {
		g := s.g
		g.SetPersistence(store)
		g.saves.transfer = writer
		h.owner = 1
		coin := placeItem(t, g, pos(111, 106, 7), goldCoin)
		coin.SetItemCount(25)
		if !g.saveHouseItems() {
			t.Fatal("could not seed the house")
		}
		c.seen = 0
		h.SetOwnerEx(0, true)
	})
	return d, 25, func(r coinRows) bool {
		return r.tile == 25 && r.depot == 0 || r.tile == 0 && r.depot == 25
	}
}

// The deed sale moves the house, the price and the documents in one commit.
func crashDeedSale(t *testing.T, c *crashAt) (db.DB, int64, func(coinRows) bool) {
	s, _, _, h, _ := newHouseScenario(t, "houseRentPeriod = 'never'\nbuyableAndSellableHouses = true\nhouseBuyAndSell = true\nhousesPerAccount = 0\nlevelToBuyHouse = 1\n")
	d, store, writer := crashStore(t, c, false)
	execWorldFixtureSQL(t, d, "UPDATE houses SET owner = 1 WHERE id = 1")
	s.must(func() {
		g, seller, buyer := s.g, s.pl("Alice"), s.pl("Bob")
		g.SetPersistence(store)
		g.saves.transfer = writer
		teleportHouseScenarioPlayer(t, g, buyer, pos(109, 105, 7))
		h.setOwner(seller.guid)
		coin := mustItem(t, g, goldCoin, 1)
		giveBackpackWithItems(t, g, seller)
		giveBackpackWithItems(t, g, buyer, coin)
		for _, p := range []*Player{seller, buyer} {
			rec := p.toRecord()
			if !store.SavePlayer(&rec, false, false) {
				t.Fatal("could not seed the players")
			}
		}
		g.HouseSell(seller, buyer.name)
		doc := seller.trade.item
		if doc == nil || !g.startTrade(buyer, seller, coin, nil) {
			t.Fatal("could not start the house trade")
		}
		c.seen = 0
		g.PlayerAcceptTrade(seller.id)
		g.PlayerAcceptTrade(buyer.id)
	})
	return d, 1, func(r coinRows) bool {
		return r.owner == 1 && r.bob == 1 && r.alice == 0 || r.owner == 2 && r.alice == 1 && r.bob == 0
	}
}

// A coin that left a house for a backpack is saved with both owners, shallow or at logout.
func crashHouseToBackpack(save func(g *Game, p *Player)) crashScenario {
	return func(t *testing.T, c *crashAt) (db.DB, int64, func(coinRows) bool) {
		s, _, _, h, _ := newHouseScenario(t, "useHouseDataStorage = false\n")
		d, store, writer := crashStore(t, c, false)
		execWorldFixtureSQL(t, d, "UPDATE houses SET owner = 1 WHERE id = 1")
		s.must(func() {
			g, alice := s.g, s.pl("Alice")
			g.SetPersistence(store)
			g.saves.transfer = writer
			g.SetWorldSaveWriter(writer, nil)
			h.owner = alice.guid
			bag := giveBackpackWithItems(t, g, alice)
			from := pos(111, 106, 7)
			coin := placeItem(t, g, from, goldCoin)
			rec := alice.toRecord()
			if !store.SavePlayer(&rec, false, false) || !g.saveHouseItems() {
				t.Fatal("could not seed the stored state")
			}
			if rv, _ := g.internalMoveItem(nil, cyl{t: g.Map.TileAt(from)}, cyl{c: bag}, coin, indexWhereever, 1, FLAG_NOLIMIT); rv != enums.RET_NOERROR {
				t.Fatalf("move to the bag: %v", rv)
			}
			c.seen = 0
			save(g, alice)
		})
		return d, 1, func(r coinRows) bool { return r.tile == 1 && r.inventory == 0 || r.tile == 0 && r.inventory == 1 }
	}
}

// !buyhouse takes the price and gives the house in one commit.
func crashBuyHouse(t *testing.T, c *crashAt) (db.DB, int64, func(coinRows) bool) {
	s, _, _, _, _ := newHouseScenario(t, "houseBuyAndSell = true\nlevelToBuyHouse = 8\nhousesPerAccount = 1\nbankSystem = false\n")
	d, store, writer := crashStore(t, c, false)
	s.must(func() {
		g, alice := s.g, s.pl("Alice")
		g.SetPersistence(store)
		g.saves.transfer = writer
		giveBackpackWithItems(t, g, alice, mustItem(t, g, crystalCoin, 1))
		rec := alice.toRecord()
		if !store.SavePlayer(&rec, false, false) {
			t.Fatal("could not seed the buyer")
		}
		c.seen = 0
		g.TalkFunction("housebuy", &alice.Creature, "alana res", "")
	})
	return d, -1, func(r coinRows) bool {
		return r.owner == 0 && r.alice == 10000 || r.owner == 1 && r.alice == 6000
	}
}

// A legacy house_id=0 row that the house loaded moves with its items and is consumed by the same commit.
func crashLegacyRowClear(t *testing.T, c *crashAt) (db.DB, int64, func(coinRows) bool) {
	s, _, _, h, _ := newHouseScenario(t, "useHouseDataStorage = false\n")
	d, store, writer := crashStore(t, c, false)
	execWorldFixtureSQL(t, d, "INSERT INTO houses (id, owner, name) VALUES (0, 0, 'legacy')")
	execWorldFixtureSQL(t, d, "UPDATE houses SET owner = 1 WHERE id = 1")
	execWorldFixtureSQL(t, d, "INSERT INTO tiles (id, house_id, x, y, z) VALUES (9, 0, 111, 106, 7)")
	execWorldFixtureSQL(t, d, "INSERT INTO tile_items (tile_id, sid, pid, itemtype, count, attributes) VALUES (9, 1, 0, 2148, 5, X'')")
	s.must(func() {
		g := s.g
		g.SetPersistence(store)
		g.saves.transfer = writer
		g.LoadHouseItems()
		if h.quarantined || len(h.legacyTiles) == 0 {
			t.Fatalf("the legacy row was not loaded: quarantined %t, rows %v", h.quarantined, h.legacyTiles)
		}
		h.owner = 1
		c.seen = 0
		h.SetOwnerEx(0, true)
	})
	return d, 5, func(r coinRows) bool { return r.tile == 5 && r.depot == 0 || r.tile == 0 && r.depot == 5 }
}

// failingReads makes the owner lookup fail without touching anything else.
type failingReads struct {
	testStore
	persist.PlayerSnapshotReader
	persist.HouseItemReader
}

func (failingReads) ReadNameByGUID(uint32, bool) (string, bool, error) {
	return "", false, errors.New("injected read failure")
}

// The freed bed and the regenerated offline sleeper are stored in one commit.
func crashBedWake(t *testing.T, c *crashAt) (db.DB, int64, func(coinRows) bool) {
	s, _, _, h, _ := newHouseScenario(t, "useHouseDataStorage = false\n")
	d, store, writer := crashStore(t, c, false)
	execWorldFixtureSQL(t, d, "UPDATE houses SET owner = 1 WHERE id = 1")
	execWorldFixtureSQL(t, d, "UPDATE players SET soul = 10 WHERE id = 3")
	s.must(func() {
		g := s.g
		g.SetPersistence(store)
		g.saves.transfer = writer
		bed := placeItem(t, g, pos(112, 106, 7), 1756)
		carol := g.newPlayer("Carol", nil)
		rec, ok := store.LoadPlayer("Carol", false)
		if !ok {
			t.Fatal("could not load Carol")
		}
		carol.applyFull(&rec)
		g.setSleeper(bed, carol)
		bed.attrs.SetInt("sleepstart", g.bedTime()-3000) // 3000 s: three soul points
		g.bedSleepers[carol.guid] = bed
		if !g.saveHouseItems() {
			t.Fatal("could not seed the bed")
		}
		c.seen = 0
		wakeUpBedsForTest(h)
	})
	return d, -1, func(r coinRows) bool {
		return r.bedBytes == 67 && r.carolSoul == 10 || r.bedBytes == 46 && r.carolSoul == 13
	}
}
