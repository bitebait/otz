// SPDX-License-Identifier: GPL-3.0-or-later

// Only the game queue mutates runtime state.

package world

import (
	"time"

	"github.com/bitebait/otz/internal/config"
	"github.com/bitebait/otz/internal/enums"
)

func (g *Game) scheduleGlobalSave() {
	h, m := g.cfgNum(config.GlobalsaveH), g.cfgNum(config.GlobalsaveM)
	if !g.cfgBool(config.GlobalsaveEnabled) || h < 1 || h > 24 || m < 0 || m > 59 {
		return
	}
	now := g.localTime()
	const minutesPerDay = 24 * 60
	saveMinute := (h*60 + m) % minutesPerDay
	nowMinute := int32(now.Hour()*60 + now.Minute())
	minutesUntilSave := (saveMinute - nowMinute + minutesPerDay) % minutesPerDay
	if minutesUntilSave <= 5 {
		g.setGameState(GAMESTATE_CLOSING)
		g.globalSaveMsg = [3]bool{minutesUntilSave <= 4, minutesUntilSave <= 2, minutesUntilSave == 0}
		if minutesUntilSave == 4 || minutesUntilSave == 2 {
			g.saveEvent = g.addEvent(time.Minute, g.prepareGlobalSave)
			return
		}
		g.prepareGlobalSave()
		return
	}
	g.saveEvent = g.addEvent(time.Duration(minutesUntilSave-5)*time.Minute, g.prepareGlobalSave)
}

func (g *Game) prepareGlobalSave() {
	switch {
	case !g.globalSaveMsg[0]:
		g.setGameState(GAMESTATE_CLOSING)
		g.globalSaveMsg[0] = true
		g.broadcastMessage("Server is going down for a global save within 5 minutes. Please logout.", enums.MSG_STATUS_WARNING)
		g.addEvent(120000*time.Millisecond, g.prepareGlobalSave) // Two minutes in milliseconds.
	case !g.globalSaveMsg[1]:
		g.globalSaveMsg[1] = true
		g.broadcastMessage("Server is going down for a global save within 3 minutes. Please logout.", enums.MSG_STATUS_WARNING)
		g.addEvent(120000*time.Millisecond, g.prepareGlobalSave) // Two minutes in milliseconds.
	case !g.globalSaveMsg[2]:
		g.globalSaveMsg[2] = true
		g.broadcastMessage("Server is going down for a global save in one minute, please logout!", enums.MSG_STATUS_WARNING)
		g.addEvent(60000*time.Millisecond, g.prepareGlobalSave) // One minute in milliseconds.
	default:
		g.globalSave()
	}
}

func (g *Game) globalSave() {
	closeServer := g.cfgBool(config.ShutdownAtGlobalsave)
	if closeServer || g.saves.rentStore != nil {
		g.setGameState(GAMESTATE_CLOSING)
	}
	if g.Scripts != nil {
		g.Scripts.GlobalSave()
	}
	g.traceStep("globalsave:event")
	if closeServer {
		g.postTask(func() { g.setGameState(GAMESTATE_SHUTDOWN) })
		return
	}
	if g.saves.rentStore == nil {
		g.postTask(func() { g.setGameState(GAMESTATE_CLOSED) })
	}
	if g.cfgBool(config.CleanMapAtGlobalsave) {
		g.cleanMapEx()
	}
	g.traceStep("globalsave:cleanMap")
	if g.saves.rentStore == nil {
		g.payHouses()
		g.finishGlobalSave()
		return
	}
	g.saves.globalRent, g.saves.globalRentFailed = true, false
	g.requestRent(func(err error) {
		if g.curState() == GAMESTATE_SHUTDOWN {
			return
		}
		if err != nil {
			g.saves.globalRentFailed = true
			g.log.Error("Global save rent failed", "error", err)
			done := func(saveErr error) {
				if saveErr != nil {
					g.log.Error("Global save recovery failed", "error", saveErr)
				}
			}
			if g.saves.ordered != nil {
				g.requestWorldSaveThen(false, done)
			} else {
				done(g.saveWorldNow(false))
			}
			return
		}
		g.finishGlobalSave()
	})
}

func (g *Game) finishGlobalSave() {
	if g.curState() == GAMESTATE_SHUTDOWN {
		return
	}
	if g.saves.ordered != nil && g.saves.rentStore != nil {
		g.recordGlobalSaveMaintenance()
		if g.curState() == GAMESTATE_SHUTDOWN {
			return
		}
		g.beginPreparedMonsterReload()
		return
	}
	g.saves.globalRent, g.saves.globalRentFailed = false, false
	g.recordGlobalSaveMaintenance()
	g.reloadInfo(RELOAD_ALL, 0)
	g.finishGlobalSaveAfterReload()
}

func (g *Game) recordGlobalSaveMaintenance() {
	g.traceStep("globalsave:payHouses")
	if g.Moderation != nil {
		g.Moderation.ClearTemporials()
	}
	if g.cfgBool(config.InitPremiumUpdate) {
		g.updatePremiumDays()
	}
}

func (g *Game) finishGlobalSaveAfterReload() {
	if g.curState() == GAMESTATE_SHUTDOWN {
		return
	}
	g.traceStep("globalsave:reload")
	for i := range g.globalSaveMsg {
		g.globalSaveMsg[i] = false
	}
	g.addEvent(86100000*time.Millisecond, g.prepareGlobalSave) // 23 hours 55 minutes in milliseconds.
	if g.saves.ordered != nil && g.saves.rentStore != nil {
		g.postTask(func() {
			g.saves.reopenAfterClose = true
			g.setGameState(GAMESTATE_CLOSED)
		})
		return
	}
	if g.saves.rentStore != nil {
		g.postTask(func() { g.setGameState(GAMESTATE_CLOSED) })
	}
	g.postTask(func() {
		if g.saves.writer == nil || g.curState() == GAMESTATE_CLOSED && g.saves.closedOK {
			g.setGameState(GAMESTATE_NORMAL)
		}
	})
}
