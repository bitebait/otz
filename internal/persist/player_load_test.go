// SPDX-License-Identifier: GPL-3.0-or-later

package persist

import (
	"math"
	"slices"
	"strings"
	"testing"

	"github.com/bitebait/otz/internal/db"
	"github.com/bitebait/otz/internal/db/dbtest"
	"github.com/bitebait/otz/internal/enums"
	"github.com/bitebait/otz/internal/position"
)

func TestPlayerLoadReadFailure(t *testing.T) {
	forBackends(t, func(t *testing.T, env envFunc) {
		s, d := env(t)
		addHeroPlayer(t, d)
		for _, table := range []string{"player_skills", "player_spells", "player_items", "player_depotitems", "player_storage", "account_viplist"} {
			t.Run(table, func(t *testing.T) {
				mustExec(t, d, "ALTER TABLE "+table+" RENAME TO l6_unavailable")
				defer mustExec(t, d, "ALTER TABLE l6_unavailable RENAME TO "+table)
				if _, ok := s.LoadPlayer("Heroi", false); ok {
					t.Fatal("read error was accepted as a complete load")
				}
			})
		}
		if _, ok := s.LoadPlayer("Heroi", false); !ok {
			t.Fatal("load failed after recovery")
		}
	})
}

func TestPlayerLoadLiteralNameAndSkullTime(t *testing.T) {
	s, d := env(t)
	dbtest.AddAccount(t, d, dbtest.Account{ID: 10, Name: "Conta10", Password: "pw"})
	dbtest.AddPlayer(t, d, dbtest.Player{ID: 100, Name: `Heroxabc\Fim`, AccountID: 10})
	dbtest.AddPlayer(t, d, dbtest.Player{ID: 101, Name: `Hero_%\Fim`, AccountID: 10})
	const skullTime = int64(1<<31 + 7)
	mustExec(t, d, "UPDATE `players` SET `skulltime` = ? WHERE `id` = 101", skullTime)

	for _, preLoad := range []bool{true, false} {
		if _, ok := s.LoadPlayer(`hero_%\%`, preLoad); ok {
			t.Fatalf("preLoad=%t: name containing metacharacters matched another player", preLoad)
		}
		rec, ok := s.LoadPlayer(`hero_%\fim`, preLoad)
		if !ok || rec.GUID != 101 {
			t.Fatalf("preLoad=%t: GUID = %d, ok = %t", preLoad, rec.GUID, ok)
		}
		if name, ok := s.GetNameByGUID(101, false); !ok || name != `Hero_%\Fim` {
			t.Errorf("preLoad=%t: cached name = %q, ok = %t", preLoad, name, ok)
		}
		if !preLoad && rec.SkullTime != skullTime {
			t.Errorf("skulltime = %d, want %d", rec.SkullTime, skullTime)
		}
	}
}

func TestPlayerLoadBatchesVIPAndReusesAccount(t *testing.T) {
	for _, tc := range []struct {
		table     string
		perPlayer bool
	}{
		{"account_viplist", false},
		{"player_viplist", true},
	} {
		t.Run(tc.table, func(t *testing.T) {
			d := dbtest.New(t)
			vipWorld(t, d, 30, 1)
			mustExec(t, d, "UPDATE `players` SET `deleted` = 1 WHERE `id` = 102")
			mustExec(t, d, "UPDATE `players` SET `world_id` = 1 WHERE `id` = 103")
			mustExec(t, d, "UPDATE `account_viplist` SET `world_id` = 1 WHERE `player_id` = 105")
			spy := dbtest.NewSpy(d)
			cfg := testConfig()
			cfg.VIPListPerPlayer = tc.perPlayer
			s := New(spy, cfg)
			spy.Reset()

			rec, ok := s.LoadPlayer("Heroi", false)
			if !ok || rec.Account != "Conta10" || rec.Password != "pw" || rec.PremiumDays != 30 {
				t.Fatal("LoadPlayer failed or lost account fields")
			}
			want := []uint32{101, 103, 104}
			if tc.perPlayer {
				want = append(want, 105)
			}
			if !slices.Equal(rec.VIP, want) {
				t.Errorf("VIP = %v, want %v", rec.VIP, want)
			}
			if name, found := s.GetNameByGUID(101, false); !found || name != "Amigo1" {
				t.Errorf("local VIP name = %q, found = %t", name, found)
			}
			var accounts, vipList, names int
			for _, stmt := range spy.Statements() {
				switch {
				case strings.Contains(stmt.SQL, " FROM `accounts`"):
					accounts++
				case strings.Contains(stmt.SQL, " FROM `"+tc.table+"`"):
					vipList++
				case strings.HasPrefix(stmt.SQL, "SELECT `name` FROM `players` WHERE `id`"):
					names++
				}
			}
			if accounts != 1 || vipList != 1 || names != 0 {
				t.Errorf("queries: account=%d, VIP list=%d, individual names=%d", accounts, vipList, names)
			}

			if name, found := s.GetNameByGUID(103, false); found || name != "" {
				t.Errorf("local lookup of another world's VIP = %q, found = %t", name, found)
			}
			spy.Reset()
			if name, found := s.GetNameByGUID(103, true); !found || name != "Amigo3" {
				t.Errorf("multiworld VIP lookup = %q, found = %t", name, found)
			}
			const query = "SELECT `name` FROM `players` WHERE `id` = 103 AND `deleted` = 0 LIMIT 1"
			if statements := spy.Statements(); len(statements) != 1 || statements[0].SQL != query {
				t.Errorf("multiworld queries = %v, want one query per GUID", statements)
			}
		})
	}
}

func TestPlayerLoadRejectsMissingAccount(t *testing.T) {
	d := dbtest.New(t)
	addHeroPlayer(t, d)
	s := New(missingPlayerAccount{d}, testConfig())
	for _, preLoad := range []bool{true, false} {
		if _, ok := s.LoadPlayer("Heroi", preLoad); ok {
			t.Errorf("preLoad=%t: accepted a player with no account", preLoad)
		}
	}
}

func TestLoadWidths(t *testing.T) {
	forBackends(t, func(t *testing.T, env envFunc) {
		const flag = enums.PlayerFlag_HasInfiniteStamina
		s, d := env(t, func(c *Config) {
			c.Groups = fakeGroups{flags: map[int32]uint64{-1: 1 << flag}}
		})
		addHeroPlayer(t, d)
		mustExec(t, d, "UPDATE accounts SET lastday = 4294967295, warnings = -1, group_id = -1 WHERE id = 10")
		mustExec(t, d, `UPDATE players SET health = -2147483648, mana = 2147483647, posx = 65553, posy = -1,
			posz = 65543, lookhead = 289, looktype = 65672, lastlogin = 4294967297, lastlogout = 4294967298,
			lastip = 4294967295, skulltime = -2147483648, balance = -1 WHERE id = 100`)
		tries := int64(math.MaxUint32)
		if d.Engine() == db.EngineSQLite {
			tries = 1<<32 + 1
		}
		mustExec(t, d, "UPDATE player_skills SET value = 4294967295, count = ? WHERE player_id = 100 AND skillid = ?", tries, int64(enums.SKILL_SWORD))

		account := s.LoadAccount(10, true)
		if account.LastDay != math.MaxUint32 || account.Warnings != -1 || !s.HasFlag(10, flag) || s.HasFlag(10, enums.PlayerFlag_CannotUseCombat) {
			t.Errorf("account field widths: lastday=%d warnings=%d flag=%t", account.LastDay, account.Warnings, s.HasFlag(10, flag))
		}
		got, ok := s.LoadPlayer("Heroi", false)
		if !ok {
			t.Fatal("load")
		}
		if got.Health != math.MinInt32 || got.Mana != math.MaxInt32 || got.Balance != math.MaxUint64 {
			t.Errorf("unexpected signed values: health=%d mana=%d balance=%d", got.Health, got.Mana, got.Balance)
		}
		if got.LoginPos != (position.Position{X: 17, Y: math.MaxUint16, Z: 7}) || got.LookHead != 33 || got.LookType != 136 {
			t.Errorf("narrowed fields: pos=%v lookhead=%d looktype=%d", got.LoginPos, got.LookHead, got.LookType)
		}
		if got.LastIP != math.MaxUint32 || got.LastLogin != 1<<32+1 || got.LastLogout != 1<<32+2 || got.SkullTime != math.MinInt32 {
			t.Errorf("IP and timestamps: lastip=%d lastlogin=%d lastlogout=%d skulltime=%d", got.LastIP, got.LastLogin, got.LastLogout, got.SkullTime)
		}
		if sk := got.Skills[enums.SKILL_SWORD]; sk != (SkillRecord{Level: math.MaxUint32, Tries: uint64(tries), Present: true}) {
			t.Errorf("skill field widths: %+v, want level=%d count=%d", sk, uint64(math.MaxUint32), tries)
		}
	})
}
