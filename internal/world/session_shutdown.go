// SPDX-License-Identifier: GPL-3.0-or-later

package world

import (
	"errors"
	"time"
)

// BeginShutdownPersistence drains accepted writes before the final full world save.
// A monster file read that the daily save has not applied is cancelled here, before the
// shutdown state is published, because this path does not go through setGameState.
func (g *Game) BeginShutdownPersistence(done func(error)) {
	g.dropMonsterPrep()
	if g.saves.ordered == nil {
		done(g.ShutdownPersistence(false))
		return
	}
	g.saves.shuttingDown = true
	g.saves.globalRent = false
	g.putState(GAMESTATE_SHUTDOWN)
	g.stopGlobalEvents()
	firstRent := g.saves.rentRound
	g.drainSessionWrites(func(err error) {
		if firstRent != nil {
			err = errors.Join(err, g.saves.rentError)
		}
		if g.saves.failure != nil {
			done(err)
			return
		}
		native := g.saves.nativePending
		if native && !g.saves.eventRan {
			g.saves.eventRan = true
			if g.Scripts != nil {
				g.Scripts.GlobalShutdown()
			}
			g.traceStep("shutdown:event")
		}
		g.shutdownSessionPlayers(g.OnlinePlayers(), nil, func(failed []string) {
			g.finishShutdownSessions(native, err, failedPlayersError(failed), done)
		})
	})
}

func (g *Game) shutdownSessionPlayers(players []*Player, failed []string, done func([]string)) {
	if len(players) == 0 || g.saves.failure != nil {
		done(failed)
		return
	}
	p := players[0]
	next := func() {
		if !p.IsRemoved() {
			failed = append(failed, p.Name())
		}
		g.shutdownSessionPlayers(players[1:], failed, done)
	}
	if !p.IsRemoved() {
		displayEffect := p.client != nil
		if g.Scripts != nil && !g.Scripts.OnLogout(p, true) {
			displayEffect = false
		}
		if !p.IsRemoved() && g.queueDeparture(p, departureLogout, displayEffect, func(removed bool) {
			if removed && p.client != nil {
				client := p.client
				g.ClientDetached(p.id, client)
				p.ReleaseClient(client)
			}
			g.queue.PostCompletion(next)
		}) {
			return
		}
	}
	g.queue.PostCompletion(next)
}

// players reports the logouts whose save failed. The final cut stores those players, so it only counts
// when the cut fails too.
func (g *Game) finishShutdownSessions(native bool, previous, players error, done func(error)) {
	g.drainSessionWrites(func(err error) {
		if g.saves.failure != nil {
			done(errors.Join(previous, err))
			return
		}
		cut := func(rentErr error) {
			job := g.startWorldSave(saveRequest{accepted: time.Now()})
			job.finish = func(saveErr error) {
				if native {
					g.traceStep("shutdown:save")
				}
				if saveErr == nil {
					players = nil
				}
				done(errors.Join(previous, players, err, rentErr, saveErr))
			}
		}
		if !native || g.saves.rentPaid {
			cut(nil)
			return
		}
		g.saves.rentPaid = true
		g.traceStep("shutdown:kick")
		onRent := func(rentErr error) {
			g.traceStep("shutdown:payHouses")
			if g.saves.failure != nil {
				done(errors.Join(previous, players, err, rentErr, g.saves.failure))
				return
			}
			cut(rentErr)
		}
		if g.saves.rentStore == nil {
			g.payHouses()
			onRent(nil)
			return
		}
		g.startRent([]rentRequest{{done: onRent}})
	})
}
