// SPDX-License-Identifier: GPL-3.0-or-later

package persist

import (
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/bitebait/otz/internal/db"
	"github.com/bitebait/otz/internal/db/dbtest"
	"github.com/bitebait/otz/internal/enums"
)

func TestUpdatePremiumDays(t *testing.T) {
	forBackends(t, func(t *testing.T, env envFunc) {
		_, d := env(t)
		const now = 1700000000
		spy := dbtest.NewSpy(d)
		s := New(spy, Config{Clock: func() time.Time { return time.Unix(now, 0) }})
		spy.Reset() // layout detection is not part of the asserted SQL
		mustExec(t, d, "UPDATE `accounts` SET `lastday` = ?", now)
		args := readArgs([]any{int64(now - 86400)})
		selectPremium := "tx.store SELECT `id`, `name`, `premdays`, `lastday` FROM `accounts` WHERE `lastday` <= ? AND (`lastday` <> 0 OR `premdays` NOT IN (0, 65535))" + args
		selectAny := "tx.store SELECT `id` FROM `accounts` WHERE `lastday` <= ? LIMIT 1" + args
		if s.UpdatePremiumDays() {
			t.Fatal("SELECT with no eligible players should return false")
		}
		if got := spyStrings(spy.Statements()); !slices.Equal(got, []string{"begin", selectPremium, selectAny, "tx.rollback"}) {
			t.Fatalf("unexpected SQL without eligible players: %q", got)
		}
		for _, a := range []dbtest.Account{
			{ID: 10, PremDays: 5, LastDay: now - 86400, Warnings: 3},
			{ID: 11, PremDays: 5, LastDay: now - 86399},
			{ID: 12, PremDays: 1, LastDay: now - 2*86400 - 7},
			{ID: 13, PremDays: 65535, LastDay: now - 2*86400},
			{ID: 14, PremDays: 5, LastDay: now - 86400},
			{ID: 15, PremDays: 5, LastDay: now - 2*86400 - 7},
			{ID: 16, PremDays: 5, LastDay: 0},
		} {
			a.Name, a.Password = fmt.Sprint(a.ID), "pw"
			dbtest.AddAccount(t, d, a)
		}
		failTrigger(t, d, "premium_fail", "UPDATE", "accounts", "NEW.id = 14")
		const query = "SELECT id, premdays, lastday, warnings FROM accounts WHERE id >= 10 ORDER BY id"
		original := rows(t, d, query, "id", "premdays", "lastday", "warnings")
		spy.Reset()
		if s.UpdatePremiumDays() {
			t.Error("UpdatePremiumDays returned success after an UPDATE failed")
		}
		failed := spyStrings(spy.Statements())
		if len(failed) < 4 || failed[len(failed)-1] != "tx.rollback" || slices.Contains(failed, "tx.commit") {
			t.Errorf("SQL from the failed batch: %q", failed)
		}
		wantRows(t, "premium time after rollback", rows(t, d, query, "id", "premdays", "lastday", "warnings"), original...)

		mustExec(t, d, "DROP TRIGGER premium_fail")
		spy.Reset()
		if !s.UpdatePremiumDays() {
			t.Fatal("UpdatePremiumDays failed on retry")
		}
		calls := spyStrings(spy.Statements())
		if len(calls) != 10 || !slices.Equal(calls[:2], []string{"begin", selectPremium}) ||
			!slices.Equal(calls[len(calls)-2:], []string{"tx.commit", "tx.rollback"}) {
			t.Fatalf("SQL for the premium update: %q", calls)
		}
		for _, stmt := range spy.Statements()[2 : len(calls)-2] {
			if !stmt.InTx || stmt.Kind != "exec" {
				t.Fatalf("expected UPDATE inside the transaction: %s", stmt)
			}
		}
		wantRows(t, "premium time after initialization",
			rows(t, d, query, "id", "premdays", "lastday", "warnings"),
			"id=10|premdays=4|lastday=1700000000|warnings=3", "id=11|premdays=5|lastday=1699913601|warnings=0",
			"id=12|premdays=0|lastday=0|warnings=0", "id=13|premdays=65535|lastday=0|warnings=0",
			"id=14|premdays=4|lastday=1700000000|warnings=0", "id=15|premdays=3|lastday=1699999993|warnings=0",
			"id=16|premdays=5|lastday=1700000000|warnings=0")
	})
}

func TestGetGUIDByName(t *testing.T) {
	forBackends(t, func(t *testing.T, env envFunc) {
		s, d := env(t)
		houseWorld(t, d)
		if g, n, ok := s.GetGUIDByName("Dono", false); !ok || g != 100 || n != "Dono" {
			t.Errorf("owner = %d %q %v", g, n, ok)
		}

		if g, n, ok := s.GetGUIDByName("vIsItAnTe", false); !ok || g != 101 || n != "Visitante" {
			t.Errorf("case: %d %q %v", g, n, ok)
		}
		if _, _, ok := s.GetGUIDByName("Excluido", false); ok {
			t.Error("deleted player (deleted=1) should not count")
		}
		if _, _, ok := s.GetGUIDByName("Excluido", true); ok {
			t.Error("players with deleted=0 should count with multiworld enabled")
		}
		if _, _, ok := s.GetGUIDByName("Mundo1", false); ok {
			t.Error("unexpected lookup result for a player from another world with multiworld disabled")
		}
		if g, n, ok := s.GetGUIDByName("MUNDO1", true); !ok || g != 103 || n != "Mundo1" {
			t.Errorf("multiworld: %d %q %v", g, n, ok)
		}
		for _, evil := range []string{"", "Nenhum", "x' OR '1'='1", "'; DROP TABLE players; --", `\`} {
			if g, _, ok := s.GetGUIDByName(evil, false); ok {
				t.Errorf("GetGUIDByName(%q) = %d", evil, g)
			}
		}

		g, _, ok := s.GetGUIDByName("Visit_nte", false)
		if ok || g != 0 {
			t.Errorf("GetGUIDByName treated _ as a wildcard: %d %v", g, ok)
		}
		if n := dbtest.Count(t, d, "SELECT COUNT(*) AS `n` FROM `players`"); n != 5 {
			t.Errorf("players = %d after lookups (possible SQL injection)", n)
		}
	})
}

func TestAccountLookups(t *testing.T) {
	forBackends(t, func(t *testing.T, env envFunc) {
		s, d := env(t)
		houseWorld(t, d)
		mustExec(t, d, "UPDATE `players` SET `lastip` = 3232235521 WHERE `id` = 100")
		mustExec(t, d, "UPDATE `players` SET `lastip` = 7 WHERE `id` IN (102, 103)")
		if s.GetLastIPByName("Dono") != 0xC0A80001 || s.GetLastIPByName("Excluido") != 0 || s.GetLastIPByName("Mundo1") != 7 || s.GetLastIPByName("Nenhum") != 0 {
			t.Error("GetLastIPByName")
		}

		if got := s.GetLastIPByName("dONO"); got != 0xC0A80001 {
			t.Errorf("GetLastIPByName with different letter case = %d", got)
		}
		if s.GetAccountIDByName("Visitante") != 10 || s.GetAccountIDByName("Mundo1") != 10 || s.GetAccountIDByName("Excluido") != 0 || s.GetAccountIDByName("") != 0 {
			t.Error("GetAccountIDByName")
		}
		a := s.LoadAccount(10, true)
		a.PremiumDays, a.Warnings, a.LastDay = 77, 3, 1700000000
		if !s.SaveAccount(a) {
			t.Fatal("SaveAccount")
		}
		if b := s.LoadAccount(10, true); b.PremiumDays != 77 || b.Warnings != 3 || b.LastDay != 1700000000 {
			t.Errorf("saved account: %+v", b)
		}
		if !s.SaveAccount(Account{Number: 999}) {
			t.Error("SaveAccount succeeded for a missing account")
		}
	})
}

func TestPlayerAccountLookupsByNameAndGUID(t *testing.T) {
	forBackends(t, func(t *testing.T, env envFunc) {
		s, d := env(t)
		useBinaryPlayerNameCollation(t, d)
		dbtest.AddAccount(t, d, dbtest.Account{ID: 10, Name: "First", Password: "pw"})
		dbtest.AddAccount(t, d, dbtest.Account{ID: 11, Name: "Second", Password: "pw"})
		const ipBase = 0xc0000200
		const utf8Eloi = "\u00c9loi"
		for _, player := range []dbtest.Player{
			{ID: 100, Name: utf8Eloi, AccountID: 10, WorldID: 7},
			{ID: 101, Name: "Eloi", AccountID: 11},
			{ID: 102, Name: "\xc1lvaro", AccountID: 10},
			{ID: 103, Name: "Mara", AccountID: 10},
			{ID: 104, Name: "mara", AccountID: 11, WorldID: 7},
			{ID: 105, Name: "Deleted", AccountID: 10, Deleted: 1},
		} {
			dbtest.AddPlayer(t, d, player)
			mustExec(t, d, "UPDATE players SET lastip = ? WHERE id = ?", ipBase+player.ID-100, player.ID)
		}
		for _, tc := range []struct {
			label, name string
			account, ip uint32
		}{
			{label: "UTF-8 name in another world", name: utf8Eloi, account: 10, ip: ipBase},
			{label: "Latin-1 input for UTF-8 record", name: "\xc9loi", account: 10, ip: ipBase},
			{label: "unaccented name is distinct", name: "Eloi", account: 11, ip: ipBase + 1},
			{label: "UTF-8 input for Latin-1 record", name: "\u00c1lvaro", account: 10, ip: ipBase + 2},
			{label: "ASCII input cannot match an accented name", name: "Alvaro"},
			{label: "literal wins over case across worlds", name: "mara", account: 11, ip: ipBase + 4},
			{label: "ambiguous case across worlds", name: "MARA"},
			{label: "deleted", name: "Deleted"},
			{label: "unknown", name: "Unknown"},
		} {
			t.Run(tc.label, func(t *testing.T) {
				if account, ip := s.GetAccountIDByName(tc.name), s.GetLastIPByName(tc.name); account != tc.account || ip != tc.ip {
					t.Errorf("lookup by name = %d, %#x; want %d, %#x", account, ip, tc.account, tc.ip)
				}
			})
		}

		var lookup PlayerAccountLookup = s
		for _, tc := range []struct {
			label             string
			guid, account, ip uint32
		}{
			{label: "another world", guid: 100, account: 10, ip: ipBase},
			{label: "first case variant", guid: 103, account: 10, ip: ipBase + 3},
			{label: "second case variant", guid: 104, account: 11, ip: ipBase + 4},
			{label: "deleted", guid: 105},
			{label: "unknown", guid: 999},
		} {
			t.Run("GUID "+tc.label, func(t *testing.T) {
				if account, ip := lookup.GetAccountIDByGUID(tc.guid), lookup.GetLastIPByGUID(tc.guid); account != tc.account || ip != tc.ip {
					t.Errorf("lookup by GUID = %d, %#x; want %d, %#x", account, ip, tc.account, tc.ip)
				}
			})
		}
	})
}

func TestPlayerLookupParameters(t *testing.T) {
	forBackends(t, func(t *testing.T, env envFunc) {
		s, d := env(t)
		const name = "D'Ouro; --"
		dbtest.AddAccount(t, d, dbtest.Account{ID: 10, Name: name, Password: "pw"})
		dbtest.AddPlayer(t, d, dbtest.Player{ID: 100, Name: name, AccountID: 10})

		if id, ok := s.GetAccountID(name); !ok || id != 10 {
			t.Fatalf("account with name %q = %d, %t", name, id, ok)
		}
		if player, ok := s.LoadPlayer(name, true); !ok || player.GUID != 100 {
			t.Fatalf("player with name %q = %d, %t", name, player.GUID, ok)
		}
		if _, ok := s.GetAccountID("Ausente'; --"); ok {
			t.Error("lookup returned an account for a missing name")
		}

		const offlineName = "Visitante D'Ouro"
		dbtest.AddPlayer(t, d, dbtest.Player{ID: 101, Name: offlineName, AccountID: 10, WorldID: 7})
		if id := s.GetAccountIDByName(offlineName); id != 10 {
			t.Errorf("account ID for character %q = %d, want 10", offlineName, id)
		} else if account := s.LoadAccount(id, true); account.Name != name || account.Characters != nil {
			t.Errorf("preloaded account for character %q = name %q, characters %v", offlineName, account.Name, account.Characters)
		}
		if id := s.GetAccountIDByName("Ausente'; --"); id != 0 {
			t.Errorf("account ID for a missing character = %d, want 0", id)
		}
		if account := s.LoadAccount(999, true); account.Number != 0 || account.Name != "" {
			t.Errorf("preload for a missing account = ID %d, name %q", account.Number, account.Name)
		}

		if _, ok := s.GetAccountID(name + "\x00resto"); ok != (d.Engine() == db.EngineSQLite) {
			t.Errorf("account lookup with a NUL suffix = %t", ok)
		}
	})
}

type pausedNameQuery struct {
	db.Source
	read, resume chan struct{}
}

func (d pausedNameQuery) StoreQuery(sql string, args ...any) (db.Result, error) {
	r, err := d.Source.StoreQuery(sql, args...)
	if strings.HasPrefix(sql, "SELECT `id`, `name`, `account_id`, `group_id` FROM `players`") {
		close(d.read)
		<-d.resume
	}
	return r, err
}

func TestAccounts(t *testing.T) {
	s, d := env(t)
	dbtest.AddAccount(t, d, dbtest.Account{ID: 10, Name: "Conta10", Password: "pw10", PremDays: 30, LastDay: 12345, Key: "k10", Warnings: 2, GroupID: 3})
	dbtest.AddPlayer(t, d, dbtest.Player{ID: 100, Name: "Zeca", AccountID: 10})
	dbtest.AddPlayer(t, d, dbtest.Player{ID: 101, Name: "Abel", AccountID: 10})
	dbtest.AddPlayer(t, d, dbtest.Player{ID: 102, Name: "Apagado", AccountID: 10, Deleted: 1})
	dbtest.AddPlayer(t, d, dbtest.Player{ID: 103, Name: "OutroMundo", AccountID: 10, WorldID: 7})

	if id, ok := s.GetAccountID("conta10"); !ok || id != 10 {
		t.Errorf("GetAccountID = %d, %v", id, ok)
	}
	if _, ok := s.GetAccountID(""); ok {
		t.Error("empty name should fail")
	}
	if _, ok := s.GetAccountID("missing account"); ok {
		t.Error("lookup succeeded for a missing account")
	}

	for _, evil := range []string{"x' OR '1'='1", "'; DROP TABLE accounts; --", `\`, "a'b"} {
		if id, ok := s.GetAccountID(evil); ok {
			t.Errorf("GetAccountID(%q) = %d", evil, id)
		}
	}
	if n := dbtest.Count(t, d, "SELECT COUNT(*) AS `n` FROM `accounts`"); n != 2 {
		t.Errorf("accounts = %d", n)
	}

	a := s.LoadAccount(10, false)
	if a.Number != 10 || a.Name != "Conta10" || a.Password != "pw10" || a.PremiumDays != 30 || a.LastDay != 12345 || a.RecoveryKey != "k10" || a.Warnings != 2 {
		t.Errorf("account = %+v", a)
	}
	if strings.Join(a.Characters, ",") != "Abel,Zeca" {
		t.Errorf("characters = %v", a.Characters)
	}
	if p := s.LoadAccount(10, true); p.Characters != nil || p.Name != "Conta10" {
		t.Errorf("preLoad = %+v", p)
	}
	if z := s.LoadAccount(999, false); z.Number != 0 || z.Name != "" {
		t.Errorf("lookup result for missing account = %+v", z)
	}

	for _, c := range []struct {
		char string
		ok   bool
	}{{"", true}, {"Account Manager", true}, {"Zeca", true}, {"Abel", true}, {"Fulano", false}, {"zeca", false}, {"Apagado", true}} {
		pw, ok := s.GetPassword(10, c.char)
		if ok != c.ok || (ok && pw != "pw10") {
			t.Errorf("GetPassword(%q) = %q, %v", c.char, pw, ok)
		}
	}
	if _, ok := s.GetPassword(999, ""); ok {
		t.Error("GetPassword succeeded for a missing account")
	}

	if !s.HasFlag(10, enums.PlayerFlag_CannotBeBanned) || s.HasFlag(1, enums.PlayerFlag_CannotBeBanned) || s.HasFlag(999, enums.PlayerFlag_CannotBeBanned) {
		t.Error("HasFlag")
	}
	if !s.HasCustomFlag(10, enums.PlayerCustomFlag_CanLoginMultipleCharacters) || s.HasCustomFlag(1, enums.PlayerCustomFlag_CanLoginMultipleCharacters) {
		t.Error("HasCustomFlag")
	}

	if n, ok := s.GetNameByGUID(100, false); !ok || n != "Zeca" {
		t.Errorf("GetNameByGUID = %q, %v", n, ok)
	}
	if _, ok := s.GetNameByGUID(103, false); ok {
		t.Error("unexpected lookup result for a player from another world with multiworld disabled")
	}
	if n, ok := s.GetNameByGUID(103, true); !ok || n != "OutroMundo" {
		t.Errorf("multiworld = %q, %v", n, ok)
	}
	if _, ok := s.GetNameByGUID(102, true); ok {
		t.Error("deleted player was selected")
	}
	if _, err := d.Exec("UPDATE `players` SET `name` = 'Trocado' WHERE `id` = 100"); err != nil {
		t.Fatal(err)
	}
	if n, _ := s.GetNameByGUID(100, false); n != "Zeca" {
		t.Errorf("cache = %q", n)
	}
}

func TestRemovePremium(t *testing.T) {
	day := int64(86400)
	now := testNow.Unix()
	cases := []struct {
		name               string
		prem, last         uint32
		wantPrem, wantLast uint32
		wantSaved          bool
	}{
		{"first premium check only sets lastday", 30, 0, 30, uint32(now), true},
		{"less than a day leaves the account unchanged", 30, uint32(now - day + 1), 30, uint32(now - day + 1), false},
		{"deduct three days and carry the remainder", 30, uint32(now - 3*day - 3600), 27, uint32(now - 3600), true},
		{"expired premium resets both fields", 2, uint32(now - 5*day), 0, 0, true},
		{"unlimited premium clears lastday", 65535, 777, 65535, 0, true},
		{"non-premium account clears lastday", 0, 777, 0, 0, true},
		{"non-premium account without lastday stays unchanged", 0, 0, 0, 0, false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			s, d := env(t)
			dbtest.AddAccount(t, d, dbtest.Account{ID: 5, Name: "c5", Password: "p", PremDays: int(c.prem), LastDay: int(c.last)})
			s.RemovePremium(s.LoadAccount(5, true))
			a := s.LoadAccount(5, true)
			if a.PremiumDays != c.wantPrem || a.LastDay != c.wantLast {
				t.Errorf("premdays=%d lastday=%d, want %d/%d", a.PremiumDays, a.LastDay, c.wantPrem, c.wantLast)
			}
		})
	}
}
