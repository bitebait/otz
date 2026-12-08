// SPDX-License-Identifier: GPL-3.0-or-later

package persist

import (
	"math"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/bitebait/otz/internal/db"
)

// Schemas that share db_version 26 still differ on killers.war.
func TestDeathRecordFollowsWarColumn(t *testing.T) {
	const version = "26"
	for _, tc := range []struct {
		name    string
		withWar bool
	}{
		{name: "column absent", withWar: false},
		{name: "column present", withWar: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			d := openDeathDB(t)
			for _, q := range deathTablesSQL(tc.withWar) {
				mustExec(t, d, q)
			}
			mustExec(t, d, "INSERT INTO `server_config` (`config`, `value`) VALUES ('db_version', '"+version+"')")
			s := New(d, testConfig())
			if s.schema.killerWar != tc.withWar {
				t.Fatalf("killerWar = %v, want %v", s.schema.killerWar, tc.withWar)
			}
			now := testNow.Unix()
			warKill := DeathKiller{PlayerGUID: 101, Last: true, Unjustified: true, WarID: 4}
			if ok, _ := s.PlayerDeath(100, 20, now, []DeathKiller{warKill}, nil); !ok {
				t.Fatal("PlayerDeath")
			}
			if n := countQuery(t, d, "SELECT COUNT(*) AS `n` FROM `player_deaths`"); n != 1 {
				t.Fatalf("player_deaths = %d, want 1", n)
			}
			if tc.withWar {
				if got := queryString(t, d, "SELECT `war` FROM `killers`"); got != "4" {
					t.Fatalf("war = %q, want 4", got)
				}
				plain := DeathKiller{PlayerGUID: 101, Last: true, Unjustified: true}
				if ok, _ := s.PlayerDeath(100, 20, now-10, []DeathKiller{plain}, nil); !ok {
					t.Fatal("PlayerDeath war 0")
				}
				dates, ok := s.GetUnjustifiedDates(101, now+1)
				if !ok || len(dates) != 1 || dates[0] != now-10 {
					t.Fatalf("dates = %v, %v; the war row must stay out", dates, ok)
				}
				return
			}
			if typ, err := d.ColumnType("killers", "war"); err != nil || typ != "" {
				t.Fatalf("war type = %q, %v", typ, err)
			}
			dates, ok := s.GetUnjustifiedDates(101, now+1)
			if !ok || len(dates) != 1 || dates[0] != now {
				t.Fatalf("dates = %v, %v", dates, ok)
			}
		})
	}
}

func deathTablesSQL(withWar bool) []string {
	war := ""
	if withWar {
		war = ", `war` INTEGER NOT NULL DEFAULT 0"
	}
	return []string{
		"CREATE TABLE `server_config` (`config` VARCHAR(35) NOT NULL, `value` VARCHAR(255) NOT NULL)",
		"CREATE TABLE `player_deaths` (`id` INTEGER PRIMARY KEY, `player_id` INTEGER NOT NULL, `date` INTEGER NOT NULL, `level` INTEGER NOT NULL)",
		"CREATE TABLE `killers` (`id` INTEGER PRIMARY KEY, `death_id` INTEGER NOT NULL, `final_hit` INTEGER NOT NULL DEFAULT 0, `unjustified` INTEGER NOT NULL DEFAULT 0" + war + ")",
		"CREATE TABLE `player_killers` (`kill_id` INTEGER NOT NULL, `player_id` INTEGER NOT NULL)",
	}
}

func openDeathDB(t *testing.T) db.Source {
	t.Helper()
	file := filepath.Join(t.TempDir(), "death.s3db")
	if err := os.WriteFile(file, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	h, err := db.Open(db.Options{Type: "sqlite", File: file})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { h.Close() })
	return h
}

func countQuery(t *testing.T, d db.DB, q string) int64 {
	t.Helper()
	r, err := d.StoreQuery(q)
	if err != nil || r == nil {
		t.Fatalf("%s: %v", q, err)
	}
	defer r.Close()
	return r.Int("n")
}

func queryString(t *testing.T, d db.DB, q string) string {
	t.Helper()
	r, err := d.StoreQuery(q)
	if err != nil || r == nil {
		t.Fatalf("%s: %v", q, err)
	}
	defer r.Close()
	return r.String("war")
}

func TestUnjustifiedDate(t *testing.T) {
	s, d := env(t)
	deathWorld(t, d)
	date := int64(math.MaxInt32) + 60
	if ok, _ := s.PlayerDeath(100, 20, date, []DeathKiller{{PlayerGUID: 101, Last: true, Unjustified: true}}, nil); !ok {
		t.Fatal("death write failed")
	}
	if dates, ok := s.GetUnjustifiedDates(101, date); !ok || !slices.Equal(dates, []int64{date}) {
		t.Fatalf("unjustified death dates = %v, %t", dates, ok)
	}
}
