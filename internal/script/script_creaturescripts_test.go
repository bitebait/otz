// SPDX-License-Identifier: GPL-3.0-or-later

package script

import (
	"fmt"
	"testing"

	"github.com/bitebait/otz/internal/luavm"
	"github.com/bitebait/otz/internal/tools"
	lua "github.com/yuin/gopher-lua"
)

func TestCreatureEventsRegisterAndReload(t *testing.T) {
	f := newFixture(t)
	f.write("data/creaturescripts/scripts/c.lua", "function onLogin(cid) return true end\nfunction onLogout(cid, forceLogout) return true end\n")
	f.write("data/creaturescripts/creaturescripts.xml", `<creaturescripts>
	<event type="login" name="Login1" script="c.lua"/>
	<event type="logout" name="Out" script="c.lua"/>
	<event type="login" name="Login1" script="c.lua"/>
	<event type="logout" name="Login1" script="c.lua"/>
	<event type="nope" name="Bad" script="c.lua"/>
	<event type="login" script="c.lua"/>
	<event name="NoType" script="c.lua"/>
</creaturescripts>`)
	c := NewCreatureEvents(f.d)
	if !c.LoadFromXml() {
		t.Fatal(f.log.String())
	}
	if got := len(c.Events()); got != 3 {
		t.Fatalf("event count = %d, want 3", got)
	}
	first := c.GetEventByName("Login1")
	if first == nil || first.Type() != CreatureEventLogin || !first.IsLoaded() || first.ScriptID() < luavm.EventIDUser {
		t.Fatalf("Login1: %+v", first)
	}
	f.wantLog(
		`[Error - CreatureEvent::configureEvent] No valid type for creature event.nope`,
		"[Error - CreatureEvent::configureEvent] No name for creature event.",
		"[Error - CreatureEvent::configureEvent] No type for creature event.",
	)

	oldPtr := first
	if !c.Reload() {
		t.Fatal(f.log.String())
	}
	if again := c.GetEventByName("Login1"); again != oldPtr || !again.IsLoaded() {
		t.Errorf("reload should reuse the Login1 event: got %p, want %p, loaded=%v", again, oldPtr, again.IsLoaded())
	}
	if got := len(c.Events()); got != 3 {
		t.Errorf("event count after reload = %d, want 3", got)
	}
	f.write("data/creaturescripts/creaturescripts.xml", `<creaturescripts>
	<event type="logout" name="Login1" script="c.lua"/>
</creaturescripts>`)
	if !c.Reload() {
		t.Fatal(f.log.String())
	}
	if event := c.GetEventByName("Login1"); event == nil || !event.IsLoaded() || event.Type() != CreatureEventLogout {
		t.Fatalf("expected a loaded logout event after reload: %+v", event)
	}
}

func TestCreatureEventReloadUpdatesBuffer(t *testing.T) {
	f := newFixture(t)
	f.write("data/creaturescripts/lib/empty.lua", "")
	const xml = "data/creaturescripts/creaturescripts.xml"
	const bufferEvent = `<creaturescripts><event type="login" name="Version" buffer="cdata"><![CDATA[
		versionSeen = %d
		_result = true
	]]></event></creaturescripts>`
	f.write(xml, fmt.Sprintf(bufferEvent, 1))
	events := NewCreatureEvents(f.d)
	t.Cleanup(events.Close)
	if !events.LoadFromXml() {
		t.Fatal(f.log.String())
	}
	original := events.GetEventByName("Version")
	p := newFakePlayer(268435457, "Tester", testPos)
	checkVersion := func(want int32) {
		t.Helper()
		event := events.GetEventByName("Version")
		if event == nil || event != original || !event.IsLoaded() {
			t.Fatalf("version %d: event missing, replaced or unloaded", want)
		}
		if !events.playerLogin(p) {
			t.Fatalf("version %d: login failed: %s", want, f.log)
		}
		if got := events.Interface().GlobalNumber("versionSeen", 0); got != want {
			t.Errorf("versionSeen = %d, want %d", got, want)
		}
	}
	checkVersion(1)

	for _, version := range []struct {
		xml  string
		want int32
	}{
		{fmt.Sprintf(bufferEvent, 2), 2},
		{`<creaturescripts><event type="login" name="Version" script="cdata"><![CDATA[
			versionSeen = 3
			return true
		]]></event></creaturescripts>`, 3},
		{fmt.Sprintf(bufferEvent, 4), 4},
	} {
		f.write(xml, version.xml)
		if !events.Reload() {
			t.Fatal(f.log.String())
		}
		checkVersion(version.want)
	}
}

func (w *testWorld) writeCreatureXML(t *testing.T, xml string) {
	t.Helper()
	ce := w.m.CreatureEvents
	ce.clear()
	ce.creatureEvents = nil
	clear(ce.byName)
	ce.loaded = false
	doc, err := tools.ParseXML("creaturescripts.xml", []byte(xml))
	if err != nil {
		t.Fatal(err)
	}
	for _, n := range doc.Root.Children {
		ce.ParseEventNode(n, "", false)
	}
}

func deathWorld(t *testing.T, events ...string) (*testWorld, *fakeUnit) {
	t.Helper()
	w := newTestWorld(t)
	w.p.events = events
	killer := w.host.add(&fakeUnit{id: 0x10000002, name: "Killer", pos: moveFrom, isPlayer: true, guid: 2})
	return w, killer
}

func globalTable(state *lua.LState, name string) []string {
	var out []string
	tbl, ok := state.GetGlobal(name).(*lua.LTable)
	if !ok {
		return nil
	}
	for i := 1; i <= tbl.Len(); i++ {
		out = append(out, tbl.RawGetInt(i).String())
	}
	return out
}

func (w *testWorld) globalOf(vm *lua.LState, name string) string {
	if v := vm.GetGlobal(name); v != lua.LNil {
		return lua.LVAsString(v)
	}
	return "<nil>"
}

func creatureState(w *testWorld) *lua.LState { return w.m.CreatureEvents.Interface().State() }
