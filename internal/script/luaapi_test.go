// SPDX-License-Identifier: GPL-3.0-or-later

package script

import (
	"fmt"
	"strings"
	"testing"

	"github.com/bitebait/otz/internal/enums"
)

func TestTimerWithRemovedThings(t *testing.T) {
	w := newTestWorld(t)
	in := w.m.Actions.Interface()
	t.Cleanup(in.Close)
	const uid = 5501
	bag := w.host.g.CreateItem(1987, 1)
	w.host.Tile(testPos).InternalAddItem(bag)
	bag.SetUniqueID(uid)
	w.hooks.AddUniqueThing(bag)

	if !in.LoadBuffer(fmt.Sprintf(`
		local cid, uid = %d, %d
		local temporary = doCreateItemEx(1987)
		assert(isCreature(cid) and isContainer(uid) and isContainer(temporary))
		fired = addEvent(function(c, u, tmp)
			assert(c == cid and u == uid and tmp == temporary)
			assert(not isCreature(c) and not isContainer(u) and not isContainer(tmp))
			ran = (ran or 0) + 1
		end, 50, cid, uid, temporary)
		canceled = addEvent(function(c, u) canceledRan = true end, 50, cid, uid)
	`, w.p.ID(), uid)) {
		t.Fatal(w.log.String())
	}
	if len(w.sched.pending) != 2 || len(in.Timers) != 2 {
		t.Fatalf("scheduled: queue=%d Lua=%d", len(w.sched.pending), len(in.Timers))
	}
	canceled := in.Timers[uint32(in.GlobalNumber("canceled", 0))]
	if canceled == nil || w.sched.pending[canceled.EventID] == nil {
		t.Fatal("missing timer to cancel")
	}
	canceledTask := w.sched.pending[canceled.EventID]
	if got := w.host.g.RemoveItem(bag, -1); got != enums.RET_NOERROR || !bag.IsRemoved() {
		t.Fatalf("remove item: result=%d removed=%t", got, bag.IsRemoved())
	}
	w.host.RemoveCreature(w.p)
	if !w.p.IsRemoved() {
		t.Fatal("player was not removed")
	}
	if !in.LoadBuffer(`assert(stopEvent(canceled) and not stopEvent(canceled))`) {
		t.Fatal(w.log.String())
	}
	if len(w.sched.pending) != 1 || len(in.Timers) != 1 {
		t.Fatalf("after stopEvent: queue=%d Lua=%d", len(w.sched.pending), len(in.Timers))
	}
	canceledTask()
	w.sched.runAll()
	if !in.LoadBuffer(`assert(ran == 1 and canceledRan == nil and not stopEvent(fired))`) {
		t.Fatal(w.log.String())
	}
	if len(w.sched.pending) != 0 || len(in.Timers) != 0 || w.log.Len() != 0 {
		t.Fatalf("after firing: queue=%d Lua=%d log=%s", len(w.sched.pending), len(in.Timers), w.log)
	}
}

func TestTimerAfterReload(t *testing.T) {
	f := newFixture(t)
	sched := newFakeScheduler()
	setTestPorts(f.d, newFakeHost(nil))
	f.d.Scheduler = sched
	f.write("data/actions/lib/empty.lua", "")
	f.write("data/actions/actions.xml", "<actions/>")
	actions := NewScriptManager(f.d).Actions
	in := actions.Interface()
	t.Cleanup(in.Close)
	if !actions.LoadFromXml() {
		t.Fatal(f.log.String())
	}
	if !in.LoadBuffer(`old = addEvent(function() oldRan = true end, 50)`) {
		t.Fatal(f.log.String())
	}
	old := in.GlobalNumber("old", 0)
	stale := sched.pending[1]
	if old <= 0 || len(sched.pending) != 1 || stale == nil {
		t.Fatal("missing old timer")
	}
	generation := in.StateGeneration()
	if !actions.Reload() || in.StateGeneration() == generation || len(in.Timers) != 0 {
		t.Fatalf("reload did not replace VM and clear timers: %s", f.log)
	}
	if len(sched.pending) != 0 || len(sched.stopped) != 1 || sched.stopped[0] != 1 {
		t.Fatalf("reload did not cancel old timer: pending=%d stopped=%v", len(sched.pending), sched.stopped)
	}

	if !in.LoadBuffer(fmt.Sprintf(`
		assert(old == nil and not stopEvent(%d))
		nextID = addEvent(function(arg) nextRan = arg end, 50, 42)
		assert(nextID > %d)
	`, old, old)) {
		t.Fatal(f.log.String())
	}
	stale()
	if len(in.Timers) != 1 || len(sched.pending) != 1 ||
		!in.LoadBuffer(`assert(oldRan == nil and nextRan == nil)`) {
		t.Fatalf("old task touched the new VM: %s", f.log)
	}
	sched.runAll()
	if !in.LoadBuffer(`assert(nextRan == 42 and oldRan == nil and not stopEvent(nextID))`) {
		t.Fatal(f.log.String())
	}
	if len(in.Timers) != 0 || len(sched.pending) != 0 || f.log.Len() != 0 {
		t.Fatalf("after firing: queue=%d Lua=%d log=%s", len(sched.pending), len(in.Timers), f.log)
	}
}

func TestTimerCoercion(t *testing.T) {
	w := newTestWorld(t)
	in := w.m.Actions.Interface()
	t.Cleanup(in.Close)
	if !in.LoadBuffer(`
		idBool = addEvent(function() end, true)
		idWrap = addEvent(function() end, "4294967345.875")
		assert(stopEvent(tostring(idBool + 2^32) .. ".875"))
		assert(not stopEvent(idBool))
	`) {
		t.Fatal(in.LastError())
	}
	if got := w.sched.delays[1]; got != 50 {
		t.Errorf("boolean: passed delay = %d ms, want 50", got)
	}
	timer := in.Timers[uint32(in.GlobalNumber("idWrap", 0))]
	if timer == nil {
		t.Fatal("missing timer with a converted delay")
	}
	if got := w.sched.delays[timer.EventID]; got != 49 {
		t.Errorf("string: passed delay = %d ms, want 49 before scheduling", got)
	}
	if len(w.sched.stopped) != 1 || w.sched.stopped[0] != 1 {
		t.Errorf("stopEvent should cancel only the first timer: %v", w.sched.stopped)
	}
}

func TestAddEventStopEvent(t *testing.T) {
	w := newTestWorld(t)
	in := w.m.Actions.Interface()
	if !in.LoadBuffer(`
		_n = 0
		function bump(a, b) _n = _n + a + b end
		_id = addEvent(bump, 10, 3, 4)
		_stopped = stopEvent(_id)
		_again = stopEvent(_id)
		_id2 = addEvent(bump, 500, 1, 2)
		_bad = addEvent(5, 100)
	`) {
		t.Fatal(in.LastError())
	}
	if in.GlobalNumber("_id", 0) != 1001 || !in.GlobalBool("_stopped", false) || in.GlobalBool("_again", true) {
		t.Errorf("id=%d stopped=%v again=%v", in.GlobalNumber("_id", 0), in.GlobalBool("_stopped", false), in.GlobalBool("_again", true))
	}
	if in.GlobalBool("_bad", true) {
		t.Error("addEvent without a function should return false")
	}
	if !strings.Contains(w.log.String(), "(luaAddEvent) Callback parameter should be a function.") {
		t.Errorf("log = %q", w.log.String())
	}
	if len(w.sched.stopped) != 1 || len(w.sched.pending) != 1 {
		t.Errorf("stopped %v, pending %d", w.sched.stopped, len(w.sched.pending))
	}
	if d := w.sched.delays[2]; d != 500 {
		t.Errorf("delay = %d", d)
	}
	w.sched.runAll()
	if n := in.GlobalNumber("_n", 0); n != 3 {
		t.Errorf("callback added %d, want 3", n)
	}
	if len(in.Timers) != 0 {
		t.Errorf("remaining timers: %d", len(in.Timers))
	}
}

func TestAddEventDelayWidth(t *testing.T) {
	w := newTestWorld(t)
	in := w.m.Actions.Interface()
	t.Cleanup(in.Close)
	for _, tc := range []struct {
		name  string
		delay string
		want  int64
	}{
		{"below the minimum", "49.875", 50},
		{"negative", "-2^32 + 1000", 50},
		{"maximum uint32", "2^32 - 1", 1<<32 - 1},
		{"wraps to zero", "2^32", 0},
		{"wraps to 49", "2^32 + 49", 49},
		{"wraps to 50", "2^32 + 50", 50},
		{"fractional string", `"4294968296.875"`, 1000},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if !in.LoadBuffer(fmt.Sprintf("eventId = addEvent(function() end, %s)", tc.delay)) {
				t.Fatal(in.LastError())
			}
			timer := in.Timers[uint32(in.GlobalNumber("eventId", 0))]
			if timer == nil {
				t.Fatal("missing Lua timer")
			}
			if got, ok := w.sched.delays[timer.EventID]; !ok || got != tc.want {
				t.Errorf("delay passed to scheduler = %d ms (scheduled = %t), want %d ms", got, ok, tc.want)
			}
			if !in.LoadBuffer("assert(stopEvent(eventId))") {
				t.Fatal(in.LastError())
			}
		})
	}
}
