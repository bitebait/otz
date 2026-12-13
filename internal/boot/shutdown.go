// SPDX-License-Identifier: GPL-3.0-or-later

package boot

import (
	"context"
	"os"

	"github.com/bitebait/otz/internal/script"
)

// Close drains queued work and releases the remaining server resources.
func (s *Server) Close() {
	s.closeOnce.Do(func() {
		s.lifecycleMu.Lock()
		s.closing = true
		s.metrics.markStopping()
		queueDone := s.queueDone
		s.lifecycleMu.Unlock()

		if queueDone != nil {
			s.Shutdown()
			s.Queue.Stop() // refuse new work now; the accepted tasks and the final cut still run
			<-queueDone
		}
		s.stopServices()
		if queueDone == nil {
			if s.Queue != nil {
				if s.Game != nil {
					s.Queue.Post(s.Game.StopAdmissions)
				}
				s.Queue.Shutdown()
				s.Queue.Run()
			} else if s.Game != nil {
				s.Game.StopAdmissions()
			}
		}
		if s.Game != nil {
			_ = s.Game.DrainAdmissions(context.Background())
			_ = s.Game.WaitForWorldPersistence()
			s.Game.CloseWorldWriter()
		}
		_ = s.metrics.Close()
		s.metricsQueue.Store(nil)
		s.metricsScripts.Store(nil)
		s.metricsGame.Store(nil)
		s.metricsServices.Store(nil)
		s.releaseWorld()
		s.closeScriptRuntime()
		if s.DB != nil {
			_ = s.DB.Close()
		}
		if s.runfile != "" {
			_ = os.WriteFile(s.runfile, nil, 0o644) // runfile marker
		}
		if s.Logger != nil {
			s.Logger.SetOutputHook(nil)
			s.Logger.Close()
		}
		if s.Game != nil {
			s.Game.Map = nil
		}
	})
}

func (s *Server) stopServices() {
	if s.admin != nil {
		s.admin.Shutdown()
	}
	if s.Services != nil {
		s.Services.Stop()
		s.Services.Wait()
	}
}

func (s *Server) releaseWorld() {
	if s.Game != nil {
		s.Game.CloseChat()
		s.Game.ReleaseSpawnsAndRaids()
		s.Game.Monsters = nil
	}
	s.Monsters, s.modMonsters = nil, nil
	s.Spawns, s.Raids, s.modSpawns, s.modRaids = nil, nil, nil, nil
	s.Npcs = nil
}

func (s *Server) closeScriptRuntime() {
	if s.Scripts != nil {
		s.Scripts.CloseManager() // Manager VM and its timers
		s.Scripts.CloseRaidVM()
		s.Scripts.CloseCreatureAndGlobalEvents()
		if s.Scripts.TalkActions != nil {
			s.Scripts.TalkActions.Close()
		}
		if s.Scripts.Spells != nil {
			s.Scripts.Spells.Close()
		}
		if s.Scripts.Actions != nil {
			s.Scripts.Actions.Interface().Close()
		}
		if s.Scripts.MoveEvents != nil {
			s.Scripts.MoveEvents.Interface().Close()
		}
		if s.Scripts.Weapons != nil {
			s.Scripts.Weapons.Interface().Close()
		}
		script.NewHooks(s.Scripts).ResetNPCVM()
		s.Scripts.DiscardCombatRegistry()
	}
}
