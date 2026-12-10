// SPDX-License-Identifier: GPL-3.0-or-later

package script

import (
	"runtime"
	"strings"
	"testing"
	"weak"

	lua "github.com/yuin/gopher-lua"

	"github.com/bitebait/otz/internal/tools"
	"github.com/bitebait/otz/internal/world"
)

func TestRegisteredBufferFollowsAliasesAndReload(t *testing.T) {
	checkRegisteredBufferFollowsAliasesAndReload(t, 3)
}

func checkRegisteredBufferFollowsAliasesAndReload(t *testing.T, runs int) {
	t.Helper()
	w := newTestWorld(t)
	attempts := 0
	w.d.onBufferCompile = func() { attempts++ }
	talk := w.m.TalkActions
	register := func(words, body string, override bool) *TalkAction {
		t.Helper()
		xml := "<talkaction words=\"" + words + "\" event=\"buffer\"><![CDATA[" + body + "]]></talkaction>"
		doc, err := tools.ParseXML("talk.xml", []byte(xml))
		if err != nil || !talk.ParseEventNode(doc.Root, "", override) {
			t.Fatalf("register %q: %v, %s", words, err, w.log)
		}
		first, _, _ := strings.Cut(words, ";")
		return talk.ByWords(first)
	}

	body := `saved = function() return param, channel ^ 2 end; _result = false`
	a := register("!left;!right", body, false)
	b := talk.ByWords("!right")
	if a == nil || b == nil || a.buffer != b.buffer || a.buffer.bound != nil {
		t.Fatal("aliases did not share a cold binding")
	}
	in := talk.Interface()
	text := "caf\xe9\"\\\n\r\x00!"
	fire := func(ev *TalkAction, text string) bool {
		return ev.executeSay(w.p, ev.words, text, 3, AuditSelector{}, tools.NameSourceInternal)
	}
	if fire(a, text) {
		t.Fatal("buffer should veto the event")
	}
	bound := a.buffer.bound
	L := in.State()
	L.SetGlobal("first", L.GetGlobal("saved"))
	for range runs - 1 {
		if fire(b, "new") || b.buffer.bound != bound {
			t.Fatal("alias did not reuse the current binding and veto")
		}
	}
	L.Push(L.GetGlobal("first"))
	if err := L.PCall(0, 2, nil); err != nil {
		t.Fatal(err)
	}
	if L.Get(1) != lua.LString(text) || L.Get(2) != lua.LNumber(9) {
		t.Errorf("escaped closure kept (%v, %v)", L.Get(1), L.Get(2))
	}
	L.Pop(2)

	newRegistration := register("!left", "last = param", true)
	if newRegistration.buffer == a.buffer {
		t.Fatal("overridden registration reused the old cache")
	}
	if fire(newRegistration, "state") || L.GetGlobal("last") != lua.LString("state") {
		t.Error("replacement should preserve the VM and read the existing _result")
	}
	in.ReInitState()
	if fire(b, "next") || b.buffer.bound == bound {
		t.Error("active record did not bind to the new generation")
	}
	if in.State().GetTop() != 0 || w.log.Len() != 0 {
		t.Errorf("run left stack entries or errors: %s", w.log)
	}
	if attempts != 3 {
		t.Errorf("compile attempts = %d, want initial, override and reload", attempts)
	}
}

func TestRegisteredBufferCachesSyntaxFailure(t *testing.T) {
	checkRegisteredBufferCachesSyntaxFailure(t, 3)
}

func checkRegisteredBufferCachesSyntaxFailure(t *testing.T, runs int) {
	t.Helper()
	w := newTestWorld(t)
	attempts := 0
	w.d.onBufferCompile = func() { attempts++ }
	in := w.m.TalkActions.Interface()
	e := newEvent(w.d, in)
	if !e.loadBuffer("local bad = @") {
		t.Fatal("registration rejected an invalid buffer before its first use")
	}
	run := func(input string) bool {
		return e.execEvent("TalkAction::executeSay", testPos, func(_ *scriptEnv, b *eventLocals) {
			b.quoted("param", input)
		}, nil)
	}
	if !run("first") || e.buffer.bound == nil {
		t.Fatal("first syntax failure must preserve the default true result")
	}
	bound, before := e.buffer.bound, in.LastError()
	w.log.Reset()
	if !run("second\nline") || e.buffer.bound != bound || in.LastError() == before || w.log.Len() == 0 || attempts != 1 {
		t.Errorf("cached diagnostic did not follow the input line offset: %q", in.LastError())
	}
	for range runs - 2 {
		w.log.Reset()
		if !run("second\nline") || e.buffer.bound != bound || attempts != 1 || w.log.Len() == 0 {
			t.Fatal("warm syntax failure recompiled or lost its diagnostic")
		}
	}
}

func TestRegisteredVariantBufferMatchesDirect(t *testing.T) {
	w := newTestWorld(t)
	attempts := 0
	w.d.onBufferCompile = func() { attempts++ }
	in := w.m.TalkActions.Interface()
	e := newEvent(w.d, in)
	if !e.loadBuffer(`
		seen = {cid, var.type, var.number, var.string, var.pos and var.pos.stackpos}
		line = debug.getinfo(1, "l").currentline
		if var.type == 1 then _result = false end
		if var.type == 2 then _result = nil end
		if var.type == 3 then _result = "no" end
		if var.type == 4 then _result = false; error("variant runtime error") end
	`) {
		t.Fatal("failed to register variant buffer")
	}
	cell := e.buffer
	L := in.State()
	type observation struct {
		result bool
		values [5]lua.LValue
		line   lua.LValue
		log    string
	}
	run := func(v luaVariant, binding *eventBuffer, previous lua.LValue) observation {
		e.buffer = binding
		L.SetGlobal("_result", previous)
		w.log.Reset()
		result := e.execVariant("CreatureSpell::execute", w.p, v)
		got := observation{result: result, line: L.GetGlobal("line"), log: w.log.String()}
		seen, ok := L.GetGlobal("seen").(*lua.LTable)
		if !ok || got.line == lua.LNil || L.GetTop() != 0 {
			t.Fatalf("buffer did not produce its observations with a clean stack, log %s", w.log)
		}
		for i := range got.values {
			got.values[i] = seen.RawGetInt(i + 1)
		}
		return got
	}
	for _, tc := range []struct {
		input    luaVariant
		previous lua.LValue
		result   bool
	}{
		{input: luaVariant{}, previous: lua.LFalse, result: false},
		{input: luaVariant{kind: variantNumber, number: 0xf0000001}, previous: lua.LTrue, result: false},
		{input: luaVariant{kind: variantPosition, pos: testPos, stackpos: -1}, previous: lua.LFalse, result: true},
		{input: luaVariant{kind: variantTargetPosition, pos: testPos, stackpos: -1}, previous: lua.LTrue, result: false},
		{input: luaVariant{kind: variantString, text: "a\"\\\n\r\x00\xe1"}, previous: lua.LFalse, result: true},
	} {
		direct := run(tc.input, nil, tc.previous)
		cached := run(tc.input, cell, tc.previous)
		if direct.result != tc.result || cached != direct {
			t.Errorf("%s direct = %+v, cached = %+v", tc.input.kind, direct, cached)
		}
	}
	if attempts != 1 {
		t.Fatalf("different variants took %d compilation attempts", attempts)
	}
}

func TestRegisteredDeathBufferMatchesDirect(t *testing.T) {
	w, _ := deathWorld(t, "Buf")
	w.writeCreatureXML(t, `<creaturescripts>
	<event type="preparedeath" name="Buf" event="buffer"><![CDATA[
	error("body ran: " .. #deathList)]]></event>
	</creaturescripts>`)
	event := w.m.CreatureEvents.GetEventByName("Buf")
	cell := event.buffer
	cr := w.p
	for _, tc := range []struct {
		name string
		body string
		list []world.DeathEntry
	}{
		{name: "empty"},
		{name: "missing method", list: []world.DeathEntry{{Name: "fire"}, {CreatureID: 0x10000002}}},
		{name: "invalid prefix", list: []world.DeathEntry{{Name: "fire"}, {Name: "life drain"}}},
		{name: "invalid body before runtime", body: "local v = @", list: []world.DeathEntry{{Name: "fire"}}},
		{name: "invalid prefix before body", body: "local v = @", list: []world.DeathEntry{{Name: "mana drain"}}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			original := event.scriptData
			if tc.body != "" {
				event.scriptData = tc.body
			}
			defer func() { event.scriptData, event.buffer = original, cell }()
			event.buffer = nil
			w.log.Reset()
			direct := event.executePrepareDeath(cr, tc.list)
			directLog := w.log.String()
			event.buffer = &eventBuffer{}
			w.log.Reset()
			if got := event.executePrepareDeath(cr, tc.list); got != direct || w.log.String() != directLog {
				t.Errorf("registered = %t, %q\n    direct = %t, %q", got, w.log, direct, directLog)
			}
		})
	}
}

func TestRegisteredBufferReloadKeepsOrCancelsTimers(t *testing.T) {
	f := newFixture(t)
	host, scheduler := newFakeHost(nil), newFakeScheduler()
	setTestPorts(f.d, host)
	f.d.Scheduler = scheduler
	attempts := 0
	f.d.onBufferCompile = func() { attempts++ }
	talk := NewScriptManager(f.d).TalkActions
	in := talk.Interface()
	t.Cleanup(in.Close)
	const xml = "data/talkactions/talkactions.xml"
	const registrations = `<talkactions>
	<talkaction words="!tick" event="buffer"><![CDATA[addEvent(function() ran = (ran or 0) + 1 end, 50)]]></talkaction>
	<talkaction words="!file" event="script" value="keep.lua"/>
	</talkactions>`
	f.write("data/talkactions/lib/fixture.lua", "")
	f.write("data/talkactions/scripts/keep.lua", "function onSay() return false end")
	f.write(xml, registrations)
	if !talk.LoadFromXml() {
		t.Fatal(f.log.String())
	}
	player := host.add(newFakePlayer(0x10000001, "Tester", testPos))
	fire := func(words string) {
		t.Helper()
		event := talk.ByWords(words)
		if event == nil {
			t.Fatalf("missing %s", words)
		}
		want := words == "!tick"
		if got := event.executeSay(player, words, "", 0, AuditSelector{}, tools.NameSourceInternal); got != want {
			t.Fatalf("%s returned %t, want %t, log %s", words, got, want, f.log)
		}
	}
	fire("!tick")
	generation := in.StateGeneration()
	binding := weak.Make(talk.ByWords("!tick").buffer.bound)
	for _, invalid := range []string{"<talkactions>", "<wrong/>"} {
		f.write(xml, invalid)
		if talk.Reload() || in.StateGeneration() != generation || len(scheduler.pending) != 1 {
			t.Fatal("invalid XML retired a live generation or timer")
		}
	}
	scheduler.runAll()
	if in.GlobalNumber("ran", 0) != 1 {
		t.Fatal("preserved generation did not run the timer once")
	}
	fire("!tick")
	stale := scheduler.pending[scheduler.next]
	f.write(xml, registrations)
	f.write("data/talkactions/scripts/keep.lua", "function onSay(")
	if talk.Reload() || in.StateGeneration() == generation || len(scheduler.pending) != 0 {
		t.Fatalf("partially invalid reload retained the old generation, log %s", f.log)
	}
	stale()
	if in.GlobalNumber("ran", 0) != 0 || len(in.Timers) != 0 {
		t.Fatal("already queued callback survived closing its generation")
	}
	fire("!file")
	fire("!tick")
	if attempts != 2 {
		t.Fatalf("compile attempts across reload = %d", attempts)
	}
	runtime.GC()
	if binding.Value() != nil {
		t.Error("old registration binding survived reload and GC")
	}
}
