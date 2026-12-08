// SPDX-License-Identifier: GPL-3.0-or-later

package boot

import (
	"fmt"
	"os"
	"os/signal"
	"sync"
	"syscall"

	"github.com/bitebait/otz/internal/world"
)

var (
	setConsoleCtrlHandler = syscall.NewLazyDLL("kernel32.dll").NewProc("SetConsoleCtrlHandler")
	consoleCtrlHandler    = syscall.NewCallback(handleConsoleCtrl)
	consoleSignalsMu      sync.Mutex
	consoleSignals        = make(map[chan<- os.Signal]struct{})
)

func notifySignals(c chan<- os.Signal) (func(), error) {
	consoleSignalsMu.Lock()
	defer consoleSignalsMu.Unlock()
	if len(consoleSignals) == 0 {
		ok, _, err := setConsoleCtrlHandler.Call(consoleCtrlHandler, 1)
		if ok == 0 {
			return nil, fmt.Errorf("register console control handler: %w", err)
		}
	}
	signal.Notify(c, os.Interrupt, syscall.SIGTERM)
	consoleSignals[c] = struct{}{}
	return func() {
		consoleSignalsMu.Lock()
		delete(consoleSignals, c)
		if len(consoleSignals) == 0 {
			setConsoleCtrlHandler.Call(consoleCtrlHandler, 0)
		}
		consoleSignalsMu.Unlock()
		signal.Stop(c)
	}, nil
}

func handleConsoleCtrl(event uint32) uintptr {
	// Consume Ctrl+Break before Go translates it to os.Interrupt.
	if event != syscall.CTRL_BREAK_EVENT {
		return 0
	}
	consoleSignalsMu.Lock()
	defer consoleSignalsMu.Unlock()
	if len(consoleSignals) == 0 {
		return 0
	}
	for c := range consoleSignals {
		select {
		case c <- syscall.SIGQUIT:
		default:
		}
	}
	return 1
}

func (s *Server) handleSignal(sig os.Signal) {
	switch sig {
	case os.Interrupt, syscall.SIGTERM:
		s.Shutdown()
	case syscall.SIGQUIT:
		s.Queue.Post(func() { s.Game.SetGameStateNow(world.GAMESTATE_SHUTDOWN) })
	}
}
