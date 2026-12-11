// SPDX-License-Identifier: GPL-3.0-or-later

package persist

import (
	"database/sql"
	"maps"
	"math"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/bitebait/otz/internal/db"
	"github.com/bitebait/otz/internal/db/dbtest"
	"github.com/bitebait/otz/internal/enums"
)

func TestAddAccountBanishment(t *testing.T) {
	forBackends(t, func(t *testing.T, env envFunc) {
		s, d := env(t)
		deathWorld(t, d)
		now := testNow.Unix()
		if !s.AddAccountBanishment(11, now+604800, 20, enums.ACTION_BANISHMENT, "Unjustified player killing.", 0, 101, "") {
			t.Fatal("AddAccountBanishment")
		}
		row := rowsOf(t, d, "SELECT `type`, `value`, `param`, `active`, `expires`, `added`, `admin_id`, `comment`, `reason`, `action`, `statement` FROM `bans`",
			"type", "value", "param", "active", "expires", "added", "admin_id", "comment", "reason", "action", "statement")
		if !reflect.DeepEqual(row, []string{"3|11|101|1|1795953600|1795348800|0|Unjustified player killing.|20|2|"}) {
			t.Errorf("bans = %v", row)
		}

		if !s.IsAccountBanished(11, 0) {
			t.Error("IsAccountBanished")
		}
		b, ok := s.GetBanData(BanRecord{Value: 11})
		if !ok || b.Type != BanAccount || b.Param != 101 || b.Reason != 20 || b.Action != enums.ACTION_BANISHMENT || b.Comment != "Unjustified player killing." || b.Added != uint32(now) {
			t.Errorf("GetBanData = %+v, %v", b, ok)
		}

		if s.AddAccountBanishment(11, now+10, 1, enums.ACTION_BANISHMENT, "outro", 5, 102, "st") {
			t.Error("already banned account should return false")
		}
		if n := dbtest.Count(t, d, "SELECT COUNT(*) AS `n` FROM `bans`"); n != 1 {
			t.Errorf("bans = %d", n)
		}

		mustExec(t, d, "UPDATE `bans` SET `expires` = ? WHERE `value` = 11", now-60)
		if !s.AddAccountBanishment(11, now+100, 2, enums.ACTION_BANISHMENT, "novo", 9, 102, "st'x") {
			t.Fatal("ban should succeed after the prior ban expires")
		}
		got := rowsOf(t, d, "SELECT `active`, `expires`, `comment`, `statement` FROM `bans` ORDER BY `id`", "active", "expires", "comment", "statement")
		if !reflect.DeepEqual(got, []string{"0|1795348740|Unjustified player killing.|", "1|1795348900|novo|st'x"}) {
			t.Errorf("bans = %v", got)
		}

		failTrigger(t, d, "falha_ban", "INSERT", "bans", "")
		if s.AddAccountBanishment(10, now+100, 2, enums.ACTION_BANISHMENT, "x", 0, 100, "") {
			t.Error("failed INSERT should return false")
		}
		if n := dbtest.Count(t, d, "SELECT COUNT(*) AS `n` FROM `bans` WHERE `value` = 10"); n != 0 {
			t.Errorf("bans for account 10 = %d", n)
		}
	})
}

func TestGlobalStorage(t *testing.T) {
	forBackends(t, func(t *testing.T, env envFunc) {
		_, d := env(t)
		spy := dbtest.NewSpy(d)
		s := New(spy, Config{WorldID: 7})
		other := New(d, Config{WorldID: 8})
		prior := map[StorageKey]string{"2": "antigo"}
		if !other.SaveGlobalStorage(prior) || !s.SaveGlobalStorage(prior) {
			t.Fatal("could not save the initial data")
		}
		keys := []uint32{1, 3, 1 << 31, math.MaxUint32}
		values := map[StorageKey]string{"1": "a'\\b;%", "3": "antes\x00depois", "2147483648": "", "4294967295": "\x00fim"}
		spy.Reset()
		saved := s.SaveGlobalStorage(values)
		const del = "tx.exec DELETE FROM `global_storage` WHERE `world_id` = ?;"
		const ins = "tx.exec INSERT INTO `global_storage` (`key`, `world_id`, `value`) VALUES "
		placeholder := "(?, ?, ?)"
		inserts := []string{ins + strings.Repeat(placeholder+",", len(keys)-1) + placeholder}
		if d.Engine() == db.EngineSQLite {
			inserts = []string{ins + placeholder, ins + placeholder, ins + placeholder, ins + placeholder}
		}
		beforeInserts := []string{"begin"}
		textRead := "tx.store SELECT CAST(`key` AS BLOB) AS `key`, `value`, 3 AS kind FROM `otz_global_storage_text` WHERE `world_id` = ?" + readArgs([]any{int64(7)})
		if d.Engine() == db.EngineMySQL {
			beforeInserts = []string{
				"begin SET TRANSACTION ISOLATION LEVEL READ COMMITTED",
				"tx.exec INSERT INTO `world_save_commits` (`world_id`, `operation_id`) VALUES (?, '') ON DUPLICATE KEY UPDATE `world_id` = `world_id`",
				"tx.store SELECT `operation_id` FROM `world_save_commits` WHERE `world_id` = ? FOR UPDATE" + readArgs([]any{int32(7)}),
			}
			textRead = "tx.store SELECT CAST(`key` AS BINARY) AS `key`, `value`, 3 AS kind FROM `otz_global_storage_text` WHERE `world_id` = ?" + readArgs([]any{int64(7)})
		}
		beforeInserts = append(beforeInserts, del)
		afterInserts := []string{textRead, "tx.commit", "tx.rollback"}
		wantSQL := slices.Concat(beforeInserts, inserts, afterInserts)
		statements := spy.Statements()
		if got := spyStrings(statements); !saved || !slices.Equal(got, wantSQL) {
			t.Fatalf("save=%t, SQL=%q, want %q", saved, got, wantSQL)
		}
		var args []any
		for _, stmt := range statements[len(beforeInserts) : len(beforeInserts)+len(inserts)] {
			args = append(args, stmt.Args...)
		}
		for i, key := range keys {
			if args[3*i] != int64(key) || args[3*i+1] != int64(7) {
				t.Fatalf("unexpected argument order or types: %v", args)
			}
		}
		nul := rows(t, d, "SELECT HEX(`value`) AS v FROM `global_storage` WHERE `world_id` = 7 AND `key` = 3", "v")
		if d.Engine() == db.EngineSQLite {
			wantRows(t, "SQLite stops at NUL on write", nul, "v=616E746573")
		} else {
			wantRows(t, "MySQL stores embedded NUL", nul, "v=616E746573006465706F6973")
		}
		values["3"], values["4294967295"] = "antes", ""
		if got, ok := s.LoadGlobalStorage(); !ok || !maps.Equal(got, values) {
			t.Fatalf("after reload: %v, want %v", got, values)
		}
		if got, ok := other.LoadGlobalStorage(); !ok || !maps.Equal(got, prior) {
			t.Fatalf("storage in the other world: %v", got)
		}
		spy.Reset()
		wantSQL = slices.Concat(beforeInserts, afterInserts)
		if saved := s.SaveGlobalStorage(nil); !saved || !slices.Equal(spyStrings(spy.Statements()), wantSQL) {
			t.Fatalf("empty save=%t, SQL=%q, want %q", saved, spyStrings(spy.Statements()), wantSQL)
		}
		if got, ok := s.LoadGlobalStorage(); !ok || got != nil {
			t.Fatalf("empty storage: values=%v, ok=%t", got, ok)
		}

		batch := make(map[StorageKey]string)
		for key := uint32(1); key <= 65; key++ {
			batch[NumericStorageKey(key)] = strings.Repeat("x", 250)
		}
		if !s.SaveGlobalStorage(batch) {
			t.Fatal("failed to save the batch")
		}
		if got, ok := s.LoadGlobalStorage(); !ok || !maps.Equal(got, batch) {
			t.Fatal("the final batch was lost on reload")
		}

		if !s.SaveGlobalStorage(prior) {
			t.Fatal("failed to restore the data for the failure test")
		}
		failTrigger(t, d, "global_storage_fail", "INSERT", "global_storage", "NEW.`key` = 4")
		if s.SaveGlobalStorage(map[StorageKey]string{"1": "primeiro", "4": "falha", "7": "último"}) {
			t.Fatal("DBInsert failure should return false")
		}
		if got, ok := s.LoadGlobalStorage(); !ok || !maps.Equal(got, prior) {
			t.Fatalf("data after failure = %v, want %v", got, prior)
		}
		if got, ok := other.LoadGlobalStorage(); !ok || !maps.Equal(got, prior) {
			t.Fatalf("failed save changed another world: %v", got)
		}
	})
}

func TestIOBanStore(t *testing.T) {
	forBackends(t, func(t *testing.T, env envFunc) {
		s, d := env(t)
		houseWorld(t, d)
		now := testNow.Unix()
		const ip = uint32(0xC0A80001)

		if !s.AddIPBanishment(ip, now+100, 5, "c\x00oculto", 1, MaskAll, "s\x00x") || s.AddIPBanishment(ip, now+100, 5, "c", 1, MaskAll, "") {
			t.Error("AddIPBanishment should write once")
		}
		wantRows(t, "IP ban", rows(t, d, "SELECT `type`, `value`, `param`, `expires`, `added`, `admin_id`, `comment`, `reason`, `statement` FROM `bans` WHERE `type` = 1", "type", "value", "param", "expires", "added", "admin_id", "comment", "reason", "statement"),
			"type=1|value=3232235521|param=4294967295|expires="+itoa64(now+100)+"|added="+itoa64(now)+"|admin_id=1|comment=c|reason=5|statement=s")
		if !s.IsIPBanished(ip, MaskAll) || s.IsIPBanished(ip+1, MaskAll) {
			t.Error("IsIPBanished")
		}
		if !s.RemoveIPBanishment(ip, MaskAll) || s.IsIPBanished(ip, MaskAll) {
			t.Error("RemoveIPBanishment")
		}

		if !s.AddPlayerBanishment(100, now+100, 3, enums.ACTION_BANISHMENT, "x", 1, PlayerBanBanishment, "st") || s.AddPlayerBanishment(100, now+100, 3, enums.ACTION_BANISHMENT, "x", 1, PlayerBanBanishment, "") {
			t.Error("AddPlayerBanishment should write once")
		}
		if !s.IsPlayerBanished(100, PlayerBanBanishment) || !s.IsPlayerBanishedByName("Dono", PlayerBanBanishment) || s.IsPlayerBanishedByName("Nenhum", PlayerBanBanishment) {
			t.Error("IsPlayerBanished")
		}
		if !s.RemovePlayerBanishment(100, PlayerBanBanishment) || s.IsPlayerBanished(100, PlayerBanBanishment) {
			t.Error("RemovePlayerBanishment")
		}
		if !s.AddPlayerBanishmentByName("Visitante", now+100, 3, enums.ACTION_BANISHMENT, "x", 1, PlayerBanLock, "") || s.AddPlayerBanishmentByName("Nenhum", now, 3, enums.ACTION_BANISHMENT, "x", 1, PlayerBanLock, "") {
			t.Error("AddPlayerBanishmentByName")
		}
		if !s.RemovePlayerBanishmentByName("Visitante", PlayerBanLock) || s.RemovePlayerBanishmentByName("Nenhum", PlayerBanLock) || s.IsPlayerBanished(101, PlayerBanLock) {
			t.Error("RemovePlayerBanishmentByName")
		}

		if !s.AddNotation(10, 4, "n1", 1, 100, "st") || !s.AddNotation(10, 4, "n2", 1, 101, "") {
			t.Fatal("AddNotation")
		}
		wantRows(t, "notation expiration", rows(t, d, "SELECT `expires`, `param` FROM `bans` WHERE `type` = 4 ORDER BY `id`", "expires", "param"), "expires=-1|param=100", "expires=-1|param=101")
		if s.GetNotationsCount(10, 0) != 2 || s.GetNotationsCount(10, 100) != 1 || s.GetNotationsCount(10, 5) != 0 || s.GetNotationsCount(11, 0) != 0 {
			t.Error("GetNotationsCount")
		}
		if !s.RemoveNotations(10, 100) || s.GetNotationsCount(10, 0) != 1 || !s.RemoveNotations(10, 0) || s.GetNotationsCount(10, 0) != 0 {
			t.Error("RemoveNotations")
		}

		if !s.AddStatement(100, 6, "c", 1, 3, "txt") || !s.AddStatement(100, 6, "c", 1, -1, "txt2") || !s.AddStatementByName("Dono", 6, "c", 1, 4, "t3") || s.AddStatementByName("Nenhum", 6, "c", 1, 4, "t3") {
			t.Error("AddStatement")
		}
		wantRows(t, "statements", rows(t, d, "SELECT `param`, `expires`, `statement` FROM `bans` WHERE `type` = 5 ORDER BY `id`", "param", "expires", "statement"),
			"param=3|expires=-1|statement=txt", "param=4294967295|expires=-1|statement=txt2", "param=4|expires=-1|statement=t3")
		if s.GetStatementsCount(100, -1) != 3 || s.GetStatementsCount(100, 3) != 1 || s.GetStatementsCountByName("Dono", -1) != 3 || s.GetStatementsCountByName("Nenhum", -1) != 0 {
			t.Error("GetStatementsCount")
		}
		if !s.RemoveStatements(100, 3) || s.GetStatementsCount(100, -1) != 2 || !s.RemoveStatementsByName("Dono", -1) || s.GetStatementsCount(100, -1) != 0 || s.RemoveStatementsByName("Nenhum", -1) {
			t.Error("RemoveStatements")
		}

		if !s.AddAccountBanishment(10, now+50, 7, enums.ACTION_BANISHMENT, "conta", 1, 100, "") || !s.IsAccountBanished(10, 0) || !s.IsAccountBanished(10, 100) || s.IsAccountBanished(10, 101) {
			t.Error("unexpected account ban result")
		}
		list := s.GetBanList(BanAccount, 0, 0)
		if len(list) != 1 || list[0].Value != 10 || list[0].Param != 100 || list[0].Comment != "conta" || list[0].Reason != 7 || list[0].Action != enums.ACTION_BANISHMENT || list[0].Expires != int32(now+50) || list[0].Added != uint32(now) {
			t.Errorf("GetBanList = %+v", list)
		}
		if len(s.GetBanList(BanAccount, 10, 100)) != 1 || len(s.GetBanList(BanAccount, 11, 0)) != 0 || len(s.GetBanList(BanAccount, 10, 5)) != 0 {
			t.Error("unexpected GetBanList filter result")
		}
		if !s.RemoveAccountBanishment(10, 101) || !s.IsAccountBanished(10, 0) || !s.RemoveAccountBanishment(10, 0) || s.IsAccountBanished(10, 0) {
			t.Error("RemoveAccountBanishment")
		}
		// The original expiry range includes zero, even for permanent bans.
		mustExec(t, d, "INSERT INTO `bans` (`type`, `value`, `param`, `active`, `expires`, `added`, `admin_id`, `comment`, `reason`, `action`, `statement`) VALUES (3, 31, 0, 1, ?, 0, 0, '', 0, 0, ''), (3, 32, 0, 1, ?, 0, 0, '', 0, 0, ''), (3, 33, 0, 1, 0, 0, 0, '', 0, 0, ''), (3, 34, 0, 1, -1, 0, 0, '', 0, 0, '')", now-5, now+5)
		if !s.ClearTemporials() {
			t.Error("ClearTemporials")
		}

		wantRows(t, "active entries after ClearTemporials", rows(t, d, "SELECT `value` FROM `bans` WHERE `type` = 3 AND `active` = 1 ORDER BY `value`", "value"), "value=32", "value=34")
	})
}

func TestOfflineMailDepotPersistence(t *testing.T) {
	forBackends(t, func(t *testing.T, env envFunc) {
		s, d := env(t)
		dbtest.AddAccount(t, d, dbtest.Account{ID: 10, Name: "Conta10", Password: "pw"})
		dbtest.AddPlayer(t, d, dbtest.Player{ID: 100, Name: "Bia", AccountID: 10, TownID: 7})
		mustExec(t, d, "INSERT INTO `player_depotitems` (`player_id`, `pid`, `sid`, `itemtype`, `count`, `attributes`) VALUES (100, 7, 101, 2589, 1, x''), (100, 101, 102, 2594, 1, x''), (100, 102, 103, 2148, 8, x'')")
		mustExec(t, d, "INSERT INTO `player_items` (`player_id`, `pid`, `sid`, `itemtype`, `count`, `attributes`) VALUES (100, 5, 101, 1988, 1, x''), (100, 101, 102, 2148, 19, x'')")

		name, ok := s.PlayerExistsByName("bIA", false, true)
		if !ok || name != "Bia" {
			t.Fatalf("recipient = %q, %t", name, ok)
		}
		rec, ok := s.LoadPlayer(name, false)
		if !ok || rec.GUID != 100 || rec.TownID != 7 || len(rec.Depots) != 1 || len(rec.Inventory) != 1 {
			t.Fatalf("offline load = GUID %d, town %d, %d depots, %d items, ok=%t", rec.GUID, rec.TownID, len(rec.Depots), len(rec.Inventory), ok)
		}
		// ATTR_TEXT (6), uint16 little-endian length, then the text bytes.
		label := []byte{6, 9, 0, 'B', 'i', 'a', '\n', 'P', 'o', 'r', 't', 'o'}
		parcel := item(0, 2596, 1, nil, item(0, 2599, 1, label), item(0, 1988, 1, nil, item(0, 2148, 37, nil)))
		rec.Depots = append([]ItemRecord{item(2, 2589, 1, nil, parcel, item(0, 2594, 1, nil))}, rec.Depots...)
		rec.Saving = true
		if !s.SavePlayer(&rec, true, false) {
			t.Fatal("failed to save the full recipient record")
		}

		reload := func() PlayerRecord {
			t.Helper()
			var opts db.Options
			query, column := "PRAGMA database_list", "file"
			if d.Engine() == db.EngineMySQL {
				opts = mysqlOptions(t)
				query, column = "SELECT DATABASE() AS dbname", "dbname"
			}
			r, err := d.StoreQuery(query)
			if err != nil || r == nil {
				t.Fatalf("locate database for reload: %v", err)
			}
			path := r.String(column)
			r.Close()
			if path == "" {
				t.Fatal("reload database has no path or name")
			}
			if d.Engine() == db.EngineMySQL {
				opts.Name = path
			} else {
				opts = db.Options{Type: "sqlite", File: path}
			}
			h, err := db.Open(opts)
			if err != nil {
				t.Fatal(err)
			}
			defer h.Close()
			got, ok := New(h, testConfig()).LoadPlayer(name, false)
			if !ok {
				t.Fatal("LoadPlayer failed on a new connection")
			}
			return got
		}
		got := reload()
		wantDepots := []ItemRecord{
			item(2, 2589, 1, nil,
				item(103, 2596, 1, nil, item(106, 2599, 1, label), item(107, 1988, 1, nil, item(109, 2148, 37, nil))),
				item(104, 2594, 1, nil)),
			item(7, 2589, 1, nil, item(105, 2594, 1, nil, item(108, 2148, 8, nil))),
		}
		wantInventory := []ItemRecord{item(5, 1988, 1, nil, item(102, 2148, 19, nil))}
		if !reflect.DeepEqual(got.Depots, wantDepots) || !reflect.DeepEqual(got.Inventory, wantInventory) {
			t.Fatalf("state after reload: depots=%+v, inventory=%+v", got.Depots, got.Inventory)
		}

		failTrigger(t, d, "fail_mail_depot", "INSERT", "player_depotitems", "NEW.itemtype = 2598")
		rec.LastLogin++
		rec.Inventory = nil
		rec.Depots[0].Items = append([]ItemRecord{item(0, 2598, 1, label)}, rec.Depots[0].Items...)
		if s.SavePlayer(&rec, true, false) {
			t.Fatal("save returned true after a mail INSERT was rejected")
		}
		if after := reload(); !reflect.DeepEqual(after, got) {
			t.Fatal("rollback changed the record, depots, or inventory after reload")
		}

		mustExec(t, d, "UPDATE `players` SET `save` = 0 WHERE `id` = 100")
		if !s.SavePlayer(&rec, true, false) {
			t.Fatal("save=0 attempted to insert the letter")
		}
		after := reload()
		if after.LastLogin != rec.LastLogin || !reflect.DeepEqual(after.Depots, got.Depots) || !reflect.DeepEqual(after.Inventory, got.Inventory) {
			t.Fatal("save=0 did not preserve the item tree or update the last login")
		}
	})
}

func TestPlayerExistsByNameForOfflineMail(t *testing.T) {
	forBackends(t, func(t *testing.T, env envFunc) {
		_, d := env(t)
		useBinaryPlayerNameCollation(t, d)
		houseWorld(t, d)
		spy := dbtest.NewSpy(d)
		s := New(spy, testConfig())
		spy.Reset() // layout detection is not part of the asserted SQL
		coldOK := d.Engine() == db.EngineSQLite
		name, ok := s.PlayerExistsByName("dONO", false, true)
		if ok != coldOK || (ok && name != "Dono") || (!ok && name != "") {
			t.Fatalf("cold cache lookup: %q, %t", name, ok)
		}
		wantSQL := "SELECT `id`, `name` FROM `players` WHERE `name` " + d.StringComparer() + "? AND `deleted` = 0 AND `world_id` = 0 LIMIT 1"
		if calls := spy.Statements(); len(calls) != 1 || calls[0].Kind != "store" || calls[0].SQL != wantSQL ||
			len(calls[0].Args) != 1 || calls[0].Args[0] != "dONO" {
			t.Fatalf("fallback SQL: %v", calls)
		}
		for _, name := range []string{"Excluido", "Mundo1", "Nenhum"} {
			if got, ok := s.PlayerExistsByName(name, false, true); ok || got != "" {
				t.Errorf("filtered fallback for %q = %q, %t", name, got, ok)
			}
		}
		if _, ok := s.LoadPlayer("Visitante", false); !ok {
			t.Fatal("failed to load using the name as stored in the database")
		}
		spy.Reset()
		name, ok = s.PlayerExistsByName("vISITANTE", false, true)
		if !ok || name != "Visitante" || len(spy.Statements()) != 0 {
			t.Fatalf("LoadPlayer cache: name=%q ok=%t queries=%v", name, ok, spy.Statements())
		}
		if p, ok := s.LoadPlayer(name, false); !ok || p.GUID != 101 {
			t.Fatalf("offline mail load: GUID=%d ok=%t", p.GUID, ok)
		}
		s = New(spy, testConfig())
		if name, ok := s.PlayerExistsByName("Dono", false, true); !ok || name != "Dono" {
			t.Fatalf("exact fallback: %q, %t", name, ok)
		}
		spy.Reset()
		if name, ok := s.PlayerExistsByName("dONO", false, true); !ok || name != "Dono" || len(spy.Statements()) != 0 {
			t.Fatalf("fallback cache: %q, %t, queries=%v", name, ok, spy.Statements())
		}

		if g, n, ok := s.GetGUIDByName("dONO", false); !ok || g != 100 || n != "Dono" || len(spy.Statements()) != 1 {
			t.Fatalf("fresh GUID lookup: %d %q %t, queries=%v", g, n, ok, spy.Statements())
		}
	})
}

func TestHouseListFeedsPostalCache(t *testing.T) {
	forBackends(t, func(t *testing.T, env envFunc) {
		_, d := env(t)
		useBinaryPlayerNameCollation(t, d)
		houseWorld(t, d)
		mustExec(t, d, "UPDATE `players` SET `name` = 'visitante' WHERE `id` = 101")
		spy := dbtest.NewSpy(d)
		fresh := func() *store {
			s := New(spy, testConfig())
			spy.Reset() // layout detection is not part of the asserted SQL
			return s
		}
		sqlite := d.Engine() == db.EngineSQLite

		cases := []struct {
			stored, house, mail string
			guid                uint32
			multiworld          bool
		}{
			{stored: "Dono", house: "Dono", mail: "dONO", guid: 100},
			{stored: "visitante", house: "visitante", mail: "VISITANTE", guid: 101},
			{stored: "Mundo1", house: "Mundo1", mail: "mUNDO1", guid: 103, multiworld: true},
		}
		if sqlite {
			cases = append(cases, struct {
				stored, house, mail string
				guid                uint32
				multiworld          bool
			}{"visitante", "VISITANTE", "vIsItAnTe", 101, false})
		}
		for _, c := range cases {

			s := fresh()
			if got, ok := s.PlayerExistsByName(c.mail, false, true); len(spy.Statements()) != 1 || (!sqlite && (ok || got != "")) {
				t.Errorf("%s without a house lookup: %q, %t, queries=%v", c.mail, got, ok, spy.Statements())
			}

			s = fresh()
			guid, real, ok := s.GetGUIDByName(c.house, c.multiworld)
			if !ok || guid != c.guid || real != c.stored {
				t.Fatalf("house lookup for %q: %d, %q, %t", c.house, guid, real, ok)
			}
			spy.Reset()
			name, ok := s.PlayerExistsByName(c.mail, false, true)
			if c.multiworld {
				if ok || name != "" || len(spy.Statements()) != 1 {
					t.Errorf("%s after looking up a house in another world: %q, %t, queries=%v", c.mail, name, ok, spy.Statements())
				}
				continue
			}
			if !ok || name != c.stored || len(spy.Statements()) != 0 {
				t.Errorf("%s after the house: %q, %t, queries=%v, want %q without queries", c.mail, name, ok, spy.Statements(), c.stored)
			}
			if p, ok := s.LoadPlayer(name, false); !ok || p.GUID != c.guid {
				t.Errorf("mail load for %q: GUID=%d, %t", name, p.GUID, ok)
			}
		}

		s := fresh()
		for _, name := range []string{"Excluido", "Nenhum"} {
			if _, _, ok := s.GetGUIDByName(name, false); ok {
				t.Errorf("GetGUIDByName(%q) should fail", name)
			}
			spy.Reset()
			if got, ok := s.PlayerExistsByName(name, false, true); ok || got != "" || len(spy.Statements()) != 1 {
				t.Errorf("first mail lookup after a house miss for %q: %q, %t, queries=%v", name, got, ok, spy.Statements())
			}
			spy.Reset()
			if got, ok := s.PlayerExistsByName(name, false, true); ok || got != "" || len(spy.Statements()) != 0 {
				t.Errorf("mail lookup did not reuse the cached mail miss for %q: %q, %t, queries=%v", name, got, ok, spy.Statements())
			}
		}
	})
}

func TestBans(t *testing.T) {
	s, d := env(t)
	now := testNow.Unix()
	ins := func(typ, value, param, active int, expires int64, comment string) {
		t.Helper()
		if _, err := d.Exec("INSERT INTO `bans` (`type`, `value`, `param`, `active`, `expires`, `added`, `admin_id`, `comment`, `reason`, `action`, `statement`) VALUES (?, ?, ?, ?, ?, 5, 9, ?, 3, 2, 'st')",
			typ, value, param, active, expires, comment); err != nil {
			t.Fatal(err)
		}
	}
	ip := func(a, b, c, e uint32) uint32 { return a | b<<8 | c<<16 | e<<24 } // The C++ packs IPv4 bytes in little-endian order.
	ins(1, int(ip(10, 0, 0, 1)), int(MaskAll), 1, 0, "ip permanente")
	ins(1, int(ip(10, 0, 0, 2)), int(MaskAll), 1, now-10, "ip vencido")
	ins(1, int(ip(192, 168, 0, 0)), int(ip(255, 255, 255, 0)), 1, now+3600, "faixa")
	ins(2, 77, int(PlayerBanLock), 1, 0, "jogador")
	ins(3, 20, 0, 1, now+3600, "conta ativa")
	ins(3, 21, 0, 1, now-60, "conta vencida")
	ins(3, 22, 0, 0, 0, "conta inativa")

	if !s.IsIPBanished(ip(10, 0, 0, 1), MaskAll) {
		t.Error("expected the IP to be banned")
	}
	if s.IsIPBanished(0, MaskAll) {
		t.Error("IP 0 should never be banned")
	}
	if s.IsIPBanished(ip(10, 0, 0, 3), MaskAll) {
		t.Error("IP outside the ban range should not be banned")
	}
	if !s.IsIPBanished(ip(192, 168, 0, 77), MaskAll) {
		t.Error("IP within the range should be banned (param is the ban mask)")
	}

	if s.IsIPBanished(ip(10, 0, 0, 2), MaskAll) {
		t.Error("expired IP ban still applies")
	}
	if n := dbtest.Count(t, d, "SELECT COUNT(*) AS `n` FROM `bans` WHERE `comment` = 'ip vencido' AND `active` = 0"); n != 1 {
		t.Errorf("expired ban was not deactivated")
	}

	if !s.IsPlayerBanished(77, PlayerBanLock) || s.IsPlayerBanished(77, PlayerBanReport) || s.IsPlayerBanished(78, PlayerBanLock) {
		t.Error("IsPlayerBanished")
	}
	if !s.IsAccountBanished(20, 0) || s.IsAccountBanished(22, 0) || s.IsAccountBanished(23, 0) {
		t.Error("IsAccountBanished")
	}
	if s.IsAccountBanished(21, 0) {
		t.Error("expired account ban still applies")
	}
	if n := dbtest.Count(t, d, "SELECT COUNT(*) AS `n` FROM `bans` WHERE `value` = 21 AND `active` = 0"); n != 1 {
		t.Error("expired account ban was not deactivated")
	}

	b, ok := s.GetBanData(BanRecord{Value: 20, Type: BanAccount})
	if !ok || b.Comment != "conta ativa" || b.Type != BanAccount || b.Expires != int32(now+3600) || b.Added != 5 || b.AdminID != 9 ||
		b.Reason != 3 || b.Action != enums.ACTION_BANISHMENT || b.Statement != "st" || b.ID == 0 {
		t.Errorf("GetBanData = %+v, %v", b, ok)
	}
	if _, ok := s.GetBanData(BanRecord{Value: 21, Type: BanAccount}); ok {
		t.Error("inactive ban should be hidden")
	}
	if _, ok := s.GetBanData(BanRecord{Value: 20, Type: BanPlayer}); ok {
		t.Error("wrong ban type")
	}
	if _, ok := s.GetBanData(BanRecord{Value: 20, Param: 5}); ok {
		t.Error("wrong ban parameter")
	}
	if b, ok := s.GetBanData(BanRecord{Value: 20}); !ok || b.Type != BanAccount {
		t.Error("a house without a type should match any type")
	}
}

func TestMotdAndRecord(t *testing.T) {
	schema, err := os.ReadFile("../../schemas/sqlite.sql")
	if err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(t.TempDir(), "motd.sqlite")
	seedDB, err := sql.Open("sqlite", file)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { seedDB.Close() })
	if _, err := seedDB.ExecContext(t.Context(), string(schema)); err != nil {
		t.Fatal(err)
	}
	d, err := db.Open(db.Options{Type: "sqlite", File: file})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { d.Close() })
	s := New(d, testConfig())
	if id, text, ok := s.LoadMotd(); !ok || id != 1 || text != "Welcome to OTZ!" {
		t.Errorf("LoadMotd = %d %q %v", id, text, ok)
	}
	evil := "linha 1\n'; DROP TABLE server_motd; --"
	if !s.SaveMotd(2, evil) {
		t.Fatal("SaveMotd")
	}
	if id, text, ok := s.LoadMotd(); !ok || id != 2 || text != evil {
		t.Errorf("LoadMotd = %d %q %v", id, text, ok)
	}
	if s.SaveMotd(2, "duplicado") {
		t.Log("SaveMotd accepted the same text again")
	}
	if rec, ok := s.LoadRecord(); !ok || rec != 0 {
		t.Errorf("LoadRecord = %d %v", rec, ok)
	}
	if _, err := d.Exec("INSERT INTO `server_record` (`record`, `world_id`, `timestamp`) VALUES (12, 0, 100), (30, 0, 200), (99, 5, 300)"); err != nil {
		t.Fatal(err)
	}
	if rec, ok := s.LoadRecord(); !ok || rec != 30 {
		t.Errorf("LoadRecord = %d %v (want the most recent record for the world)", rec, ok)
	}
	s2 := New(d, Config{WorldID: 5})
	if rec, ok := s2.LoadRecord(); !ok || rec != 99 {
		t.Errorf("record from the other world = %d", rec)
	}
	if _, _, ok := s2.LoadMotd(); ok {
		t.Error("the other world should have no MOTD")
	}
}
