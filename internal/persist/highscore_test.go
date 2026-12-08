// SPDX-License-Identifier: GPL-3.0-or-later

package persist

import (
	"slices"
	"testing"

	"github.com/bitebait/otz/internal/db"
	"github.com/bitebait/otz/internal/db/dbtest"
)

func TestHighscoreSortsBySkillAndHandlesInvalidNames(t *testing.T) {
	forBackends(t, func(t *testing.T, env envFunc) {
		s, d := env(t)
		dbtest.AddPlayer(t, d, dbtest.Player{ID: 10, AccountID: 1, Name: "Alpha", GroupID: 1, Level: 20})
		dbtest.AddPlayer(t, d, dbtest.Player{ID: 11, AccountID: 1, Name: "Beta", GroupID: 1, Level: 20, WorldID: 7, Deleted: 1})
		mustExec(t, d, "UPDATE players SET maglevel = 10, manaspent = 2, experience = 99 WHERE id IN (10, 11)")
		mustExec(t, d, "UPDATE players SET manaspent = 3, experience = 100 WHERE id = 11")
		mustExec(t, d, "UPDATE player_skills SET value = 25, count = 22 WHERE player_id IN (10, 11)")
		mustExec(t, d, "UPDATE player_skills SET count = 23 WHERE player_id = 11")
		for skill := uint16(0); skill < 9; skill++ {
			value := uint32(25)
			switch skill {
			case 7:
				value = 10
			case 8:
				value = 20
			}
			if got := s.Highscore(skill, 1); !slices.Equal(got, []HighscoreEntry{{"Beta", value}}) {
				t.Errorf("skill %d: %v", skill, got)
			}
		}
		mustExec(t, d, "UPDATE players SET name = '' WHERE id = 11")
		if got := s.Highscore(8, 1); len(got) != 0 {
			t.Errorf("empty name counts toward LIMIT: %v", got)
		}
		if got := s.Highscore(8, 2); !slices.Equal(got, []HighscoreEntry{{"Alpha", 20}}) {
			t.Errorf("top two should skip the empty name: %v", got)
		}
		mustExec(t, d, "UPDATE players SET name = ? WHERE id = 11", "Beta\x00resto")
		if got := s.Highscore(8, 1); !slices.Equal(got, []HighscoreEntry{{"Beta", 20}}) {
			t.Errorf("leaderboard name should end at the first NUL: %#v", got)
		}
		mustExec(t, d, "UPDATE players SET name = ? WHERE id = 11", "\x00Beta")
		if got := s.Highscore(8, 1); len(got) != 0 {
			t.Errorf("name truncated to empty counts toward LIMIT: %v", got)
		}
		mustExec(t, d, "UPDATE players SET level = -1 WHERE id = 10")
		if got := s.Highscore(8, 3); !slices.Contains(got, HighscoreEntry{"Alpha", ^uint32(0)}) {
			t.Errorf("unexpected level conversion: %v", got)
		}
		if got := s.Highscore(8, -1); (len(got) > 0) != (d.Engine() == db.EngineSQLite) {
			t.Errorf("negative LIMIT by database engine: %v", got)
		}
		mustExec(t, d, "DROP TABLE player_skills")
		if len(s.Highscore(0, 3)) != 0 || len(s.Highscore(8, 3)) == 0 {
			t.Error("one failed query should not affect the other skills")
		}
	})
}
