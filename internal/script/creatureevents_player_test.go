// SPDX-License-Identifier: GPL-3.0-or-later

package script

import (
	"slices"
	"strings"
	"testing"
	"testing/synctest"

	lua "github.com/yuin/gopher-lua"

	"github.com/bitebait/otz/internal/luavm"
	"github.com/bitebait/otz/internal/position"
	"github.com/bitebait/otz/internal/world"
)

func TestEventAdvance(t *testing.T) {
	w := newTestWorld(t)
	w.p.events = []string{"AdvF", "AdvB"}
	w.writeCreatureXML(t, `<creaturescripts>
	<event type="advance" name="AdvF" event="script"><![CDATA[function onAdvance(cid, skill, oldLevel, newLevel) fn = cid .. ":" .. skill .. ":" .. oldLevel .. ":" .. newLevel return false end]]></event>
	<event type="advance" name="AdvB" event="buffer"><![CDATA[ bf = cid .. ":" .. skill .. ":" .. oldLevel .. ":" .. newLevel ]]></event>
	<event type="advance" name="NotMine" event="buffer"><![CDATA[ never = 1 .. "xxxxxx" ]]></event>
</creaturescripts>`)
	w.hooks.OnAdvance(new(world.Player), 8, 9, 4294967295)
	vm := creatureState(w)
	if got := w.globalOf(vm, "fn"); got != "268435457:8:9:4294967295" {
		t.Errorf("function mode: %s", got)
	}
	if got := w.globalOf(vm, "bf"); got != "268435457:8:9:4294967295" {
		t.Errorf("buffer mode: %s", got)
	}
	if got := w.globalOf(vm, "never"); got != "<nil>" {
		t.Errorf("unregistered event ran: %s", got)
	}
}

func TestEventTextBuffersCarryBytesAndNeverExecute(t *testing.T) {
	const nasty = "a\"b\\c\r\nd\xE1\x00z"
	const injection = `"; injected = true --`
	for _, text := range []string{nasty, injection} {
		w := newTestWorld(t)
		w.p.events = []string{"RB", "RF", "EB", "EF", "TB", "TF"}
		w.writeCreatureXML(t, `<creaturescripts>
	<event type="reportbug" name="RB" event="buffer"><![CDATA[ rb = comment .. "" ]]></event>
	<event type="reportbug" name="RF" event="script"><![CDATA[function onReportBug(cid, comment) rf = comment end]]></event>
	<event type="extendedopcode" name="EB" event="buffer"><![CDATA[ eb = buffer .. "|" .. opcode ]]></event>
	<event type="extendedopcode" name="EF" event="script"><![CDATA[function onExtendedOpcode(cid, opcode, buffer) ef = buffer .. "|" .. opcode end]]></event>
	<event type="textedit" name="TB" event="buffer"><![CDATA[ tb = newText .. "" ]]></event>
	<event type="textedit" name="TF" event="script"><![CDATA[function onTextEdit(cid, item, newText) tf = newText return true end]]></event>
</creaturescripts>`)
		vm := creatureState(w)
		sword := w.host.g.CreateItem(2597, 1)

		w.hooks.OnReportBug(new(world.Player), text)
		if got, want := w.globalOf(vm, "rb"), cString(text); got != want {
			t.Errorf("reportbug buffer: %q, want %q", got, want)
		}
		if got, want := w.globalOf(vm, "rf"), cString(text); got != want {
			t.Errorf("reportbug function: %q, want %q", got, want)
		}
		w.hooks.OnExtendedOpcode(new(world.Player), 7, text)
		if got, want := w.globalOf(vm, "eb"), text+"|7"; got != want {
			t.Errorf("extendedopcode buffer: %q, want %q", got, want)
		}
		if got, want := w.globalOf(vm, "ef"), text+"|7"; got != want {
			t.Errorf("extendedopcode function: %q, want %q", got, want)
		}
		if !w.hooks.OnTextEdit(new(world.Player), sword, text) {
			t.Error("textedit vetoed the edit")
		}
		if got, want := w.globalOf(vm, "tb"), cString(text); got != want {
			t.Errorf("textedit buffer: %q, want %q", got, want)
		}
		if got := w.globalOf(vm, "injected"); got != "<nil>" {
			t.Errorf("injection %q ran: injected = %s\n%s", text, got, w.log.String())
		}
	}
}

func TestEventTextEditAnyFalseDenies(t *testing.T) {
	w := newTestWorld(t)
	w.p.events = []string{"T1", "T2", "T3"}
	w.writeCreatureXML(t, `<creaturescripts>
	<event type="textedit" name="T1" event="script"><![CDATA[function onTextEdit(cid, item, newText) trace = (trace or "") .. "1" itemid = item.itemid return false end]]></event>
	<event type="textedit" name="T2" event="script"><![CDATA[function onTextEdit(cid, item, newText) trace = trace .. "2" return true end]]></event>
	<event type="textedit" name="T3" event="script"><![CDATA[function onTextEdit(cid, item, newText) trace = trace .. "3" end]]></event>
</creaturescripts>`)
	if w.hooks.OnTextEdit(new(world.Player), w.host.g.CreateItem(2597, 1), "x") {
		t.Error("T1 vetoes the event")
	}
	vm := creatureState(w)
	if got := w.globalOf(vm, "trace"); got != "123" {
		t.Errorf("trace = %q", got)
	}
	if got := w.globalOf(vm, "itemid"); got != "2597" {
		t.Errorf("itemid = %q", got)
	}
}

func TestEventLook(t *testing.T) {
	w := newTestWorld(t)
	w.p.events = []string{"LF", "LB"}
	w.writeCreatureXML(t, `<creaturescripts>
	<event type="look" name="LF" event="script"><![CDATA[function onLook(cid, thing, position, lookDistance) lf = thing.itemid .. ":" .. position.x .. ":" .. position.stackpos .. ":" .. lookDistance return false end]]></event>
	<event type="look" name="LB" event="buffer"><![CDATA[ lb = thing .. ":" .. position.y .. ":" .. position.stackpos .. ":" .. lookDistance ]]></event>
</creaturescripts>`)
	item := w.host.g.CreateItem(2160, 1)
	pos := position.Position{X: 101, Y: 102, Z: 7}
	if w.hooks.OnLook(new(world.Player), world.Thing{Item: item}, pos, -1, 3) {
		t.Error("LF cancels the event")
	}
	vm := creatureState(w)
	if got := w.globalOf(vm, "lf"); got != "2160:101:-1:3" {
		t.Errorf("function mode: %q", got)
	}
	if got := w.globalOf(vm, "lb"); !strings.HasSuffix(got, ":102:4294967295:3") {
		t.Errorf("buffer mode: %q", got)
	}
	w.p.events = nil
	if !w.hooks.OnLook(new(world.Player), world.Thing{Item: item}, pos, 0, 0) {
		t.Error("description is returned without an event")
	}
}

func TestEventJoinLeave(t *testing.T) {
	w := newTestWorld(t)
	other := w.host.add(&fakeUnit{id: 0x10000002, name: "Other", pos: testPos, isPlayer: true})
	pa, pb := new(world.Player), new(world.Player)
	w.host.players = map[*world.Player]*fakeUnit{pa: w.p, pb: other}
	w.p.events = []string{"JF", "LF", "JB"}
	w.writeCreatureXML(t, `<creaturescripts>
	<event type="joinchannel" name="JF" event="script"><![CDATA[function onJoinChannel(cid, channel, users) join = cid .. ":" .. channel .. ":" .. #users .. ":" .. users[1] .. ":" .. users[2] end]]></event>
	<event type="leavechannel" name="LF" event="script"><![CDATA[function onLeaveChannel(cid, channel, users) leave = channel .. ":" .. #users end]]></event>
	<event type="joinchannel" name="JB" event="buffer"><![CDATA[
		bufjoin = cid .. ":" .. channel .. ":" .. #users .. ":" .. table.concat(users, ":")
		local condition = createConditionObject(CONDITION_DRUNK, 1000)
		assert(doAddCondition(cid, condition))
	]]></event>
</creaturescripts>`)
	persistentConditions := len(w.d.runtime().conditions)
	w.hooks.OnJoinChannel(pa, 9, []*world.Player{pa, pb})
	w.hooks.OnLeaveChannel(pa, 9, []*world.Player{pb})
	vm := creatureState(w)
	if got := w.globalOf(vm, "join"); got != "268435457:9:2:268435457:268435458" {
		t.Errorf("join = %q", got)
	}
	if got := w.globalOf(vm, "leave"); got != "9:1" {
		t.Errorf("leave = %q", got)
	}
	if got := w.globalOf(vm, "bufjoin"); got != "268435457:9:2:268435457:268435458" {
		t.Errorf("bufjoin = %q, log: %s", got, w.log.String())
	}
	if len(w.d.runtime().conditions) != persistentConditions || len(w.host.conditions) != 1 || w.log.Len() != 0 {
		t.Errorf("buffer condition was not applied and released: %v, log: %s", w.host.conditions, w.log.String())
	}
}

func TestEventChannelUsersOmitLoggingOutPlayers(t *testing.T) {
	w := newTestWorld(t)
	leaving := w.host.add(&fakeUnit{id: 0x10000002, name: "Leaving", pos: testPos, isPlayer: true, loggingOut: true})
	staying := w.host.add(&fakeUnit{id: 0x10000003, name: "Staying", pos: testPos, isPlayer: true})
	pa, pb, pc := new(world.Player), new(world.Player), new(world.Player)
	w.host.players = map[*world.Player]*fakeUnit{pa: w.p, pb: leaving, pc: staying}
	w.p.events = []string{"JF", "LF"}
	w.writeCreatureXML(t, `<creaturescripts>
	<event type="joinchannel" name="JF" event="script"><![CDATA[function onJoinChannel(cid, channel, users) join = cid .. ":" .. #users .. ":" .. users[1] end]]></event>
	<event type="leavechannel" name="LF" event="script"><![CDATA[function onLeaveChannel(cid, channel, users) leave = cid .. ":" .. #users .. ":" .. users[1] end]]></event>
</creaturescripts>`)
	w.hooks.OnJoinChannel(pa, 9, []*world.Player{pa, pb, pc})
	w.hooks.OnLeaveChannel(pa, 9, []*world.Player{pb, pc})
	vm := creatureState(w)
	if got := w.globalOf(vm, "join"); got != "268435457:2:268435457" {
		t.Errorf("join = %q", got)
	}
	if got := w.globalOf(vm, "leave"); got != "268435457:1:268435459" {
		t.Errorf("leave = %q", got)
	}
}

func TestAdvanceSave(t *testing.T) {
	w := newTestWorld(t)
	w.p.events = []string{"AdvanceSave"}
	w.p.saveResult = true
	w.hooks.OnAdvance(new(world.Player), 8, 9, 10)
	if !slices.Equal(w.p.calls, []string{"Save(true)"}) || w.log.Len() != 0 {
		t.Errorf("Player = %q\n%s", w.p.calls, w.log.String())
	}
}

func TestExtendedOpcodeCallbacksPreserveOrderAndPayload(t *testing.T) {
	f := newFixture(t)
	host := newFakeHost(nil)
	setTestPorts(f.d, host)
	const playerID = 0x10000001
	player := host.add(newFakePlayer(playerID, "Tester", testPos))
	player.events = []string{"First", "Next"}
	f.write("data/creaturescripts/creaturescripts.xml", `<creaturescripts>
	<event type="extendedopcode" name="Next" event="buffer"><![CDATA[
		table.insert(received, {"Next", cid, opcode, buffer})
	]]></event>
	<event type="extendedopcode" name="First" script="first.lua"/>
	<event type="extendedopcode" name="Unregistered" event="buffer"><![CDATA[
		table.insert(received, {"Unregistered", cid, opcode, buffer})
	]]></event>
</creaturescripts>`)
	f.write("data/creaturescripts/scripts/first.lua", `function onExtendedOpcode(cid, opcode, buffer)
	table.insert(received, {"First", cid, opcode, buffer})
	legacy.missing()
end
`)
	manager := NewScriptManager(f.d)
	events := manager.CreatureEvents
	t.Cleanup(events.Close)
	if !events.LoadFromXml() {
		t.Fatalf("load creature events: %s", f.log)
	}
	hooks := NewHooks(manager)
	L := events.Interface().State()
	received := L.NewTable()
	L.SetGlobal("received", received)
	legacy := L.NewTable()
	L.SetField(legacy, "missing", L.NewFunction(luavm.NotImplemented("legacy.missing")))
	L.SetGlobal("legacy", legacy)
	f.log.Reset()
	var exits []AuditCall
	manager.SetAuditObserver(func(call AuditCall) {
		if call.Phase == AuditExit {
			exits = append(exits, call)
		}
	})

	hooks.OnExtendedOpcode(nil, 0, "")
	if received.Len() != 0 || len(exits) != 0 || f.log.Len() != 0 {
		t.Fatal("extended opcode dispatched without a player")
	}

	p := new(world.Player)
	frames := []struct {
		opcode uint8
		data   string
	}{
		{0, ""},
		{7, "\x00"},
		{255, strings.Repeat("\xff\x00", 4096)},
	}
	synctest.Test(t, func(t *testing.T) {
		for _, frame := range frames {
			hooks.OnExtendedOpcode(p, frame.opcode, frame.data)
		}
	})
	if want := 2 * len(frames); received.Len() != want || len(exits) != want {
		t.Fatalf("callbacks = %d, audit exits = %d, want %d each", received.Len(), len(exits), want)
	}
	for i, frame := range frames {
		for j, name := range []string{"First", "Next"} {
			index := 2*i + j
			record, ok := received.RawGetInt(index + 1).(*lua.LTable)
			if !ok {
				t.Fatalf("callback %d did not record its arguments", index)
			}
			if record.RawGetInt(1) != lua.LString(name) || record.RawGetInt(2) != lua.LNumber(playerID) ||
				record.RawGetInt(3) != lua.LNumber(frame.opcode) || record.RawGetInt(4) != lua.LString(frame.data) {
				t.Errorf("callback %d (%s) changed its arguments for opcode %d, payload length %d", index, name, frame.opcode, len(frame.data))
			}
			if got := exits[index].Registration.Selector.Name; got != name {
				t.Errorf("audit callback %d = %s, want %s", index, got, name)
			}
		}
		if first, next := exits[2*i], exits[2*i+1]; first.Result != false || next.Result != true ||
			!strings.Contains(first.Error, luavm.NotImplementedText("legacy.missing")) || next.Error != "" {
			t.Errorf("frame %d audit results = %v, %v; errors = %q, %q", i, first.Result, next.Result, first.Error, next.Error)
		}
	}
	if got := strings.Count(f.log.String(), "first.lua:3 in onExtendedOpcode (First) (legacy.missing)"); got != 1 {
		t.Errorf("first occurrence logged %d times: %s", got, f.log)
	}
}
