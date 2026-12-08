// SPDX-License-Identifier: GPL-3.0-or-later

package boot

import "github.com/bitebait/otz/internal/persist"

var _ persist.GroupVIPLimits = (*groupFlags)(nil)

// Group max depot/VIP limits resolved via Groups::getGroup(group_id).
func (a *groupFlags) MaxVips(id int32, premium bool, vipDefault, vipDefaultPremium int32) (uint32, bool) {
	g := a.group(id)
	if g == nil {
		return 0, false
	}
	return g.MaxVips(premium, vipDefault, vipDefaultPremium), true
}
