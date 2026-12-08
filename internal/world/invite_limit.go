// SPDX-License-Identifier: GPL-3.0-or-later

package world

import "github.com/bitebait/otz/internal/enums"

func (p *Player) inviteBlocked() bool {
	if p.g.cfg().WorldShield().InviteExhaustMs > 0 && p.inviteCooldownUntil > p.g.now() {
		p.SendCancelMessage(enums.RET_YOUHAVETOWAIT)
		return true
	}
	return false
}

func (p *Player) markInvite() {
	if window := p.g.cfg().WorldShield().InviteExhaustMs; window > 0 {
		p.inviteCooldownUntil = p.g.now() + int64(window)
	}
}
