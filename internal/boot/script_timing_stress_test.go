// SPDX-License-Identifier: GPL-3.0-or-later

//go:build stress

package boot

import (
	"testing"
	"time"

	"github.com/bitebait/otz/internal/dispatch"
	"github.com/bitebait/otz/internal/otbm"
)

type worldClockObserver struct {
	*dispatch.Queue
	worldTime func() int32
	ticks     chan<- int32
}

func (s worldClockObserver) AddEvent(delay time.Duration, task dispatch.Task) dispatch.EventID {
	return s.Queue.AddEvent(delay, func() {
		before := s.worldTime()
		task()
		if advance := s.worldTime() - before; advance != 0 {
			select {
			case s.ticks <- advance:
			default:
			}
		}
	})
}

func TestWorldLightClockAdvancesOnWallClock860(t *testing.T) {
	ticks := make(chan int32, 1)
	env := newReservedEnv(t, "")
	env.opts.beforeLoadSpawns = func(s *Server, _ *otbm.Header) {
		s.Game.SetEventScheduler(worldClockObserver{Queue: s.Queue, worldTime: s.Game.WorldTime, ticks: ticks})
	}
	s, done := startRun(t, env)
	stopTestRun(t, s, done)
	select {
	case advance := <-ticks:
		if advance != 4 {
			t.Fatalf("world clock advanced by %d minutes, want 4", advance)
		}
	case <-time.After(12 * time.Second):
		t.Fatal("world clock did not advance after a light tick")
	}
}

func TestApocalypseWaveSequenceOnWallClock860(t *testing.T) {
	checkApocalypseWaveSequence860(t, true)
}

func TestApocalypseWavesOnWallClock860(t *testing.T) {
	checkApocalypseWaves860(t, true)
}

func TestHouseBedKickOnWallClock860(t *testing.T) {
	t.Run("binary", func(t *testing.T) { testHouseBedKickAndRelog(t, "true", true) })
	t.Run("relational", func(t *testing.T) { testHouseBedKickAndRelog(t, "false", true) })
}

func TestDeathPenaltyBanDisconnectOnWallClock860(t *testing.T) {
	checkDeathPenaltyBanDisconnect860(t, true)
}
