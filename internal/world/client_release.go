// SPDX-License-Identifier: GPL-3.0-or-later

package world

func (p *Player) indexClient() {
	g := p.g
	if p.client != nil {
		if g.playersByClient == nil {
			g.playersByClient = make(map[SessionClient]*Player)
		}
		g.playersByClient[p.client] = p
	}
}

func (p *Player) unindexClient() {
	g := p.g
	if g.playersByClient[p.client] == p {
		delete(g.playersByClient, p.client)
		delete(g.statements, p.client)
	}
	p.seenStatementIDs = nil
}

func (p *Player) setClient(client GameClient) {
	p.unindexClient()
	p.client = client
	if p.listed {
		p.indexClient()
	}
}

// ReleaseClient detaches the player's client when it still owns the session.
func (p *Player) ReleaseClient(client SessionClient) {
	if p == nil || client == nil {
		return
	}
	p.g.assertOnQueue("ReleaseClient")
	if p.client != client {
		return
	}
	if p.cast.active {
		p.closeCast()
	}
	p.setClient(nil)
	if p.IsRemoved() {
		p.discard()
	}
}
