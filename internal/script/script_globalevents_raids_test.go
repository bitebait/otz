// SPDX-License-Identifier: GPL-3.0-or-later

package script

import (
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/bitebait/otz/internal/dispatch"
	"github.com/bitebait/otz/internal/position"
	"github.com/bitebait/otz/internal/tools"
	"github.com/bitebait/otz/internal/world"
)

func TestTimerKeepsSchedulingAlias(t *testing.T) {
	w := newTestWorld(t)
	dir := t.TempDir()
	xmlFile := filepath.Join(dir, "timer.xml")
	if err := os.WriteFile(xmlFile, []byte(`<mod name="timer" enabled="yes">
  <talkaction words="!schedule;!alias" event="buffer"><![CDATA[
    addEvent(function(a, b) got = a .. b; addEvent(function() return true end, 50); return false end, 1, "x", "y")
    addEvent(function() error("timer failure") end, 75)
    canceled = addEvent(function() error("canceled timer ran") end, 50)
  ]]></talkaction>
  <globalevent name="audit-clock" time="21:35:11" event="buffer"><![CDATA[ _result = time == 1385227 ]]></globalevent>
</mod>`), 0o600); err != nil {
		t.Fatal(err)
	}
	w.d.ModsDir = dir + "/"
	if !w.m.LoadMods() {
		t.Fatal(w.log.String())
	}
	var alias, clock AuditRegistration
	for _, reg := range w.m.AuditRegistrations() {
		if filepath.Clean(reg.XMLFile) == filepath.Clean(xmlFile) {
			switch reg.Selector.Name {
			case "!alias":
				alias = reg
			case "audit-clock":
				clock = reg
			}
		}
	}
	if alias.Mode != AuditBuffer || alias.XMLIndex != 1 || clock.Callback != "onTime" || clock.XMLIndex != 2 {
		t.Fatalf("registrations: %+v / %+v", alias, clock)
	}
	var calls []AuditCall
	w.m.SetAuditObserver(func(call AuditCall) { calls = append(calls, call) })
	w.log.Reset()
	if !w.m.TalkActions.onPlayerSay(w.p, 1, "!alias", false) {
		t.Fatal(w.log.String())
	}
	checkAuditPair(t, calls, alias, true)
	scheduledBy := calls[0].ID
	in := w.m.TalkActions.Interface()
	canceled := w.sched.pending[3]
	if w.sched.delays[1] != 50 || w.sched.delays[2] != 75 || canceled == nil ||
		!in.LoadBuffer(`assert(stopEvent(canceled))`) {
		t.Fatalf("scheduling: %v, %s", w.sched.delays, w.log.String())
	}
	calls = nil
	canceled()
	if len(calls) != 0 {
		t.Fatalf("canceled timer: %+v", calls)
	}
	fire := func(task uint64) {
		t.Helper()
		fn := w.sched.pending[task]
		if fn == nil {
			t.Fatalf("missing task %d", task)
		}
		delete(w.sched.pending, task)
		fn()
	}
	checkTimer := func(id uint32, parent uint64, wantError string) {
		t.Helper()
		for _, call := range calls {
			if call.TimerVM != in.Name || call.TimerID != id || call.ScheduledBy != parent || call.TimerSource == "" {
				t.Fatalf("timer metadata: %+v", call)
			}
		}
		if calls[1].Error != "" && wantError == "" || !strings.Contains(calls[1].Error, wantError) {
			t.Fatalf("diagnostic: %q", calls[1].Error)
		}
	}
	fire(1)
	checkAuditPair(t, calls, alias, false)
	checkTimer(1001, scheduledBy, "")
	chainedBy := calls[0].ID
	if in.GlobalString("got", "") != "xy" {
		t.Fatal("arguments were received out of order")
	}
	calls = nil
	in.Errors = false
	fire(2)
	in.Errors = true
	checkAuditPair(t, calls, alias, false)
	checkTimer(1002, scheduledBy, "timer failure")
	if w.log.Len() != 0 {
		t.Fatalf("VM wrote to the log with errors disabled: %s", w.log.String())
	}
	calls = nil
	fire(4)
	checkAuditPair(t, calls, alias, true)
	checkTimer(1004, chainedBy, "")
	if len(in.Timers) != 0 || w.d.auditCurrent != nil {
		t.Fatal("scope or timers remained active")
	}
	calls = nil
	w.hooks.GlobalTimer(time.Date(2026, 11, 23, 21, 35, 10, 0, time.Local))
	if len(calls) != 0 {
		t.Fatalf("global event fired early: %+v", calls)
	}
	w.hooks.GlobalTimer(time.Date(2026, 11, 23, 21, 35, 11, 0, time.Local))
	checkAuditPair(t, calls, clock, true)
	if calls[1].TimerVM != "" || calls[1].Error != "" {
		t.Fatalf("onTime should use its own timer: %+v", calls[1])
	}
	calls = nil
	if !in.LoadBuffer(`addEvent(function() return true end, 50)`) {
		t.Fatal(w.log.String())
	}
	fire(5)
	if len(calls) != 2 || calls[1].Registration.XMLFile != "" {
		t.Fatalf("timer has no registration: %+v", calls)
	}
	checkAuditPair(t, calls, AuditRegistration{Mechanism: "timer", Mode: AuditScript, Callback: "addEvent",
		Selector: AuditSelector{Kind: "vm", Name: in.Name}, ScriptFile: calls[1].TimerSource}, true)
	checkTimer(1005, 0, "")
}

type eventCloseScheduler struct {
	queue          *dispatch.Queue
	added, stopped []uint64
}

func (s *eventCloseScheduler) AddEvent(delayMS int64, fn func()) uint64 {
	id := s.queue.AddEvent(time.Duration(delayMS)*time.Millisecond, fn)
	if id != 0 && delayMS == dispatch.MinTicks.Milliseconds() {
		if !s.queue.StopEvent(id) || !s.queue.Post(fn) {
			id = 0
		}
	}
	s.added = append(s.added, uint64(id))
	return uint64(id)
}

func (s *eventCloseScheduler) StopEvent(id uint64) bool {
	if id != 0 {
		s.stopped = append(s.stopped, id)
	}
	return s.queue.StopEvent(dispatch.EventID(id))
}

func TestGlobalEventsConfigure(t *testing.T) {
	f := newFixture(t)
	f.write("data/globalevents/scripts/g.lua", `function onThink(interval) end
function onTime(time) end
function onStartup() end
function onShutdown() end
function onGlobalSave() end
function onRecord(current, old, cid) end
`)
	f.write("data/globalevents/globalevents.xml", `<globalevents>
	<globalevent name="think1" interval="10" script="g.lua"/>
	<globalevent name="think2" interval="5000" script="g.lua"/>
	<globalevent name="timer1" time="06:30:15" script="g.lua"/>
	<globalevent name="timer2" at="23" script="g.lua"/>
	<globalevent name="start" type="start" script="g.lua"/>
	<globalevent name="quit" type="EXIT" script="g.lua"/>
	<globalevent name="save" type="global" script="g.lua"/>
	<globalevent name="rec" type="playersrecord" script="g.lua"/>
	<globalevent name="think1" interval="9" script="g.lua"/>
	<globalevent name="badhour" time="24:00" script="g.lua"/>
	<globalevent name="badmin" time="1:60" script="g.lua"/>
	<globalevent name="badsec" time="1:2:60" script="g.lua"/>
	<globalevent name="badtype" type="nope" script="g.lua"/>
	<globalevent name="nothing" script="g.lua"/>
	<globalevent interval="5" script="g.lua"/>
</globalevents>`)
	g := NewGlobalEvents(f.d)
	if !g.LoadFromXml() {
		t.Fatal(f.log.String())
	}
	think, server, timer := g.Counts()
	if think != 2 || server != 4 || timer != 2 {
		t.Errorf("think=%d server=%d timer=%d", think, server, timer)
	}
	if ge := g.thinkMap["think1"]; ge == nil || ge.Interval() != 50 {
		t.Errorf("minimum interval (SCHEDULER_MINTICKS): %+v", ge)
	}
	if ge := g.timerMap["timer1"]; ge == nil || ge.Interval() != 6<<16|30<<8|15 || ge.Type() != GlobalEventTimer {
		t.Errorf("timer1: %+v", ge)
	}
	if ge := g.timerMap["timer2"]; ge == nil || ge.Interval() != 23<<16 {
		t.Errorf("timer2: %+v", ge)
	}
	if ge := g.serverMap["rec"]; ge == nil || ge.Type() != GlobalEventRecord || ge.scriptEventName() != "onRecord" {
		t.Errorf("rec: %+v", ge)
	}
	f.wantLog(
		"[Warning - GlobalEvents::configureEvent] Duplicate registered globalevent with name: think1",
		`No valid hour "24:00" for globalevent with name badhour`,
		`No valid minute "1:60" for globalevent with name badmin`,
		`No valid second "1:2:60" for globalevent with name badsec`,
		`No valid type "nope" for globalevent with name badtype`,
		"No interval for globalevent with name nothing",
		"[Error - GlobalEvent::configureEvent] No name for a globalevent.",
	)
}

type unit5 struct {
	master                    Creature
	summons, targets, friends []Creature
}

func (u *fakeUnit) Master() Creature { return u.master }

func (u *fakeUnit) Summons() []Creature { return u.summons }

func (u *fakeUnit) Targets() []Creature { return u.targets }

func (u *fakeUnit) Friends() []Creature { return u.friends }

type monsterCreateCall struct {
	name          string
	pos           position.Position
	extend, force bool
}

type host5 struct {
	createMonsterCalls []monsterCreateCall
	monsterUID         uint32
	monsterResult      world.MonsterCreateResult
	raidNames          []string
	rankingSkills      []uint16
	refreshCount       int
	convinceCalls      int
	challengeCalls     int
	summonName         string
	convincePos        position.Position
	refuseNativeSpell  bool
	spellInReach       bool
}

func (h *fakeHost) CreateMonster(name string, pos position.Position, extend, force bool) (uint32, world.MonsterCreateResult) {
	h.createMonsterCalls = append(h.createMonsterCalls, monsterCreateCall{name, pos, extend, force})
	return h.monsterUID, h.monsterResult
}

func (h *fakeHost) ExecuteRaid(name string) (bool, bool) {
	h.raidNames = append(h.raidNames, name)
	return name == "start", name == "missing"
}

func (h *fakeHost) RefreshMap() { h.refreshCount++ }

func (h *fakeHost) HighscoreString(skill uint16) (string, bool) {
	h.rankingSkills = append(h.rankingSkills, skill)
	return "skill " + strconv.Itoa(int(skill)) + "\x00ignored", true
}

func (h *fakeHost) SummonSpell(_ uint32, _ world.SpellRules, name string) bool {
	h.spellCalls = append(h.spellCalls, "summon")
	h.summonName = name
	return !h.refuseNativeSpell
}

func (h *fakeHost) ConvinceSpell(_ uint32, _ world.SpellRules, pos position.Position) bool {
	h.spellCalls = append(h.spellCalls, "convince")
	h.convincePos = pos
	return !h.refuseNativeSpell
}

func (h *fakeHost) ConvinceCreature(master, target Creature) bool {
	h.convinceCalls++
	target.(*fakeUnit).master = master
	return false
}

func (h *fakeHost) ChallengeCreature(_, _ Creature) bool {
	h.challengeCalls++
	return false
}

func (h *fakeHost) MonsterCanThrowSpell(_, _ Creature, _ int32, _ bool) bool {
	return h.spellInReach
}

type fakeScheduler struct {
	next    uint64
	pending map[uint64]func()
	delays  map[uint64]int64
	stopped []uint64
}

func newFakeScheduler() *fakeScheduler {
	return &fakeScheduler{pending: map[uint64]func(){}, delays: map[uint64]int64{}}
}

func (s *fakeScheduler) AddEvent(delayMS int64, fn func()) uint64 {
	s.next++
	s.pending[s.next], s.delays[s.next] = fn, delayMS
	return s.next
}

func (s *fakeScheduler) StopEvent(id uint64) bool {
	if _, ok := s.pending[id]; !ok {
		return false
	}
	delete(s.pending, id)
	s.stopped = append(s.stopped, id)
	return true
}

func (s *fakeScheduler) runAll() {
	for id, fn := range s.pending {
		delete(s.pending, id)
		fn()
	}
}

func (w *testWorld) loadGlobal(t *testing.T, xml string) {
	t.Helper()
	w.loadXML(t, xml, w.m.GlobalEvents.clear, func(n *tools.XMLNode) { w.m.GlobalEvents.ParseEventNode(n, "", false) })
	w.log.Reset()
}

func (s *fakeScheduler) drain() []int64 {
	var delays []int64
	for len(s.pending) > 0 {
		var first uint64
		for id := range s.pending {
			if first == 0 || id < first {
				first = id
			}
		}
		delays = append(delays, s.delays[first])
		fn := s.pending[first]
		delete(s.pending, first)
		fn()
	}
	return delays
}
