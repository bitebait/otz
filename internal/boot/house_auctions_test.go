// SPDX-License-Identifier: GPL-3.0-or-later

package boot

import (
	"context"
	"database/sql"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/bitebait/otz/internal/db"
	"github.com/bitebait/otz/internal/otbm"
	"github.com/bitebait/otz/internal/persist"
)

type auctionCommitCounter struct {
	persist.WorldSaveWriter
	attempts, commits int
	beforeSettlement  func()
}

func (w *auctionCommitCounter) Transfer(ctx context.Context, b persist.TransferBatch) persist.WorldSaveResult {
	if len(b.SettledAuctions) == 0 {
		return w.WorldSaveWriter.Transfer(ctx, b)
	}
	w.attempts++
	if w.beforeSettlement != nil {
		w.beforeSettlement()
	}
	result := w.WorldSaveWriter.Transfer(ctx, b)
	if result.Outcome == persist.WorldSaveCommitted {
		w.commits++
	}
	return result
}

type auctionSelectFault struct{ db.Source }

func (d auctionSelectFault) StoreQuery(query string, args ...any) (db.Result, error) {
	if strings.Contains(query, "house_auctions") {
		return nil, errors.New("select failed")
	}
	return d.Source.StoreQuery(query, args...)
}

func TestBootExpiredAuctionReadFailure(t *testing.T) {
	env := newReservedEnv(t, "houseRentPeriod = 'never'\n")
	d, err := sql.Open("sqlite", env.dbFile)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = d.Close() })
	seedAlice(t, d)
	env.opts.beforeLoadSpawns = func(s *Server, _ *otbm.Header) {
		s.Game.HouseRecords = persist.New(auctionSelectFault{s.persistence}, persist.Config{Holder: s.ConfigHolder})
	}
	server, err := Boot(env.opts)
	if server != nil {
		server.Close()
	}
	if err == nil || !strings.Contains(err.Error(), "expired house auctions") {
		t.Fatalf("Boot with SELECT auction failed: %v", err)
	}
}

func TestHouseAuctionItemsStayWithPreviousOwner(t *testing.T) {
	for _, backend := range []string{"sqlite", "mariadb"} {
		t.Run(backend, func(t *testing.T) {
			for _, name := range []string{"refused", "eligible"} {
				t.Run(name, func(t *testing.T) { testHouseAuctionItems(t, backend, name) })
			}
		})
	}
}

func testHouseAuctionItems(t *testing.T, backend, name string) {
	t.Helper()
	var d *sql.DB
	cfg := "houseRentPeriod = 'daily'\nhousePriceAsRent = true\nhouseNeedPremium = true\nhouseCleanOld = 0\nbankSystem = true\nuseHouseDataStorage = false\nfreePremium = false\n"
	if backend == "mariadb" {
		var sqlConfig string
		d, sqlConfig = openDepotTestMariaDB(t)
		cfg += sqlConfig
	}
	env := newReservedEnv(t, cfg)
	if d == nil {
		var err error
		d, err = sql.Open("sqlite", env.dbFile)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = d.Close() })
		seedAlice(t, d)
	}
	today := time.Now().Unix() / 86400
	if _, err := d.Exec(`INSERT INTO accounts (id, name, password, premdays, lastday, group_id) VALUES (12, 'bob', 'pw', 30, ?, 1)`, today); err != nil {
		t.Fatal(err)
	}
	if _, err := d.Exec(`INSERT INTO players (id, name, world_id, group_id, account_id, level, vocation, health, healthmax, experience,
		looktype, town_id, posx, posy, posz, conditions, cap, sex, rank_id, mana, manamax, maglevel)
		VALUES (12, 'Bob', 0, 1, 12, 20, 4, 300, 400, 5000, 128, 2, 0, 0, 0, X'', 500, 1, 0, 50, 60, 2)`); err != nil {
		t.Fatal(err)
	}
	premium := 30
	wantOwner := 11
	if name == "refused" {
		premium = 0
		wantOwner = 0
	}
	if _, err := d.Exec("UPDATE accounts SET premdays = ? WHERE id = 10", premium); err != nil {
		t.Fatal(err)
	}
	if _, err := d.Exec("UPDATE players SET balance = 100000 WHERE id = 11"); err != nil {
		t.Fatal(err)
	}
	execFixtureSQL(t, d, "INSERT INTO houses (id, owner, paid, warnings, lastwarning, name) VALUES (1, 12, 0, 0, 0, 'Rhyves Flats 14')")
	if _, err := d.Exec("INSERT INTO house_auctions (house_id, world_id, player_id, bid, endtime) VALUES (1, 0, 11, 500, 1699999999)"); err != nil {
		t.Fatal(err)
	}
	if _, err := d.Exec("INSERT INTO tiles (id, house_id, world_id, x, y, z) VALUES (701, 1, 0, 167, 359, 6)"); err != nil {
		t.Fatal(err)
	}
	if _, err := d.Exec("INSERT INTO tile_items (tile_id, world_id, sid, itemtype, count, attributes) VALUES (701, 0, 1, 2148, 7, X'')"); err != nil {
		t.Fatal(err)
	}
	s, err := Boot(env.opts)
	if err != nil {
		t.Fatalf("boot: %v", err)
	}
	t.Cleanup(s.Close)
	var owner int
	if err := d.QueryRow("SELECT owner FROM houses WHERE id = 1 AND world_id = 0").Scan(&owner); err != nil {
		t.Fatal(err)
	}
	if owner != wantOwner {
		t.Fatalf("Owner = %d, expected %d", owner, wantOwner)
	}
	var houseCoins, winnerCoins, previousCoins int
	if err := d.QueryRow(`SELECT COUNT(*) FROM tile_items i JOIN tiles t ON t.id = i.tile_id AND t.world_id = i.world_id
		WHERE t.house_id = 1 AND t.world_id = 0 AND i.itemtype = 2148 AND i.count = 7`).Scan(&houseCoins); err != nil {
		t.Fatal(err)
	}
	if err := d.QueryRow("SELECT COUNT(*) FROM player_depotitems WHERE player_id = 11 AND itemtype = 2148").Scan(&winnerCoins); err != nil {
		t.Fatal(err)
	}
	if err := d.QueryRow("SELECT COUNT(*) FROM player_depotitems WHERE player_id = 12 AND itemtype = 2148").Scan(&previousCoins); err != nil {
		t.Fatal(err)
	}
	if houseCoins != 1 || winnerCoins != 0 || previousCoins != 0 {
		t.Fatalf("Coins: home=%d winning deposit=%d previous owner's deposit=%d", houseCoins, winnerCoins, previousCoins)
	}
	var auctions int
	if err := d.QueryRow("SELECT COUNT(*) FROM house_auctions WHERE house_id = 1 AND world_id = 0").Scan(&auctions); err != nil || auctions != 0 {
		t.Fatalf("auctions = %d, error = %v", auctions, err)
	}
}

func TestHouseAuctionSettlementAtBoot(t *testing.T) {
	for _, backend := range []string{"sqlite", "mariadb"} {
		t.Run(backend, func(t *testing.T) {
			for _, name := range []string{"paid", "rollback", "changed bid", "different world", "rent never", "ignore rent", "insufficient funds"} {
				t.Run(name, func(t *testing.T) { testHouseAuctionSettlementAtBoot(t, backend, name) })
			}
		})
	}
}

func testHouseAuctionSettlementAtBoot(t *testing.T, backend, name string) {
	t.Helper()
	var d *sql.DB
	cfg := houseRentTestConfig + "bankSystem = true\n"
	if backend == "mariadb" {
		var sqlConfig string
		d, sqlConfig = openDepotTestMariaDB(t)
		cfg += sqlConfig
	}
	if name == "rent never" {
		cfg += "houseRentPeriod = 'never'\n"
	}
	env := newReservedEnv(t, cfg)
	if d == nil {
		var err error
		d, err = sql.Open("sqlite", env.dbFile)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = d.Close() })
		seedAlice(t, d)
	}
	const oldOwner, oldPaid, oldWarnings, oldWarning = 77, 2000000000, 6, 1690000000
	execFixtureSQL(t, d, "INSERT INTO houses (id, owner, paid, warnings, lastwarning, name) VALUES (1, 77, 2000000000, 6, 1690000000, 'Rhyves Flats 14')")
	auctionWorld := 0
	if name == "different world" {
		auctionWorld = 1
		execFixtureSQL(t, d, "INSERT INTO houses (id, world_id, owner, name) VALUES (1, 1, 0, 'Other world')")
	}
	if _, err := d.Exec("INSERT INTO house_auctions (house_id, world_id, player_id, bid, endtime) VALUES (1, ?, 11, 500, 1699999999)", auctionWorld); err != nil {
		t.Fatal(err)
	}
	initialBalance := uint64(100000)
	if name == "insufficient funds" {
		initialBalance = 10
	}
	if _, err := d.Exec("UPDATE players SET balance = ? WHERE id = 11", initialBalance); err != nil {
		t.Fatal(err)
	}
	if name == "rent never" || name == "ignore rent" {
		execFixtureSQL(t, d, "UPDATE players SET save = 0 WHERE id = 11")
	}
	if name == "ignore rent" {
		// The original God group (6) has IgnoreHouseRent.
		execFixtureSQL(t, d, "UPDATE players SET group_id = 6 WHERE id = 11")
	}
	if name == "rollback" {
		if backend == "sqlite" {
			execFixtureSQL(t, d, "CREATE TRIGGER reject_auction BEFORE DELETE ON house_auctions BEGIN SELECT RAISE(IGNORE); END")
		} else {
			execFixtureSQL(t, d, "CREATE TRIGGER reject_auction BEFORE DELETE ON house_auctions FOR EACH ROW SIGNAL SQLSTATE '45000' SET MESSAGE_TEXT = 'auction rollback test'")
		}
	}

	var writer auctionCommitCounter
	if name == "changed bid" {
		writer.beforeSettlement = func() {
			if _, err := d.Exec("UPDATE house_auctions SET bid = 700 WHERE house_id = 1 AND world_id = 0"); err != nil {
				t.Errorf("replace bid before settlement: %v", err)
			}
		}
	}
	env.opts.beforeLoadSpawns = func(s *Server, _ *otbm.Header) {
		writer.WorldSaveWriter = persist.NewWorldSaveWriter(s.DB, persist.Config{})
		s.Game.SetWorldSaveWriter(&writer, nil)
	}
	start := time.Now().Unix()
	s, err := Boot(env.opts)
	if err != nil {
		t.Fatalf("boot: %v", err)
	}
	t.Cleanup(s.Close)
	end := time.Now().Unix()
	h := s.Game.HouseByID(1)
	if h == nil || h.Rent() == 0 {
		t.Fatal("auction house or rent missing")
	}
	if name == "rollback" {
		s.Queue.Initialize(func() {
			if s.Game.UpdateAuctions(end) {
				t.Error("a failed settlement returned true")
			}
		})
	}

	wantOwner, wantWarnings, wantAuctions, attempts, commits := uint32(11), uint32(0), 0, 1, 1
	wantBalance, wantPaid, wantWarning := initialBalance, int64(0), int64(0)
	switch name {
	case "paid":
		wantBalance -= uint64(h.Rent()) + 500
		wantPaid = h.PaidUntil()
		if wantPaid < start+86400 || wantPaid > end+86400 {
			t.Errorf("daily deadline %d outside boot interval", wantPaid)
		}
	case "rollback", "changed bid", "different world":
		wantOwner, wantWarnings, wantPaid, wantWarning = oldOwner, oldWarnings, oldPaid, oldWarning
		wantAuctions, commits = 1, 0
		switch name {
		case "rollback":
			attempts = 2
		case "different world":
			attempts = 0
		case "changed bid":
			var bid uint32
			if err := d.QueryRow("SELECT bid FROM house_auctions WHERE house_id = 1 AND world_id = 0").Scan(&bid); err != nil || bid != 700 {
				t.Errorf("replacement bid = %d, error = %v", bid, err)
			}
		}
	case "insufficient funds":
		wantWarnings, wantWarning = 1, h.LastWarning()
		if wantWarning < start || wantWarning > end {
			t.Errorf("warning time %d outside boot interval", wantWarning)
		}
		var warningLetters int
		if err := d.QueryRow("SELECT COUNT(*) FROM player_depotitems WHERE player_id = 11 AND itemtype = 2598").Scan(&warningLetters); err != nil || warningLetters != 1 {
			t.Errorf("warning letters = %d, error = %v", warningLetters, err)
		}
	}
	if writer.attempts != attempts || writer.commits != commits {
		t.Errorf("writer attempts = %d, commits = %d; want %d and %d", writer.attempts, writer.commits, attempts, commits)
	}
	var owner, warnings uint32
	var paid, lastWarning int64
	if err := d.QueryRow("SELECT owner, paid, warnings, lastwarning FROM houses WHERE id = 1 AND world_id = 0").Scan(&owner, &paid, &warnings, &lastWarning); err != nil {
		t.Fatal(err)
	}
	if owner != wantOwner || paid != wantPaid || warnings != wantWarnings || lastWarning != wantWarning {
		t.Errorf("stored house: owner = %d, paid = %d, warnings = %d, last warning = %d", owner, paid, warnings, lastWarning)
	}
	if h.Owner() != owner || h.PaidUntil() != paid || h.Warnings() != warnings || h.LastWarning() != lastWarning {
		t.Error("live house differs from the database")
	}
	var balance uint64
	if err := d.QueryRow("SELECT balance FROM players WHERE id = 11").Scan(&balance); err != nil || balance != wantBalance {
		t.Errorf("balance = %d, want %d, error = %v", balance, wantBalance, err)
	}
	var auctions int
	if err := d.QueryRow("SELECT COUNT(*) FROM house_auctions WHERE house_id = 1 AND world_id = ?", auctionWorld).Scan(&auctions); err != nil || auctions != wantAuctions {
		t.Errorf("auctions = %d, want %d, error = %v", auctions, wantAuctions, err)
	}
}

func TestGuildHallAuctionSettlement(t *testing.T) {
	for _, backend := range []string{"sqlite", "mariadb"} {
		t.Run(backend, func(t *testing.T) {
			for _, name := range []string{"guild", "absent", "other leader"} {
				t.Run(name, func(t *testing.T) { testGuildHallAuctionSettlement(t, backend, name) })
			}
		})
	}
}

func testGuildHallAuctionSettlement(t *testing.T, backend, name string) {
	t.Helper()
	var d *sql.DB
	cfg := houseRentTestConfig + "bankSystem = true\nguildHalls = true\nuseHouseDataStorage = false\n"
	if backend == "mariadb" {
		var sqlConfig string
		d, sqlConfig = openDepotTestMariaDB(t)
		cfg += sqlConfig
	}
	file := filepath.Join(t.TempDir(), "hall.xml")
	const hallXML = `<houses><house houseid="1" name="Rhyves Flats 14" townid="2" size="14" rent="100" guildhall="yes" entryx="167" entryy="361" entryz="6"/></houses>`
	if err := os.WriteFile(file, []byte(hallXML), 0o600); err != nil {
		t.Fatal(err)
	}
	env := newReservedEnv(t, cfg)
	if d == nil {
		var err error
		d, err = sql.Open("sqlite", env.dbFile)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = d.Close() })
		seedAlice(t, d)
	}
	today := time.Now().Unix() / 86400
	if _, err := d.Exec(`INSERT INTO accounts (id, name, password, premdays, lastday, group_id) VALUES (12, 'bob', 'pw', 30, ?, 1)`, today); err != nil {
		t.Fatal(err)
	}
	if _, err := d.Exec(`INSERT INTO players (id, name, world_id, group_id, account_id, level, vocation, health, healthmax, experience,
		looktype, town_id, posx, posy, posz, conditions, cap, sex, rank_id, mana, manamax, maglevel)
		VALUES (12, 'Bob', 0, 1, 12, 20, 4, 300, 400, 5000, 128, 2, 0, 0, 0, X'', 500, 1, 0, 50, 60, 2)`); err != nil {
		t.Fatal(err)
	}
	// Guild 11 shares Alice's player id and must not become the hall owner.
	execFixtureSQL(t, d,
		`INSERT INTO guilds (id, world_id, name, ownerid, creationdata, checkdata, motd) VALUES (11, 0, 'Decoy', 12, 0, 0, '')`,
		`INSERT INTO guilds (id, world_id, name, ownerid, creationdata, checkdata, motd) VALUES (7, 0, 'Real', 11, 0, 0, '')`)
	if name == "other leader" {
		execFixtureSQL(t, d, `UPDATE guilds SET ownerid = 12 WHERE id = 7`)
	}
	if name != "absent" {
		level := 3
		if name == "other leader" {
			level = 1
		}
		if _, err := d.Exec(`UPDATE players SET rank_id = (SELECT id FROM guild_ranks WHERE guild_id = 7 AND level = ?) WHERE id = 11`, level); err != nil {
			t.Fatal(err)
		}
	}
	if name == "other leader" {
		execFixtureSQL(t, d, `UPDATE players SET rank_id = (SELECT id FROM guild_ranks WHERE guild_id = 7 AND level = 3) WHERE id = 12`)
	}
	if _, err := d.Exec(`UPDATE players SET balance = 100000 WHERE id IN (11, 12)`); err != nil {
		t.Fatal(err)
	}
	const oldPaid, oldWarnings, oldWarning = 2000000000, 6, 1690000000
	execFixtureSQL(t, d, `INSERT INTO houses (id, owner, paid, warnings, lastwarning, name) VALUES (1, 77, 2000000000, 6, 1690000000, 'Rhyves Flats 14')`)
	if _, err := d.Exec(`INSERT INTO house_auctions (house_id, world_id, player_id, bid, endtime) VALUES (1, 0, 11, 500, 1699999999)`); err != nil {
		t.Fatal(err)
	}
	if _, err := d.Exec(`INSERT INTO tiles (id, house_id, world_id, x, y, z) VALUES (701, 1, 0, 167, 359, 6)`); err != nil {
		t.Fatal(err)
	}
	if _, err := d.Exec(`INSERT INTO tile_items (tile_id, world_id, sid, itemtype, count, attributes) VALUES (701, 0, 1, 2148, 7, X'')`); err != nil {
		t.Fatal(err)
	}
	env.opts.beforeLoadSpawns = func(_ *Server, hdr *otbm.Header) { hdr.HouseFile = file }
	start := time.Now().Unix()
	s, err := Boot(env.opts)
	if err != nil {
		t.Fatalf("boot: %v", err)
	}
	t.Cleanup(s.Close)
	end := time.Now().Unix()
	h := s.Game.HouseByID(1)
	if h == nil || !h.IsGuild() || h.Rent() == 0 {
		t.Fatal("guild hall or rent missing")
	}
	wantOwner, wantAuctions := uint32(7), 0
	wantPaid, wantWarnings, wantLast := int64(0), uint32(0), int64(0)
	wantAlice, wantBob := uint64(100000), uint64(100000)
	switch name {
	case "guild":
		wantAlice -= uint64(h.Rent()) + 500
		wantPaid = h.PaidUntil()
		if wantPaid < start+86400 || wantPaid > end+86400 {
			t.Errorf("daily deadline %d outside boot interval", wantPaid)
		}
	case "absent":
		wantOwner, wantAuctions = 77, 1
		wantPaid, wantWarnings, wantLast = oldPaid, oldWarnings, oldWarning
	case "other leader":
		wantBob -= uint64(h.Rent()) + 500
		wantPaid = h.PaidUntil()
		if wantPaid < start+86400 || wantPaid > end+86400 {
			t.Errorf("daily deadline %d outside boot interval", wantPaid)
		}
	}
	var owner, warnings uint32
	var paid, lastWarning int64
	if err := d.QueryRow(`SELECT owner, paid, warnings, lastwarning FROM houses WHERE id = 1 AND world_id = 0`).Scan(&owner, &paid, &warnings, &lastWarning); err != nil {
		t.Fatal(err)
	}
	if owner != wantOwner || paid != wantPaid || warnings != wantWarnings || lastWarning != wantLast {
		t.Errorf("stored house: owner = %d, paid = %d, warnings = %d, last warning = %d", owner, paid, warnings, lastWarning)
	}
	if h.Owner() != owner || h.PaidUntil() != paid || h.Warnings() != warnings || h.LastWarning() != lastWarning {
		t.Error("live house differs from the database")
	}
	var aliceBalance, bobBalance uint64
	if err := d.QueryRow(`SELECT balance FROM players WHERE id = 11`).Scan(&aliceBalance); err != nil || aliceBalance != wantAlice {
		t.Errorf("alice balance = %d, want %d, error = %v", aliceBalance, wantAlice, err)
	}
	if err := d.QueryRow(`SELECT balance FROM players WHERE id = 12`).Scan(&bobBalance); err != nil || bobBalance != wantBob {
		t.Errorf("bob balance = %d, want %d, error = %v", bobBalance, wantBob, err)
	}
	var auctions, houseCoins int
	if err := d.QueryRow(`SELECT COUNT(*) FROM house_auctions WHERE house_id = 1 AND world_id = 0`).Scan(&auctions); err != nil || auctions != wantAuctions {
		t.Errorf("auctions = %d, want %d, error = %v", auctions, wantAuctions, err)
	}
	if err := d.QueryRow(`SELECT COUNT(*) FROM tile_items i JOIN tiles t ON t.id = i.tile_id AND t.world_id = i.world_id
		WHERE t.house_id = 1 AND t.world_id = 0 AND i.itemtype = 2148 AND i.count = 7`).Scan(&houseCoins); err != nil || houseCoins != 1 {
		t.Errorf("house coins = %d, error = %v", houseCoins, err)
	}
}
