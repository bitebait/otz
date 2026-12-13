// SPDX-License-Identifier: GPL-3.0-or-later

package world

import (
	"time"

	"github.com/bitebait/otz/internal/config"
	"github.com/bitebait/otz/internal/dispatch"
)

// The held reconnect stays on the queue until its own callback. Closing the fence does not stop it.
func (g *Game) scheduleBarrierReconnect(a *admissionAttempt, p *Player) {
	if a.holdReconnect || a.replacing || !g.cfgBool(config.ReplaceKickOnLogin) || !g.replacementAllowed(a.client, p) {
		g.refuseAdmission(a, loginDuplicate)
		return
	}
	var event dispatch.EventID
	event = g.addEvent(time.Second, func() {
		if a.reconnect != event || g.admissions == nil || g.admissions.pending[a.client] != a {
			return
		}
		a.reconnect = 0
		a.holdReconnect = false
		live := g.livePlayer(a.liveID)
		if live != p || p.client == nil || p.client == a.client || !g.replacementAllowed(a.client, p) || g.replacementBlocked(a.req, a.client) {
			g.discardAttempt(a)
			return
		}
		if !g.finishBarrierReplacement(p, a.client, a.req) {
			g.discardAttempt(a)
			return
		}
		a.published = true
		g.endAdmission(a)
		g.pumpAdmissions()
	})
	if event == 0 {
		g.refuseAdmission(a, loginNotLoaded)
		return
	}
	a.reconnect = event
	a.holdReconnect = true
	a.result = nil
}

func (g *Game) scheduleDirectBarrierReconnect(p *Player, req LoginRequest, client GameClient) {
	if !g.cfgBool(config.ReplaceKickOnLogin) || !g.replacementAllowed(client, p) {
		client.DisconnectClient(0x14, loginDuplicate)
		return
	}
	b := g.barrier
	if b.direct[p.id] != nil {
		client.DisconnectClient(0x14, loginDuplicate)
		return
	}
	hold := &directReplacement{player: p.id, owner: p.client, client: client, req: req}
	var event dispatch.EventID
	event = g.addEvent(time.Second, func() {
		if b.direct[p.id] != hold || hold.event != event {
			return
		}
		delete(b.direct, p.id)
		live := g.livePlayer(hold.player)
		if live == nil || live.client != hold.owner || !g.replacementAllowed(hold.client, live) || g.replacementBlocked(hold.req, hold.client) {
			return
		}
		g.finishBarrierReplacement(live, hold.client, hold.req)
	})
	if event == 0 {
		client.DisconnectClient(0x14, loginNotLoaded)
		return
	}
	hold.event = event
	b.direct[p.id] = hold
}

// finishBarrierReplacement transfers the owner, publishes and disconnects the old client
// before this queue pass returns.
func (g *Game) finishBarrierReplacement(p *Player, client GameClient, req LoginRequest) bool {
	if !g.publicationAllowed(client, p) {
		return false
	}
	old := p.client
	if old == nil || old == client {
		return false
	}
	g.chatRemoveUserFromAllChannels(p)
	g.publishLoginFrame(p, req, client)
	old.Disconnect()
	return true
}

// replacementBlocked keeps the current session when the new attempt can no longer be published.
func (g *Game) replacementBlocked(req LoginRequest, client GameClient) bool {
	if g.loginPersistenceFailed() || admissionTransportClosing(client) {
		return true
	}
	return admissionEnded(req, client)
}

func (g *Game) discardAttempt(a *admissionAttempt) {
	if g.admissions == nil || g.admissions.pending[a.client] != a {
		return
	}
	g.endAdmission(a)
	g.pumpAdmissions()
}
