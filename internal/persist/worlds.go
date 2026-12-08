// SPDX-License-Identifier: GPL-3.0-or-later

package persist

import "github.com/bitebait/otz/internal/db"

// WorldCharacter identifies a character and its destination world for distributed login.
type WorldCharacter struct {
	Name    string
	WorldID uint32
}

// LoadWorldCharacters reads active characters across worlds for the distributed login server.
func LoadWorldCharacters(d db.DB, accountID uint32) []WorldCharacter {
	r, _ := d.StoreQuery("SELECT `name`, `world_id` FROM `players` WHERE `account_id` = ? AND `deleted` = 0", accountID)
	if r == nil {
		return nil
	}
	var characters []WorldCharacter
	forEach(r, func(r db.Result) {
		characters = append(characters, WorldCharacter{
			Name:    r.String("name"),
			WorldID: uint32(int32(r.Int("world_id"))), // getDataInt (int32) becomes a uint32 server ID.
		})
	})
	return characters
}
