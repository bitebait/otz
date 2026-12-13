// SPDX-License-Identifier: GPL-3.0-or-later

package world

import (
	"context"
	"fmt"
	"log/slog"
	"math"
	"os"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/bitebait/otz/internal/config"
	"github.com/bitebait/otz/internal/datapack"
	"github.com/bitebait/otz/internal/dispatch"
	"github.com/bitebait/otz/internal/enums"
	"github.com/bitebait/otz/internal/otbm"
	"github.com/bitebait/otz/internal/persist"
	"github.com/bitebait/otz/internal/position"
)

func (c *recClient) SendTextWindow(id uint32, it *Item, maxLen uint16, canWrite bool) {
	c.rec("textwin:%d:%d:%d:%t:%s", id, it.ID, maxLen, canWrite, it.text())
}
func (c *recClient) SendTextWindowRaw(id uint32, itemID uint16, text string) {
	c.rec("textraw:%d:%d:%s", id, itemID, text)
}
func (f *fakeClient) SendTextWindow(uint32, *Item, uint16, bool) { f.rec("SendTextWindow") }
func (f *fakeClient) SendTextWindowRaw(uint32, uint16, string)   { f.rec("SendTextWindowRaw") }

func (s *recScripts) OnAdvance(*Player, uint8, uint32, uint32)                    {}
func (s *recScripts) OnReportBug(*Player, string)                                 {}
func (s *recScripts) OnExtendedOpcode(*Player, uint8, string)                     {}
func (s *recScripts) OnTextEdit(*Player, *Item, string) bool                      { return true }
func (s *recScripts) OnLook(*Player, Thing, position.Position, int16, int32) bool { return true }
func (s *recScripts) GlobalStartup()                                              {}
func (s *recScripts) GlobalShutdown()                                             {}
func (s *recScripts) GlobalSave()                                                 {}
func (s *recScripts) GlobalThink(int64)                                           {}
func (s *recScripts) GlobalTimer(time.Time)                                       {}
func (s *recScripts) LoadGlobalStorage() bool                                     { return true }
func (s *recScripts) SaveGlobalStorage() bool                                     { return true }
func (s *recScripts) HasCreatureEvent(string) bool                                { return true }
func (s *recScripts) ReloadSystem(ReloadKind) bool                                { return true }

func (f *fakeScripts) OnAdvance(*Player, uint8, uint32, uint32)                    {}
func (f *fakeScripts) OnReportBug(*Player, string)                                 {}
func (f *fakeScripts) OnExtendedOpcode(*Player, uint8, string)                     {}
func (f *fakeScripts) OnTextEdit(*Player, *Item, string) bool                      { return true }
func (f *fakeScripts) OnLook(*Player, Thing, position.Position, int16, int32) bool { return true }
func (f *fakeScripts) GlobalStartup()                                              {}
func (f *fakeScripts) GlobalShutdown()                                             {}
func (f *fakeScripts) GlobalSave()                                                 {}
func (f *fakeScripts) GlobalThink(int64)                                           {}
func (f *fakeScripts) GlobalTimer(time.Time)                                       {}
func (f *fakeScripts) LoadGlobalStorage() bool                                     { return true }
func (f *fakeScripts) SaveGlobalStorage() bool                                     { return true }
func (f *fakeScripts) HasCreatureEvent(string) bool                                { return true }
func (f *fakeScripts) ReloadSystem(ReloadKind) bool                                { return true }

type vev struct {
	id  dispatch.EventID
	due int64
	seq uint64
	fn  dispatch.Task
}

type vsched struct {
	now     int64 // Game clock in milliseconds (OTSYS_TIME).
	seq     uint64
	next    dispatch.EventID
	evs     []*vev
	tasks   []dispatch.Task
	stopped bool
}

func (v *vsched) AddEvent(d time.Duration, t dispatch.Task) dispatch.EventID {
	if v.stopped {
		return 0
	}
	if d < dispatch.MinTicks {
		d = dispatch.MinTicks
	}
	v.next++
	v.seq++
	v.evs = append(v.evs, &vev{id: v.next, due: v.now + d.Milliseconds(), seq: v.seq, fn: t})
	return v.next
}

func (v *vsched) StopEvent(id dispatch.EventID) bool {
	for i, e := range v.evs {
		if e.id == id {
			v.evs = append(v.evs[:i], v.evs[i+1:]...)
			return true
		}
	}
	return false
}

func (v *vsched) Post(t dispatch.Task) bool {
	if v.stopped {
		return false
	}
	v.tasks = append(v.tasks, t)
	return true
}

func (v *vsched) Stop() { v.stopped = true }

func (v *vsched) drain() {
	for len(v.tasks) > 0 {
		t := v.tasks[0]
		v.tasks = v.tasks[1:]
		t()
	}
}

func (v *vsched) advance(ms int64) {
	end := v.now + ms
	for {
		bi := -1
		for i, e := range v.evs {
			if e.due <= end && (bi < 0 || e.due < v.evs[bi].due || (e.due == v.evs[bi].due && e.seq < v.evs[bi].seq)) {
				bi = i
			}
		}
		if bi < 0 {
			break
		}
		e := v.evs[bi]
		v.evs = append(v.evs[:bi], v.evs[bi+1:]...)
		if e.due > v.now {
			v.now = e.due
		}
		e.fn()
		v.drain()
	}
	v.now = end
}

func utcMs(y int, mo time.Month, d, h, mi, s int) int64 {
	return time.Date(y, mo, d, h, mi, s, 0, time.UTC).UnixMilli()
}

type stateHooks struct {
	*recScripts
	calls        []string
	events       map[string]bool     // Nil means all events exist.
	reloadOK     map[ReloadKind]bool // Missing reload results default to true.
	reloaded     []ReloadKind
	spellStamp   int
	textEdit     func(*Player, *Item, string) bool
	look         func(*Player, Thing, position.Position, int16, int32) bool
	advanceProbe func(*Player) string
}

func (h *stateHooks) rec(f string, a ...any) { h.calls = append(h.calls, fmt.Sprintf(f, a...)) }

func (h *stateHooks) GlobalStartup()  { h.rec("startup") }
func (h *stateHooks) GlobalShutdown() { h.rec("shutdown") }
func (h *stateHooks) GlobalSave()     { h.rec("globalsave") }
func (h *stateHooks) GlobalThink(now int64) {
	h.rec("think:%d", now)
}
func (h *stateHooks) GlobalTimer(t time.Time) { h.rec("timer:%s", t.Format("15:04:05")) }
func (h *stateHooks) OnAdvance(p *Player, skill uint8, old, new uint32) {
	probe := ""
	if h.advanceProbe != nil {
		probe = ":" + h.advanceProbe(p)
	}
	h.rec("advance:%s:%d:%d>%d%s", p.Name(), skill, old, new, probe)
}
func (h *stateHooks) OnReportBug(p *Player, c string) { h.rec("bug:%s:%s", p.Name(), c) }
func (h *stateHooks) OnExtendedOpcode(p *Player, op uint8, b string) {
	h.rec("ext:%s:%d:%s", p.Name(), op, b)
}
func (h *stateHooks) OnTextEdit(p *Player, it *Item, text string) bool {
	h.rec("textedit:%s:%d:%s", p.Name(), it.ID, text)
	return h.textEdit == nil || h.textEdit(p, it, text)
}
func (h *stateHooks) OnLook(p *Player, th Thing, pos position.Position, stack int16, dist int32) bool {
	h.rec("look:%s:%d,%d,%d#%d:d%d", p.Name(), pos.X, pos.Y, pos.Z, stack, dist)
	return h.look == nil || h.look(p, th, pos, stack, dist)
}
func (h *stateHooks) HasCreatureEvent(name string) bool {
	if h.events == nil {
		return true
	}
	return h.events[name]
}
func (h *stateHooks) ReloadSystem(k ReloadKind) bool {
	h.reloaded = append(h.reloaded, k)
	if k == RELOAD_SPELLS {
		h.spellStamp++
	}
	ok, has := h.reloadOK[k]
	return !has || ok
}

type spyStore struct {
	*fakeStore
	saves     []string
	temporals int
	premium   int
}

func (s *spyStore) SavePlayer(rec *persist.PlayerRecord, preSave, shallow bool) bool {
	s.saves = append(s.saves, fmt.Sprintf("%d:%t:%t", rec.GUID, preSave, shallow))
	return s.fakeStore.SavePlayer(rec, preSave, shallow)
}
func (s *spyStore) Transfer(ctx context.Context, batch persist.TransferBatch) persist.WorldSaveResult {
	for _, p := range batch.Players {
		s.saves = append(s.saves, fmt.Sprintf("%d:%t:false", p.Record.GUID, p.PreSave))
	}
	return s.fakeStore.Transfer(ctx, batch)
}
func (s *spyStore) ClearTemporials() bool { s.temporals++; return true }
func (s *spyStore) UpdatePremiumDays() bool {
	s.premium++
	return true
}

type stateEnv struct {
	s     *scenario
	cl    map[string]*recClient
	vs    *vsched
	h     *stateHooks
	logs  *logBuf
	store *spyStore
	order []string
}

func stateScenario(t *testing.T, cfg string, start time.Time) *stateEnv {
	t.Helper()
	s, cl := combatScenario(t, cfg, cfx{"Alice", pos(110, 105, 7), 4}, cfx{"Bob", pos(112, 105, 7), 4})
	e := &stateEnv{s: s, cl: cl, vs: &vsched{now: start.UnixMilli()}, logs: &logBuf{}}
	e.h = &stateHooks{recScripts: s.scripts}
	e.store = &spyStore{fakeStore: s.store}
	s.must(func() {
		g := s.g
		g.sched, g.Now, g.loc = e.vs, func() int64 { return e.vs.now }, time.UTC
		g.Scripts = e.h
		g.SetPersistence(e.store)
		g.log = slog.New(slog.NewTextHandler(e.logs, &slog.HandlerOptions{ReplaceAttr: func(_ []string, a slog.Attr) slog.Attr {
			if a.Key == slog.TimeKey || a.Key == slog.LevelKey {
				return slog.Attr{}
			}
			return a
		}}))
		g.trace = func(step string) { e.order = append(e.order, step) }
		g.Map.Width, g.Map.Height = 200, 200
	})
	return e
}

func (e *stateEnv) wantOrder(t *testing.T, what string, want ...string) {
	t.Helper()
	if fmt.Sprint(e.order) != fmt.Sprint(want) {
		t.Errorf("%s:\n got %q\nwant %q", what, e.order, want)
	}
	e.order = nil
}

func (e *stateEnv) logHas(sub string) bool {
	for _, l := range e.logs.lines() {
		if strings.Contains(l, sub) {
			return true
		}
	}
	return false
}

func (e *stateEnv) text(name string, class enums.MessageClasses, msg string) bool {
	return e.cl[name].has(fmt.Sprintf("text:%#x:%s", int32(class), msg))
}

func withFlag(p *Player, f enums.PlayerFlags) {
	gr := *p.group
	gr.Flags |= 1 << uint(f)
	p.group = &gr
}

func TestStateSetGameStateRulesAndInit(t *testing.T) {
	// Startup schedules global think in 50 ms and the timer in 1000 ms.
	e := stateScenario(t, "", time.Date(2026, 11, 23, 6, 0, 0, 0, time.UTC))
	s := e.s
	s.must(func() {
		g := s.g
		g.setGameState(GAMESTATE_NORMAL)
		e.wantOrder(t, "same state")
		g.setGameState(GAMESTATE_INIT)
		e.wantOrder(t, "INIT", "state:2", "init:loadGameState", "init:startup", "init:temporials", "init:premium")
		if got := e.h.calls; fmt.Sprint(got) != "[startup]" {
			t.Errorf("GlobalStartup: %v", got)
		}
		if e.store.temporals != 1 || e.store.premium != 1 {
			t.Errorf("clearTemporials=%d updatePremiumDays=%d, expected 1 and 1", e.store.temporals, e.store.premium)
		}
		e.h.calls = nil
		start := e.vs.now
		e.vs.advance(1000)
		var thinks, timers []string
		for _, c := range e.h.calls {
			if strings.HasPrefix(c, "think:") {
				thinks = append(thinks, c)
			} else if strings.HasPrefix(c, "timer:") {
				timers = append(timers, c)
			}
		}
		if len(thinks) != 20 || thinks[0] != fmt.Sprintf("think:%d", start+50) || thinks[19] != fmt.Sprintf("think:%d", start+1000) {
			t.Errorf("think: %d calls %v", len(thinks), thinks)
		}
		if fmt.Sprint(timers) != "[timer:06:00:01]" {
			t.Errorf("timer: %v", timers)
		}
		g.setGameState(GAMESTATE_SHUTDOWN)
		g.setGameState(GAMESTATE_NORMAL)
		if g.GameState() != GAMESTATE_SHUTDOWN {
			t.Errorf("SHUTDOWN was reversed: %d", g.GameState())
		}
	})
}

func TestStateShutdownOrder(t *testing.T) {
	e := stateScenario(t, "", time.Date(2026, 11, 23, 6, 0, 0, 0, time.UTC))
	s := e.s
	hook := false
	s.must(func() {
		g := s.g
		g.ShutdownHook = func() {
			hook = true
			_ = g.ShutdownPersistence(false)
		}
		g.setGameState(GAMESTATE_SHUTDOWN)
		if !e.vs.stopped || hook || len(e.h.calls) != 0 {
			t.Errorf("the queue for before the final cut, which runs on the hook: stopped=%v hook=%v", e.vs.stopped, hook)
		}
		e.vs.drain()
		if !hook {
			t.Error("ShutdownHook didn't roll")
		}
		e.wantOrder(t, "SHUTDOWN", "state:7", "shutdown:event", "shutdown:kick", "shutdown:payHouses", "save:players", "save:map", "shutdown:save")
		if g.PlayerByName("Alice") != nil || g.PlayerByName("Bob") != nil {
			t.Error("Everybody's kick left players online")
		}
		if fmt.Sprint(e.h.calls) != "[shutdown]" {
			t.Errorf("global events: %v", e.h.calls)
		}
	})
}

func TestStateSaveGameState(t *testing.T) {
	e := stateScenario(t, "useHouseDataStorage = false\n", time.Date(2026, 11, 23, 6, 0, 0, 0, time.UTC))
	s := e.s
	s.must(func() {
		g := s.g
		alice := g.PlayerByName("Alice")
		alice.loginPos = pos(1, 1, 7)
		e.store.saves = nil
		g.trace = func(step string) {
			e.order = append(e.order, step)
			if step == "save:map" {
				e.vs.now += 1500
			}
		}
		g.SaveServer(true)
		if len(e.store.saves) != 0 {
			t.Error("SaveServer rode before the task")
		}
		e.vs.drain()
		e.wantOrder(t, "save", "state:4", "save:players", "save:map", "state:3")
		if fmt.Sprint(e.store.saves) != "[1:false:true 2:false:true]" {
			t.Errorf("saves (preSave=false, shallow=true): %v", e.store.saves)
		}
		if alice.loginPos != alice.Position() || e.store.players[1].LoginPos != alice.Position() {
			t.Errorf("loginPosition=%v, recorded %v, expected %v", alice.loginPos, e.store.players[1].LoginPos, alice.Position())
		}
		lines := e.logs.lines()
		if len(lines) < 2 || lines[len(lines)-2] != "> Saving server..." ||
			lines[len(lines)-1] != "> SAVE: Complete in 1.5 seconds using relational house storage." {
			t.Errorf("log: %q", lines)
		}
	})
	e2 := stateScenario(t, "useHouseDataStorage = true\n", time.Date(2026, 11, 23, 6, 0, 0, 0, time.UTC))
	e2.s.must(func() {
		e2.s.g.SaveServerNow(false)
		if got := fmt.Sprint(e2.store.saves); got != "[1:false:false 2:false:false]" {
			t.Errorf("SIGHUP must save on its own task with shallow=false: %s", got)
		}
		if !e2.logHas("using binary house storage.") {
			t.Errorf("with useHouseDataStorage log says binary: %q", e2.logs.lines())
		}
	})
}

func TestStateFormatSecondsConversion(t *testing.T) {
	for ms, want := range map[int64]string{0: "0", 1: "0.001", 1500: "1.5", 12345: "12.345", 1234567: "1234.57", 100000000: "100000", 1000000000: "1e+06"} {
		if got := formatSeconds(ms); got != want {
			t.Errorf("formatSeconds (%d)=%q, expected %q", ms, got, want)
		}
	}
}

func swordAt(t *testing.T, g *Game, at position.Position) *Item { return placeItem(t, g, at, 2376) }

func TestStateGlobalSaveSchedule(t *testing.T) {
	e := stateScenario(t, "", time.Date(2026, 11, 23, 6, 0, 0, 0, time.UTC))
	s := e.s
	cfg830 := "globalSaveHour = 8\nglobalSaveMinute = 30\n"
	cfg800 := "globalSaveHour = 8\nglobalSaveMinute = 0\n"
	cfg2400 := "globalSaveHour = 24\nglobalSaveMinute = 0\n"
	cfg2403 := "globalSaveHour = 24\nglobalSaveMinute = 3\n"
	rows := []struct {
		cfg     string
		h, m    int
		delayMs int64
		flags   [3]bool
		warns   int
		nextMs  int64
	}{
		{cfg800, 6, 0, 6900000, [3]bool{}, 0, 0},
		{cfg800, 7, 30, 1500000, [3]bool{}, 0, 0},
		{cfg800, 7, 54, 60000, [3]bool{}, 0, 0},
		{cfg800, 7, 55, 0, [3]bool{true, false, false}, 1, 120000},
		{cfg800, 7, 56, 60000, [3]bool{true, false, false}, 0, 0},
		{cfg800, 7, 57, 0, [3]bool{true, true, false}, 1, 120000},
		{cfg800, 7, 58, 60000, [3]bool{true, true, false}, 0, 0},
		{cfg800, 7, 59, 0, [3]bool{true, true, true}, 1, 60000},
		{cfg800, 8, 1, 86040000, [3]bool{}, 0, 0},
		{cfg2400, 23, 54, 60000, [3]bool{}, 0, 0},
		{cfg2400, 23, 55, 0, [3]bool{true, false, false}, 1, 120000},
		{cfg2400, 23, 58, 60000, [3]bool{true, true, false}, 0, 0},
		{cfg2400, 23, 59, 0, [3]bool{true, true, true}, 1, 60000},
		{cfg2400, 0, 1, 86040000, [3]bool{}, 0, 0},
		{cfg2403, 23, 58, 0, [3]bool{true, false, false}, 1, 120000},
		{cfg2403, 0, 1, 60000, [3]bool{true, true, false}, 0, 0},
		{cfg830, 6, 0, 8700000, [3]bool{}, 0, 0},
		{cfg830, 9, 10, 83700000, [3]bool{}, 0, 0},
		{cfg830, 9, 25, 82800000, [3]bool{}, 0, 0},
		{cfg830, 9, 40, 81900000, [3]bool{}, 0, 0},
		{cfg830, 8, 25, 0, [3]bool{true, false, false}, 1, 120000},
		{cfg830, 8, 28, 60000, [3]bool{true, true, false}, 0, 0},
		{cfg830, 8, 29, 0, [3]bool{true, true, true}, 1, 60000},
		{cfg830, 8, 35, 85800000, [3]bool{}, 0, 0},
		{cfg830, 8, 20, 300000, [3]bool{}, 0, 0},
		{cfg830, 6, 25, 7200000, [3]bool{}, 0, 0},
		{"globalSaveEnabled = false\nglobalSaveHour = 8\n", 6, 0, 0, [3]bool{}, 0, 0},
		{"globalSaveHour = 25\n", 6, 0, 0, [3]bool{}, 0, 0},
		{"globalSaveHour = 0\n", 6, 0, 0, [3]bool{}, 0, 0},
		{"globalSaveHour = 8\nglobalSaveMinute = 60\n", 6, 0, 0, [3]bool{}, 0, 0},
	}
	for i, r := range rows {
		s.must(func() {
			g := s.g
			g.Config = testConfig(t, combatCfg+"globalSaveEnabled = true\n"+r.cfg)
			g.globalSaveMsg = [3]bool{}
			g.putState(GAMESTATE_NORMAL)
			vs := &vsched{now: utcMs(2026, 11, 23, r.h, r.m, 0)}
			g.sched, g.Now = vs, func() int64 { return vs.now }
			mark := len(e.cl["Alice"].events())
			g.scheduleGlobalSave()
			where := fmt.Sprintf("%d line (%d: %02d %q)", i, r.h, r.m, r.cfg)
			if g.globalSaveMsg != r.flags {
				t.Errorf("%s: %v flags, expected %v", where, g.globalSaveMsg, r.flags)
			}
			if got := only(since(e.cl["Alice"], mark), "text:0x15"); len(got) != r.warns {
				t.Errorf("%s: immediate warnings: %v", where, got)
			}
			switch {
			case r.warns > 0:
				if len(vs.evs) != 1 || vs.evs[0].due-vs.now != r.nextMs {
					t.Errorf("%s: %d ms waiting after immediate preparation, %v events", where, r.nextMs, vs.evs)
				}
			case r.delayMs == 0:
				if len(vs.evs) != 0 {
					t.Errorf("%s: should not schedule, scheduled %d", where, len(vs.evs))
				}
			default:
				d := int64(-1)
				if len(vs.evs) == 1 {
					d = vs.evs[0].due - vs.now
				}
				if d != r.delayMs {
					t.Errorf("%s: booked on %d ms (%d events), expected %d", where, d, len(vs.evs), r.delayMs)
				}
			}
		})
	}
}

func TestStateGlobalSaveBootDuringWarnings(t *testing.T) {
	for _, hour := range []int{8, 24} {
		saveAt := time.Date(2026, 11, 23, hour, 0, 0, 0, time.UTC)
		nextPrepare := saveAt.AddDate(0, 0, 1).Add(-5 * time.Minute)
		for minutes := 5; minutes >= 0; minutes-- {
			start := saveAt.Add(-time.Duration(minutes) * time.Minute)
			t.Run(start.Format("15:04"), func(t *testing.T) {
				cfg := fmt.Sprintf("globalSaveEnabled = true\nglobalSaveHour = %d\nglobalSaveMinute = 0\nshutdownAtGlobalSave = false\n", hour)
				e := stateScenario(t, cfg, start)
				e.s.must(func() {
					g := e.s.g
					g.scheduleGlobalSave()
					if got := g.GameState(); got != GAMESTATE_CLOSING {
						t.Fatalf("game state %d minutes before global save: got %v, want %v", minutes, got, GAMESTATE_CLOSING)
					}
					if minutes > 0 {
						e.vs.advance(saveAt.UnixMilli() - e.vs.now - 1)
						if len(e.h.calls) != 0 {
							t.Fatalf("Global save before %s: %v", saveAt.Format("15:04"), e.h.calls)
						}
						e.vs.advance(1)
					}
					e.vs.drain()
					if len(e.h.calls) == 0 || e.h.calls[0] != "globalsave" || e.store.temporals != 1 {
						t.Fatalf("Global Save did not end at %s: %v", saveAt.Format("15:04"), e.h.calls)
					}
					e.vs.advance(nextPrepare.UnixMilli() - e.vs.now - 1)
					if g.globalSaveMsg != [3]bool{} {
						t.Fatalf("Next preparation began before %s", nextPrepare.Format("15:04"))
					}
					e.vs.advance(1)
					if !g.globalSaveMsg[0] || g.GameState() != GAMESTATE_CLOSING {
						t.Errorf("Next preparation didn't start at %s", nextPrepare.Format("15:04"))
					}
				})
			})
		}
	}
}

func TestStateGlobalSaveFlow(t *testing.T) {
	// Start at 06:00 and warn at 07:55, 07:57, and 07:59 before saving at 08:00.
	cfg := "globalSaveEnabled = true\nglobalSaveHour = 8\nglobalSaveMinute = 0\nshutdownAtGlobalSave = false\ncleanMapAtGlobalSave = true\nstoreTrash = false\n"
	e := stateScenario(t, cfg, time.Date(2026, 11, 23, 6, 0, 0, 0, time.UTC))
	s := e.s
	var junk *Item
	s.must(func() {
		g := s.g
		withFlag(g.PlayerByName("Bob"), enums.PlayerFlag_CanAlwaysLogin)
		junk = swordAt(t, g, pos(100, 100, 7))
		g.scheduleGlobalSave()
		if len(e.vs.evs) != 1 || e.vs.evs[0].due != utcMs(2026, 11, 23, 7, 55, 0) {
			t.Fatalf("The first one should be at 07: 55: 00: %+v", e.vs.evs)
		}
	})
	warn := func(mark map[string]int, name string) int {
		return len(only(since(e.cl[name], mark[name]), "text:0x15"))
	}
	mark := map[string]int{"Alice": len(e.cl["Alice"].events()), "Bob": len(e.cl["Bob"].events())}
	s.must(func() {
		e.vs.advance(utcMs(2026, 11, 23, 7, 55, 0) - e.vs.now)
		if !e.text("Alice", enums.MSG_STATUS_WARNING, "Server is going down for a global save within 5 minutes. Please logout.") ||
			s.g.GameState() != GAMESTATE_CLOSING {
			t.Errorf("07:55: 5-minute warning and CLOSING: state %d, %v", s.g.GameState(), e.cl["Alice"].events())
		}
		e.vs.advance(120000)
		if !e.text("Alice", enums.MSG_STATUS_WARNING, "Server is going down for a global save within 3 minutes. Please logout.") {
			t.Error("07:57: 3-minute warning")
		}
		e.vs.advance(120000)
		if !e.text("Alice", enums.MSG_STATUS_WARNING, "Server is going down for a global save in one minute, please logout!") {
			t.Error("07:59: 1-minute warning")
		}
		if warn(mark, "Alice") != 3 || warn(mark, "Bob") != 3 {
			t.Errorf("3 warnings come to everyone: %d %d", warn(mark, "Alice"), warn(mark, "Bob"))
		}
		e.order = nil
		e.h.calls = nil
		e.vs.advance(60000)
		e.wantOrder(t, "globalSave", "globalsave:event", "globalsave:cleanMap", "globalsave:payHouses", "globalsave:reload",
			"state:5", "closed:kick", "save:players", "save:map", "state:3")
	})
	s.must(func() {
		g := s.g
		if fmt.Sprint(e.h.calls[:1]) != "[globalsave]" {
			t.Errorf("GlobalSave: %v", e.h.calls)
		}
		if !junk.IsRemoved() {
			t.Error("cleanMapAtGlobalSave: the mobile item should leave")
		}
		if g.PlayerByName("Alice") != nil || g.PlayerByName("Bob") == nil {
			t.Error("CLOSED kicks out those who don't have CanAlwaysLogin and NORMAL reopens")
		}
		if g.GameState() != GAMESTATE_NORMAL {
			t.Errorf("final state %d", g.GameState())
		}
		if e.store.temporals != 1 || e.store.premium != 1 {
			t.Errorf("clearTemporials=%d updatePremiumDays=%d", e.store.temporals, e.store.premium)
		}
		var next []*vev
		for _, ev := range e.vs.evs {
			if ev.due-e.vs.now == 86100000 {
				next = append(next, ev)
			}
		}
		if len(next) != 1 || g.globalSaveMsg != [3]bool{} {
			t.Errorf("Next prepare: %d events in + 86100000, %v messages", len(next), g.globalSaveMsg)
		}
		if len(e.h.reloaded) == 0 || e.h.reloaded[len(e.h.reloaded)-1] != RELOAD_MODS {
			t.Errorf("reloadInfo(ALL): %v", e.h.reloaded)
		}
	})
}

func TestStateGlobalSaveShutdownVariant(t *testing.T) {
	cfg := "shutdownAtGlobalSave = true\n"
	e := stateScenario(t, cfg, time.Date(2026, 11, 23, 7, 59, 0, 0, time.UTC))
	s := e.s
	s.must(func() {
		g := s.g
		g.globalSaveMsg = [3]bool{true, true, true}
		g.postTask(func() { g.prepareGlobalSave() })
		e.vs.drain()
		e.wantOrder(t, "globalSave+shutdown", "state:6", "globalsave:event", "state:7", "shutdown:event", "shutdown:kick", "shutdown:payHouses", "save:players", "save:map", "shutdown:save")
		if fmt.Sprint(e.h.calls) != "[globalsave shutdown]" {
			t.Errorf("events: %v", e.h.calls)
		}
	})
}

type fakeReloader struct {
	channels *datapack.Channels
	chOK     bool
	quests   *datapack.Quests
	qOK      bool
	stages   *datapack.Stages
	sOK      bool
	vocs     *datapack.Vocations
	vOK      bool
}

func (r *fakeReloader) Channels() (*datapack.Channels, bool)   { return r.channels, r.chOK }
func (r *fakeReloader) Quests() (*datapack.Quests, bool)       { return r.quests, r.qOK }
func (r *fakeReloader) Stages() (*datapack.Stages, bool)       { return r.stages, r.sOK }
func (r *fakeReloader) Vocations() (*datapack.Vocations, bool) { return r.vocs, r.vOK }

func TestStateReloadInfoTypes(t *testing.T) {
	e := stateScenario(t, "", time.Date(2026, 11, 23, 6, 0, 0, 0, time.UTC))
	s := e.s
	const errP, noticeP = "[Error - Game::reloadInfo] Failed to reload ", "[Notice - Game::reloadInfo] Reload type is not supported."
	rows := []struct {
		kind ReloadKind
		done bool
		log  string
		sys  []ReloadKind
	}{
		{RELOAD_ACTIONS, true, "", []ReloadKind{1, 22}},
		{RELOAD_CHAT, false, errP + "chat.", []ReloadKind{22}},
		{RELOAD_CREATUREEVENTS, true, "", []ReloadKind{4, 22}},
		{RELOAD_GAMESERVERS, false, "", []ReloadKind{22}},
		{RELOAD_GLOBALEVENTS, true, "", []ReloadKind{6, 22}},
		{RELOAD_GROUPS, false, "", []ReloadKind{22}},
		{RELOAD_HIGHSCORES, true, "", []ReloadKind{22}},
		{9, false, "[Warning - Game::reloadInfo] Reload type not found.", []ReloadKind{22}},
		{RELOAD_ITEMS, true, noticeP, []ReloadKind{22}},
		{RELOAD_MONSTERS, false, errP + "monsters.", []ReloadKind{22}},
		{RELOAD_MOVEEVENTS, true, "", []ReloadKind{12, 22}},
		{RELOAD_NPCS, true, "", []ReloadKind{22}},
		{RELOAD_OUTFITS, true, noticeP, []ReloadKind{22}},
		{RELOAD_RAIDS, false, errP + "raids.", []ReloadKind{22}},
		{RELOAD_SPELLS, false, errP + "monsters when reloading spells.", []ReloadKind{17, 22}},
		{RELOAD_TALKACTIONS, true, "", []ReloadKind{19, 22}},
		{RELOAD_WEAPONS, true, noticeP, []ReloadKind{22}},
		{RELOAD_MODS, true, "", []ReloadKind{22}},
	}
	for _, r := range rows {
		s.must(func() {
			g := s.g
			e.h.reloaded = nil
			before := len(e.logs.lines())
			done := g.reloadInfo(r.kind, 0)
			lines := e.logs.lines()[before:]
			if done != r.done {
				t.Errorf("%d type: done=%v, expected %v", r.kind, done, r.done)
			}
			if fmt.Sprint(e.h.reloaded) != fmt.Sprint(r.sys) {
				t.Errorf("type %d: Lua reloaded %v, expected %v", r.kind, e.h.reloaded, r.sys)
			}
			if (r.log == "") != (len(lines) == 0) || (r.log != "" && !strings.Contains(strings.Join(lines, "\n"), r.log)) {
				t.Errorf("Type %d: log %q, expected %q", r.kind, lines, r.log)
			}
		})
	}
	s.must(func() {
		g := s.g
		e.h.reloadOK = map[ReloadKind]bool{RELOAD_ACTIONS: false, RELOAD_MODS: false}
		before := len(e.logs.lines())
		if g.reloadInfo(RELOAD_ACTIONS, 0) {
			t.Error("failed actions should give false")
		}
		out := strings.Join(e.logs.lines()[before:], "\n")
		if !strings.Contains(out, errP+"actions.") || !strings.Contains(out, errP+"mods.") {
			t.Errorf("failures: %q", out)
		}
		e.h.reloadOK = nil
		pending := len(e.vs.evs)
		for _, k := range []ReloadKind{0, 24} {
			if g.ReloadInfo(k, 0) {
				t.Errorf("ReloadInfo(%d) accepted an invalid kind", k)
			}
		}
		if len(e.vs.evs) != pending {
			t.Error("invalid reload kinds scheduled work")
		}
	})
}

func TestStateReloadInfoDelayAndMessages(t *testing.T) {
	// Script reload is scheduled with a 50 ms delay.
	e := stateScenario(t, "", time.Date(2026, 11, 23, 6, 0, 0, 0, time.UTC))
	s := e.s
	var aliceID uint32
	s.must(func() {
		g := s.g
		aliceID = g.PlayerByName("Alice").ID()
		if !g.ReloadInfo(RELOAD_TALKACTIONS, aliceID) || len(e.h.reloaded) != 0 {
			t.Fatal("reload cannot run on the call itself")
		}
		e.vs.advance(49)
		if len(e.h.reloaded) != 0 {
			t.Error("It drove before the 50 ms.")
		}
		e.vs.advance(1)
		if fmt.Sprint(e.h.reloaded) != "[19 22]" || !e.text("Alice", enums.MSG_STATUS_CONSOLE_BLUE, "Reloaded successfully.") {
			t.Errorf("at 50 ms: %v %v", e.h.reloaded, e.cl["Alice"].events())
		}
		e.h.reloadOK = map[ReloadKind]bool{RELOAD_CREATUREEVENTS: false}
		g.ReloadInfo(RELOAD_CREATUREEVENTS, aliceID)
		e.vs.advance(50)
		if !e.text("Alice", enums.MSG_STATUS_CONSOLE_BLUE, "Failed to reload.") {
			t.Error("Failure: \"Failed to reload.\"")
		}
		e.h.reloadOK = nil
		mark := len(e.cl["Bob"].events())
		g.reloadInfo(RELOAD_TALKACTIONS, 0)
		g.reloadInfo(RELOAD_TALKACTIONS, 987654)
		if got := only(since(e.cl["Bob"], mark), "text:"); len(got) != 0 {
			t.Errorf("messages: %v", got)
		}
	})
}

func TestStateReloadReloaderRule(t *testing.T) {
	e := stateScenario(t, "", time.Date(2026, 11, 23, 6, 0, 0, 0, time.UTC))
	s := e.s
	s.must(func() {
		g := s.g
		old := &datapack.Quests{}
		g.Quests = old
		fresh := &datapack.Quests{}
		g.Reloader = &fakeReloader{quests: fresh, qOK: false}
		if g.reloadInfo(RELOAD_QUESTS, 0) || g.Quests != fresh || !e.logHas("Failed to reload quests.") {
			t.Errorf("quests with ok=false: swap=%v log=%v", g.Quests == fresh, e.logs.lines())
		}
		g.Reloader = &fakeReloader{quests: nil, qOK: false}
		if g.reloadInfo(RELOAD_QUESTS, 0) || g.Quests != fresh {
			t.Error("nil keeps the previous value")
		}
		g.Reloader = &fakeReloader{quests: old, qOK: true}
		if !g.reloadInfo(RELOAD_QUESTS, 0) || g.Quests != old {
			t.Error("quests with ok=true")
		}
		st := &datapack.Stages{}
		g.Reloader = &fakeReloader{stages: st, sOK: true}
		if !g.reloadInfo(RELOAD_STAGES, 0) || g.Stages != st {
			t.Error("stages")
		}
		g.Reloader = &fakeReloader{stages: nil, sOK: true}
		if !g.reloadInfo(RELOAD_STAGES, 0) || g.Stages != st {
			t.Error("nil stages with ok=true not clean")
		}
		g.Reloader = &fakeReloader{channels: &datapack.Channels{}, chOK: true}
		if !g.reloadInfo(RELOAD_CHAT, 0) {
			t.Errorf("chat ok: %q", e.logs.lines())
		}
		g.Reloader = &fakeReloader{chOK: false}
		if g.reloadInfo(RELOAD_CHAT, 0) || !e.logHas("Failed to reload chat.") {
			t.Error("failed chat")
		}
	})
}

func vocationsXML(t *testing.T, ids ...int) *datapack.Vocations {
	t.Helper()
	var b strings.Builder
	b.WriteString("<?xml version=\"1.0\"?>\n<vocations>\n")
	for _, id := range ids {
		fmt.Fprintf(&b, `<vocation id="%d" name="V%d" description="v" needpremium="0" gaincap="10" gainhp="5" gainmana="30" gainhpticks="12" gainhpamount="1" gainmanaticks="3" gainmanaamount="2" manamultiplier="1.1" attackspeed="2000" soulmax="100" gainsoulticks="120" fromvoc="%d">
<formula meleeDamage="1.0" distDamage="1.0" wandDamage="1.0" magDamage="1.0" magHealingDamage="1.0" defense="1.0" magDefense="1.0" armor="1.0"/>
<skill fist="1.5" club="2.0" sword="2.0" axe="2.0" distance="2.0" shielding="1.5" fishing="1.1" experience="1.0"/>
</vocation>
`, id, id, id)
	}
	b.WriteString("</vocations>\n")
	path := t.TempDir() + "/vocations.xml"
	if err := osWriteFile(path, b.String()); err != nil {
		t.Fatal(err)
	}
	v, _, err := datapack.LoadVocations(path)
	if err != nil {
		t.Fatal(err)
	}
	return v
}

func TestStatusBoardTruncatesBeforeUnixEpoch(t *testing.T) {
	minusHalfMS := time.Unix(0, -500_000)
	b := NewStatusBoard(minusHalfMS)
	b.Touch(time.UnixMilli(123))
	if start := b.Start().UnixMilli(); start != 0 {
		t.Errorf("start in −0,5 ms must fix 0 ms: gave %d", start)
	}
	if got := b.Uptime(time.UnixMilli(999)); got != 0 {
		t.Errorf("start in −0,5 ms, query in + 999 ms: gave %d ss, expected 0", got)
	}
	if got := NewStatusBoard(time.UnixMilli(-1000)).Uptime(minusHalfMS); got != 1 {
		t.Errorf("start in −1000 ms, query in −0,5 ms: gave %d ss, expected 1", got)
	}
	for _, ms := range []int64{math.MinInt64, math.MaxInt64} {
		at := time.UnixMilli(ms)
		if got := StatusMillis(at); got != ms {
			t.Errorf("StatusMillis of %d ms: got %d", ms, got)
		}
	}
}

func TestStateWorldUpTimeAndStatusTouch(t *testing.T) {
	// Status starts on first use. Uptime counts seconds from a millisecond clock.
	e := stateScenario(t, "", time.Date(2026, 11, 23, 6, 0, 0, 0, time.UTC))
	s := e.s
	s.must(func() {
		g := s.g
		g.Status = NewStatusBoard()
		if up := g.WorldUpTime(); up != 0 {
			t.Errorf("first getWorldUpTime call should return 0, got %d", up)
		}
		e.vs.now += 5999
		if up := g.WorldUpTime(); up != 5 {
			t.Errorf("5999 ms should return 5, got %d", up)
		}
		e.vs.now += 1
		if up := g.WorldUpTime(); up != 6 {
			t.Errorf("6 s should return 6, got %d", up)
		}
		g.Status.Touch(time.UnixMilli(e.vs.now + 1_000_000))
		if up := g.WorldUpTime(); up != 6 {
			t.Errorf("The beginning is 1's Touch: %d", up)
		}
		if g.SetWorldTypeValue(0) || g.SetWorldTypeValue(4) || !g.SetWorldTypeValue(3) || g.WorldType() != WORLDTYPE_HARDCORE {
			t.Error("setWorldType only accepts 1 – 3")
		}
	})
	b := NewStatusBoard()
	t0 := time.UnixMilli(1_700_000_000_000)
	b.Touch(t0)
	if got := b.Uptime(t0.Add(time.Duration(1<<32+5) * time.Second)); got != 5 {
		t.Errorf("Uptime u 32=%d, expected 5", got)
	}
	// The Unix epoch is a valid start time. Millisecond clocks can exceed the UnixNano range.
	for _, ms := range []int64{0, -1, 10_000_000_000_000} {
		clock := NewStatusBoard()
		clock.Touch(time.UnixMilli(ms))
		clock.Touch(time.UnixMilli(ms + 500))
		if start := clock.Start().UnixMilli(); start != ms {
			t.Errorf("start=%d, expected %d", start, ms)
		}
		if up := clock.Uptime(time.UnixMilli(ms + 1999)); up != 1 {
			t.Errorf("start %d and 1999 ms of uptime: gave %d s, expected 1", ms, up)
		}
		if up := clock.Uptime(time.UnixMilli(ms + 2000)); up != 2 {
			t.Errorf("start %d and 2000 ms of uptime: gave %d s, expected 2", ms, up)
		}
	}
	c := NewStatusBoard()
	done := make(chan struct{})
	for i := 0; i < 8; i++ {
		go func() { c.Touch(time.UnixMilli(1_700_000_000_000 + int64(i))); done <- struct{}{} }()
	}
	for i := 0; i < 8; i++ {
		<-done
	}
	first := c.Start()
	c.Touch(time.UnixMilli(9_999_999_999_999))
	if !c.Start().Equal(first) {
		t.Error("Only the first Touch records")
	}
}

type liveHooks struct {
	*recScripts
	startup, think, timer  atomic.Int32
	firstThink, firstTimer chan struct{}
}

func (h *liveHooks) GlobalStartup() { h.startup.Add(1) }

func (h *liveHooks) GlobalThink(int64) {
	if h.think.Add(1) == 1 && h.firstThink != nil {
		close(h.firstThink)
	}
}

func (h *liveHooks) GlobalTimer(time.Time) {
	if h.timer.Add(1) == 1 && h.firstTimer != nil {
		close(h.firstTimer)
	}
}

// The deadline only fails the test. Success is the hook closing the channel.
func waitForHook(t *testing.T, ch <-chan struct{}, what string) {
	t.Helper()
	select {
	case <-ch:
	case <-time.After(5 * time.Second):
		t.Fatalf("%s did not run", what)
	}
}

func TestStateBootSetGameStateBeforeRun(t *testing.T) {
	g, _ := newTestGame(t)
	q := dispatch.New(dispatch.Options{})
	g.Attach(q)
	h := &liveHooks{
		recScripts: &recScripts{},
		firstThink: make(chan struct{}),
		firstTimer: make(chan struct{}),
	}
	g.Scripts = h
	g.BootSetGameState(GAMESTATE_INIT)
	if h.startup.Load() != 1 || g.GameState() != GAMESTATE_INIT {
		t.Fatalf("INIT: startup=%d state=%d", h.startup.Load(), g.GameState())
	}
	if h.think.Load() != 0 || h.timer.Load() != 0 {
		t.Fatal("Before Run nothing goes off")
	}
	go q.Run()
	t.Cleanup(q.Shutdown)
	waitForHook(t, h.firstThink, "think")
	waitForHook(t, h.firstTimer, "timer")
	if id := (&Game{}).addEvent(time.Second, func() {}); id != 0 {
		t.Errorf("No queue, addEvent returns %d", id)
	}
}

func TestStateShutdownHookRunsAfterQueueStop(t *testing.T) {
	// Post the shutdown hook before stopping the queue so pending tasks still run.
	g, _ := newTestGame(t)
	q := dispatch.New(dispatch.Options{})
	g.Attach(q)
	g.Scripts = &recScripts{}
	hook, done := make(chan struct{}), make(chan struct{})
	g.ShutdownHook = func() { close(hook); q.Shutdown() }
	go q.Run()
	t.Cleanup(q.Shutdown)
	if !q.Post(func() { g.setGameState(GAMESTATE_SHUTDOWN); close(done) }) {
		t.Fatal("queue refused task")
	}
	<-done
	select {
	case <-hook:
	case <-time.After(5 * time.Second):
		t.Fatal("ShutdownHook posted before Stop didn't roll")
	}
	if q.Post(func() {}) {
		t.Error("after the shutdown the queue refuses tasks")
	}
}

const configHousePrice = config.HousePrice

func osWriteFile(path, content string) error             { return os.WriteFile(path, []byte(content), 0o600) }
func removeFile(path string)                             { _ = os.Remove(path) }
func loadConfigFile(path string) (*config.Config, error) { return config.Load(path) }
func newConfigHolder(c *config.Config) *config.Holder    { return config.NewHolder(c) }

func (f *fakeClient) SendWaitingList(uint32, uint8) { f.rec("SendWaitingList") }
func (f *fakeClient) AcceptViewer(uint32)           { f.rec("AcceptViewer") }
func (f *fakeClient) SendViewerSay(*Player, string, enums.SpeakClasses, string, uint16) {
	f.rec("SendViewerSay")
}
func (f *fakeClient) SendCreatureShield(*Creature)            { f.rec("SendCreatureShield") }
func (f *fakeClient) SendCreatureImpassable(*Creature)        { f.rec("SendCreatureImpassable") }
func (f *fakeClient) SendVIPLogIn(uint32)                     { f.rec("SendVIPLogIn") }
func (f *fakeClient) SendVIPLogOut(uint32)                    { f.rec("SendVIPLogOut") }
func (f *fakeClient) SendQuestLog([]QuestEntry)               { f.rec("SendQuestLog") }
func (f *fakeClient) SendQuestLine(uint16, []QuestMission)    { f.rec("SendQuestLine") }
func (c *recClient) SendWaitingList(slot uint32, retry uint8) { c.rec("wait %d %d", slot, retry) }
func (c *recClient) AcceptViewer(id uint32)                   { c.rec("viewer %d", id) }
func (c *recClient) SendViewerSay(_ *Player, name string, class enums.SpeakClasses, text string, ch uint16) {
	c.rec("viewer say %s %d %s %d", name, class, text, ch)
}
func (c *recClient) SendCreatureShield(*Creature)         { c.rec("shield") }
func (c *recClient) SendCreatureImpassable(*Creature)     { c.rec("impassable") }
func (c *recClient) SendVIPLogIn(id uint32)               { c.rec("viplogin %d", id) }
func (c *recClient) SendVIPLogOut(id uint32)              { c.rec("viplogout %d", id) }
func (c *recClient) SendQuestLog([]QuestEntry)            { c.rec("questlog") }
func (c *recClient) SendQuestLine(uint16, []QuestMission) { c.rec("questline") }

func (f *fakeClient) SendTutorial(uint8) { f.rec("SendTutorial") }
func (f *fakeClient) SendMapMarker(position.Position, uint8, string) {
	f.rec("SendMapMarker")
}
func (f *fakeClient) SendExtendedOpcode(uint8, string) { f.rec("SendExtendedOpcode") }

func (c *recClient) SendTutorial(id uint8) { c.rec("tutorial:%d", id) }
func (c *recClient) SendMapMarker(pos position.Position, mark uint8, description string) {
	c.rec("map marker:%d,%d,%d:%d:%s", pos.X, pos.Y, pos.Z, mark, description)
}
func (c *recClient) SendExtendedOpcode(opcode uint8, buffer string) {
	c.rec("extended opcode:%d:%s", opcode, buffer)
}

type noopCreatureRaidHooks struct{}

func (noopCreatureRaidHooks) CastMonsterSpell(*Creature, *Creature, datapack.MonsterSpell, int32, int32) bool {
	return true
}
func (noopCreatureRaidHooks) ConfigureRaidScript(datapack.RaidScriptSource) (bool, []datapack.Warning) {
	return false, nil
}
func (noopCreatureRaidHooks) RunRaidScript(string) bool { return false }
func (noopCreatureRaidHooks) ResetRaidVM()              {}

func (noopCreatureRaidHooks) OnDirection(*Creature, position.Direction) bool { return true }
func (noopCreatureRaidHooks) OnOutfit(*Creature, enums.Outfit) bool          { return true }
func (noopCreatureRaidHooks) OnStatsChange(*Creature, *Creature, uint32, enums.CombatType, int32) bool {
	return true
}
func (noopCreatureRaidHooks) OnAreaCombat(*Creature, *Tile, bool) bool { return true }
func (noopCreatureRaidHooks) OnCombat(*Creature, *Creature) bool       { return true }
func (noopCreatureRaidHooks) OnAttack(*Creature, func())               {}
func (noopCreatureRaidHooks) OnFollow(*Creature, *Creature) bool       { return true }

type monsterVetoScripts struct {
	*recScripts
	casts int
	allow bool
}

func (s *monsterVetoScripts) CastMonsterSpell(*Creature, *Creature, datapack.MonsterSpell, int32, int32) bool {
	s.casts++
	return s.allow
}

type viewerSpeechClient struct {
	recClient
	owner *Player
	name  string
	class enums.SpeakClasses
}

func (c *viewerSpeechClient) SendViewerSay(owner *Player, name string, class enums.SpeakClasses, text string, ch uint16) {
	c.owner, c.name, c.class = owner, name, class
	c.recClient.SendViewerSay(owner, name, class, text, ch)
}

type highscoreStore struct {
	*fakeStore
	calls []uint16
}

func (s *highscoreStore) Highscore(skill uint16, _ int32) []persist.HighscoreEntry {
	s.calls = append(s.calls, skill)
	if skill == 7 {
		return []persist.HighscoreEntry{{Name: "Bia", Value: 73}}
	}
	return nil
}

type npcSayHooks struct {
	commerceHooks
	say func(*NPC, *Creature, enums.SpeakClasses, string)
}

func (h npcSayHooks) OnNPCSay(n *NPC, c *Creature, class enums.SpeakClasses, text string) {
	if h.say != nil {
		h.say(n, c, class, text)
	}
}

func TestCancelMessageMatchesPlayerCpp(t *testing.T) {
	requireReference(t)
	const src = referenceRoot + "/src/"
	playerCpp, err := os.ReadFile(src + "player.cpp")
	if err != nil {
		t.Fatal(err)
	}
	thingH, err := os.ReadFile(src + "thing.h")
	if err != nil {
		t.Fatal(err)
	}

	values := map[string]int{}
	for _, m := range regexp.MustCompile(`(RET_\w+)\s*=\s*(\d+)`).FindAllStringSubmatch(string(thingH), -1) {
		v, _ := strconv.Atoi(m[2])
		values[m[1]] = v
	}
	if len(values) != 66 {
		t.Fatalf("reference return values: got %d, expected 66", len(values))
	}

	body := string(playerCpp)
	i := regexp.MustCompile(`void Player::sendCancelMessage\(ReturnValue message\) const`).FindStringIndex(body)
	j := regexp.MustCompile(`Item\* Player::getWriteItem`).FindStringIndex(body)
	if i == nil || j == nil {
		t.Fatal("missing cancel-message implementation in the reference")
	}
	body = body[i[0]:j[0]]

	texts := map[string]string{}
	re := regexp.MustCompile(`((?:case RET_\w+:\s*)+)(?:default:\s*)?sendCancel\("([^"]*)"\);`)
	for _, m := range re.FindAllStringSubmatch(body, -1) {
		for _, c := range regexp.MustCompile(`RET_\w+`).FindAllString(m[1], -1) {
			texts[c] = m[2]
		}
	}
	if len(texts) < 55 {
		t.Fatalf("I read only %d cancellation texts", len(texts))
	}

	for name, v := range values {
		got, ok := CancelMessage(enums.ReturnValue(v))
		switch {
		case name == "RET_DONTSHOWMESSAGE":
			if ok || got != "" {
				t.Errorf("%s must return ok=false", name)
			}
		case texts[name] != "":
			if !ok || got != texts[name] {
				t.Errorf("%s = %q, reference %q", name, got, texts[name])
			}
		default:
			if !ok || got != "Sorry, not possible." {
				t.Errorf("%s=%q, expected default text", name, got)
			}
		}
	}
	if got, ok := CancelMessage(enums.ReturnValue(200)); !ok || got != "Sorry, not possible." {
		t.Errorf("unknown value=%q", got)
	}
	if got, _ := CancelMessage(enums.RET_NOERROR); got != "Sorry, not possible." {
		t.Errorf("RET_NOERROR = %q", got)
	}
	if got, _ := CancelMessage(enums.RET_NEEDEXCHANGE); got != "There is not enough room." {
		t.Errorf("RET_NEEDEXCHANGE = %q", got)
	}
}

func TestStatusBoard(t *testing.T) {
	var zero StatusBoard
	if zero.State() != GAMESTATE_STARTUP {
		t.Error("zero value is in STARTUP")
	}
	start := time.Unix(1700000000, 5)
	b := NewStatusBoard(start)
	if b.State() != GAMESTATE_STARTUP {
		t.Error("initial state")
	}
	if got, want := b.Start(), time.UnixMilli(1_700_000_000_000); !got.Equal(want) {
		t.Errorf("start in milliseconds=%v, expected %v", got, want)
	}
	var s Status = b
	b.SetState(GAMESTATE_NORMAL)
	b.SetPlayersOnline(7)
	b.SetPlayersRecord(11)
	if s.State() != GAMESTATE_NORMAL || s.PlayersOnline() != 7 || s.PlayersRecord() != 11 {
		t.Error("reading")
	}
	var wg sync.WaitGroup
	for i := 0; i < 4; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for j := 0; j < 1000; j++ {
				_ = s.State() == GAMESTATE_NORMAL
				_ = s.PlayersOnline()
			}
		}()
	}
	for j := uint32(0); j < 1000; j++ {
		b.SetPlayersOnline(j)
	}
	wg.Wait()
	if int(GAMESTATE_SHUTDOWN) != 7 || int(WORLDTYPE_HARDCORE) != 3 || int(WORLDTYPE_OPTIONAL) != 1 {
		t.Error("GameState_t and WorldType_t values")
	}
}

func TestNoGlobalState(t *testing.T) {
	a, _ := newTestGame(t)
	b, _ := newTestGame(t)
	a.AddTown(1, "A", pos(1, 1, 1))
	a.Houses.Get(9, true)
	a.AddWaypoint("w", pos(2, 2, 2))
	if b.Towns.Len() != 0 || b.Houses.Len() != 0 || b.Map.Waypoints.Len() != 0 {
		t.Error("The state leaked between two Game")
	}
}

func TestWorldType(t *testing.T) {
	g, _ := newTestGame(t)
	if g.WorldType() != 0 {
		t.Errorf("before setting=%d", g.WorldType())
	}
	g.SetWorldType(WORLDTYPE_HARDCORE)
	if g.WorldType() != WORLDTYPE_HARDCORE {
		t.Errorf("WorldType = %d", g.WorldType())
	}
}

func TestMutateInsideQueueTask(t *testing.T) {
	g, _ := newTestGame(t)
	id := pick(t, g)
	q := dispatch.New(dispatch.Options{})
	done := make(chan struct{})
	go func() { defer close(done); q.Run() }()
	defer func() {
		q.Shutdown()
		<-done
	}()
	g.Attach(q)

	res := make(chan error, 1)
	q.Post(func() { res <- g.LoadTile(pos(5, 5, 7), 0, 0, []otbm.ItemData{{ID: id.ground}}) })
	select {
	case err := <-res:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("task did not turn")
	}
	if g.Map.TileAt(pos(5, 5, 7)) == nil {
		t.Error("Tile not created")
	}
}

func TestCheckCreaturesThinksEveryHalfSecond(t *testing.T) {
	s := newScenario(t, "")
	s.store.add("Alice", s.record(1, position.New(110, 105, 7)))
	s.login("Alice", 10)
	s.do(func() {
		s.g.PlayerByName("Alice").RegisterEvent("Idle")
		s.g.Start()
	})
	// The game clock is fake, while the queue and scheduler use real time.
	s.waitFor("first think tick", 3*time.Second, func() bool {
		s.scripts.mu.Lock()
		defer s.scripts.mu.Unlock()
		return s.scripts.thinks >= 1
	})
}

func TestLoadGameStatePublishesMotdAndRecord(t *testing.T) {
	s := newScenario(t, "motd = \"hello world\"\n")
	s.store.motdID, s.store.motdText, s.store.record = 41, "old", 17
	s.do(func() { s.g.LoadGameState() })
	mustEq(t, "record", s.g.Status.PlayersRecord(), 17)
	mustEq(t, "INIT publishes the loaded id", s.g.Status.MotdID(), 41)
	mustEq(t, "INIT does not save", len(s.store.motdSaved), 0)
	s.do(func() {
		id, text := s.g.LoginMOTD()
		mustEq(t, "a new motd takes the next id", id, 42)
		mustEq(t, "paired text", text, "hello world")
	})
	mustEq(t, "saved on login", s.store.motdSaved, []string{"42:hello world"})

	s2 := newScenario(t, "motd = \"same\"\n")
	s2.store.motdID, s2.store.motdText = 9, "same"
	s2.do(func() {
		s2.g.LoadGameState()
		id, text := s2.g.LoginMOTD()
		mustEq(t, "id of the same text", id, 9)
		mustEq(t, "same text", text, "same")
	})
	mustEq(t, "same id", s2.g.Status.MotdID(), 9)
	mustEq(t, "no save", len(s2.store.motdSaved), 0)

	g3, lb := newTestGame(t)
	g3.SetPersistence(newFakeStore())
	g3.Metadata.(*fakeStore).noRecord = true
	g3.LoadGameState()
	lines := strings.Join(lb.lines(), "|")
	if !strings.Contains(lines, "> ERROR: Failed to load motd!") || !strings.Contains(lines, "> ERROR: Failed to load players record!") {
		t.Errorf("messages: %q", lines)
	}
}
