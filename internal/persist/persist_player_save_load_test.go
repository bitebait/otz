// SPDX-License-Identifier: GPL-3.0-or-later

package persist

import (
	"bytes"
	"fmt"
	"math"
	"reflect"
	"strings"
	"sync"
	"testing"

	"github.com/bitebait/otz/internal/db"
	"github.com/bitebait/otz/internal/db/dbtest"
	"github.com/bitebait/otz/internal/enums"
	"github.com/bitebait/otz/internal/position"
)

func world(t *testing.T, s *store, d db.DB) {
	t.Helper()
	dbtest.AddAccount(t, d, dbtest.Account{ID: 10, Name: "Conta10", Password: "pw10", PremDays: 30, GroupID: 3})
	dbtest.AddPlayer(t, d, dbtest.Player{ID: 100, Name: "Heroi", AccountID: 10})
	dbtest.AddPlayer(t, d, dbtest.Player{ID: 101, Name: "Amigo1", AccountID: 10})
	dbtest.AddPlayer(t, d, dbtest.Player{ID: 102, Name: "Amigo2", AccountID: 10})
	mustExec(t, d, "INSERT INTO `guilds` (`name`, `ownerid`, `creationdata`, `checkdata`, `motd`) VALUES ('G1', 100, 1, 1, '')")
	mustExec(t, d, "INSERT INTO `guilds` (`name`, `ownerid`, `creationdata`, `checkdata`, `motd`) VALUES ('G2', 102, 1, 1, '')")
}

func rankID(t *testing.T, d db.DB, guild, level int) uint32 {
	t.Helper()
	return uint32(dbtest.Count(t, d, "SELECT `id` AS `n` FROM `guild_ranks` WHERE `guild_id` = "+itoa(guild)+" AND `level` = "+itoa(level)))
}

func itoa(n int) string {
	return strings.TrimSpace(strings.Join([]string{string(rune('0' + n/10%10)), string(rune('0' + n%10))}, ""))
}

func item(slot int32, id uint16, count uint16, attrs []byte, kids ...ItemRecord) ItemRecord {
	it := ItemRecord{Slot: slot, ID: id, Count: count, Attrs: attrs}
	if len(kids) > 0 {
		it.Items = kids
	}
	return it
}

// cppRows seeds breadth-first SIDs as the original saveItems does.
func cppRows(t *testing.T, d db.DB) {
	t.Helper()
	row := func(table string, pid, sid, id, count int, attrs []byte) {
		mustExec(t, d, "INSERT INTO `"+table+"` (`player_id`, `pid`, `sid`, `itemtype`, `count`, `attributes`) VALUES (100, ?, ?, ?, ?, ?)", pid, sid, id, count, attrs)
	}

	row("player_items", 1, 101, 2000, 1, []byte{})
	row("player_items", 3, 102, 1988, 1, []byte{0x01, 0x00, 0xff})
	row("player_items", 6, 103, 2175, 1, []byte{})
	row("player_items", 102, 104, 2160, 100, []byte{})
	row("player_items", 102, 105, 1987, 1, []byte{0x09, 0x00})
	row("player_items", 102, 106, 2666, 2, []byte{})
	row("player_items", 105, 107, 2148, 3, []byte{0x00})
	row("player_items", 105, 108, 2594, 1, []byte{})
	row("player_items", 108, 109, 2152, 7, []byte{0x00, 0x00, 0x00})

	row("player_depotitems", 0, 101, 2591, 1, []byte{})
	row("player_depotitems", 1, 102, 2591, 1, []byte{})
	row("player_depotitems", 101, 103, 2400, 1, []byte{0x05})
	row("player_depotitems", 101, 104, 2595, 1, []byte{})
	row("player_depotitems", 102, 105, 2401, 1, []byte{})
	row("player_depotitems", 104, 106, 2402, 1, []byte{0x00})
}

func TestLoadBuildsItemTreesLikeCpp(t *testing.T) {
	s, d := env(t)
	world(t, s, d)
	cppRows(t, d)
	rec, ok := s.LoadPlayer("Heroi", false)
	if !ok {
		t.Fatal("LoadPlayer")
	}
	wantInv := []ItemRecord{
		item(1, 2000, 1, nil),
		item(3, 1988, 1, []byte{1, 0, 0xff},
			item(104, 2160, 100, nil),
			item(105, 1987, 1, []byte{9, 0},
				item(107, 2148, 3, []byte{0}),
				item(108, 2594, 1, nil, item(109, 2152, 7, []byte{0, 0, 0}))),
			item(106, 2666, 2, nil)),
		item(6, 2175, 1, nil),
	}
	if !reflect.DeepEqual(rec.Inventory, wantInv) {
		t.Errorf("inventory:\n got %+v\nwant %+v", rec.Inventory, wantInv)
	}
	wantDep := []ItemRecord{
		item(0, 2591, 1, nil, item(103, 2400, 1, []byte{5}), item(104, 2595, 1, nil, item(106, 2402, 1, []byte{0}))),
		item(1, 2591, 1, nil, item(105, 2401, 1, nil)),
	}
	if !reflect.DeepEqual(rec.Depots, wantDep) {
		t.Errorf("depots:\n got %+v\nwant %+v", rec.Depots, wantDep)
	}

	before := dbtest.DumpTable(t, d, "player_items", "") + dbtest.DumpTable(t, d, "player_depotitems", "")
	rec.Saving = true
	if !s.SavePlayer(&rec, false, false) {
		t.Fatal("SavePlayer")
	}
	after := dbtest.DumpTable(t, d, "player_items", "") + dbtest.DumpTable(t, d, "player_depotitems", "")
	if before != after {
		t.Errorf("item rows changed:\n--- before\n%s\n--- after\n%s", before, after)
	}
}

func TestLoadDropsOrphansAndKeepsOrder(t *testing.T) {
	s, d := env(t)
	world(t, s, d)
	ins := func(pid, sid, id int) {
		mustExec(t, d, "INSERT INTO `player_items` (`player_id`, `pid`, `sid`, `itemtype`, `count`, `attributes`) VALUES (100, ?, ?, ?, 1, x'')", pid, sid, id)
	}
	ins(2, 101, 1)
	ins(555, 102, 2)
	ins(101, 103, 3)
	ins(11, 104, 4)
	ins(101, 105, 5)
	rec, _ := s.LoadPlayer("Heroi", false)
	want := []ItemRecord{item(2, 1, 1, nil, item(103, 3, 1, nil), item(105, 5, 1, nil))}
	if !reflect.DeepEqual(rec.Inventory, want) {
		t.Errorf("got %+v", rec.Inventory)
	}
}

func fullRecord() PlayerRecord {
	return PlayerRecord{
		GUID: 100, AccountID: 10, GroupID: 3, Sex: 1, Vocation: 4, Experience: 4200, Level: 20, MagLevel: 5,
		Health: 300, HealthMax: 400, Blessings: 3, Mana: 100, ManaMax: 150, ManaSpent: 77, Soul: 100,
		LookBody: 10, LookFeet: 20, LookHead: 30, LookLegs: 40, LookType: 128, LookAddons: 2,
		LoginPos: position.Position{X: 32097, Y: 32219, Z: 7}, Cap: 420, LastLogin: 1700000000, LastLogout: 1700000100,
		LastIP: 0x0100007f, Conditions: []byte{1, 0, 2, 0xff, 0}, Skull: enums.SKULL_WHITE, SkullTime: 12345, TownID: 2,
		Balance: 1000, Stamina: 151200000, Direction: position.SOUTH,
		LossExperience: 10, LossMana: 20, LossSkills: 30, LossContainers: 40, LossItems: 50, Marriage: 9, Promotion: 1,
		Description: " (testador)", Saving: true, SaveDescription: true, Premium: true,
		Skills: [SkillCount]SkillRecord{
			{Level: 10, Tries: 1, Present: true}, {Level: 11, Tries: 2, Present: true}, {Level: 12, Tries: 3, Present: true},
			{Level: 13, Tries: 4, Present: true}, {Level: 14, Tries: 5, Present: true}, {Level: 15, Tries: 6, Present: true},
			{Level: 16, Tries: 7, Present: true},
		},
		Spells:  []string{"Light", "Magic Shield", "O'Neil's \"spell\"; DROP TABLE x"},
		Storage: []StorageEntry{{"1", "um"}, {"5", "cinco' OR '1'='1"}, {"30018", ""}, {"4000000000", "uint32 alto"}},
		VIP:     []uint32{101, 102},
		Inventory: []ItemRecord{
			item(1, 2000, 1, nil),
			item(3, 1988, 1, []byte{1, 0, 2}, item(0, 2160, 100, nil), item(0, 1987, 1, []byte{0}, item(0, 2148, 3, nil))),
		},
		Depots: []ItemRecord{item(0, 2591, 1, nil, item(0, 2400, 1, []byte{7, 0, 7})), item(5, 2591, 1, nil)},
	}
}

// Compare six-digit C++ capacity formatting with int32 getDataInt on reload.
func TestPlayerCapacityMatchesCppRoundTrip(t *testing.T) {
	forBackends(t, func(t *testing.T, env envFunc) {
		s, d := env(t)
		dbtest.AddAccount(t, d, dbtest.Account{ID: 10, Name: "Conta10", Password: "pw"})
		dbtest.AddPlayer(t, d, dbtest.Player{ID: 100, Name: "Heroi", AccountID: 10})
		dbtest.AddPlayer(t, d, dbtest.Player{ID: 101, Name: "Referencia", AccountID: 10})
		for _, c := range []struct {
			cap      float64
			cppValue string
			sqlite   float64
			mysql    float64
		}{
			{99999.99, "100000", 100000, 100000},
			{99999.499, "99999.5", 99999, 100000},
			{1234567.89, "1.23457e+06", 1234570, 1234570},
		} {
			t.Run(c.cppValue, func(t *testing.T) {
				rec := fullRecord()
				rec.Cap = c.cap
				if !s.SavePlayer(&rec, false, true) {
					t.Fatal("SavePlayer")
				}

				mustExec(t, d, "UPDATE `players` SET `cap` = "+c.cppValue+" WHERE `id` = 101")
				if n := dbtest.Count(t, d, "SELECT COUNT(*) AS `n` FROM `players` a JOIN `players` b ON a.`cap` = b.`cap` WHERE a.`id` = 100 AND b.`id` = 101"); n != 1 {
					t.Errorf("stored cap %g differs from C++ literal %s", c.cap, c.cppValue)
				}
				want := c.sqlite
				if d.Engine() == db.EngineMySQL {
					want = c.mysql
				}
				got, ok := s.LoadPlayer("Heroi", false)
				if !ok || got.Cap != want {
					t.Errorf("LoadPlayer(%g): cap=%g, ok=%t, want cap=%g", c.cap, got.Cap, ok, want)
				}
			})
		}
	})
}

// The original writes unsigned decimal balance and reads it as signed.
func TestPlayerBalanceMatchesCpp(t *testing.T) {
	const overflow = "UPDATE `players` SET `balance` = 9223372036854775808"

	t.Run("sqlite", func(t *testing.T) {
		s, d := env(t)
		addHeroPlayer(t, d)
		dbtest.AddPlayer(t, d, dbtest.Player{ID: 101, Name: "Referencia", AccountID: 10})
		mustExec(t, d, overflow+" WHERE `id` = 101")

		rec := fullRecord()
		rec.Balance = 1 << 63
		if !s.SavePlayer(&rec, false, false) {
			t.Fatal("failed to save a balance of 2^63")
		}
		if n := dbtest.Count(t, d, `SELECT COUNT(*) AS n FROM players AS a JOIN players AS b ON a.balance = b.balance
			WHERE a.id = 100 AND b.id = 101 AND typeof(a.balance) = 'real' AND typeof(b.balance) = 'real'`); n != 1 {
			t.Error("stored balance differs from the REAL value of the C++ literal")
		}
		got, ok := s.LoadPlayer("Heroi", false)
		if !ok || got.Balance != math.MaxInt64 {
			t.Errorf("loaded REAL balance: balance=%d ok=%t, want MaxInt64", got.Balance, ok)
		}
	})

	t.Run("MySQL strict mode", func(t *testing.T) {
		setSQLMode(t, "STRICT_TRANS_TABLES")
		s, d := mysqlEnv(t)
		addHeroPlayer(t, d)
		rec := fullRecord()
		rec.Inventory = []ItemRecord{item(5, 2148, 10, nil)}
		if !s.SavePlayer(&rec, false, false) {
			t.Fatal("initial save failed")
		}
		if _, err := d.Exec(overflow + " WHERE `id` = 100"); err == nil {
			t.Fatal("signed BIGINT in strict mode should reject the C++ literal")
		}

		rec.Balance, rec.Inventory = 1<<63, nil
		if s.SavePlayer(&rec, false, false) {
			t.Error("save should return false for a balance of 2^63")
		}
		got, ok := s.LoadPlayer("Heroi", false)
		if !ok || got.Balance != 1000 || len(got.Inventory) != 1 || got.Inventory[0].ID != 2148 || got.Inventory[0].Count != 10 {
			t.Errorf("rejected save changed the balance or coins: balance=%d inventory=%+v ok=%t", got.Balance, got.Inventory, ok)
		}
		rec.Balance = 1001
		if !s.SavePlayer(&rec, false, false) {
			t.Error("regular save failed after rollback")
		}
	})
}

func TestPlayerRoundTrip(t *testing.T) {
	s, d := env(t)
	world(t, s, d)
	rec := fullRecord()

	rec.GuildID, rec.GuildLevel, rec.GuildNick = 1, enums.GUILDLEVEL_VICE, "Vice' 'nick"
	mustExec(t, d, "INSERT INTO `guild_wars` (`guild_id`, `enemy_id`, `status`) VALUES (1, 2, 1)")
	mustExec(t, d, "INSERT INTO `guild_wars` (`guild_id`, `enemy_id`, `status`) VALUES (2, 1, 4)")
	mustExec(t, d, "INSERT INTO `guild_wars` (`guild_id`, `enemy_id`, `status`) VALUES (1, 2, 2)")
	mustExec(t, d, "INSERT INTO `guild_wars` (`guild_id`, `enemy_id`, `status`) VALUES (2, 2, 1)")

	saved := rec
	if !s.SavePlayer(&saved, false, false) {
		t.Fatal("SavePlayer")
	}
	got, ok := s.LoadPlayer("Heroi", false)
	if !ok {
		t.Fatal("LoadPlayer")
	}

	want := rec
	want.Name = "Heroi"
	want.Account, want.Password, want.PremiumDays, want.WorldID = "Conta10", "pw10", 30, 0
	want.RankID, want.RankName, want.GuildName = rankID(t, d, 1, 2), "Vice-Leader", "G1"
	want.Wars = []WarRecord{{War: 1, Type: enums.WAR_ENEMY, Guild: 2}, {War: 2, Type: enums.WAR_GUILD, Guild: 2}}
	want.Storage = []StorageEntry{{"1", "um"}, {"5", "cinco' OR '1'='1"}, {"30018", ""}, {"4000000000", "uint32 alto"}}

	got.Saving, got.SaveDescription, got.Premium = true, true, true
	want.Inventory = renumber(want.Inventory)
	want.Depots = renumber(want.Depots)
	if !reflect.DeepEqual(got, want) {
		t.Errorf("record differs\n got %+v\nwant %+v", got, want)
		if !reflect.DeepEqual(got.Inventory, want.Inventory) {
			t.Errorf("inventory\n got %+v\nwant %+v", got.Inventory, want.Inventory)
		}
	}

	tables := []string{"players", "player_skills", "player_spells", "player_items", "player_depotitems", "player_storage", "account_viplist", "guild_invites"}
	dump := func() string {
		var b strings.Builder
		for _, tb := range tables {
			b.WriteString(dbtest.DumpTable(t, d, tb, ""))
		}
		return b.String()
	}
	d1 := dump()
	again := got
	if !s.SavePlayer(&again, false, false) {
		t.Fatal("SavePlayer 2")
	}
	if d2 := dump(); d1 != d2 {
		t.Errorf("loading and saving changed rows:\n%s", firstDiff(d1, d2))
	}
}

func renumber(roots []ItemRecord) []ItemRecord {
	out := make([]ItemRecord, len(roots))
	copy(out, roots)
	next := int32(101) + int32(len(out))
	var queue []*ItemRecord
	for k := range out {
		out[k].Items = append([]ItemRecord(nil), out[k].Items...)
		if len(out[k].Items) == 0 {
			out[k].Items = nil
		}
		queue = append(queue, &out[k])
	}
	for len(queue) > 0 {
		c := queue[0]
		queue = queue[1:]
		for k := range c.Items {
			c.Items[k].Slot = next
			next++
			c.Items[k].Items = append([]ItemRecord(nil), c.Items[k].Items...)
			if len(c.Items[k].Items) == 0 {
				c.Items[k].Items = nil
			}
			queue = append(queue, &c.Items[k])
		}
	}
	return out
}

func TestPreLoadAndNotFound(t *testing.T) {
	s, d := env(t)
	world(t, s, d)
	rec, ok := s.LoadPlayer("heroi", true)
	if !ok || rec.GUID != 100 || rec.AccountID != 10 || rec.GroupID != 1 || rec.Account != "Conta10" || rec.PremiumDays != 30 {
		t.Errorf("preLoad = %+v, %v", rec, ok)
	}
	if rec.Level != 0 || rec.Inventory != nil || rec.Password != "" {
		t.Errorf("preLoad returned more than the basic fields: %+v", rec)
	}
	dbtest.AddPlayer(t, d, dbtest.Player{ID: 200, Name: "Apagado", AccountID: 10, Deleted: 1})
	dbtest.AddPlayer(t, d, dbtest.Player{ID: 201, Name: "Mundo7", AccountID: 10, WorldID: 7})
	dbtest.AddPlayer(t, d, dbtest.Player{ID: 203, Name: "O'Brien", AccountID: 10})

	mustExec(t, d, "DROP TRIGGER `oninsert_players`")
	mustExec(t, d, "INSERT INTO `players` (`id`, `name`, `group_id`, `account_id`, `town_id`, `conditions`, `rank_id`) VALUES (202, 'SemConta', 1, 0, 1, x'', 0)")
	for _, n := range []string{"Apagado", "Mundo7", "SemConta", "Ninguem", "", "Her", "x' OR '1'='1"} {
		if _, ok := s.LoadPlayer(n, false); ok {
			t.Errorf("LoadPlayer(%q) should fail", n)
		}
	}
	if rec, ok := s.LoadPlayer("O'Brien", false); !ok || rec.GUID != 203 {
		t.Errorf("name containing a quote: %+v %v", rec, ok)
	}

	mustExec(t, d, "INSERT INTO `players` (`id`, `name`, `group_id`, `account_id`, `town_id`, `conditions`, `rank_id`) VALUES (300, 'Orfao', 1, 999, 1, x'', 0)")
	for _, preLoad := range []bool{false, true} {
		if _, ok := s.LoadPlayer("Orfao", preLoad); ok {
			t.Errorf("preLoad=%t accepted a player with no account", preLoad)
		}
	}
	dbtest.AddAccount(t, d, dbtest.Account{ID: 999, Name: "Conta999"})
	if rec, ok := s.LoadPlayer("Orfao", true); !ok || rec.GUID != 300 || rec.AccountID != 999 || rec.Account != "Conta999" {
		t.Errorf("preLoad after creating the account = %+v, %t", rec, ok)
	}
}

func TestMRAudSavePlayerSkull(t *testing.T) {
	s, d := env(t, func(c *Config) { c.UseBlackSkull = false })
	world(t, s, d)
	cases := []struct {
		name        string
		skull, want enums.Skulls
	}{
		{"none", enums.SKULL_NONE, enums.SKULL_NONE},
		{"yellow", enums.SKULL_YELLOW, enums.SKULL_YELLOW},
		{"green", enums.SKULL_GREEN, enums.SKULL_GREEN},
		{"white", enums.SKULL_WHITE, enums.SKULL_WHITE},
		{"red", enums.SKULL_RED, enums.SKULL_RED},
		{"black", enums.SKULL_BLACK, enums.SKULL_RED},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			rec := fullRecord()
			rec.Skull = tc.skull
			if !s.SavePlayer(&rec, false, false) {
				t.Fatal("SavePlayer")
			}
			got := rows(t, d, "SELECT `skull` FROM `players` WHERE `id` = 100", "skull")
			wantRows(t, "saved skull", got, fmt.Sprintf("skull=%d", tc.want))
		})
	}
}

func TestSavePlayerRules(t *testing.T) {
	t.Run("preSave refreshes health and mana", func(t *testing.T) {
		s, d := env(t)
		world(t, s, d)
		rec := fullRecord()
		rec.Health, rec.Mana, rec.Skull = 0, 0, enums.SKULL_NONE
		if !s.SavePlayer(&rec, true, false) || rec.Health != 400 || rec.Mana != 150 {
			t.Errorf("rec = %d/%d", rec.Health, rec.Mana)
		}
		rec2, _ := s.LoadPlayer("Heroi", false)
		if rec2.Health != 400 || rec2.Mana != 150 {
			t.Errorf("database = %d/%d", rec2.Health, rec2.Mana)
		}
		rec.Health, rec.Skull = -5, enums.SKULL_BLACK
		if !s.SavePlayer(&rec, true, false) || rec.Health != 40 || rec.Mana != 0 {
			t.Errorf("black skull: %d/%d", rec.Health, rec.Mana)
		}
		rec.Health = 0
		if !s.SavePlayer(&rec, false, false) {
			t.Fatal("save")
		}
		if r, _ := s.LoadPlayer("Heroi", false); r.Health != 0 {
			t.Errorf("health changed without preSave: %d", r.Health)
		}
	})

	t.Run("save=0 or Saving disabled updates only lastlogin and lastip", func(t *testing.T) {
		for _, mode := range []string{"coluna", "registro"} {
			s, d := env(t)
			world(t, s, d)
			rec := fullRecord()
			if !s.SavePlayer(&rec, false, false) {
				t.Fatal("save")
			}
			rec.LastLogin, rec.LastIP, rec.Level, rec.Inventory = 1800000000, 99, 77, nil
			if mode == "coluna" {
				mustExec(t, d, "UPDATE `players` SET `save` = 0 WHERE `id` = 100")
			} else {
				rec.Saving = false
			}
			items := dbtest.DumpTable(t, d, "player_items", "") + dbtest.DumpTable(t, d, "player_storage", "")
			if !s.SavePlayer(&rec, false, false) {
				t.Fatal("partial save failed")
			}
			got, _ := s.LoadPlayer("Heroi", false)
			if got.LastLogin != 1800000000 || got.LastIP != 99 || got.Level != 20 || len(got.Inventory) != 2 {
				t.Errorf("%s: lastlogin=%d lastip=%d level=%d inv=%d", mode, got.LastLogin, got.LastIP, got.Level, len(got.Inventory))
			}
			if items != dbtest.DumpTable(t, d, "player_items", "")+dbtest.DumpTable(t, d, "player_storage", "") {
				t.Errorf("%s: items or storage changed", mode)
			}
		}
	})

	t.Run("shallow save writes player and skills without items", func(t *testing.T) {
		s, d := env(t)
		world(t, s, d)
		rec := fullRecord()
		if !s.SavePlayer(&rec, false, false) {
			t.Fatal("save")
		}
		items := dbtest.DumpTable(t, d, "player_items", "") + dbtest.DumpTable(t, d, "player_storage", "") + dbtest.DumpTable(t, d, "player_spells", "")
		rec.Level, rec.Skills[3].Level, rec.Inventory, rec.Storage, rec.Spells = 33, 99, nil, nil, nil
		if !s.SavePlayer(&rec, false, true) {
			t.Fatal("shallow")
		}
		got, _ := s.LoadPlayer("Heroi", false)
		if got.Level != 33 || got.Skills[3].Level != 99 || len(got.Inventory) != 2 || len(got.Storage) != 4 || len(got.Spells) != 3 {
			t.Errorf("shallow: level=%d skill=%d inv=%d storage=%d spells=%d", got.Level, got.Skills[3].Level, len(got.Inventory), len(got.Storage), len(got.Spells))
		}
		if items != dbtest.DumpTable(t, d, "player_items", "")+dbtest.DumpTable(t, d, "player_storage", "")+dbtest.DumpTable(t, d, "player_spells", "") {
			t.Error("shallow save changed items, storage, or spells")
		}
	})

	t.Run("failure midway rolls back all writes", func(t *testing.T) {
		s, d := env(t)
		world(t, s, d)
		rec := fullRecord()
		if !s.SavePlayer(&rec, false, false) {
			t.Fatal("save")
		}
		before := dbtest.DumpTable(t, d, "players", "") + dbtest.DumpTable(t, d, "player_items", "") + dbtest.DumpTable(t, d, "player_spells", "") + dbtest.DumpTable(t, d, "player_storage", "")
		mustExec(t, d, "CREATE TRIGGER `falha_storage` BEFORE INSERT ON `player_storage` WHEN NEW.`key` = 999 BEGIN SELECT RAISE(ABORT, 'falha de teste'); END;")
		rec.Level, rec.Spells, rec.Inventory = 99, []string{"Novo"}, nil
		rec.Storage = append(rec.Storage, StorageEntry{"999", "x"})
		if s.SavePlayer(&rec, false, false) {
			t.Fatal("SavePlayer should fail")
		}
		after := dbtest.DumpTable(t, d, "players", "") + dbtest.DumpTable(t, d, "player_items", "") + dbtest.DumpTable(t, d, "player_spells", "") + dbtest.DumpTable(t, d, "player_storage", "")
		if before != after {
			t.Errorf("failed save left partial writes:\n%s", firstDiff(before, after))
		}

		mustExec(t, d, "DROP TRIGGER `falha_storage`")
		if !s.SavePlayer(&rec, false, false) {
			t.Error("save failed after an earlier failure")
		}
	})

	t.Run("description, direction, skull, blessings and minimum level", func(t *testing.T) {
		cases := []struct {
			name string
			mod  func(*PlayerRecord, *Config)
			chk  func(t *testing.T, got PlayerRecord)
		}{
			{"virtual player skips description", func(r *PlayerRecord, c *Config) { r.Virtual = true }, func(t *testing.T, g PlayerRecord) {
				if g.Description != "" {
					t.Errorf("description = %q", g.Description)
				}
			}},
			{"account manager skips description", func(r *PlayerRecord, c *Config) { r.AccountManager = true }, func(t *testing.T, g PlayerRecord) {
				if g.Description != "" {
					t.Errorf("description = %q", g.Description)
				}
			}},
			{"disabled SaveDescription skips description", func(r *PlayerRecord, c *Config) { r.SaveDescription = false }, func(t *testing.T, g PlayerRecord) {
				if g.Description != "" {
					t.Errorf("description = %q", g.Description)
				}
			}},
			{"disabled StoreDirection skips direction", func(r *PlayerRecord, c *Config) { c.StoreDirection = false; r.Direction = position.WEST }, func(t *testing.T, g PlayerRecord) {
				if g.Direction != position.SOUTH {
					t.Errorf("direction = %v", g.Direction)
				}
			}},
			{"disabled UseBlackSkull maps black skull to red", func(r *PlayerRecord, c *Config) { c.UseBlackSkull = false; r.Skull = enums.SKULL_BLACK }, func(t *testing.T, g PlayerRecord) {
				if g.Skull != enums.SKULL_RED {
					t.Errorf("skull = %v", g.Skull)
				}
			}},
			{"premium-only blessings are skipped without premium", func(r *PlayerRecord, c *Config) { c.BlessingOnlyPremium = true; r.Premium = false }, func(t *testing.T, g PlayerRecord) {
				if g.Blessings != 0 {
					t.Errorf("blessings = %d", g.Blessings)
				}
			}},
			{"premium-only blessings are saved with premium", func(r *PlayerRecord, c *Config) { c.BlessingOnlyPremium = true }, func(t *testing.T, g PlayerRecord) {
				if g.Blessings != 3 {
					t.Errorf("blessings = %d", g.Blessings)
				}
			}},
			{"disabled Blessings skips blessings", func(r *PlayerRecord, c *Config) { c.Blessings = false }, func(t *testing.T, g PlayerRecord) {
				if g.Blessings != 0 {
					t.Errorf("blessings = %d", g.Blessings)
				}
			}},
			{"level zero becomes one", func(r *PlayerRecord, c *Config) { r.Level = 0 }, func(t *testing.T, g PlayerRecord) {
				if g.Level != 1 {
					t.Errorf("level = %d", g.Level)
				}
			}},
		}
		for _, c := range cases {
			t.Run(c.name, func(t *testing.T) {
				var mod func(*PlayerRecord, *Config) = c.mod
				cfgMod := func(cfg *Config) { var r PlayerRecord; mod(&r, cfg) }
				s, d := env(t, cfgMod)
				world(t, s, d)
				rec := fullRecord()
				var dummy Config
				c.mod(&rec, &dummy)
				if !s.SavePlayer(&rec, false, false) {
					t.Fatal("save")
				}
				got, _ := s.LoadPlayer("Heroi", false)
				c.chk(t, got)
			})
		}
	})
}

func TestSavePlayerGodLogoutRespectsSaveFlag(t *testing.T) {
	forBackends(t, func(t *testing.T, env envFunc) {
		s, d := env(t)
		const godName, commonName = "God Player", "Common Player"
		dbtest.AddAccount(t, d, dbtest.Account{ID: 10, Name: "logout", Password: "pw"})
		dbtest.AddPlayer(t, d, dbtest.Player{ID: 100, Name: godName, AccountID: 10, GroupID: 6, Save: 1})
		dbtest.AddPlayer(t, d, dbtest.Player{
			ID: 101, Name: commonName, AccountID: 10, GroupID: 1, Save: 1, PosX: 110, PosY: 120, PosZ: 7,
		})
		load := func(name string) PlayerRecord {
			t.Helper()
			rec, ok := s.LoadPlayer(name, false)
			if !ok {
				t.Fatalf("LoadPlayer(%q) failed", name)
			}
			return rec
		}
		god, common := load(godName), load(commonName)
		if god.GroupID != 6 || common.GroupID != 1 {
			t.Fatalf("fixture groups: God=%d, common=%d, want 6 and 1", god.GroupID, common.GroupID)
		}
		god.Saving = true
		checkSave := func(save int, wantPos position.Position, wantLogout int64) {
			t.Helper()
			if !s.SavePlayer(&god, true, false) {
				t.Fatalf("SavePlayer failed with save=%d", save)
			}
			got := load(godName)
			if got.LoginPos != wantPos || got.LastLogout != wantLogout {
				t.Errorf("save=%d: pos=%+v lastlogout=%d, want pos=%+v lastlogout=%d", save, got.LoginPos, got.LastLogout, wantPos, wantLogout)
			}
			if got.LastLogin != god.LastLogin || got.LastIP != god.LastIP {
				t.Errorf("save=%d: lastlogin=%d lastip=%d, want lastlogin=%d lastip=%d", save, got.LastLogin, got.LastIP, god.LastLogin, god.LastIP)
			}
			if got := load(commonName); !reflect.DeepEqual(got, common) {
				t.Errorf("save=%d: common player changed after saving God", save)
			}
		}

		savedPos := position.Position{X: 93, Y: 141, Z: 7}
		const savedLogout = 1700000100
		god.LoginPos, god.LastLogout = savedPos, savedLogout
		god.LastLogin, god.LastIP = 1700000000, 0x0100007f
		checkSave(1, savedPos, savedLogout)

		mustExec(t, d, "UPDATE `players` SET `save` = 0 WHERE `id` = ?", god.GUID)
		god.LoginPos, god.LastLogout = position.Position{X: 95, Y: 145, Z: 6}, 1700000300
		god.LastLogin, god.LastIP = 1700000200, 0x0200007f
		checkSave(0, savedPos, savedLogout)
	})
}

func TestPlayerTextStopsAtNULAndBlobsStayIntact(t *testing.T) {
	forBackends(t, func(t *testing.T, env envFunc) {
		s, d := env(t)
		world(t, s, d)
		all := make([]byte, 256)
		for k := range all {
			all[k] = byte(k)
		}
		rec := fullRecord()
		rec.Conditions = all
		rec.Inventory = []ItemRecord{item(2, 2000, 1, all)}
		rec.Depots, rec.Spells, rec.Storage = nil, nil, nil
		if !s.SavePlayer(&rec, false, false) {
			t.Fatal("save")
		}

		mustExec(t, d, "INSERT INTO `player_storage` (`player_id`, `key`, `value`) VALUES (100, 1, ?), (100, 2, ?)", "prefixo\x00sufixo", "\x00sufixo")
		mustExec(t, d, "INSERT INTO `player_spells` (`player_id`, `name`) VALUES (100, ?)", "Exura\x00sufixo")
		mustExec(t, d, "UPDATE `players` SET `description` = ? WHERE `id` = 100", "Heroi\x00sufixo")
		got, ok := s.LoadPlayer("Heroi", false)
		if !ok {
			t.Fatal("load")
		}
		if !bytes.Equal(got.Conditions, all) || len(got.Inventory) != 1 || !bytes.Equal(got.Inventory[0].Attrs, all) {
			t.Error("conditions or attributes changed")
		}
		if want := []StorageEntry{{"1", "prefixo"}, {"2", ""}}; !reflect.DeepEqual(got.Storage, want) {
			t.Errorf("storage = %#v, want %#v", got.Storage, want)
		}
		if want := []string{"Exura"}; !reflect.DeepEqual(got.Spells, want) {
			t.Errorf("spells = %q, want %q", got.Spells, want)
		}
		if got.Description != "Heroi" {
			t.Errorf("description = %q, want %q", got.Description, "Heroi")
		}

		rec.Conditions = nil
		if !s.SavePlayer(&rec, false, false) {
			t.Fatal("failed to save without conditions")
		}
	})
}

func TestUpdateOnlineStatus(t *testing.T) {
	for _, clones := range []int32{0, 1} {
		s, d := env(t, func(c *Config) { c.AllowClones = clones })
		dbtest.AddAccount(t, d, dbtest.Account{ID: 5, Name: "c5", Password: "p"})
		dbtest.AddPlayer(t, d, dbtest.Player{ID: 50, Name: "On", AccountID: 5})
		online := func() int64 { return dbtest.Count(t, d, "SELECT `online` AS `n` FROM `players` WHERE `id` = 50") }
		steps := []struct {
			login bool
			want  int64
		}{{true, 1}, {true, 1 + int64(clones)}, {false, int64(clones)}, {false, 0}, {false, 0}}
		for k, st := range steps {
			if !s.UpdateOnlineStatus(50, st.login) || online() != st.want {
				t.Errorf("clones=%d step %d: online=%d, want %d", clones, k, online(), st.want)
			}
		}
	}
	s, _ := env(t, func(c *Config) { c.AllowClones = 1 })
	if s.UpdateOnlineStatus(9999, true) {
		t.Error("missing player with AllowClones should fail when SELECT returns no rows")
	}
}

func TestConcurrentReadsAndSaves(t *testing.T) {
	s, d := env(t)
	dbtest.AddAccount(t, d, dbtest.Account{ID: 5, Name: "c5", Password: "p"})
	for k := 0; k < 4; k++ {
		dbtest.AddPlayer(t, d, dbtest.Player{ID: uint32(50 + k), Name: fmt.Sprint("P", k), AccountID: 5})
	}
	var wg sync.WaitGroup
	errs := make(chan string, 200)
	for g := 0; g < 4; g++ {
		wg.Add(1)
		go func(g int) {
			defer wg.Done()
			for k := 0; k < 15; k++ {
				name := fmt.Sprint("P", g)
				rec, ok := s.LoadPlayer(name, false)
				if !ok {
					errs <- "LoadPlayer " + name
					continue
				}
				rec.Saving, rec.Level = true, uint32(10+k)
				if !s.SavePlayer(&rec, false, false) {
					errs <- "SavePlayer " + name
				}
				if _, ok := s.GetAccountID("c5"); !ok {
					errs <- "GetAccountID"
				}
			}
		}(g)
	}
	wg.Wait()
	close(errs)
	for e := range errs {
		t.Error(e)
	}
}
