// SPDX-License-Identifier: GPL-3.0-or-later

package script

import (
	"fmt"
	"slices"
	"testing"
	"time"

	"github.com/bitebait/otz/internal/config"
	"github.com/bitebait/otz/internal/db/dbtest"
	"github.com/bitebait/otz/internal/persist"
)

func TestAccountPlayerAndIpBanLookup(t *testing.T) {
	w := newTestWorld(t)
	d := dbtest.NewPureSchema(t)
	dbtest.AddAccount(t, d, dbtest.Account{ID: 10, Name: "stored-account"})
	dbtest.AddAccount(t, d, dbtest.Account{ID: 11, Name: "offline-account"})
	dbtest.AddPlayer(t, d, dbtest.Player{ID: 601, Name: "Tester", AccountID: 10})
	dbtest.AddPlayer(t, d, dbtest.Player{ID: 602, Name: "Offline", AccountID: 11})
	dbtest.AddPlayer(t, d, dbtest.Player{ID: 603, Name: "Deleted", AccountID: 11, Deleted: 1})

	now := time.Unix(1700000000, 0)
	w.d.Now = func() time.Time { return now }
	store := persist.New(d, persist.Config{Clock: w.d.Now})
	w.d.Accounts, w.d.Moderation = store, store
	w.p.guid, w.p.accountID, w.p.accountName = 601, 10, "session-account\x00hidden"
	other := w.host.add(newFakePlayer(0x10000003, "Other", testPos))
	other.guid, other.accountID = 604, 10
	removed := w.host.add(newFakePlayer(0x10000002, "Removed", testPos))
	removed.guid, removed.accountID, removed.removed = 603, 10, true

	t.Run("accounts and paths", func(t *testing.T) {
		w.mustCast(t, fmt.Sprintf(`
			assert(getPlayerByGUID(0x100000000 + 601) == cid)
			assert(getPlayerByGUID(604) == 0x10000003)
			assert(getPlayerByGUID(0) == nil and getPlayerByGUID(602) == nil and getPlayerByGUID(603) == nil)
			local players = getPlayersByAccountId(0x100000000 + 10)
			assert(#players == 2 and players[0] == nil and players[1] == cid and players[2] == 0x10000003)
			local offline = getPlayersByAccountId(11)
			assert(type(offline) == "table" and next(offline) == nil)
			assert(getAccountByName("tEsTeR") == "session-account")
			assert(getAccountByName("offline") == "offline-account")
			assert(getAccountByName("Deleted") == "" and getAccountByName("missing") == "")
			assert(getAccountByAccountId(0x100000000 + 10) == "stored-account")
			assert(getAccountByAccountId(11) == "offline-account")
			assert(getAccountByAccountId(1) == "1" and getAccountByAccountId(0) == "" and getAccountByAccountId(12) == "")
			assert(getLogsDir() == "data/logs/")
			assert(getConfigFile() == %q)
		`, w.d.cfg().String(config.ConfigFile)))
	})

	t.Run("bans, notations, and statements", func(t *testing.T) {
		w.mustCast(t, `
			assert(doAddIpBanishment(0x0100007F) == true)
			assert(doAddIpBanishment(0x0100007F) == false)
			assert(doAddIpBanishment(0x10200007F, 0x100FFFFFF, 4294967298, 3, "ip\000oculto", 9, "prova-ip") == true)
			assert(doAddPlayerBanishment("601") == true)
			assert(doAddPlayerBanishment("601") == false)
			assert(doAddPlayerBanishment("Offline", 1, -2, 4, 4, "player", 8, "prova-player") == true)
			assert(doAddPlayerBanishment("missing") == false)
			assert(doAddAccountBanishment(10) == true)
			assert(doAddAccountBanishment(10, 601) == false)
			assert(doAddAccountBanishment(0x10000000B, 602, 0, 5, 5, "account", 7, "prova-account") == true)
			assert(doAddNotation(10) == true)
			assert(doAddNotation(11, 602, 6, "notation", 6, "prova-notation") == true)
			assert(doAddStatement("601") == true)
			assert(doAddStatement("Offline", 65538, 7, "statement", 5, "prova-statement") == true)
			assert(doAddStatement("missing") == false)
		`)
		type row struct {
			kind, value, param, expires, reason, action, adminID int64
			comment, statement                                   string
		}
		want := []row{
			{1, 16777343, 4294967295, 1700000000 + 86400, 21, 0, 0, "", ""},
			{1, 33554559, 16777215, 4294967298, 3, 0, 9, "ip", "prova-ip"},
			{2, 601, 2, -1, 21, 8, 0, "", ""},
			{2, 602, 1, -2, 4, 4, 8, "player", "prova-player"},
			{3, 10, 0, 1700000000 + 604800, 21, 2, 0, "", ""},
			{3, 11, 602, 0, 5, 5, 7, "account", "prova-account"},
			{4, 10, 0, -1, 21, 0, 0, "", ""},
			{4, 11, 602, -1, 6, 0, 6, "notation", "prova-notation"},
			{5, 601, 4294967295, -1, 21, 0, 0, "", ""},
			{5, 602, 2, -1, 7, 0, 5, "statement", "prova-statement"},
		}
		result, err := d.StoreQuery("SELECT * FROM bans ORDER BY id")
		if err != nil || result == nil {
			t.Fatalf("reading bans: %v", err)
		}
		defer result.Close()
		var got []row
		for {
			got = append(got, row{
				result.Int("type"), result.Int("value"), result.Int("param"), result.Int("expires"),
				result.Int("reason"), result.Int("action"), result.Int("admin_id"),
				result.String("comment"), result.String("statement"),
			})
			if result.Int("added") != now.Unix() || result.Int("active") != 1 {
				t.Errorf("row %d: added=%d, active=%d", result.Int("id"), result.Int("added"), result.Int("active"))
			}
			if !result.Next() {
				break
			}
		}
		if !slices.Equal(got, want) {
			t.Errorf("bans = %+v\n want %+v", got, want)
		}
	})

	t.Run("store unavailable", func(t *testing.T) {
		w.d.Accounts, w.d.Moderation = nil, nil
		w.mustCast(t, `
			assert(getAccountByName("Tester") == "session-account")
			assert(getAccountByName("Offline") == "" and getAccountByAccountId(11) == "")
			assert(doAddIpBanishment(1) == false and doAddAccountBanishment(10) == false)
			assert(doAddPlayerBanishment(601) == false and doAddNotation(10) == false and doAddStatement(601) == false)
		`)
	})
}
