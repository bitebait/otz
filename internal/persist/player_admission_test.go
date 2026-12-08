// SPDX-License-Identifier: GPL-3.0-or-later

package persist

import (
	"context"
	"errors"
	"reflect"
	"strings"
	"testing"

	"github.com/bitebait/otz/internal/db"
	"github.com/bitebait/otz/internal/db/dbtest"
)

// admissionWorld fills player 100 (account 10) with every table the login reads.
func admissionWorld(t *testing.T, d db.DB, depotRows int) {
	t.Helper()
	houseWorld(t, d)
	mustExec(t, d, "INSERT INTO `guild_ranks` (`guild_id`, `name`, `level`) VALUES (1, 'Leader', 3)")
	mustExec(t, d, "UPDATE `players` SET `level` = 55, `experience` = 123456, `conditions` = ?, `description` = ' in a test', "+
		"`balance` = 77, `rank_id` = (SELECT MAX(`id`) FROM `guild_ranks`), `guildnick` = 'nick', `lastip` = 16777343, `save` = 1 WHERE `id` = 100", []byte{1, 2, 0, 3})
	mustExec(t, d, "INSERT INTO `guild_wars` (`guild_id`, `enemy_id`, `status`) VALUES (1, 2, 1), (2, 1, 4), (1, 2, 0)")
	mustExec(t, d, "UPDATE `player_skills` SET `value` = 33, `count` = 12345 WHERE `player_id` = 100 AND `skillid` = 2")
	mustExec(t, d, "INSERT INTO `player_spells` (`player_id`, `name`) VALUES (100, 'exura'), (100, 'exori')")
	mustExec(t, d, "INSERT INTO `player_storage` (`player_id`, `key`, `value`) VALUES (100, 9, 'nine'), (100, 3, 'three')")
	mustExec(t, d, "INSERT INTO `account_viplist` (`account_id`, `world_id`, `player_id`) VALUES (10, 0, 101), (10, 0, 102)")
	mustExec(t, d, "INSERT INTO `player_viplist` (`player_id`, `vip_id`) VALUES (100, 101)")
	mustExec(t, d, "INSERT INTO `player_items` (`player_id`, `sid`, `pid`, `itemtype`, `count`, `attributes`) VALUES "+
		"(100, 101, 1, 2480, 1, ?), (100, 102, 2, 2160, 3, ''), (100, 103, 101, 2148, 5, ?), (100, 104, 101, 2152, 7, ?), "+
		"(100, 105, 999, 2148, 1, ''), (100, 110, 3, 2000, 1, ''), (100, 111, 110, 2148, 9, ?)",
		[]byte{4, 5}, []byte("deep"), []byte{}, []byte("leaf"))
	for start := 0; start < depotRows; start += 200 {
		var rows []string
		var args []any
		for i := start; i < min(start+200, depotRows); i++ {
			pid := 101 + (i-40)/3
			switch {
			case i < 40:
				pid = i
			case i >= depotRows-30:
				pid = 100 + i
			}
			rows = append(rows, "(100, ?, ?, ?, ?, ?)")
			args = append(args, 101+i, pid, 2148+i%7, 1+i%100, []byte{byte(i), byte(i >> 8)})
		}
		mustExec(t, d, "INSERT INTO `player_depotitems` (`player_id`, `sid`, `pid`, `itemtype`, `count`, `attributes`) VALUES "+strings.Join(rows, ", "), args...)
	}
}

func TestPlayerAdmissionMatchesLegacy(t *testing.T) {
	forBackends(t, func(t *testing.T, env envFunc) {
		for _, rows := range []int{0, 170, 2022} {
			t.Run(itoa64(int64(rows)), func(t *testing.T) {
				s, src := env(t)
				admissionWorld(t, src.(db.DB), rows)
				req := AdmissionRequest{AccountID: 10, GUID: 100, Name: "Dono"}
				legacy, found, err := s.ReadPlayer("Dono", false)
				if err != nil || !found || legacy.Password == "" {
					t.Fatalf("legacy read = %v, %t, %v", legacy.Password, found, err)
				}
				legacy.Password = ""
				got, found, err := s.LoadAdmission(t.Context(), req)
				if err != nil || !found {
					t.Fatalf("admission read = %t, %v", found, err)
				}
				if !reflect.DeepEqual(got, legacy) {
					t.Fatalf("admission image differs from the legacy reader:\n got %+v\nwant %+v", got, legacy)
				}
				if rows != 0 && len(got.Depots) == 0 || got.Level != 55 || len(got.Wars) != 2 || len(got.Storage) != 2 {
					t.Fatalf("fixture did not reach the image: depots %d level %d wars %d storage %d", len(got.Depots), got.Level, len(got.Wars), len(got.Storage))
				}
				light, _, _ := s.ReadPlayer("Dono", true)
				pre, found, err := s.PreloadAdmission(t.Context(), req)
				if err != nil || !found || !reflect.DeepEqual(pre, light) {
					t.Fatalf("preload = %+v, %t, %v; want %+v", pre, found, err, light)
				}
			})
		}
	})
}

func TestPlayerAdmissionIdentityFilters(t *testing.T) {
	forBackends(t, func(t *testing.T, env envFunc) {
		s, src := env(t)
		d := src.(db.DB)
		admissionWorld(t, d, 0)
		for name, req := range map[string]AdmissionRequest{
			"other account": {AccountID: 11, GUID: 100, Name: "Dono"},
			"renamed":       {AccountID: 10, GUID: 100, Name: "Antigo"},
			"deleted":       {AccountID: 10, GUID: 102, Name: "Excluido"},
			"other world":   {AccountID: 10, GUID: 103, Name: "Mundo1"},
			"unknown guid":  {AccountID: 10, GUID: 999, Name: "Dono"},
		} {
			for _, read := range []func(context.Context, AdmissionRequest) (PlayerRecord, bool, error){s.PreloadAdmission, s.LoadAdmission} {
				if rec, found, err := read(t.Context(), req); found || err != nil || !reflect.DeepEqual(rec, PlayerRecord{}) {
					t.Errorf("%s = %+v, %t, %v", name, rec, found, err)
				}
			}
		}
		mustExec(t, d, "UPDATE `players` SET `name` = 'Novo' WHERE `id` = 100")
		if _, found, err := s.LoadAdmission(t.Context(), AdmissionRequest{AccountID: 10, GUID: 100, Name: "Dono"}); found || err != nil {
			t.Fatalf("renamed during the wait: %t, %v", found, err)
		}
	})
}

func TestPlayerAdmissionRefusesGuildOfAnotherWorld(t *testing.T) {
	forBackends(t, func(t *testing.T, env envFunc) {
		s, src := env(t)
		d := src.(db.DB)
		admissionWorld(t, d, 0)
		mustExec(t, d, "UPDATE `guilds` SET `name` = 'Moved', `world_id` = 1 WHERE `id` = 1")
		legacy, found, err := s.ReadPlayer("Dono", false)
		if err != nil || !found || legacy.GuildID != 1 || legacy.RankID == 0 {
			t.Fatalf("legacy reader dropped the link: %+v, %t, %v", legacy, found, err)
		}
		req := AdmissionRequest{AccountID: 10, GUID: 100, Name: "Dono"}
		rec, found, err := s.LoadAdmission(t.Context(), req)
		if !errors.Is(err, ErrGuildOtherWorld) || !found || !reflect.DeepEqual(rec, PlayerRecord{}) {
			t.Fatalf("admission = %+v, %t, %v; want a typed error and no image", rec, found, err)
		}
		if _, found, err := s.PreloadAdmission(t.Context(), req); err != nil || !found {
			t.Fatalf("preload does not read the guild: %t, %v", found, err)
		}
		const link = "SELECT `rank_id` AS n FROM `players` WHERE `id` = 100"
		if got := dbtest.Count(t, d, link); got != int64(legacy.RankID) {
			t.Fatalf("rank_id = %d after the refused load, want %d", got, legacy.RankID)
		}
	})
}

func TestPlayerAdmissionOwnsItsValue(t *testing.T) {
	s, src := env(t)
	admissionWorld(t, src.(db.DB), 170)
	req := AdmissionRequest{AccountID: 10, GUID: 100, Name: "Dono"}
	first, _, err := s.LoadAdmission(t.Context(), req)
	if err != nil {
		t.Fatal(err)
	}
	second, _, err := s.LoadAdmission(t.Context(), req)
	if err != nil {
		t.Fatal(err)
	}
	first.Conditions[0] = 99
	first.Inventory[0].Attrs[0] = 99
	first.Depots[0].Attrs[0] ^= 0xff
	first.Spells[0], first.VIP[0], first.Storage[0].Value = "x", 0, "x"
	first.Wars[0].Guild = 99
	clean, _, _ := s.ReadPlayer("Dono", false)
	clean.Password = ""
	if !reflect.DeepEqual(second, clean) {
		t.Fatalf("a mutated image leaked into another load:\n got %+v\nwant %+v", second, clean)
	}
}

func TestPlayerAdmissionCancelsDuringRead(t *testing.T) {
	s, src := env(t)
	d := src.(db.DB)
	admissionWorld(t, d, 170)
	req := AdmissionRequest{AccountID: 10, GUID: 100, Name: "Dono"}
	release, _ := cancelDuringLock(t, src, func(ctx context.Context) error {
		_, _, err := s.LoadAdmission(ctx, req)
		return err
	})
	release()
	rec, found, err := s.LoadAdmission(t.Context(), req)
	if err != nil || !found || rec.Level != 55 {
		t.Fatalf("read after the cancelled one = %+v, %t, %v", rec.Level, found, err)
	}
}

func TestAdmissionSnapshotIsRepeatableAndReadOnlyMySQL(t *testing.T) {
	_, src := mysqlEnv(t)
	d := src.(db.DB)
	houseWorld(t, d)
	snapshot, err := db.BeginReadSnapshotContext(t.Context(), src.NewScope())
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = snapshot.Rollback() }()
	const level = "SELECT `level` AS n FROM `players` WHERE `id` = 100"
	before := dbtest.Count(t, snapshot, level)
	mustExec(t, d, "UPDATE `players` SET `level` = `level` + 10 WHERE `id` = 100")
	if after := dbtest.Count(t, snapshot, level); after != before {
		t.Fatalf("snapshot saw a later commit: %d then %d", before, after)
	}
	if _, err := snapshot.Exec("UPDATE `players` SET `level` = 1 WHERE `id` = 100"); err == nil {
		t.Fatal("a read snapshot accepted a write")
	}
}
