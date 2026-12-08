// SPDX-License-Identifier: GPL-3.0-or-later

package script

import (
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/bitebait/otz/internal/dispatch"
	"github.com/bitebait/otz/internal/enums"
	"github.com/bitebait/otz/internal/persist"
	"github.com/bitebait/otz/internal/position"
	"github.com/bitebait/otz/internal/tools"
	lua "github.com/yuin/gopher-lua"
)

func FuzzGlobalEventsXML(f *testing.F) {
	const seed = `<globalevents>
		<globalevent name="start" type="startup" buffer="return true"/>
		<globalevent name="think" interval="2000" buffer="return true"/>
		<globalevent name="think" interval="3000" buffer="return false"/>
		<globalevent name="timer" time="12:34:56" buffer="return true"/>
		<globalevent name="invalid" time="24:00:00" buffer="return true"/>
		<globalevent name="no-interval" buffer="return true"/>
		<globalevent type="startup" buffer="return true"/>
	</globalevents>`
	const clamped = `<globalevents><globalevent name="short" interval="0" event="script"><![CDATA[return true]]></globalevent></globalevents>`
	f.Add(seed)
	f.Add(clamped)
	f.Add(`<globalevents><globalevent`)
	f.Add(`<globalevent/>`)
	f.Fuzz(func(t *testing.T, source string) {
		if len(source) > maxXML {
			t.Skip()
		}
		d := fuzzDeps(t)
		g := NewGlobalEvents(d)
		loaded := fuzzEvents(t, source, d, g)
		for _, group := range []map[string]*GlobalEvent{g.thinkMap, g.serverMap, g.timerMap} {
			for name, ev := range group {
				if ev.Name() != name || ev.last != d.nowMS() {
					t.Fatal("global event has inconsistent registration or initial time")
				}
			}
		}
		if source == seed {
			start, think, timer := g.serverMap["start"], g.thinkMap["think"], g.timerMap["timer"]
			if !loaded || start == nil || start.Type() != GlobalEventStartup ||
				think == nil || think.Interval() != 2000 ||
				timer == nil || timer.Interval() != 12<<16|34<<8|56 ||
				len(g.serverMap) != 1 || len(g.thinkMap) != 1 || len(g.timerMap) != 1 {
				t.Fatal("expected startup, interval, and valid timer registrations")
			}
		}
		if source == clamped {
			event := g.thinkMap["short"]
			if !loaded || event == nil || event.Interval() != int32(dispatch.MinTicks.Milliseconds()) || event.ScriptID() == 0 {
				t.Fatal("expected a scripted global event at the minimum interval")
			}
		}
	})
}

func TestGlobalEventInterval(t *testing.T) {
	f := newFixture(t)
	for _, tc := range []struct {
		attribute string
		want      int32
	}{
		{`interval="4294967351tail"`, 55},
		{`interval="2147483648"`, 50},
		{`interval="2147483647"`, 2147483647},
		{`time="23:59:59"`, 23<<16 | 59<<8 | 59},
	} {
		t.Run(tc.attribute, func(t *testing.T) {
			doc, err := tools.ParseXML("probe.xml", []byte(`<globalevent name="probe" `+tc.attribute+`/>`))
			if err != nil {
				t.Fatal(err)
			}
			event := newGlobalEvent(f.d, nil)
			if !event.configureEvent(doc.Root) || event.Interval() != tc.want {
				t.Fatalf("interval = %d, expected %d", event.Interval(), tc.want)
			}
		})
	}
}

func TestRecordInsertsAndBroadcasts(t *testing.T) {
	w := newTestWorld(t)
	other := w.host.add(newFakePlayer(0x10000002, "Other", position.Position{X: 102, Y: 100, Z: 7}))

	w.hooks.OnRecord(5, 4, nil)
	if w.log.Len() != 0 {
		t.Fatalf("log:\n%s", w.log.String())
	}
	if len(w.db.queries) != 1 {
		t.Fatalf("queries = %v", w.db.queries)
	}
	re := regexp.MustCompile("^INSERT INTO `server_record` \\(`record`, `world_id`, `timestamp`\\) VALUES \\(5, 0, \\d{10}\\);$")
	if !re.MatchString(w.db.queries[0]) {
		t.Errorf("INSERT = %q", w.db.queries[0])
	}

	if len(w.sched.pending) != 1 {
		t.Fatalf("scheduled events = %d", len(w.sched.pending))
	}
	for id, d := range w.sched.delays {
		if d != 150 {
			t.Errorf("event %d delay = %d ms", id, d)
		}
	}
	w.sched.runAll()
	want := "24 New record: 5 players are logged in."
	for _, u := range []*fakeUnit{w.p, other} {
		if got := w.textsOf(u); len(got) != 1 || got[0] != want {
			t.Errorf("%s received %q", u.name, got)
		}
	}
	if w.log.Len() != 0 {
		t.Errorf("log do timer:\n%s", w.log.String())
	}
}

func TestRecordWaitsForStoreBeforeSchedulingBroadcast(t *testing.T) {
	w := newTestWorld(t)
	w.loadGlobal(t, `<globalevents>
	<globalevent name="record" type="record" event="script"><![CDATA[
		function onRecord(current)
			storeOnlineRecord(1700000000, function(log)
				addEvent(function()
					log("New record: " .. current .. " players are logged in.")
				end, 150)
			end)
		end
	]]></globalevent>
</globalevents>`)
	var complete func()
	w.d.StoreOnlineRecord = func(record persist.RecordWrite, done func()) bool {
		if record.Count != 5 || record.Timestamp != 1700000000 {
			t.Errorf("record = %+v", record)
		}
		complete = done
		return true
	}
	var line string
	w.d.LogOnlineRecord = func(msg string) { line = msg }

	w.hooks.OnRecord(5, 4, nil)
	if complete == nil || len(w.sched.pending) != 0 || len(w.db.queries) != 0 {
		t.Fatalf("record did not wait for the writer: %v pending timers, %v queries", len(w.sched.pending), w.db.queries)
	}
	complete()
	if line != "" {
		t.Fatal("record announced before the timer")
	}
	delays := w.sched.drain()
	if len(delays) != 1 || delays[0] != 150 || line != "New record: 5 players are logged in." {
		t.Errorf("delays = %v, announcement = %q", delays, line)
	}
	if value := w.m.GlobalEvents.Interface().State().GetGlobal("storeOnlineRecord"); value != lua.LNil {
		t.Errorf("record writer remains visible outside the callback: %v", value)
	}
}

func TestGlobalServerEvents(t *testing.T) {
	w := newTestWorld(t)
	w.loadGlobal(t, `<globalevents>
	<globalevent name="b" type="startup" event="script"><![CDATA[function onStartup() order = (order or "") .. "b" end]]></globalevent>
	<globalevent name="a" type="startup" event="script"><![CDATA[function onStartup() order = (order or "") .. "a" return false end]]></globalevent>
	<globalevent name="s" type="shutdown" event="script"><![CDATA[function onShutdown() order = order .. "S" end]]></globalevent>
	<globalevent name="g" type="globalsave" event="script"><![CDATA[function onGlobalSave() order = order .. "G" end]]></globalevent>
</globalevents>`)
	w.hooks.GlobalStartup()
	w.hooks.GlobalShutdown()
	w.hooks.GlobalSave()
	if got := w.globalOf(w.m.GlobalEvents.Interface().State(), "order"); got != "abSG" {
		t.Errorf("order = %q", got)
	}
}

func TestGlobalThink(t *testing.T) {
	w := newTestWorld(t)
	t0 := time.Unix(1700000000, 0)
	w.d.Now = func() time.Time { return t0 }
	w.loadGlobal(t, `<globalevents>
	<globalevent name="z" interval="2000" event="buffer"><![CDATA[ ticks = (ticks or "") .. "z" .. interval .. "," ]]></globalevent>
	<globalevent name="y" interval="2000" event="script"><![CDATA[function onThink(interval) ticks = (ticks or "") .. "y" .. interval .. "," return false end]]></globalevent>
	<globalevent name="fast" interval="10" event="buffer"><![CDATA[ fast = (fast or 0) + 1 ]]></globalevent>
</globalevents>`)
	if got := w.m.GlobalEvents.thinkMap["fast"].Interval(); got != 50 {
		t.Errorf("minimum interval = %d, want 50", got)
	}
	ms := t0.UnixMilli()
	w.hooks.GlobalThink(ms + 49)
	w.hooks.GlobalThink(ms + 50)
	w.hooks.GlobalThink(ms + 1999)
	vm := w.m.GlobalEvents.Interface().State()
	if got := w.globalOf(vm, "ticks"); got != "<nil>" || w.globalOf(vm, "fast") != "2" {
		t.Errorf("before 2000 ms: ticks=%s fast=%s", got, w.globalOf(vm, "fast"))
	}
	w.hooks.GlobalThink(ms + 2000)
	if got := w.globalOf(vm, "ticks"); got != "y2000,z2000," {
		t.Errorf("ticks = %q", got)
	}
	if !strings.Contains(w.log.String(), "[Error - GlobalEvents::think] Couldn't execute event: y\n") {
		t.Errorf("log = %q", w.log.String())
	}
	w.hooks.GlobalThink(ms + 3999)
	if got := w.globalOf(vm, "ticks"); got != "y2000,z2000," {
		t.Errorf("last = now: fired before 4000: %q", got)
	}
	w.hooks.GlobalThink(ms + 4000)
	if got := w.globalOf(vm, "ticks"); got != "y2000,z2000,y2000,z2000," {
		t.Errorf("ticks = %q", got)
	}
}

func TestGlobalTimer(t *testing.T) {
	w := newTestWorld(t)
	w.loadGlobal(t, `<globalevents>
	<globalevent name="t" time="21:35:11" event="script"><![CDATA[function onTime(time) fired = (fired or "") .. time .. "," end]]></globalevent>
	<globalevent name="u" at="21:35" event="buffer"><![CDATA[ firedBuf = (firedBuf or "") .. time .. "," ]]></globalevent>
	<globalevent name="v" time="00:00:00" event="buffer"><![CDATA[ midnight = (midnight or 0) + 1 ]]></globalevent>
</globalevents>`)
	w.m.GlobalEvents.timerMap["nil"] = nil
	loc := time.FixedZone("game", 9*60*60)
	at := func(h, m, s int) time.Time { return time.Date(2026, 11, 23, h, m, s, 0, loc) }
	w.hooks.GlobalTimer(at(21, 34, 59))
	w.hooks.GlobalTimer(at(21, 35, 1))
	w.hooks.GlobalTimer(at(21, 35, 1))
	w.hooks.GlobalTimer(at(21, 35, 10))
	w.hooks.GlobalTimer(at(21, 35, 12))
	w.hooks.GlobalTimer(at(21, 35, 9))
	w.hooks.GlobalTimer(at(21, 35, 12))
	vm := w.m.GlobalEvents.Interface().State()
	if got := w.globalOf(vm, "fired"); got != "1385227," {
		t.Errorf("fired = %q", got)
	}
	if got := w.globalOf(vm, "firedBuf"); got != "1385216," {
		t.Errorf("firedBuf = %q", got)
	}
	w.hooks.GlobalTimer(at(23, 59, 59))
	w.hooks.GlobalTimer(at(24, 0, 1))
	w.hooks.GlobalTimer(at(24, 0, 1))
	if got := w.m.GlobalEvents.Interface().GlobalNumber("midnight", 0); got != 1 {
		t.Errorf("midnight = %v", got)
	}
	w.hooks.GlobalTimer(at(48, 0, 0))
	if got := w.m.GlobalEvents.Interface().GlobalNumber("midnight", 0); got != 2 {
		t.Errorf("midnight after other day = %v", got)
	}
}

func TestSaveAndClean(t *testing.T) {
	w := newTestWorld(t)
	t0 := time.Unix(1700000000, 0)
	w.d.Now = func() time.Time { return t0 }
	if !w.m.GlobalEvents.Reload() {
		t.Fatalf("reload global events:\n%s", w.log.String())
	}
	w.log.Reset()
	ms := t0.UnixMilli()
	warn := itoaClass(enums.MSG_STATUS_WARNING)

	w.hooks.GlobalThink(ms + 899999)
	if len(w.p.texts) != 0 {
		t.Fatalf("before 900000 ms: %v", w.textsOf(w.p))
	}
	w.hooks.GlobalThink(ms + 900000)
	delays := w.sched.drain()
	want := []string{warn + " Full server save within 120 seconds, please mind it may freeze!", warn + " Full server save within 30 seconds, please mind it may freeze!"}
	if got := w.textsOf(w.p); !slices.Equal(got, want) {
		t.Errorf("save broadcasts = %q\nwant %q", got, want)
	}
	if !slices.Equal(delays, []int64{30000, 30000, 30000, 30000}) {
		t.Errorf("delays = %v", delays)
	}
	if !slices.Equal(w.host.calls, []string{"SaveServer(false)"}) {
		t.Errorf("Host = %q", w.host.calls)
	}

	delete(w.m.GlobalEvents.thinkMap, "save")
	w.p.texts, w.host.calls, w.host.cleanedMap = nil, nil, 2
	w.hooks.GlobalThink(ms + 7200000)
	if got := w.textsOf(w.p); !slices.Equal(got, []string{warn + " Game map cleaning within 30 seconds, please pick up your items!"}) {
		t.Errorf("clean warning = %q", got)
	}
	if delays := w.sched.drain(); !slices.Equal(delays, []int64{30000}) {
		t.Errorf("clean delay = %v", delays)
	}
	if got := w.textsOf(w.p); len(got) != 2 || got[1] != warn+" Game map cleaned, next clean in 2 hours." {
		t.Errorf("after the clean = %q", got)
	}
	if strings.Contains(w.log.String(), "[Error") || strings.Contains(w.log.String(), "[Lua Error") {
		t.Errorf("log:\n%s", w.log.String())
	}
}
