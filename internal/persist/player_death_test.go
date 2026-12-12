// SPDX-License-Identifier: GPL-3.0-or-later

package persist

import (
	"bytes"
	"reflect"
	"testing"

	"github.com/bitebait/otz/internal/db"
	"github.com/bitebait/otz/internal/db/dbtest"
)

func deathWorld(t *testing.T, d db.DB) {
	t.Helper()
	dbtest.AddAccount(t, d, dbtest.Account{ID: 10, Name: "Conta10", Password: "pw"})
	dbtest.AddAccount(t, d, dbtest.Account{ID: 11, Name: "Conta11", Password: "pw"})
	dbtest.AddPlayer(t, d, dbtest.Player{ID: 100, Name: "V", AccountID: 10})
	dbtest.AddPlayer(t, d, dbtest.Player{ID: 101, Name: "K", AccountID: 11})
	dbtest.AddPlayer(t, d, dbtest.Player{ID: 102, Name: "Outro", AccountID: 11})
}

func TestPlayerDeathRows(t *testing.T) {
	forBackends(t, func(t *testing.T, env envFunc) {
		s, d := env(t)
		deathWorld(t, d)
		now := testNow.Unix()

		if !playerDeath(s, 100, 20, now, []DeathKiller{{PlayerGUID: 101, Last: true, Unjustified: true}}) {
			t.Fatal("PlayerDeath")
		}
		if got := rowsOf(t, d, "SELECT `player_id`, `date`, `level` FROM `player_deaths`", "player_id", "date", "level"); !reflect.DeepEqual(got, []string{"100|1795348800|20"}) {
			t.Errorf("player_deaths = %v", got)
		}
		if got := rowsOf(t, d, "SELECT `death_id`, `final_hit`, `unjustified`, `war` FROM `killers`", "death_id", "final_hit", "unjustified", "war"); !reflect.DeepEqual(got, []string{"1|1|1|0"}) {
			t.Errorf("killers = %v", got)
		}
		if got := rowsOf(t, d, "SELECT `kill_id`, `player_id` FROM `player_killers`", "kill_id", "player_id"); !reflect.DeepEqual(got, []string{"1|101"}) {
			t.Errorf("player_killers = %v", got)
		}
		if n := dbtest.Count(t, d, "SELECT COUNT(*) AS `n` FROM `environment_killers`"); n != 0 {
			t.Errorf("environment_killers = %d, want 0", n)
		}

		killers := []DeathKiller{
			{Environment: "a rat", Last: true},
			{PlayerGUID: 102, Environment: "a demon (Outro)"},
			{PlayerGUID: 101, WarID: 7, Unjustified: false},
			{Environment: "O'Neil \"x\"; DROP TABLE killers; --"},
		}
		if !playerDeath(s, 100, 19, now+60, killers) {
			t.Fatal("PlayerDeath 2")
		}
		if got := rowsOf(t, d, "SELECT `id`, `death_id`, `final_hit`, `unjustified`, `war` FROM `killers` WHERE `death_id` = 2 ORDER BY `id`", "id", "death_id", "final_hit", "unjustified", "war"); !reflect.DeepEqual(got, []string{"2|2|1|0|0", "3|2|0|0|0", "4|2|0|0|7", "5|2|0|0|0"}) {
			t.Errorf("killers for the second death = %v", got)
		}
		if got := rowsOf(t, d, "SELECT `kill_id`, `player_id` FROM `player_killers` WHERE `kill_id` > 1 ORDER BY `kill_id`", "kill_id", "player_id"); !reflect.DeepEqual(got, []string{"3|102", "4|101"}) {
			t.Errorf("player_killers = %v", got)
		}
		if got := rowsOf(t, d, "SELECT `kill_id`, `name` FROM `environment_killers` ORDER BY `kill_id`", "kill_id", "name"); !reflect.DeepEqual(got,
			[]string{"2|a rat", "3|a demon (Outro)", "5|O'Neil \"x\"; DROP TABLE killers; --"}) {
			t.Errorf("environment_killers = %v", got)
		}

		if !playerDeath(s, 100, 18, now+120, nil) {
			t.Fatal("PlayerDeath failed without killers")
		}
		if n := dbtest.Count(t, d, "SELECT COUNT(*) AS `n` FROM `player_deaths`"); n != 3 {
			t.Errorf("deaths = %d", n)
		}
		if n := dbtest.Count(t, d, "SELECT COUNT(*) AS `n` FROM `killers`"); n != 5 {
			t.Errorf("killers = %d", n)
		}
	})
}

func TestPlayerDeathRollsBackWhole(t *testing.T) {
	forBackends(t, func(t *testing.T, env envFunc) {
		s, d := env(t)
		deathWorld(t, d)
		failTrigger(t, d, "environment_fail", "INSERT", "environment_killers", "NEW.`name` = 'failure'")
		ok := playerDeath(s, 100, 20, testNow.Unix(), []DeathKiller{{PlayerGUID: 101, Last: true}, {Environment: "failure"}})
		if ok {
			t.Fatal("PlayerDeath should fail")
		}
		for _, tb := range []string{"player_deaths", "killers", "player_killers", "environment_killers"} {
			if n := dbtest.Count(t, d, "SELECT COUNT(*) AS `n` FROM `"+tb+"`"); n != 0 {
				t.Errorf("%s had %d rows after the failure", tb, n)
			}
		}

		if playerDeath(s, 9999, 20, testNow.Unix(), nil) {
			t.Error("death of a missing player should be rejected")
		}
		mustExec(t, d, "DROP TRIGGER `environment_fail`")
		if !playerDeath(s, 100, 20, testNow.Unix(), []DeathKiller{{Environment: "failure"}}) {
			t.Error("PlayerDeath failed after an earlier failure")
		}
	})
}

func TestGetUnjustifiedDates(t *testing.T) {
	forBackends(t, func(t *testing.T, env envFunc) {
		s, d := env(t)
		deathWorld(t, d)
		now := testNow.Unix()
		day := int64(86400)
		if dates, ok := s.GetUnjustifiedDates(101, now); ok || dates != nil {
			t.Errorf("query with no deaths: %v, %v", dates, ok)
		}
		death := func(victim uint32, at int64, killers ...DeathKiller) {
			t.Helper()
			if !playerDeath(s, victim, 20, at, killers) {
				t.Fatal("PlayerDeath")
			}
		}
		death(100, now-1*day, DeathKiller{PlayerGUID: 101, Last: true, Unjustified: true})
		death(100, now-5*day, DeathKiller{PlayerGUID: 101, Last: true, Unjustified: true})
		death(100, now-30*day, DeathKiller{PlayerGUID: 101, Last: true, Unjustified: true})
		death(100, now-30*day-1, DeathKiller{PlayerGUID: 101, Last: true, Unjustified: true})
		death(100, now-2*day, DeathKiller{PlayerGUID: 101, Last: true, Unjustified: false})
		death(100, now-3*day, DeathKiller{PlayerGUID: 101, Last: true, Unjustified: true, WarID: 4})
		death(100, now-4*day, DeathKiller{PlayerGUID: 102, Last: true, Unjustified: true})
		death(100, now-6*day, DeathKiller{Environment: "a rat", Last: true, Unjustified: true})
		death(100, now-7*day, DeathKiller{PlayerGUID: 101, Environment: "summon", Unjustified: true})
		dates, ok := s.GetUnjustifiedDates(101, now)
		got := map[int64]bool{}
		for _, dt := range dates {
			got[dt] = true
		}
		want := map[int64]bool{now - 1*day: true, now - 5*day: true, now - 30*day: true, now - 7*day: true}
		if !ok || len(dates) != 4 || !reflect.DeepEqual(got, want) {
			t.Errorf("dates for K = %v, %v", dates, ok)
		}
		if dates, ok := s.GetUnjustifiedDates(102, now); !ok || len(dates) != 1 || dates[0] != now-4*day {
			t.Errorf("dates for player 102 = %v, %v", dates, ok)
		}
		if _, ok := s.GetUnjustifiedDates(100, now); ok {
			t.Error("the victim should have no frags")
		}
	})
}

// A load/save round trip must preserve the opaque conditions blob.
func TestConditionsBlobOpaqueRoundTrip(t *testing.T) {
	forBackends(t, func(t *testing.T, env envFunc) {
		s, d := env(t)
		world(t, s, d)
		all := make([]byte, 256)
		for k := range all {
			all[k] = byte(k)
		}
		big := bytes.Repeat([]byte{0x01, 0x00, 0xFF, 0x7F}, 15000)
		cases := map[string][]byte{
			"empty":                       nil,
			"one byte":                    {0},
			"all byte values":             all,
			"end marker without a record": {0xFF},
			"unknown suffix":              {1, 0, 0, 0, 0xFE, 0x01, 0x02, 0x03, 0xFF, 0x00, 0xAA},
			"large blob":                  big,
		}
		for name, blob := range cases {
			rec := fullRecord()
			rec.Conditions = blob
			if !s.SavePlayer(&rec, false, false) {
				t.Fatalf("%s: save", name)
			}
			got, ok := s.LoadPlayer("Heroi", false)
			if !ok || !bytes.Equal(got.Conditions, blob) {
				t.Errorf("%s: loaded %d bytes, want %d", name, len(got.Conditions), len(blob))
			}
			before := rowsOf(t, d, "SELECT `level`, `lastlogin`, `lastip`, `balance`, `vocation` FROM `players` WHERE `id` = 100", "level", "lastlogin", "lastip", "balance", "vocation")
			got.Saving = true
			if !s.SavePlayer(&got, false, false) {
				t.Fatalf("%s: save 2", name)
			}
			if after := rowsOf(t, d, "SELECT `level`, `lastlogin`, `lastip`, `balance`, `vocation` FROM `players` WHERE `id` = 100", "level", "lastlogin", "lastip", "balance", "vocation"); !reflect.DeepEqual(after, before) {
				t.Errorf("%s: loading and saving changed the row: %v to %v", name, before, after)
			}
			if again, _ := s.LoadPlayer("Heroi", false); !bytes.Equal(again.Conditions, blob) {
				t.Errorf("%s: second round trip changed the blob", name)
			}

			if n := dbtest.Count(t, d, "SELECT COUNT(*) AS `n` FROM `players` WHERE `id` = 100 AND `conditions` IS NULL"); n != 0 {
				t.Errorf("%s: conditions NULL", name)
			}
		}
	})
}

// Skip the guild frag branch for tests that only exercise the death rows.
func playerDeath(s *store, guid, level uint32, now int64, killers []DeathKiller) bool {
	ok, _ := s.PlayerDeath(guid, level, now, killers, nil)
	return ok
}
