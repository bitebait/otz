// SPDX-License-Identifier: GPL-3.0-or-later

package world

// retainPublished keeps a ticket visible after its record is retired.
// A viewer is removed with its connection. A player is removed by the session index.
func (g *Game) retainPublished(ticket *admissionTicket, playerID uint32, client SessionClient) {
	b := g.barrier
	b.publishedIDs[ticket.id] = playerID
	if client != nil {
		b.publishedClients[client] = ticket.id
		return
	}
	b.publishedBySession[playerID] = append(b.publishedBySession[playerID], ticket.id)
}

// forgetViewerClient drops one cast viewer. The ticket record is often already gone, so the connection is the key.
func (g *Game) forgetViewerClient(client SessionClient) {
	delete(g.castViewers, client)
	if !g.barrierOn() || client == nil {
		return
	}
	if id := g.barrier.publishedClients[client]; id != 0 {
		delete(g.barrier.publishedClients, client)
		if g.barrier.publishedIDs[id] == 0 {
			delete(g.barrier.publishedIDs, id)
		}
	}
	ticket := g.ticketFor(client)
	if ticket == nil {
		return
	}
	ticket.removed = true
	g.settleTicket(ticket)
}
