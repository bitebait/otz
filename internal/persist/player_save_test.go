// SPDX-License-Identifier: GPL-3.0-or-later

package persist

import (
	"bytes"
	"math"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/bitebait/otz/internal/db"
	"github.com/bitebait/otz/internal/db/dbtest"
	"github.com/bitebait/otz/internal/enums"
)

func TestSQLiteRollsBackSaveOnBusyCommit(t *testing.T) {
	s, d := env(t)
	world(t, s, d)
	cppRows(t, d)
	before := antiExploitLoad(t, s, "Heroi")
	update := before
	update.Saving = true
	update.Level++
	update.Depots = []ItemRecord{item(7, 2591, 1, []byte{10, 7, 0})}

	peer := antiExploitReader(t, d)
	reader, err := peer.NewScope().Begin()
	if err != nil {
		t.Fatal(err)
	}
	defer reader.Rollback()
	if n := dbtest.Count(t, reader, "SELECT COUNT(*) AS n FROM player_depotitems"); n == 0 {
		t.Fatal("missing baseline depot items")
	}
	spy := dbtest.NewSpy(d)
	if New(spy, testConfig()).SavePlayer(&update, false, false) {
		t.Fatal("SavePlayer acknowledged a blocked commit")
	}
	if !slices.ContainsFunc(spy.Statements(), func(stmt dbtest.Statement) bool { return stmt.Kind == "commit" }) {
		t.Fatal("save failed before reaching COMMIT")
	}
	if got := antiExploitLoad(t, s, "Heroi"); !reflect.DeepEqual(got, before) {
		t.Fatal("failed commit left changes on the writer connection")
	}
	if err := reader.Rollback(); err != nil {
		t.Fatal(err)
	}
	if !s.SavePlayer(&update, false, false) {
		t.Fatal("writer connection could not commit after the reader released its lock")
	}
	got := antiExploitLoad(t, New(peer, testConfig()), "Heroi")
	if got.Level != update.Level || !reflect.DeepEqual(got.Depots, update.Depots) {
		t.Fatal("retry changes were not visible from a separate connection")
	}
}

func TestPlayerSave_RoundTrip(t *testing.T) {
	s, rec := persistPlayerBenchFixture(t)
	a := s.LoadAccount(benchAccountID, false)
	if a.Number != benchAccountID || a.Name != "Conta10" || !slices.Equal(a.Characters, []string{"Amigo1", "Amigo2", benchPlayerName}) {
		t.Fatalf("LoadAccount: id=%d, name=%q, characters=%v", a.Number, a.Name, a.Characters)
	}

	rec.LastLogin ^= 1
	if !s.SavePlayer(&rec, false, false) {
		t.Fatal("SavePlayer")
	}
	got, ok := s.LoadPlayer(benchPlayerName, false)
	if !ok || got.GUID != rec.GUID || got.LastLogin != rec.LastLogin || got.Balance != rec.Balance {
		t.Fatalf("LoadPlayer: GUID=%d, lastlogin=%d, balance=%d, ok=%t", got.GUID, got.LastLogin, got.Balance, ok)
	}
	if !reflect.DeepEqual(got.Inventory, renumber(rec.Inventory)) || !reflect.DeepEqual(got.Depots, renumber(rec.Depots)) {
		t.Fatal("inventory or depot differs from the fixture")
	}
	if got.Skills != rec.Skills || !slices.Equal(got.VIP, rec.VIP) || !bytes.Equal(got.Conditions, rec.Conditions) ||
		!slices.Equal(got.Spells, rec.Spells) || !slices.Equal(got.Storage, rec.Storage) {
		t.Fatal("skills, VIP list, conditions, spells, or storage differ from the fixture")
	}

	s, houses := persistHouseBenchFixture(t)
	houses[0].Paid ^= 1
	houses[1].Lists[0].Text = "Amigo1"
	if !s.SaveHouses(houses) {
		t.Fatal("SaveHouses")
	}
	states, ok := s.LoadHouseState(0)
	if !ok || len(states) != len(houses) {
		t.Fatalf("LoadHouseState: houses=%d, ok=%t", len(states), ok)
	}
	for _, house := range houses {
		want := HouseState{ID: house.ID, Owner: house.Owner, PaidUntil: house.Paid, Warnings: house.Warnings, LastWarning: house.LastWarning}
		if !slices.Contains(states, want) {
			t.Errorf("missing state: %+v, houses=%+v", want, states)
		}
		lists, ok := s.LoadHouseLists(0, house.ID)
		if !ok || len(lists) != len(house.Lists) {
			t.Fatalf("LoadHouseLists(%d): lists=%d, ok=%t", house.ID, len(lists), ok)
		}
		for _, list := range house.Lists {
			if !slices.Contains(lists, list) {
				t.Errorf("house %d: list %+v is missing from %+v", house.ID, list, lists)
			}
		}
	}
}

func TestPlayerSaveRankReadFailure(t *testing.T) {
	forBackends(t, func(t *testing.T, env envFunc) {
		s, d := env(t)
		world(t, s, d)
		rec := fullRecord()
		rec.GuildID, rec.GuildLevel = 1, enums.GUILDLEVEL_VICE
		if !s.SavePlayer(&rec, false, false) {
			t.Fatal("initial save failed")
		}
		before, ok := s.LoadPlayer("Heroi", false)
		if !ok || before.GuildLevel != enums.GUILDLEVEL_VICE || before.RankID == 0 {
			t.Fatal("initial load is missing the vice leader rank")
		}
		mustExec(t, d, "ALTER TABLE guild_ranks RENAME TO l6_unavailable")
		rec.Balance++
		if s.SavePlayer(&rec, false, false) {
			t.Error("save committed despite failing to read the rank")
		}
		mustExec(t, d, "ALTER TABLE l6_unavailable RENAME TO guild_ranks")
		after, ok := s.LoadPlayer("Heroi", false)
		if !ok || after.RankID != before.RankID || after.Balance != before.Balance {
			t.Fatal("rejected save changed the balance or rank")
		}
		if !s.SavePlayer(&rec, false, false) {
			t.Fatal("save failed after restoring the table")
		}
	})
}

func TestSaveFlagWidth(t *testing.T) {
	s, d := env(t)
	addHeroPlayer(t, d)
	mustExec(t, d, "UPDATE players SET save = 4294967296, balance = 7 WHERE id = 100")

	rec := fullRecord()
	rec.LastLogin, rec.LastIP = 1<<32+1, math.MaxUint32
	if !s.SavePlayer(&rec, false, false) {
		t.Fatal("partial save failed")
	}
	got, ok := s.LoadPlayer("Heroi", false)
	if !ok || got.Balance != 7 || got.LastLogin != rec.LastLogin || got.LastIP != rec.LastIP {
		t.Errorf("partial save: balance=%d login=%d IP=%d ok=%t", got.Balance, got.LastLogin, got.LastIP, ok)
	}
}

func TestUnsignedSaveWidth(t *testing.T) {
	const overflow = 1 << 63
	fields := []struct {
		column string
		field  func(*PlayerRecord) *uint64
	}{
		{"experience", func(r *PlayerRecord) *uint64 { return &r.Experience }},
		{"manaspent", func(r *PlayerRecord) *uint64 { return &r.ManaSpent }},
		{"balance", func(r *PlayerRecord) *uint64 { return &r.Balance }},
		{"stamina", func(r *PlayerRecord) *uint64 { return &r.Stamina }},
	}

	t.Run("sqlite", func(t *testing.T) {
		s, d := env(t)
		addHeroPlayer(t, d)
		dbtest.AddPlayer(t, d, dbtest.Player{ID: 101, Name: "Referencia", AccountID: 10})
		rec := fullRecord()
		rec.Skills[enums.SKILL_SWORD].Tries = math.MaxUint32
		for _, f := range fields {
			mustExec(t, d, "UPDATE players SET "+f.column+" = 9223372036854775808 WHERE id = 101")
			*f.field(&rec) = overflow
		}
		if !s.SavePlayer(&rec, false, true) {
			t.Fatal("failed to save values of 2^63")
		}
		got, ok := s.LoadPlayer("Heroi", false)
		if !ok {
			t.Fatal("failed to load after saving")
		}
		if tries := got.Skills[enums.SKILL_SWORD].Tries; tries != math.MaxUint32 {
			t.Errorf("skill after saving and reloading: count=%d, want MaxUint32", tries)
		}
		for _, f := range fields {
			a, b := "a."+f.column, "b."+f.column
			q := "SELECT COUNT(*) AS n FROM players AS a JOIN players AS b ON " + a + " = " + b +
				" WHERE a.id = 100 AND b.id = 101 AND typeof(" + a + ") = 'real' AND typeof(" + b + ") = 'real'"
			if n := dbtest.Count(t, d, q); n != 1 {
				t.Errorf("%s differs from the REAL value of the C++ literal", f.column)
			}
			if v := *f.field(&got); v != math.MaxInt64 {
				t.Errorf("%s after load = %d, want MaxInt64", f.column, v)
			}
		}
	})

	t.Run("MySQL strict mode", func(t *testing.T) {
		setSQLMode(t, "STRICT_TRANS_TABLES")
		s, d := mysqlEnv(t)
		addHeroPlayer(t, d)
		initial := fullRecord()
		if !s.SavePlayer(&initial, false, true) {
			t.Fatal("initial save failed")
		}
		for _, f := range fields {
			t.Run(f.column, func(t *testing.T) {
				if _, err := d.Exec("UPDATE players SET " + f.column + " = 9223372036854775808 WHERE id = 100"); err == nil {
					t.Fatal("signed schema should reject the C++ literal")
				}
				rec := initial
				rec.LastLogin++
				*f.field(&rec) = overflow
				if s.SavePlayer(&rec, false, true) {
					t.Error("save should return false for 2^63")
				}
				got, ok := s.LoadPlayer("Heroi", false)
				if !ok || got.LastLogin != initial.LastLogin || *f.field(&got) != *f.field(&initial) {
					t.Errorf("rejected save changed %s=%d or login=%d, ok=%t", f.column, *f.field(&got), got.LastLogin, ok)
				}
			})
		}
		rec := initial
		rec.LastLogin++
		if !s.SavePlayer(&rec, false, true) {
			t.Error("valid save failed after previous rejections")
		}
	})
}

func TestTradeLocksAndVIPBatch(t *testing.T) {
	forBackends(t, func(t *testing.T, env envFunc) {
		s, d := env(t)
		world(t, s, d)
		mustExec(t, d, "UPDATE players SET deleted = 1 WHERE id = 102")
		dbtest.AddPlayer(t, d, dbtest.Player{ID: 103, Name: "Other world", AccountID: 10, WorldID: 1})
		dbtest.AddPlayer(t, d, dbtest.Player{ID: 700, Name: "Second batch", AccountID: 10})
		first, second := fullRecord(), fullRecord()
		first.GUID, first.VIP = 101, nil
		second.VIP = []uint32{101, 101, 102, 103}
		for id := uint32(200); id <= 700; id++ {
			second.VIP = append(second.VIP, id)
		}
		spy := dbtest.NewSpy(d)
		ss := New(spy, testConfig())
		spy.Reset()
		if !ss.SavePlayers(&first, &second) {
			t.Fatal("pair save failed")
		}
		var lockQueries []string
		var vipReads int
		for _, st := range spy.Statements() {
			if st.Kind != "store" {
				continue
			}
			switch {
			case strings.HasPrefix(st.SQL, "SELECT `save` FROM"):
				lockQueries = append(lockQueries, st.SQL)
			case strings.Contains(st.SQL, "`id` IN ("):
				vipReads++
				if !st.InTx {
					t.Fatal("VIP validation read outside transaction")
				}
			}
		}
		suffix := ""
		if d.Engine() == db.EngineMySQL {
			suffix = " FOR UPDATE"
		}
		wantLocks := []string{
			"SELECT `save` FROM `players` WHERE `id` = 100 LIMIT 1" + suffix,
			"SELECT `save` FROM `players` WHERE `id` = 101 LIMIT 1" + suffix,
		}
		if !slices.Equal(lockQueries, wantLocks) || vipReads != 2 {
			t.Fatalf("locks = %v, VIP reads = %d", lockQueries, vipReads)
		}
		if len(ss.names) != 0 {
			t.Fatal("VIP validation populated the shared name cache")
		}
		wantRows(t, "VIP", rows(t, d, "SELECT player_id FROM account_viplist WHERE account_id = 10 ORDER BY player_id", "player_id"),
			"player_id=101", "player_id=700")
	})
}
