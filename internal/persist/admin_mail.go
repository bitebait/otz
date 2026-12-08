// SPDX-License-Identifier: GPL-3.0-or-later

package persist

// DefaultTownByName searches undeleted characters across worlds.
func (s *store) DefaultTownByName(name string) (uint32, bool) {
	d := s.db
	comparison, value := accountNameLookup(d, name)
	query := "SELECT `town_id` FROM `players` WHERE `name` " + comparison + " AND `deleted` = 0 LIMIT 1"
	r, _ := d.StoreQuery(query, value)
	if r == nil {
		return 0, false
	}
	defer r.Close()
	return uint32(int32(r.Int("town_id"))), true // getDataInt (int32) becomes a uint32 town ID.
}
