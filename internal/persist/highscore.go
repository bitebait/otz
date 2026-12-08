// SPDX-License-Identifier: GPL-3.0-or-later

package persist

import "github.com/bitebait/otz/internal/db"

// Highscore reads the leading characters for the selected skill or progression category.
func (s *store) Highscore(skill uint16, top int32) []HighscoreEntry {
	var column, query string
	switch {
	case skill < 7:
		column = "value"
		query = "SELECT `player_skills`.`value`, `players`.`name` FROM `player_skills`,`players` WHERE `player_skills`.`skillid`=" + u(uint32(skill)) +
			" AND `player_skills`.`player_id`=`players`.`id` ORDER BY `player_skills`.`value` DESC, `player_skills`.`count` DESC"
	case skill == 7:
		column = "maglevel"
		query = "SELECT `maglevel`, `name` FROM `players` ORDER BY `maglevel` DESC, `manaspent` DESC"
	case skill == 8:
		column = "level"
		query = "SELECT `level`, `name` FROM `players` ORDER BY `level` DESC, `experience` DESC"
	default:
		return nil
	}
	// LIMIT is int32 in config. SQLite accepts negative values, while MySQL rejects them.
	r, _ := s.db.StoreQuery(query + " LIMIT " + i(top))
	var entries []HighscoreEntry
	if r != nil {
		forEach(r, func(r db.Result) {
			// Both original drivers construct std::string from a NUL-terminated char*.
			if name := cstr(r.String("name")); name != "" {
				entries = append(entries, HighscoreEntry{Name: name, Value: uint32(int32(r.Int(column)))})
			}
		})
	}
	return entries
}
