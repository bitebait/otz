// SPDX-License-Identifier: GPL-3.0-or-later

package persist

import (
	"fmt"

	"github.com/bitebait/otz/internal/db"
	"github.com/bitebait/otz/internal/tools"
)

func (s *store) readHouseStateRows(r db.Result) []HouseState {
	var rows []HouseState
	forEach(r, func(r db.Result) {
		rows = append(rows, HouseState{
			ID:          uint32(r.Int("id")),
			Owner:       uint32(r.Int("owner")),
			Warnings:    uint32(r.Int("warnings")),
			LastWarning: r.Int("lastwarning"),
			PaidUntil:   r.Int("paid"),
			// getDataInt examines only the low 32 bits of clear.
			Clear: int32(r.Int("clear")) != 0,
		})
	})
	return rows
}

func (s *store) houseStateQuery() string {
	return "SELECT * FROM `houses` WHERE `world_id` = " + s.worldID()
}

func (s *store) allHouseListsQuery() string {
	return "SELECT `house_id`, `listid`, `list` FROM `house_lists` WHERE `world_id` = " + s.worldID()
}

func collectAllHouseLists(r db.Result) map[uint32][]HouseAccessList {
	lists := make(map[uint32][]HouseAccessList)
	if r != nil {
		forEach(r, func(r db.Result) {
			id := uint32(r.Int("house_id"))
			lists[id] = append(lists[id], HouseAccessList{ListID: uint32(r.Int("listid")), Text: r.String("list")})
		})
	}
	return lists
}

// LoadHouseState uses the configured int32 world ID, as loadHouses does.
func (s *store) LoadHouseState(_ uint32) ([]HouseState, bool) {
	r, _ := s.db.StoreQuery(s.houseStateQuery())
	if r == nil {
		return nil, false
	}
	return s.readHouseStateRows(r), true
}

// ReadHouseState reads ownership and rent state for houses in the configured world.
func (s *store) ReadHouseState(_ uint32) ([]HouseState, error) {
	r, err := s.db.StoreQuery(s.houseStateQuery())
	if err != nil {
		return nil, fmt.Errorf("read house state: %w", err)
	}
	if r == nil {
		return nil, nil
	}
	return s.readHouseStateRows(r), nil
}

// LoadHouseLists uses the configured world ID and an unsigned 32-bit house ID.
func (s *store) LoadHouseLists(_ uint32, houseID uint32) ([]HouseAccessList, bool) {
	r, _ := s.db.StoreQuery("SELECT `listid`, `list` FROM `house_lists` WHERE `house_id` = " + u(houseID) + " AND `world_id` = " + s.worldID())
	if r == nil {
		return nil, false
	}
	var lists []HouseAccessList
	forEach(r, func(r db.Result) {
		lists = append(lists, HouseAccessList{ListID: uint32(r.Int("listid")), Text: r.String("list")})
	})
	return lists, true
}

// LoadAllHouseLists groups stored access lists by house ID for the current world.
func (s *store) LoadAllHouseLists(_ uint32) (map[uint32][]HouseAccessList, bool) {
	r, err := s.db.StoreQuery(s.allHouseListsQuery())
	if err != nil {
		return nil, false
	}
	return collectAllHouseLists(r), true
}

// ReadAllHouseLists reads grouped access lists while preserving any query error.
func (s *store) ReadAllHouseLists(_ uint32) (map[uint32][]HouseAccessList, error) {
	r, err := s.db.StoreQuery(s.allHouseListsQuery())
	if err != nil {
		return nil, fmt.Errorf("read house lists: %w", err)
	}
	if r == nil {
		return nil, nil
	}
	return collectAllHouseLists(r), nil
}

// GetGUIDByName resolves a name to a character ID and stored spelling.
func (s *store) GetGUIDByName(name string, multiworld bool) (uint32, string, bool) {
	s.nameChange.RLock()
	defer s.nameChange.RUnlock()
	hit, status, err := s.ResolvePlayerName(name, tools.NameSourceInternal, multiworld)
	if err != nil || status != tools.NameFound {
		return 0, "", false
	}
	if !multiworld {
		s.cacheLocalGUID(hit.GUID, hit.Canonical)
	}
	return hit.GUID, hit.Canonical, true
}

// GetGuildIDByName resolves a guild name within the configured world.
func (s *store) GetGuildIDByName(name string) (uint32, bool) {
	d := s.db
	comparison, value := accountNameLookup(d, name)
	r, _ := d.StoreQuery("SELECT `id` FROM `guilds` WHERE `name` "+comparison+" AND `world_id` = "+s.worldID()+" LIMIT 1", value)
	if r == nil {
		return 0, false
	}
	defer r.Close()
	return uint32(r.Int("id")), true
}

// GetGuildNameByID resolves the display name of a guild within the configured world.
func (s *store) GetGuildNameByID(guildID uint32) (string, bool) { return s.GetGuildByID(guildID) }

// GetRankIDByName resolves a rank name within a single guild.
func (s *store) GetRankIDByName(guildID uint32, name string) uint32 {
	d := s.db
	comparison, value := accountNameLookup(d, name)
	r, _ := d.StoreQuery("SELECT `id` FROM `guild_ranks` WHERE `guild_id` = "+u(guildID)+" AND `name` "+comparison+" LIMIT 1", value)
	if r == nil {
		return 0
	}
	defer r.Close()
	return uint32(r.Int("id"))
}
