// SPDX-License-Identifier: GPL-3.0-or-later

package world

import (
	"time"

	"github.com/bitebait/otz/internal/config"
	"github.com/bitebait/otz/internal/enums"
)

// PlayerUnknownByte handles an unrecognized game opcode reported for a session.
func (g *Game) PlayerUnknownByte(pid uint32, client SessionClient) {
	g.assertOnQueue("PlayerUnknownByte")
	if !g.IsCurrentPlayerClient(pid, client) {
		return
	}
	cfg := g.cfg()
	if cfg == nil || !cfg.Bool(config.BanUnknownBytes) || g.Moderation == nil {
		return
	}
	p := g.PlayerByID(pid)
	if !g.Moderation.ApplyUnknownByteBan(p.accountID, p.guid, g.nowSeconds(),
		cfg.Number(config.WarningsToFinalban), cfg.Number(config.WarningsToDeletion),
		cfg.Number(config.BanLength), cfg.Number(config.FinalbanLength)) {
		return
	}

	p.SendTextMessage(enums.MSG_INFO_DESCR, "You have been banished.")
	g.addMagicEffect(p.Position(), uint8(enums.MAGIC_EFFECT_WRAPS_GREEN))
	g.addEvent(time.Second, func() {
		if g.IsCurrentPlayerClient(pid, client) {
			g.KickPlayer(pid, false)
		}
	})
}
