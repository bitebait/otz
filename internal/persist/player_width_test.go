// SPDX-License-Identifier: GPL-3.0-or-later

package persist

import (
	"reflect"
	"sort"
	"strings"
	"testing"

	"github.com/bitebait/otz/internal/db"
	"github.com/bitebait/otz/internal/db/dbtest"
)

func addHeroPlayer(t *testing.T, d db.DB) {
	t.Helper()
	dbtest.AddAccount(t, d, dbtest.Account{ID: 10, Name: "Conta10", Password: "pw"})
	dbtest.AddPlayer(t, d, dbtest.Player{ID: 100, Name: "Heroi", AccountID: 10})
}

// Exercise text lengths beyond the original sprintf buffers without truncation.
func TestSavePlayerLongTextsHaveNoBufferLimit(t *testing.T) {
	quotes, slashes := strings.Repeat("'", 255), strings.Repeat(`\`, 255)
	forBackends(t, func(t *testing.T, env envFunc) {
		s, d := env(t)
		dbtest.AddAccount(t, d, dbtest.Account{ID: 10, Name: "Conta10", Password: "pw"})
		dbtest.AddPlayer(t, d, dbtest.Player{ID: 100, Name: "Heroi", AccountID: 10})
		rec := fullRecord()
		rec.Spells = []string{quotes, slashes, "Light"}
		rec.Storage = []StorageEntry{{"7", quotes}, {"8", slashes}, {"9", "curto"}}
		if !s.SavePlayer(&rec, false, false) {
			t.Fatal("SavePlayer failed")
		}
		got, ok := s.LoadPlayer("Heroi", false)
		if !ok {
			t.Fatal("LoadPlayer failed")
		}
		sort.Strings(got.Spells)
		want := []string{quotes, slashes, "Light"}
		sort.Strings(want)
		if !reflect.DeepEqual(got.Spells, want) {
			t.Errorf("spells: %d entries, lengths %v", len(got.Spells), lens(got.Spells))
		}
		wantStorage := []StorageEntry{{"7", quotes}, {"8", slashes}, {"9", "curto"}}
		var gotStorage []StorageEntry
		for _, e := range got.Storage {
			if key, ok := e.Key.Uint32(); ok && key >= 7 && key <= 9 {
				gotStorage = append(gotStorage, e)
			}
		}
		if !reflect.DeepEqual(gotStorage, wantStorage) {
			t.Errorf("storage: %d entries", len(gotStorage))
		}
	})
}

func lens(v []string) []int {
	out := make([]int, len(v))
	for i, s := range v {
		out[i] = len(s)
	}
	return out
}

// Exercise unsigned IDs above MaxInt32 in saved relation rows.
func TestSavePlayerHighGUIDKeepsRowsSQLite(t *testing.T) {
	const hi = 3000000000
	for _, perPlayer := range []bool{false, true} {
		name := "account_viplist"
		if perPlayer {
			name = "player_viplist"
		}
		t.Run(name, func(t *testing.T) {
			s, d := env(t, func(c *Config) { c.VIPListPerPlayer = perPlayer })
			dbtest.AddAccount(t, d, dbtest.Account{ID: 10, Name: "Conta10", Password: "pw"})
			dbtest.AddPlayer(t, d, dbtest.Player{ID: hi, Name: "Alto", AccountID: 10})
			dbtest.AddPlayer(t, d, dbtest.Player{ID: hi + 1, Name: "Amigo", AccountID: 10})
			mustExec(t, d, "INSERT INTO `guilds` (`name`, `world_id`, `ownerid`, `creationdata`, `checkdata`, `motd`) VALUES ('Clan', 0, ?, 1, 1, '')", int64(hi+1))
			rec := fullRecord()
			rec.GUID = hi
			rec.Spells = []string{"Light"}
			rec.GuildInvites = []uint32{1}
			rec.VIP = []uint32{hi + 1}
			if !s.SavePlayer(&rec, false, false) {
				t.Fatal("SavePlayer failed for GUID ≥ 2³¹")
			}
			count := func(table, col string) string {
				return strings.Join(rows(t, d, "SELECT COUNT(*) AS n FROM `"+table+"` WHERE `"+col+"` = 3000000000", "n"), "")
			}
			if got := count("player_spells", "player_id"); got != "n=1" {
				t.Errorf("player_spells: %s", got)
			}
			if got := count("guild_invites", "player_id"); got != "n=1" {
				t.Errorf("guild_invites: %s", got)
			}
			if perPlayer {
				if got := count("player_viplist", "player_id"); got != "n=1" {
					t.Errorf("player_viplist: %s", got)
				}
			} else if got := strings.Join(rows(t, d, "SELECT COUNT(*) AS n FROM `account_viplist` WHERE `account_id` = 10 AND `player_id` = 3000000001", "n"), ""); got != "n=1" {
				t.Errorf("account_viplist: %s", got)
			}
			if got := count("player_storage", "player_id"); got == "n=0" {
				t.Errorf("player_storage is empty: %s", got)
			}
			back, ok := s.LoadPlayer("Alto", false)
			if !ok || back.GUID != hi || !reflect.DeepEqual(back.Spells, []string{"Light"}) || !reflect.DeepEqual(back.GuildInvites, []uint32{1}) || !reflect.DeepEqual(back.VIP, []uint32{hi + 1}) {
				t.Errorf("reload: ok=%t guid=%d spells=%v invites=%v vip=%v", ok, back.GUID, back.Spells, back.GuildInvites, back.VIP)
			}
		})
	}
}
