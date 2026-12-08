// SPDX-License-Identifier: GPL-3.0-or-later

//go:build unix

package boot

import (
	"os"
	"os/signal"
	"syscall"

	"github.com/bitebait/otz/internal/world"
)

func notifySignals(c chan<- os.Signal) (func(), error) {
	signal.Notify(c, syscall.SIGINT, syscall.SIGTERM, syscall.SIGQUIT, syscall.SIGUSR1, syscall.SIGUSR2,
		syscall.SIGHUP, syscall.SIGCONT, syscall.SIGTRAP)
	return func() { signal.Stop(c) }, nil
}

func (s *Server) handleSignal(sig os.Signal) {
	switch sig {
	case syscall.SIGINT, syscall.SIGTERM:
		s.Shutdown()
	case syscall.SIGQUIT:
		s.Queue.Post(func() { s.Game.SetGameStateNow(world.GAMESTATE_SHUTDOWN) })
	case syscall.SIGUSR1:
		s.Queue.Post(func() { s.Game.SetGameStateNow(world.GAMESTATE_CLOSED) })
	case syscall.SIGUSR2:
		s.Queue.Post(func() { s.Game.SetGameStateNow(world.GAMESTATE_NORMAL) })
	case syscall.SIGHUP:
		s.Queue.Post(func() { s.Game.SaveServer(false) })
	case syscall.SIGCONT:
		s.Queue.Post(s.Game.ReloadAllNow)
	case syscall.SIGTRAP:
		s.Queue.Post(func() { s.Game.CleanMap() })
	}
}
