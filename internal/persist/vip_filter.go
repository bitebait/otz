// SPDX-License-Identifier: GPL-3.0-or-later

package persist

import "github.com/bitebait/otz/internal/enums"

// vipFilter loads up to limit+1 entries for compatibility with r3777 saves.
// PlayerAddVIP rejects additions when the list size is already >= limit.
type vipFilter struct {
	self    uint32
	limit   uint32
	limited bool
	seen    map[uint32]struct{}
	list    []uint32
}

func newVIPFilter(self, limit uint32, limited bool) *vipFilter {
	return &vipFilter{self: self, limit: limit, limited: limited, seen: map[uint32]struct{}{}}
}

func (f *vipFilter) add(guid uint32) bool {
	if guid == f.self {
		return false
	}
	if f.limited && uint32(len(f.list)) > f.limit {
		return false
	}
	if _, dup := f.seen[guid]; dup {
		return false
	}
	f.seen[guid] = struct{}{}
	f.list = append(f.list, guid)
	return true
}

// vipLimit uses the original group and premium rules. A missing limit provider
// leaves the list uncapped.
func (s *store) vipLimit(rec *PlayerRecord) (uint32, bool) {
	c := s.conf()
	g, ok := c.Groups.(GroupVIPLimits)
	if !ok {
		return 0, false
	}
	premium := c.FreePremium || c.Groups.HasFlag(rec.GroupID, enums.PlayerFlag_IsAlwaysPremium) || rec.PremiumDays != 0
	limit, known := g.MaxVips(rec.GroupID, premium, c.VIPDefaultLimit, c.VIPDefaultPremiumLimit)
	if !known {
		return uint32(c.VIPDefaultLimit), true
	}
	return limit, true
}
