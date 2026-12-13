// SPDX-License-Identifier: GPL-3.0-or-later

package world

import (
	"log"
	"slices"

	"github.com/bitebait/otz/internal/enums"
	"github.com/bitebait/otz/internal/persist"
)

type departureMode uint8

const (
	departureLogout departureMode = iota
	departureVoluntary
	departureDeath
	departureRejected
)

func (mode departureMode) isLogout() bool {
	return mode == departureLogout || mode == departureVoluntary
}

func (s *sessionWrites) departureScheduled(p *Player) bool {
	return slices.Contains(s.departures[p.guid], p)
}

func (s *sessionWrites) departureBlocked(p *Player) bool {
	return p.appearancePending || s.departureScheduled(p) || s.owners[durableKey{id: p.guid}]
}

func (g *Game) queueDeparture(p *Player, mode departureMode, effect bool, done func(bool)) bool {
	s := &g.saves.session
	if p.shopClosing || s.departureScheduled(p) {
		return false
	}
	var tp persist.TransferPlayer
	prepare := func() (persist.TransferPlayer, bool) {
		if p.IsRemoved() || p.tile == nil {
			return tp, false
		}
		lastLogout := p.lastLogout
		if mode != departureDeath {
			p.loginPos, lastLogout = p.Position(), g.nowSeconds()
		}
		s.preparing = p
		closed := p.closeLogoutShop()
		if closed {
			p.closeLogoutTradeAndParty()
		}
		s.preparing = nil
		if !closed {
			return tp, false
		}
		tp = p.logoutRecord(lastLogout)
		if mode == departureDeath {
			tp.Record.LoginPos = p.loginPos
		}
		return tp, g.Players != nil
	}
	complete := func(outcome persist.WorldSaveOutcome) {
		finish := func(removed bool) {
			p.loggingOut = false
			players := s.departures[p.guid]
			players = slices.DeleteFunc(players, func(other *Player) bool { return other == p })
			if len(players) == 0 {
				delete(s.departures, p.guid)
			} else {
				s.departures[p.guid] = players
			}
			done(removed)
		}
		saved := outcome == persist.WorldSaveCommitted
		if p.IsRemoved() || p.tile == nil {
			finish(p.IsRemoved())
			return
		}
		if !saved {
			name := p.name
			s.log.write(func() { log.Printf("Error while saving player: %s.", name) })
			if mode.isLogout() {
				p.SendCancelMessage(enums.RET_NOTPOSSIBLE)
				finish(false)
				return
			}
			g.keepOrphan(p, tp)
			if outcome == persist.WorldSaveIndeterminate {
				finish(false)
				return
			}
		} else {
			rec := tp.Record
			p.loginPos, p.lastLogout = rec.LoginPos, rec.LastLogout
			p.health, p.mana = rec.Health, rec.Mana
		}
		if mode.isLogout() && effect && !p.IsGhost() {
			g.addMagicEffect(p.Position(), magicEffectPoff)
		}
		p.finishLogoutThen(func() {
			if mode == departureRejected && effect && !p.IsGhost() {
				g.addMagicEffect(p.Position(), magicEffectPoff)
			}
			if mode.isLogout() && p.client != nil {
				if client, ok := p.client.(interface{ DisconnectLogout() }); ok && mode == departureVoluntary {
					client.DisconnectLogout()
				} else {
					p.client.Disconnect()
				}
			}
			if p.IsRemoved() || p.tile == nil {
				finish(p.IsRemoved())
				return
			}
			// Removal callbacks still need to see the player.
			p.loggingOut = false
			finish(g.removePlacedCreature(&p.Creature))
		})
	}
	if !g.queueOwnerTransfer(p.guid, p.authAccountID, p.id, true, prepare, complete) {
		return false
	}
	if s.departures == nil {
		s.departures = make(map[uint32][]*Player)
	}
	s.departures[p.guid] = append(s.departures[p.guid], p)
	p.loggingOut = mode.isLogout()
	return true
}

// LoggingOut reports a player whose logout save has not completed. Scripts see that player as already gone.
func (c *Creature) LoggingOut() bool { return c.player != nil && c.player.loggingOut }

func (g *Game) queueOwnerTransfer(guid, accountID, generation uint32, reserved bool, snapshot func() (persist.TransferPlayer, bool), done func(persist.WorldSaveOutcome)) bool {
	id := persist.SessionWriteID{GUID: guid, AccountID: accountID, Generation: uint64(generation)}
	prepare := func() (persist.TransferBatch, error) {
		player, ok := snapshot()
		if !ok {
			return persist.TransferBatch{}, nil
		}
		batch := persist.TransferBatch{Players: []persist.TransferPlayer{player}}
		if err := g.closeBatch(&batch, nil); err != nil {
			return persist.TransferBatch{}, err
		}
		if len(batch.Players) > 1 || len(batch.Houses) != 0 {
			for i := range batch.Players {
				batch.Players[i].Record.Mode = persist.PlayerSaveFull
			}
		}
		return batch, nil
	}
	return g.queueSessionTransfer(id, reserved, prepare, done)
}

func (g *Game) queueSessionTransfer(id persist.SessionWriteID, reserved bool, prepare func() (persist.TransferBatch, error), done func(persist.WorldSaveOutcome)) bool {
	var batch persist.TransferBatch
	var epoch uint64
	write := sessionMutation{
		id: id, reserved: reserved,
		prepare: func() persist.SessionPayload {
			var err error
			batch, err = prepare()
			if err != nil {
				failure := err
				g.saves.session.log.write(func() { g.log.Error("Durable links cannot be saved", "error", failure) })
				return nil
			}
			if len(batch.Players)+len(batch.Houses) == 0 {
				return nil
			}
			batch.Options = g.saveOptions()
			epoch = g.saves.durable.links.epoch
			g.saves.session.owners = batchKeys(&batch)
			g.invalidateTransferAdmissions(batch)
			g.invalidateTransferHouses(batch.Houses)
			return batch
		},
		finish: func(result persist.WorldSaveResult) {
			if result.Outcome == persist.WorldSaveCommitted {
				g.settleTransferred(&batch, g.saves.session.owners, epoch)
			}
			g.saves.session.owners = nil
			g.invalidateTransferAdmissions(batch)
			done(result.Outcome)
		},
	}
	return g.enqueueSessionWrite(write)
}

func (g *Game) invalidateTransferAdmissions(batch persist.TransferBatch) {
	for _, player := range batch.Players {
		g.admissionWrote(player.Record.GUID)
		g.admissionWroteAccount(player.Record.AccountID)
	}
}

func (g *Game) sessionOwnerReserved(key durableKey) bool {
	if !key.house {
		s := &g.saves.session
		if len(s.departures[key.id]) != 0 && (s.preparing == nil || s.preparing.guid != key.id) {
			return true
		}
	}
	_, reserved := g.saves.session.owners[key]
	return reserved
}

func (g *Game) sessionPlayerReserved(p *Player) bool {
	return p != nil && (p.appearancePending || g.sessionOwnerReserved(durableKey{id: p.guid}))
}

func (g *Game) sessionAccountReserved(id uint32) bool {
	for _, players := range g.saves.session.departures {
		if slices.ContainsFunc(players, func(player *Player) bool { return player.authAccountID == id }) {
			return true
		}
	}
	return false
}
