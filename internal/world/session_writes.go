// SPDX-License-Identifier: GPL-3.0-or-later

package world

import (
	"errors"
	"fmt"
	"slices"

	"github.com/bitebait/otz/internal/persist"
)

const maxPendingSessionWrites = 256

type sessionWrites struct {
	pending    []sessionMutation
	issued     uint64
	current    uint64
	completing bool
	scheduled  bool
	inFlight   *saveJob
	drain      func(error)
	presence   map[uint32]*sessionPresence
	retried    bool
	departures map[uint32][]*Player
	preparing  *Player
	owners     map[durableKey]bool
	log        sessionLogger
}

type sessionPresence struct {
	id      persist.SessionWriteID
	name    string
	visible bool
	target  persist.PresenceWrite
	err     error
}

type sessionMutation struct {
	reserved bool
	order    uint64
	id       persist.SessionWriteID
	payload  persist.SessionPayload
	prepare  func() persist.SessionPayload
	finish   func(persist.WorldSaveResult)
}

// StoreOnlineRecord schedules the record write and returns its completion to the game queue.
func (g *Game) StoreOnlineRecord(record persist.RecordWrite, done func()) bool {
	return g.enqueueSessionWrite(sessionMutation{reserved: true, payload: record, finish: func(persist.WorldSaveResult) {
		done()
	}})
}

func (g *Game) enqueueSessionWrite(write sessionMutation) bool {
	s := &g.saves.session
	if g.saves.ordered == nil || g.saves.failure != nil || !write.reserved && !s.completing && len(s.pending) >= maxPendingSessionWrites {
		return false
	}
	index := len(s.pending)
	if s.completing {
		write.order = s.current
		index = 0
		for index < len(s.pending) && s.pending[index].order <= write.order {
			index++
		}
	} else {
		write.order = g.nextSessionOrder()
	}
	s.pending = slices.Insert(s.pending, index, write)
	if !s.scheduled {
		s.scheduled = g.queue.PostCompletion(func() {
			s.scheduled = false
			g.pumpSessionWrites()
		})
	}
	if !s.scheduled {
		s.pending = slices.Delete(s.pending, index, index+1)
	}
	return s.scheduled
}

func (g *Game) nextSessionOrder() uint64 {
	g.saves.session.issued++
	return g.saves.session.issued
}

func (g *Game) sessionWritesBefore(cut uint64) bool {
	s := &g.saves.session
	return s.inFlight != nil && s.current <= cut || len(s.pending) != 0 && s.pending[0].order <= cut
}

func (g *Game) pumpSessionWrites() {
	s := &g.saves.session
	if s.inFlight != nil || g.saves.inFlight != nil || g.rentReserved() || g.luaSaveBusy() {
		return
	}
	for {
		if g.startPendingWorldSave() {
			return
		}
		if r := g.saves.rentRound; r != nil && !g.sessionWritesBefore(r.order) {
			if r.next != nil {
				g.nextRent(r, r.next)
			}
			return
		}
		if len(s.pending) == 0 {
			break
		}
		write := s.pending[0]
		s.pending[0] = sessionMutation{}
		s.pending = s.pending[1:]
		if g.saves.failure != nil {
			write.finish(persist.WorldSaveResult{Outcome: persist.WorldSaveIndeterminate, Err: g.saves.failure})
			continue
		}
		job := &saveJob{done: make(chan struct{})}
		s.inFlight, s.current = job, write.order
		if write.prepare != nil {
			write.payload = write.prepare()
			if write.payload == nil {
				g.publishSessionResult(write, persist.WorldSaveResult{Outcome: persist.WorldSaveRolledBack})
				g.wakeAdmissions()
				continue
			}
		}
		write.id.Sequence = g.nextSaveID()
		g.saves.active.Store(job)
		g.submitSessionWrite(job, write.id, write.payload, func() {
			if job.result.Outcome == persist.WorldSaveIndeterminate {
				g.reportSaveFailure(job)
			} else {
				g.saves.active.CompareAndSwap(job, nil)
			}
			g.publishSessionResult(write, job.result)
			g.pumpSessionWrites()
			g.wakeAdmissions()
		})
		return
	}
	g.finishSessionDrain()
}

func (g *Game) publishSessionResult(write sessionMutation, result persist.WorldSaveResult) {
	s := &g.saves.session
	s.completing = true
	write.finish(result)
	s.completing = false
	s.inFlight = nil
	// Finish callbacks observe the write while it is still in flight. Recompute after it is cleared.
	g.recomputeDrains()
}

func (g *Game) drainSessionWrites(done func(error)) {
	g.saves.session.drain = done
	g.saves.session.retried = false
	g.pumpSessionWrites()
}

func (g *Game) finishSessionDrain() {
	s := &g.saves.session
	if s.drain == nil || g.saves.rentRound != nil {
		return
	}
	if g.saves.failure == nil && !s.retried {
		s.retried = true
		for _, presence := range s.presence {
			g.enqueuePresence(presence, func() {})
		}
		if len(s.pending) > 0 {
			return
		}
	}
	var err error
	for _, presence := range s.presence {
		err = errors.Join(err, presence.err)
	}
	drain := s.drain
	s.drain = nil
	result := errors.Join(g.saves.failure, err)
	g.observeSessionDrain(result)
	if g.queue == nil {
		drain(result)
	} else {
		g.queue.PostCompletion(func() { drain(result) })
	}
}

func (g *Game) writePlayerPresence(p *Player, visible bool) {
	g.writePlayerPresenceThen(p, visible, func() {})
}

func (g *Game) writePlayerPresenceThen(p *Player, visible bool, done func()) {
	if g.Players == nil {
		done()
		return
	}
	if g.saves.ordered == nil {
		if !g.Players.UpdateOnlineStatus(p.guid, visible) {
			g.log.Error("Failed to update player online status", "player", p.name, "online", visible)
		}
		done()
		return
	}
	var count uint16
	for _, other := range g.playerOrder {
		if other.guid != p.guid || other.IsRemoved() {
			continue
		}
		if (other == p && visible || other != p && !other.IsGhost()) && count != ^uint16(0) {
			count++
		}
	}
	writes := &g.saves.session
	if writes.presence == nil {
		writes.presence = make(map[uint32]*sessionPresence)
	}
	presence := &sessionPresence{
		id:      persist.SessionWriteID{GUID: p.guid, AccountID: p.authAccountID, Generation: uint64(p.id)},
		name:    p.name,
		visible: visible,
		target:  persist.PresenceWrite{Online: count},
	}
	writes.presence[p.guid] = presence
	if g.barrierOn() {
		g.holdTicketPresence(p)
	}
	if !g.enqueuePresence(presence, done) {
		g.finishPresence(presence, persist.WorldSaveResult{Outcome: persist.WorldSaveRolledBack, Err: persist.ErrSessionWriterFull})
		done()
	}
}

func (g *Game) enqueuePresence(presence *sessionPresence, done func()) bool {
	return g.enqueueSessionWrite(sessionMutation{id: presence.id, payload: presence.target, finish: func(result persist.WorldSaveResult) {
		g.finishPresence(presence, result)
		done()
	}})
}

func (g *Game) finishPresence(presence *sessionPresence, result persist.WorldSaveResult) {
	if g.barrierOn() {
		if p := g.playerByGUID(presence.id.GUID); p != nil {
			g.releaseTicketPresence(p, result.Outcome)
		}
	}
	guid := presence.id.GUID
	writes := &g.saves.session
	if writes.presence[guid] != presence {
		return
	}
	if result.Outcome == persist.WorldSaveCommitted {
		delete(writes.presence, guid)
		return
	}
	presence.err = fmt.Errorf("update player %d presence: %w", guid, saveResultError(result))
	logger, name, visible, err := g.log, presence.name, presence.visible, presence.err
	writes.log.write(func() {
		if result.Outcome != persist.WorldSaveIndeterminate {
			logSaveFailure(logger, result) // Indeterminate results are reported when the write completes.
		}
		logger.Error("Failed to update player online status", "player", name, "online", visible, "error", err)
	})
}
