// SPDX-License-Identifier: GPL-3.0-or-later

package persist

import (
	"bytes"
	"errors"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"testing"

	sqlite "modernc.org/sqlite"
	sqlite3 "modernc.org/sqlite/lib"

	"github.com/bitebait/otz/internal/db"
	"github.com/bitebait/otz/internal/db/dbtest"
	"github.com/bitebait/otz/internal/position"
)

func houseWorld(t *testing.T, d db.DB) {
	t.Helper()
	dbtest.AddAccount(t, d, dbtest.Account{ID: 10, Name: "Conta10", Password: "pw"})
	dbtest.AddPlayer(t, d, dbtest.Player{ID: 100, Name: "Dono", AccountID: 10})
	dbtest.AddPlayer(t, d, dbtest.Player{ID: 101, Name: "Visitante", AccountID: 10})
	dbtest.AddPlayer(t, d, dbtest.Player{ID: 102, Name: "Excluido", AccountID: 10, Deleted: 1})
	dbtest.AddPlayer(t, d, dbtest.Player{ID: 103, Name: "Mundo1", AccountID: 10, WorldID: 1})
	mustExec(t, d, "INSERT INTO `guilds` (`name`, `world_id`, `ownerid`, `creationdata`, `checkdata`, `motd`) VALUES ('Clan', 0, 100, 1, 1, '')")
	mustExec(t, d, "INSERT INTO `guilds` (`name`, `world_id`, `ownerid`, `creationdata`, `checkdata`, `motd`) VALUES ('Clan', 1, 100, 1, 1, '')")
	mustExec(t, d, "INSERT INTO `houses` (`id`, `world_id`, `owner`, `paid`, `warnings`, `lastwarning`, `name`, `clear`) VALUES (1, 0, 100, 1700000000, 2, 1690000000, 'Casa 1', 0)")
	mustExec(t, d, "INSERT INTO `houses` (`id`, `world_id`, `owner`, `name`, `clear`) VALUES (2, 0, 0, 'Casa 2', 1)")
	mustExec(t, d, "INSERT INTO `houses` (`id`, `world_id`, `owner`, `name`) VALUES (1, 1, 103, 'Casa 1 do mundo 1')")
	mustExec(t, d, "INSERT INTO `house_lists` (`house_id`, `world_id`, `listid`, `list`) VALUES (1, 0, 256, '# Convidados\nExcluido\n!excluido\nmember@clan\nVisitante\r\n')")
	mustExec(t, d, "INSERT INTO `house_lists` (`house_id`, `world_id`, `listid`, `list`) VALUES (1, 0, 257, 'Visitante')")
	mustExec(t, d, "INSERT INTO `house_lists` (`house_id`, `world_id`, `listid`, `list`) VALUES (1, 1, 256, 'Mundo1')")
	mustExec(t, d, "INSERT INTO `house_lists` (`house_id`, `world_id`, `listid`, `list`) VALUES (1, 0, 1, '')")
}

func TestLoadHouseState(t *testing.T) {
	forBackends(t, func(t *testing.T, env envFunc) {
		s, d := env(t)
		if rows, ok := s.LoadHouseState(0); ok || rows != nil {
			t.Errorf("query with no rows: %v, %v", rows, ok)
		}
		houseWorld(t, d)
		rows, ok := s.LoadHouseState(0)
		want := []HouseState{
			{ID: 1, Owner: 100, Warnings: 2, LastWarning: 1690000000, PaidUntil: 1700000000, Clear: false},
			{ID: 2, Owner: 0, Warnings: 0, LastWarning: 0, PaidUntil: 0, Clear: true},
		}
		if !ok || !reflect.DeepEqual(rows, want) {
			t.Errorf("world 0: %+v, %v\nwant %+v", rows, ok, want)
		}
		if rows, ok := New(d, Config{WorldID: 1}).LoadHouseState(0); !ok || len(rows) != 1 || rows[0].ID != 1 || rows[0].Owner != 103 {
			t.Errorf("world 1: %+v, %v", rows, ok)
		}
		if rows, ok := New(d, Config{WorldID: 7}).LoadHouseState(0); ok || rows != nil {
			t.Errorf("world without houses: %v, %v", rows, ok)
		}

		mustExec(t, d, "UPDATE `houses` SET `paid` = 4294967295, `lastwarning` = 2147483648 WHERE `id` = 2 AND `world_id` = 0")
		rows, _ = s.LoadHouseState(0)
		if rows[1].PaidUntil != 4294967295 || rows[1].LastWarning != 2147483648 {
			t.Errorf("timestamps: paid=%d lastwarning=%d", rows[1].PaidUntil, rows[1].LastWarning)
		}
	})
}

func TestLoadHouseLists(t *testing.T) {
	forBackends(t, func(t *testing.T, env envFunc) {
		s, d := env(t)
		houseWorld(t, d)
		mustExec(t, d, "UPDATE `house_lists` SET `list` = ? WHERE `house_id` = 1 AND `world_id` = 0 AND `listid` = 257", "Visitante\x00\nDono")
		lists, ok := s.LoadHouseLists(0, 1)

		byID := map[uint32]string{}
		for _, l := range lists {
			byID[l.ListID] = l.Text
		}
		want := map[uint32]string{
			256: "# Convidados\nExcluido\n!excluido\nmember@clan\nVisitante\r\n",
			257: "Visitante",
			1:   "",
		}
		if !ok || len(lists) != 3 || !reflect.DeepEqual(byID, want) {
			t.Errorf("house 1 in world 0: %#v, %v", lists, ok)
		}
		if lists, ok := New(d, Config{WorldID: 1}).LoadHouseLists(0, 1); !ok || len(lists) != 1 || lists[0].Text != "Mundo1" {
			t.Errorf("house 1 in world 1: %+v, %v", lists, ok)
		}
		for _, c := range []struct {
			world int32
			house uint32
		}{{0, 2}, {0, 99}, {5, 1}} {
			if lists, ok := New(d, Config{WorldID: c.world}).LoadHouseLists(0, c.house); ok || lists != nil {
				t.Errorf("world %d, house %d: %v, %v, want false when there are no rows", c.world, c.house, lists, ok)
			}
		}
	})
}

// Both house queries use a signed int32 world ID.
func TestHouseWorldIDUsesSignedConfig(t *testing.T) {
	forBackends(t, func(t *testing.T, env envFunc) {
		_, d := env(t)
		spy := dbtest.NewSpy(d)
		s := New(spy, Config{WorldID: -2147483648})
		spy.Reset() // layout detection is not part of the asserted SQL
		s.LoadHouseState(0)
		s.LoadHouseLists(0, 1)
		want := []dbtest.Statement{
			{Kind: "store", SQL: "SELECT * FROM `houses` WHERE `world_id` = -2147483648"},
			{Kind: "store", SQL: "SELECT `listid`, `list` FROM `house_lists` WHERE `house_id` = 1 AND `world_id` = -2147483648"},
		}
		if got := spy.Statements(); !reflect.DeepEqual(got, want) {
			t.Errorf("house queries = %v, want %v", got, want)
		}
	})
}

// SQLite reads clear through int32. MySQL stores it as an unsigned TINYINT.
func TestHouseClearUsesInt32(t *testing.T) {
	forBackends(t, func(t *testing.T, env envFunc) {
		s, d := env(t)
		mustExec(t, d, "INSERT INTO `houses` (`id`, `owner`, `name`, `clear`) VALUES (1, 0, 'Casa', 0)")
		type clearCase struct {
			value int64
			want  bool
		}
		cases := []clearCase{{0, false}, {255, true}}
		if d.Engine() == db.EngineSQLite {
			cases = append(cases, clearCase{1 << 32, false})
		}
		for _, c := range cases {
			mustExec(t, d, "UPDATE `houses` SET `clear` = ? WHERE `id` = 1", c.value)
			rows, ok := s.LoadHouseState(0)
			if !ok || len(rows) != 1 || rows[0].Clear != c.want {
				t.Errorf("clear=%d: %+v, %v, want clear=%t", c.value, rows, ok, c.want)
			}
		}
	})
}

func houseRecords(t *testing.T, d db.DB) []HouseRecord {
	t.Helper()
	mustExec(t, d, "DELETE FROM `houses` WHERE `id` = 2 AND `world_id` = 0")
	mustExec(t, d, "INSERT INTO `houses` (`id`, `world_id`, `owner`, `name`) VALUES (3, 0, 0, 'Casa 3')")
	return []HouseRecord{
		{ID: 1, Owner: 101, Warnings: 1, Paid: 1700000500, LastWarning: 1690000500,
			Lists: []HouseAccessList{{ListID: 256, Text: "Visitante\nDono"}, {ListID: 257, Text: ""}, {ListID: 5, Text: "Porta"}}},
		{ID: 2, Owner: 101, Lists: []HouseAccessList{{ListID: 256, Text: "Novo"}}},
		{ID: 3, Owner: 100, Paid: 1700000900, Lists: []HouseAccessList{{ListID: 257, Text: "Vice"}}},
	}
}

func TestSaveHousesRollbackOnMissingHouse(t *testing.T) {
	forBackends(t, func(t *testing.T, env envFunc) {
		_, d := env(t)
		houseWorld(t, d)
		recs := houseRecords(t, d)
		spy := dbtest.NewSpy(d)
		s := New(spy, testConfig())
		spy.Reset() // layout detection is not part of the asserted SQL
		ok := s.SaveHouses(recs)

		h1 := rows(t, d, "SELECT `owner`, `paid`, `warnings`, `lastwarning` FROM `houses` WHERE `id` = 1 AND `world_id` = 0", "owner", "paid", "warnings", "lastwarning")
		l1 := rows(t, d, "SELECT `listid`, `list` FROM `house_lists` WHERE `house_id` = 1 AND `world_id` = 0 ORDER BY `listid`", "listid", "list")
		h3 := rows(t, d, "SELECT `owner`, `paid` FROM `houses` WHERE `id` = 3 AND `world_id` = 0", "owner", "paid")
		l3 := rows(t, d, "SELECT `listid`, `list` FROM `house_lists` WHERE `house_id` = 3 AND `world_id` = 0", "listid", "list")
		l2 := rows(t, d, "SELECT `listid` FROM `house_lists` WHERE `house_id` = 2", "listid")

		const upd = "UPDATE `houses` SET `owner` = ?, `paid` = ?, `warnings` = ?, `lastwarning` = ?, `clear` = 0 WHERE `id` = ? AND `world_id` = ?"
		const del = "DELETE FROM `house_lists` WHERE `house_id` = ? AND `world_id` = ?"
		const ins = "INSERT INTO `house_lists` (`house_id`, `world_id`, `listid`, `list`) VALUES "
		lim := d.UpdateLimiter()
		insertOne := "tx.exec " + ins + "(?, ?, ?, ?)"
		firstHouseInserts := []string{"tx.exec " + ins + "(?, ?, ?, ?),(?, ?, ?, ?)"}
		if ok {
			t.Error("SaveHouses committed a batch containing a missing house")
		}
		wantRows(t, "house 1 after rollback", h1, "owner=100|paid=1700000000|warnings=2|lastwarning=1690000000")
		wantRows(t, "house 1 lists after rollback", l1, "listid=1|list=", "listid=256|list=# Convidados\nExcluido\n!excluido\nmember@clan\nVisitante\r\n", "listid=257|list=Visitante")
		wantRows(t, "house 3 unchanged", h3, "owner=0|paid=0")
		wantRows(t, "house 3 lists", l3)
		wantRows(t, "no list added to house 2", l2)
		wantSQL := append([]string{"begin", "tx.exec " + upd + lim, "tx.exec " + del}, firstHouseInserts...)
		wantSQL = append(wantSQL, "tx.exec "+upd+lim, "tx.exec "+del, insertOne, "tx.rollback")
		if got := spyStrings(spy.Statements()); !reflect.DeepEqual(got, wantSQL) {
			t.Errorf("SaveHouses SQL\n got %q\nwant %q", got, wantSQL)
		}
	})
}

func TestSaveHouseMissingRow(t *testing.T) {
	forBackends(t, func(t *testing.T, env envFunc) {
		s, d := env(t)
		houseWorld(t, d)
		recs := houseRecords(t, d)
		if s.SaveHouse(recs[1]) {
			t.Error("SaveHouse committed a list for a missing house")
		}
		wantRows(t, "lists for the missing house", rows(t, d, "SELECT `listid` FROM `house_lists` WHERE `house_id` = 2 AND `world_id` = 0", "listid"))

		if !s.SaveHouse(recs[0]) {
			t.Error("SaveHouse failed for an existing house")
		}
		wantRows(t, "house 1", rows(t, d, "SELECT `owner`, `warnings` FROM `houses` WHERE `id` = 1 AND `world_id` = 0", "owner", "warnings"), "owner=101|warnings=1")

		if !s.SaveHouse(HouseRecord{ID: 2, Owner: 5}) {
			t.Error("SaveHouse without a list should succeed on both engines")
		}
	})
}

func TestUpdateHouses(t *testing.T) {
	forBackends(t, func(t *testing.T, env envFunc) {
		s, d := env(t)
		houseWorld(t, d)
		all := HouseSyncName | HouseSyncTown | HouseSyncSize | HouseSyncPrice | HouseSyncRent
		hs := []HouseSync{
			{ID: 1, Name: "Casa 1 do XML", TownID: 2, Size: 10, Price: 5000, Rent: 100, Doors: 2, Beds: 1, Tiles: 12, Flags: all | HouseSyncGuild, Guild: true},
			{ID: 2, Name: "ignorado", Price: 0, Doors: 3, Beds: 0, Tiles: 7},
			{ID: 7, Name: "New", TownID: 1, Size: 4, Price: 400, Rent: 40, Doors: 1, Beds: 2, Tiles: 5, Guild: true},
		}
		changed, ok := s.UpdateHouses(0, hs)
		if !ok || !reflect.DeepEqual(changed, []bool{true, false, false}) {
			t.Fatalf("UpdateHouses = %v, %t", changed, ok)
		}
		wantRows(t, "house 1 with all flags",
			rows(t, d, "SELECT `name`, `town`, `size`, `price`, `rent`, `doors`, `beds`, `tiles`, `guild`, `owner` FROM `houses` WHERE `id` = 1 AND `world_id` = 0", "name", "town", "size", "price", "rent", "doors", "beds", "tiles", "guild", "owner"),
			"name=Casa 1 do XML|town=2|size=10|price=5000|rent=100|doors=2|beds=1|tiles=12|guild=1|owner=100")
		wantRows(t, "house 2 with counts only",
			rows(t, d, "SELECT `name`, `doors`, `beds`, `tiles`, `price` FROM `houses` WHERE `id` = 2 AND `world_id` = 0", "name", "doors", "beds", "tiles", "price"),
			"name=Casa 2|doors=3|beds=0|tiles=7|price=0")
		wantRows(t, "house 7 inserted with owner 0",
			rows(t, d, "SELECT `owner`, `name`, `town`, `size`, `price`, `rent`, `doors`, `beds`, `tiles`, `guild` FROM `houses` WHERE `id` = 7 AND `world_id` = 0", "owner", "name", "town", "size", "price", "rent", "doors", "beds", "tiles", "guild"),
			"owner=0|name=New|town=1|size=4|price=400|rent=40|doors=1|beds=2|tiles=5|guild=1")

		changed, ok = s.UpdateHouses(0, []HouseSync{{ID: 1, Price: 5000, Doors: 2, Beds: 1, Tiles: 12}, {ID: 7, Price: 401}})
		if !ok || !reflect.DeepEqual(changed, []bool{false, true}) {
			t.Errorf("UpdateHouses = %v, %t", changed, ok)
		}

		failTrigger(t, d, "house8_fail", "INSERT", "houses", "NEW.id = 8")
		changed, ok = s.UpdateHouses(0, []HouseSync{
			{ID: 1, Doors: 9, Tiles: 1},
			{ID: 6, Name: "New"},
			{ID: 8, Name: "Failure"},
			{ID: 9, Name: "Unreached"},
		})
		if ok || changed != nil {
			t.Errorf("UpdateHouses = %v, %t, want nil, false", changed, ok)
		}
		wantRows(t, "house 1 after rollback", rows(t, d, "SELECT doors, tiles FROM houses WHERE id = 1 AND world_id = 0", "doors", "tiles"), "doors=2|tiles=12")
		if n := dbtest.Count(t, d, "SELECT COUNT(*) AS n FROM houses WHERE world_id = 0 AND id IN (6, 8, 9)"); n != 0 {
			t.Errorf("houses 6, 8 and 9 after rollback: %d rows, want 0", n)
		}
	})
}

func TestUpdateHousesRollsBackOnTriggerRollback(t *testing.T) {
	s, d := env(t)
	houseWorld(t, d)
	mustExec(t, d, "UPDATE houses SET price = 100 WHERE world_id = 0")
	mustExec(t, d, "CREATE TRIGGER house_fail BEFORE UPDATE ON houses WHEN NEW.id = 2 BEGIN SELECT RAISE(ROLLBACK, 'test failure'); END")
	changed, ok := s.UpdateHouses(0, []HouseSync{
		{ID: 1, Price: 200, Flags: HouseSyncPrice},
		{ID: 7, Price: 300},
		{ID: 2, Price: 200, Flags: HouseSyncPrice},
		{ID: 3, Price: 200},
	})
	if ok || changed != nil {
		t.Errorf("UpdateHouses = %v, %t, want nil, false", changed, ok)
	}
	wantRows(t, "prices after rollback",
		rows(t, d, "SELECT id, price FROM houses WHERE world_id = 0 ORDER BY id", "id", "price"),
		"id=1|price=100", "id=2|price=100")
}

func TestUpdateHousesRollsBackOnStatementFailure(t *testing.T) {
	for _, tc := range []houseRollbackCase{{name: "unlocked"}, {name: "reader lock", lockReader: true}} {
		t.Run(tc.name, func(t *testing.T) {
			_, d := env(t)
			houseWorld(t, d)
			mustExec(t, d, "CREATE TABLE house_sync_audit (id INTEGER NOT NULL)")
			mustExec(t, d, `CREATE TRIGGER house_fail AFTER UPDATE ON houses BEGIN
				INSERT INTO house_sync_audit VALUES (NEW.id);
				SELECT CASE WHEN NEW.id = 2 THEN RAISE(FAIL, 'test failure') END;
			END`)
			if tc.lockReader {
				peer := antiExploitReader(t, d)
				reader, err := peer.NewScope().Begin()
				if err != nil {
					t.Fatal(err)
				}
				defer func() {
					if err := reader.Rollback(); err != nil {
						t.Error(err)
					}
				}()
				dbtest.Count(t, reader, "SELECT COUNT(*) AS n FROM houses")
			}

			writer := dbtest.NewSpy(d)
			houseStore := New(writer, testConfig())
			writer.Reset() // layout detection is not part of the asserted SQL
			changed, ok := houseStore.UpdateHouses(0, []HouseSync{
				{ID: 1, Price: 200, Flags: HouseSyncPrice},
				{ID: 7, Price: 300},
				{ID: 2, Price: 200, Flags: HouseSyncPrice},
				{ID: 3, Price: 200},
			})
			if ok || changed != nil {
				t.Errorf("UpdateHouses = %v, %t, want nil, false", changed, ok)
			}
			statements := writer.Statements()
			want := []string{"begin", "store", "exec", "exec", "exec", "rollback"}
			if !slices.EqualFunc(statements, want, func(st dbtest.Statement, kind string) bool {
				return st.Kind == kind && (kind == "begin" || st.InTx)
			}) {
				t.Errorf("house sync statements = %v, want %v", statements, want)
			}
			wantRows(t, "houses after statement failure",
				rows(t, d, "SELECT id, price FROM houses WHERE world_id = 0 ORDER BY id", "id", "price"),
				"id=1|price=0", "id=2|price=0")
			wantRows(t, "trigger effects after rollback", rows(t, d, "SELECT id FROM house_sync_audit", "id"))
		})
	}
}

func TestUpdateHousesBusyCommit(t *testing.T) {
	_, d := env(t)
	houseWorld(t, d)
	peer := antiExploitReader(t, d)
	reader, err := peer.NewScope().Begin()
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if err := reader.Rollback(); err != nil {
			t.Error(err)
		}
	}()
	dbtest.Count(t, reader, "SELECT COUNT(*) AS n FROM houses")

	writer := houseCommitHook{d, func(err error) {
		var sqliteErr *sqlite.Error
		if !errors.As(err, &sqliteErr) || sqliteErr.Code() != sqlite3.SQLITE_BUSY {
			t.Fatalf("COMMIT error = %v, want SQLITE_BUSY", err)
		}
		// Make any replay after the failed COMMIT able to write.
		if err := reader.Rollback(); err != nil {
			t.Fatal(err)
		}
	}}
	changed, ok := New(writer, testConfig()).UpdateHouses(0, []HouseSync{
		{ID: 1, Price: 200, Flags: HouseSyncPrice},
		{ID: 7, Price: 300},
		{ID: 2, Price: 400, Flags: HouseSyncPrice},
		{ID: 3, Price: 500},
	})
	if reader.Connected() {
		t.Fatal("UpdateHouses did not reach COMMIT")
	}
	if ok || changed != nil {
		t.Errorf("UpdateHouses = %v, %t, want nil, false", changed, ok)
	}
	wantRows(t, "houses after busy COMMIT",
		rows(t, peer, "SELECT id, price FROM houses WHERE world_id = 0 ORDER BY id", "id", "price"),
		"id=1|price=0", "id=2|price=0")
}

type houseRollbackCase struct {
	name       string
	lockReader bool
}

type houseCommitHook struct {
	db.Source
	afterCommit func(error)
}

func (h houseCommitHook) NewScope() db.Scope {
	return houseCommitScope{h.Source.NewScope(), h.afterCommit}
}

type houseCommitScope struct {
	db.Scope
	afterCommit func(error)
}

func (s houseCommitScope) Begin() (db.Tx, error) {
	tx, err := s.Scope.Begin()
	if err != nil {
		return nil, err
	}
	return houseCommitTx{tx, s.afterCommit}, nil
}

type houseCommitTx struct {
	db.Tx
	afterCommit func(error)
}

type auctionQueryFault struct{ db.Source }

func (d auctionQueryFault) StoreQuery(q string, args ...any) (db.Result, error) {
	if strings.Contains(q, "house_auctions") {
		return nil, errors.New("select failed")
	}
	return d.Source.StoreQuery(q, args...)
}

func (t houseCommitTx) Commit() error {
	err := t.Tx.Commit()
	t.afterCommit(err)
	return err
}

func TestAuctionsStore(t *testing.T) {
	forBackends(t, func(t *testing.T, env envFunc) {
		d := worldSaveFixture(t, env)
		s := New(d, Config{})
		const T int64 = 4102444800
		mustExec(t, d, "INSERT INTO `houses` (`id`, `world_id`, `owner`, `name`) VALUES (999, 0, 0, 'So no banco')")
		mustExec(t, d, "INSERT INTO `house_auctions` (`house_id`, `world_id`, `player_id`, `bid`, `limit`, `endtime`) VALUES (1, 0, 100, 500, 0, ?)", T-1)
		mustExec(t, d, "INSERT INTO `house_auctions` (`house_id`, `world_id`, `player_id`, `bid`, `limit`, `endtime`) VALUES (999, 0, 101, 300, 0, ?)", T-10)
		mustExec(t, d, "INSERT INTO `house_auctions` (`house_id`, `world_id`, `player_id`, `bid`, `limit`, `endtime`) VALUES (2, 0, 100, 700, 0, ?)", T)
		mustExec(t, d, "INSERT INTO `house_auctions` (`house_id`, `world_id`, `player_id`, `bid`, `limit`, `endtime`) VALUES (1, 1, 103, 800, 0, ?)", T-1)
		got, ok := s.ExpiredAuctions(0, T)
		want := []Auction{
			{HouseID: 1, PlayerID: 100, Bid: 500, EndTime: T - 1},
			{HouseID: 999, PlayerID: 101, Bid: 300, EndTime: T - 10},
		}
		if !ok || !reflect.DeepEqual(got, want) {
			t.Fatalf("ExpiredAuctions = %v, %t", got, ok)
		}
		w := NewWorldSaveWriter(d, Config{})
		rec := HouseRecord{ID: 1, Owner: 100}
		batch := TransferBatch{Houses: []TransferHouse{{ID: 1, Record: &rec}}, SettledAuctions: []Auction{got[0]}}
		for _, changed := range []struct {
			column   string
			old, new int64
		}{
			{column: "player_id", old: 100, new: 101},
			{column: "bid", old: 500, new: 501},
			{column: "endtime", old: T - 1, new: T - 2},
		} {
			t.Run(changed.column, func(t *testing.T) {
				update := "UPDATE `house_auctions` SET `" + changed.column + "` = ? WHERE `house_id` = 1 AND `world_id` = 0"
				mustExec(t, d, update, changed.new)
				t.Cleanup(func() { mustExec(t, d, update, changed.old) })
				if result := w.Transfer(t.Context(), batch); result.Outcome != WorldSaveRolledBack || result.Stage != WorldSaveHouses {
					t.Fatalf("settling a changed auction: %+v", result)
				}
				query := "SELECT `" + changed.column + "` AS `value` FROM `house_auctions` WHERE `house_id` = 1 AND `world_id` = 0"
				wantRows(t, "auction after rollback", rows(t, d, query, "value"), "value="+strconv.FormatInt(changed.new, 10))
			})
		}
		if result := w.Transfer(t.Context(), batch); result.Outcome != WorldSaveCommitted {
			t.Fatalf("settling the auction: %+v", result)
		}
		got, ok = s.ExpiredAuctions(0, T)
		if !ok || !reflect.DeepEqual(got, want[1:]) {
			t.Errorf("row for house 999 should remain because the world does not delete it: %v, %t", got, ok)
		}
		if got, ok := s.ExpiredAuctions(1, T); !ok || !reflect.DeepEqual(got, []Auction{{HouseID: 1, PlayerID: 103, Bid: 800, EndTime: T - 1}}) {
			t.Fatalf("auction in world 1: %v, %t", got, ok)
		}
		if _, ok := s.ExpiredAuctions(0, T-1000); !ok {
			t.Error("empty query result should count as success")
		}
		bad := New(auctionQueryFault{d}, Config{})
		if _, ok := bad.ExpiredAuctions(0, T); ok {
			t.Error("SELECT error should return false")
		}
		rec.Owner = 101
		if result := w.Transfer(t.Context(), batch); result.Outcome != WorldSaveRolledBack || result.Stage != WorldSaveHouses {
			t.Fatalf("settling a missing auction: %+v", result)
		}
		if list, ok := s.LoadHouseState(0); !ok || len(list) == 0 || list[0].ID != 1 || list[0].Owner != 100 {
			t.Fatalf("house changed after rollback: %+v", list)
		}
		batch.Houses[0].Record = nil
		if err := batch.validate(false); err == nil {
			t.Fatal("settlement accepted without a house record")
		}
	})
}

func TestHouseDataBlobRoundtrip(t *testing.T) {
	forBackends(t, func(t *testing.T, env envFunc) {
		s, d := env(t)
		houseWorld(t, d)
		blob1 := []byte{0x00, 0x27, 0x5C, 0xFF, 'a', 0x00, 0x22, 0x0A, 0x00}
		blob2 := bytes.Repeat([]byte{0x00, 0x27, 0x5C}, 3000)
		mustExec(t, d, "INSERT INTO `house_data` (`house_id`, `world_id`, `data`) VALUES (1, 1, x'0027')")
		if !s.SaveHouseData(0, []HouseBlob{{HouseID: 1, Data: blob1}, {HouseID: 2, Data: blob2}}) {
			t.Fatal("SaveHouseData failed")
		}
		got, ok := s.LoadHouseData(0)
		if !ok || len(got) != 2 || got[0].HouseID != 1 || !bytes.Equal(got[0].Data, blob1) || got[1].HouseID != 2 || !bytes.Equal(got[1].Data, blob2) {
			t.Fatalf("round trip: %d rows, ok=%t (bytes changed)", len(got), ok)
		}
		if n := dbtest.Count(t, d, "SELECT COUNT(*) AS `n` FROM `house_data` WHERE `world_id` = 1"); n != 1 {
			t.Errorf("DELETE removed rows from another world: %d rows", n)
		}

		if !s.SaveHouseData(0, []HouseBlob{{HouseID: 1, Data: []byte{0x5C}}}) {
			t.Fatal("saving again failed")
		}
		got, _ = s.LoadHouseData(0)
		if len(got) != 1 || !bytes.Equal(got[0].Data, []byte{0x5C}) {
			t.Errorf("result after saving again: %v", got)
		}

		failTrigger(t, d, "house_data_fail", "INSERT", "house_data", "NEW.house_id = 2")
		if s.SaveHouseData(0, []HouseBlob{{HouseID: 1, Data: []byte{0x01}}, {HouseID: 2, Data: []byte{0x02}}}) {
			t.Error("SaveHouseData should fail")
		}
		got, _ = s.LoadHouseData(0)
		if len(got) != 1 || !bytes.Equal(got[0].Data, []byte{0x5C}) {
			t.Errorf("rollback did not restore contents: %v", got)
		}

		if _, ok := New(d, Config{WorldID: 9}).LoadHouseData(0); ok {
			t.Error("loading a world with no houses should return ok=false")
		}
	})
}

func TestTilesRoundtrip(t *testing.T) {
	forBackends(t, func(t *testing.T, env envFunc) {
		s, d := env(t)
		houseWorld(t, d)
		a1 := []byte{0x00, 0x27, 0x5C, 0x01}
		tiles := []TileRow{{ID: 10, HouseID: 1, Pos: position.New(100, 200, 7)}, {ID: 11, HouseID: 2, Pos: position.New(101, 200, 7)}}
		items := []TileItemRow{
			{TileID: 10, SID: 1, PID: 0, ItemType: 1234, Count: 1, Attrs: a1},
			{TileID: 10, SID: 2, PID: 1, ItemType: 2000, Count: -5, Attrs: nil},
			{TileID: 11, SID: 1, PID: 0, ItemType: 1999, Count: 100, Attrs: []byte{0x00}},
		}
		if !s.SaveTiles(0, tiles, items) {
			t.Fatal("SaveTiles failed")
		}

		wantRows(t, "tiles", rows(t, d, "SELECT `id`, `house_id`, `x`, `y`, `z` FROM `tiles` ORDER BY `id`", "id", "house_id", "x", "y", "z"),
			"id=0|house_id=1|x=100|y=200|z=7", "id=1|house_id=2|x=101|y=200|z=7")
		got, ok := s.LoadHouseTiles(0, 1)
		if !ok || !reflect.DeepEqual(got, []TileRow{{ID: 0, HouseID: 1, Pos: position.New(100, 200, 7)}}) {
			t.Errorf("LoadHouseTiles(1) = %v, %t", got, ok)
		}
		if _, ok := s.LoadHouseTiles(0, 3); ok {
			t.Error("loading a house with no tiles should return ok=false in legacy mode")
		}
		if id, ok := s.TileIDAt(0, position.New(101, 200, 7)); !ok || id != 1 {
			t.Errorf("TileIDAt = %d, %t", id, ok)
		}
		if _, ok := s.TileIDAt(0, position.New(1, 2, 3)); ok {
			t.Error("missing tile should return ok=false")
		}
		ti, ok := s.LoadTileItems(0, 0)
		if !ok || len(ti) != 2 || ti[0].SID != 2 || ti[1].SID != 1 {
			t.Fatalf("LoadTileItems = %v, %t", ti, ok)
		}
		if ti[1].ItemType != 1234 || ti[1].Count != 1 || !bytes.Equal(ti[1].Attrs, a1) || ti[0].PID != 1 || ti[0].Count != -5 || len(ti[0].Attrs) != 0 {
			t.Errorf("unexpected item fields: %+v", ti)
		}
		if _, ok := s.LoadTileItems(0, 77); ok {
			t.Error("loading a tile with no items should return ok=false")
		}

		if !s.SaveTiles(0, tiles[:1], items[:1]) {
			t.Fatal("saving again failed")
		}
		if n := dbtest.Count(t, d, "SELECT COUNT(*) AS `n` FROM `tiles`"); n != 1 {
			t.Errorf("tiles after saving again = %d", n)
		}
	})
}

// Persisted tile IDs advance only after all rows are accepted.
func TestSaveTilesNoPartialInsert(t *testing.T) {
	forBackends(t, func(t *testing.T, env envFunc) {
		s, d := env(t)
		houseWorld(t, d)
		failTrigger(t, d, "tile_item_fail", "INSERT", "tile_items", "NEW.itemtype = 9999")
		tiles := []TileRow{{ID: 1, HouseID: 1, Pos: position.New(100, 200, 7)}, {ID: 2, HouseID: 2, Pos: position.New(101, 200, 7)}}
		items := []TileItemRow{
			{TileID: 1, SID: 1, ItemType: 1111, Count: 1, Attrs: []byte{1}},
			{TileID: 1, SID: 2, ItemType: 9999, Count: 1, Attrs: []byte{2}},
			{TileID: 2, SID: 1, ItemType: 2222, Count: 1, Attrs: []byte{3}},
		}
		if s.SaveTiles(0, tiles, items) {
			t.Fatal("SaveTiles committed a batch containing a rejected item")
		}
		gotTiles := rows(t, d, "SELECT `id`, `house_id` FROM `tiles` ORDER BY `id`", "id", "house_id")
		gotItems := rows(t, d, "SELECT `tile_id`, `itemtype` FROM `tile_items` ORDER BY `tile_id`, `sid`", "tile_id", "itemtype")
		wantRows(t, "tiles", gotTiles)
		wantRows(t, "items", gotItems)
	})
}

func TestSaveHouseStopsAtFirstFailure(t *testing.T) {
	forBackends(t, func(t *testing.T, env envFunc) {
		_, d := env(t)
		houseWorld(t, d)
		mustExec(t, d, "INSERT INTO `houses` (`id`, `world_id`, `owner`, `name`) VALUES (3, 0, 0, 'Casa 3')")
		recs := []HouseRecord{
			{ID: 1, Owner: 101, Lists: []HouseAccessList{{ListID: 256, Text: "Novo"}}},
			{ID: 3, Owner: 100, Lists: []HouseAccessList{{ListID: 256, Text: "Tres"}}},
		}
		for _, c := range []struct {
			trigger, event, table string
			wantSQL               int
		}{
			{"house_update_fail", "UPDATE", "houses", 1},
			{"house_list_delete_fail", "DELETE", "house_lists", 2},
			{"house_list_insert_fail", "INSERT", "house_lists", 3},
		} {
			cond := "NEW.house_id = 1"
			if c.event == "DELETE" {
				cond = "OLD.house_id = 1"
			} else if c.table == "houses" {
				cond = "NEW.id = 1"
			}
			failTrigger(t, d, c.trigger, c.event, c.table, cond)
			spy := dbtest.NewSpy(d)
			houseStore := New(spy, testConfig())
			spy.Reset() // layout detection is not part of the asserted SQL
			ok := houseStore.SaveHouses(recs)

			total := 0
			for _, st := range spy.Statements() {
				if st.Kind == "exec" {
					total++
				}
			}
			if total != c.wantSQL {
				t.Errorf("%s failure: got %d statements, want %d up to the failure: %v", c.event, total, c.wantSQL, spyStrings(spy.Statements()))
			}

			if ok {
				t.Errorf("%s failure: SaveHouses committed the batch", c.event)
			}
			wantRows(t, c.event+" failure: house 3 unchanged", rows(t, d, "SELECT `list` FROM `house_lists` WHERE `house_id` = 3 AND `world_id` = 0", "list"))
			mustExec(t, d, "DROP TRIGGER `"+c.trigger+"`")
		}
	})
}
