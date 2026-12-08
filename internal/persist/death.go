// SPDX-License-Identifier: GPL-3.0-or-later

package persist

import (
	"strconv"

	"github.com/bitebait/otz/internal/db"
)

// GetUnjustifiedDates searches the previous 30 days and preserves the original adjacent SQL tokens.
func (s *store) GetUnjustifiedDates(guid uint32, now int64) ([]int64, bool) {
	q := "SELECT `pd`.`date` FROM `player_killers` pk LEFT JOIN `killers` k ON `pk`.`kill_id` = `k`.`id`" +
		"LEFT JOIN `player_deaths` pd ON `k`.`death_id` = `pd`.`id` WHERE `pk`.`player_id` = " + u(guid) +
		" AND `k`.`unjustified` = 1 AND `pd`.`date` >= " + strconv.FormatInt(now-(30*86400), 10)
	if s.schema.killerWar {
		q += " AND `k`.`war` = 0"
	}
	r, _ := s.db.StoreQuery(q)
	if r == nil {
		return nil, false
	}
	var dates []int64
	forEach(r, func(r db.Result) { dates = append(dates, r.Int("date")) })
	return dates, true
}

// PlayerDeath writes one transaction per death. A frag is saved only if its INSERT and the commit succeed.
func (s *store) PlayerDeath(guid, level uint32, now int64, killers []DeathKiller, frag *GuildKill) (ok, fragSaved bool) {
	tx, err := s.db.NewScope().Begin()
	if err != nil {
		return false, false
	}
	defer tx.Rollback()
	return savePlayerDeath(tx, s.schema.killerWar, guid, level, now, killers, frag)
}

func savePlayerDeath(tx db.Tx, killerWar bool, guid, level uint32, now int64, killers []DeathKiller, frag *GuildKill) (bool, bool) {
	res, err := tx.Exec("INSERT INTO `player_deaths` (`player_id`, `date`, `level`) VALUES (?, ?, ?)", int64(guid), now, int64(level))
	if err != nil {
		return false, false
	}
	deathID := res.LastInsertID()
	for _, k := range killers {
		var res db.ExecResult
		if killerWar {
			res, err = tx.Exec("INSERT INTO `killers` (`death_id`, `final_hit`, `unjustified`, `war`) VALUES (?, ?, ?, ?)",
				deathID, b2i(k.Last), b2i(k.Unjustified), int64(k.WarID))
		} else {
			res, err = tx.Exec("INSERT INTO `killers` (`death_id`, `final_hit`, `unjustified`) VALUES (?, ?, ?)",
				deathID, b2i(k.Last), b2i(k.Unjustified))
		}
		if err != nil {
			return false, false
		}
		killID := res.LastInsertID()
		if k.PlayerGUID != 0 {
			if _, err := tx.Exec("INSERT INTO `player_killers` (`kill_id`, `player_id`) VALUES (?, ?)", killID, int64(k.PlayerGUID)); err != nil {
				return false, false
			}
		}
		if k.Environment != "" {
			if _, err := tx.Exec("INSERT INTO `environment_killers` (`kill_id`, `name`) VALUES (?, ?)", killID, k.Environment); err != nil {
				return false, false
			}
		}
	}
	if frag != nil {
		// Commit the death even if the optional guild_kills INSERT fails.
		_, err := tx.Exec("INSERT INTO `guild_kills` (`guild_id`, `war_id`, `death_id`) VALUES (?, ?, ?)",
			int64(frag.GuildID), int64(frag.WarID), deathID)
		ok := tx.Commit() == nil
		return ok, ok && err == nil
	}
	return tx.Commit() == nil, false
}

func b2i(b bool) int64 {
	if b {
		return 1
	}
	return 0
}
