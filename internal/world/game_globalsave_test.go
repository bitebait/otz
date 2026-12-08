// SPDX-License-Identifier: GPL-3.0-or-later

package world

import (
	"fmt"
	"io"
	"log/slog"
	"slices"
	"testing"
	"time"

	"github.com/bitebait/otz/internal/config"
	"github.com/bitebait/otz/internal/enums"
)

func TestGlobalSaveSchedule(t *testing.T) {
	const dayMinutes = 24 * 60
	for _, tc := range []struct {
		name         string
		enabled      bool
		hour, minute int32
		from, to     int
		second       int
	}{
		{"midnight", true, 24, 0, dayMinutes - 6, dayMinutes + 1, 59},
		{"after_midnight", true, 24, 3, dayMinutes - 3, dayMinutes + 4, 59},
		{"morning", true, 8, 0, 8*60 - 6, 8*60 + 1, 0},
		{"disabled", false, 8, 0, 8*60 - 5, 8*60 - 5, 0},
		{"zero", true, 0, 0, 0, 0, 0},
		{"negative_hour", true, -1, 0, 0, 0, 0},
		{"above_max_hour", true, 25, 0, 0, 0, 0},
		{"negative_minute", true, 24, -1, 0, 0, 0},
		{"above_max_minute", true, 24, 60, 0, 0, 0},
	} {
		for clockMinute := tc.from; clockMinute <= tc.to; clockMinute++ {
			t.Run(fmt.Sprintf("%s/%02d-%02d", tc.name, clockMinute%dayMinutes/60, clockMinute%60), func(t *testing.T) {
				checkGlobalSaveSchedule(t, tc.enabled, tc.hour, tc.minute, clockMinute%dayMinutes, tc.second)
			})
		}
	}
}

func checkGlobalSaveSchedule(t *testing.T, enabled bool, hour, minute int32, nowMinute, second int) {
	t.Helper()
	const dayMinutes = 24 * 60
	cfg, _ := (&config.Config{}).WithBool(config.GlobalsaveEnabled, enabled)
	cfg, _ = cfg.WithBool(config.ShutdownAtGlobalsave, true)
	cfg, _ = cfg.WithNumber(config.GlobalsaveH, hour)
	cfg, _ = cfg.WithNumber(config.GlobalsaveM, minute)

	g := NewGame(nil, slog.New(slog.NewTextHandler(io.Discard, nil)))
	g.Config = cfg
	g.loc = time.FixedZone("Local clock", 5*3600+30*60)
	start := time.Date(2026, 11, 23, nowMinute/60, nowMinute%60, second, 0, g.loc).UnixMilli()
	scheduler := &vsched{now: start}
	g.sched, g.Now = scheduler, func() int64 { return scheduler.now }
	client := &recClient{}
	g.playerOrder = []*Player{g.newPlayer("Observer", client)}
	saves := 0
	g.trace = func(step string) {
		if step == "globalsave:event" {
			saves++
		}
	}
	g.scheduleGlobalSave()

	if !enabled || hour < 1 || hour > 24 || minute < 0 || minute > 59 {
		if len(scheduler.evs) != 0 || len(scheduler.tasks) != 0 || len(client.events()) != 0 ||
			saves != 0 || g.GameState() != GAMESTATE_NORMAL || g.globalSaveMsg != [3]bool{} {
			t.Fatal("disabled or invalid schedule changed the world")
		}
		return
	}

	saveMinute := (int(hour)%24)*60 + int(minute)
	if saveMinute < nowMinute {
		saveMinute += dayMinutes
	}
	remaining := saveMinute - nowMinute
	wantState := GAMESTATE_NORMAL
	if remaining <= 5 {
		wantState = GAMESTATE_CLOSING
	}
	wantFlags := [3]bool{remaining <= 5, remaining <= 3, remaining <= 1}
	if g.GameState() != wantState || g.globalSaveMsg != wantFlags {
		t.Fatalf("initial state = %v, flags = %v, want %v and %v", g.GameState(), g.globalSaveMsg, wantState, wantFlags)
	}

	warnings := []struct {
		minutes int
		text    string
	}{
		{5, "Server is going down for a global save within 5 minutes. Please logout."},
		{3, "Server is going down for a global save within 3 minutes. Please logout."},
		{1, "Server is going down for a global save in one minute, please logout!"},
	}
	runAt := func(minutes int) {
		t.Helper()
		if minutes == 0 {
			return
		}
		due := start + int64(minutes)*time.Minute.Milliseconds()
		if len(scheduler.evs) != 1 {
			t.Fatalf("want one event at +%d min, got %d events", minutes, len(scheduler.evs))
		}
		event := scheduler.evs[0]
		if event.due != due {
			t.Fatalf("event delay = %d ms, want %d ms", event.due-start, due-start)
		}
		scheduler.evs = nil
		scheduler.now = event.due
		event.fn()
	}
	var wantMessages []string
	for _, warning := range warnings {
		if remaining >= warning.minutes {
			runAt(remaining - warning.minutes)
			wantMessages = append(wantMessages, fmt.Sprintf("text:%#x:%s", enums.MSG_STATUS_WARNING, warning.text))
			if g.GameState() != GAMESTATE_CLOSING || saves != 0 || len(scheduler.tasks) != 0 ||
				!slices.Equal(client.events(), wantMessages) {
				t.Fatalf("warning at %d min: got %v, want %v", warning.minutes, client.events(), wantMessages)
			}
		}
	}
	runAt(remaining)
	if saves != 1 || len(scheduler.tasks) != 1 || len(scheduler.evs) != 0 || !slices.Equal(client.events(), wantMessages) {
		t.Fatalf("deadline: %d saves, %d queued tasks, %d scheduled events, warnings %v",
			saves, len(scheduler.tasks), len(scheduler.evs), client.events())
	}
}
