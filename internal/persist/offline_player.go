// SPDX-License-Identifier: GPL-3.0-or-later

package persist

import "github.com/bitebait/otz/internal/enums"

// IsPremium checks free premium, the character's group, and the account balance across worlds.
func (s *store) IsPremium(guid uint32) bool {
	if s.conf().FreePremium {
		return true
	}

	r, _ := s.db.StoreQuery("SELECT `account_id`, `group_id` FROM `players` WHERE `id` = " + u(guid) + " AND `deleted` = 0 LIMIT 1")
	if r == nil {
		return false
	}
	groupID := int32(r.Int("group_id"))
	accountID := uint32(int32(r.Int("account_id")))
	r.Close()

	// Use the online premium flag in place of the original offline mask.
	if s.cfg.Groups != nil && s.cfg.Groups.HasFlag(groupID, enums.PlayerFlag_IsAlwaysPremium) {
		return true
	}

	r, _ = s.db.StoreQuery("SELECT `premdays` FROM `accounts` WHERE `id` = " + u(accountID) + " LIMIT 1")
	if r == nil {
		return false
	}
	defer r.Close()
	return uint32(int32(r.Int("premdays"))) != 0
}

// GetLevel reads the stored level of a nondeleted character regardless of world.
func (s *store) GetLevel(guid uint32) uint32 {
	r, _ := s.db.StoreQuery("SELECT `level` FROM `players` WHERE `id` = " + u(guid) + " AND `deleted` = 0 LIMIT 1")
	if r == nil {
		return 0
	}
	defer r.Close()
	return uint32(int32(r.Int("level")))
}
