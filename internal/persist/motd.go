// SPDX-License-Identifier: GPL-3.0-or-later

package persist

import "strconv"

// LoadMotd returns the latest stored server message and its revision.
func (s *store) LoadMotd() (int32, string, bool) {
	r, _ := s.db.StoreQuery("SELECT `id`, `text` FROM `server_motd` WHERE `world_id` = " + s.worldID() + " ORDER BY `id` DESC LIMIT 1")
	if r == nil {
		return 0, "", false
	}
	defer r.Close()
	return int32(r.Int("id")), r.String("text"), true
}

// SaveMotd stores a new server message with the supplied revision.
func (s *store) SaveMotd(id int32, text string) bool {
	_, err := s.db.Exec("INSERT INTO `server_motd` (`id`, `world_id`, `text`) VALUES (?, ?, ?)", int64(id), int64(s.cfg.WorldID), text)
	return err == nil
}

// LoadRecord reads the stored peak player count.
func (s *store) LoadRecord() (uint32, bool) {
	r, _ := s.db.StoreQuery("SELECT `record` FROM `server_record` WHERE `world_id` = " + strconv.FormatInt(int64(s.cfg.WorldID), 10) + " ORDER BY `timestamp` DESC LIMIT 1")
	if r == nil {
		return 0, false
	}
	defer r.Close()
	return uint32(r.Int("record")), true
}
