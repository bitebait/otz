// SPDX-License-Identifier: GPL-3.0-or-later

package script

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/bitebait/otz/internal/luavm"
	"github.com/bitebait/otz/internal/otb"
	"github.com/bitebait/otz/internal/otbm"
	"github.com/bitebait/otz/internal/position"
	"github.com/bitebait/otz/internal/tools"
	"github.com/bitebait/otz/internal/world"
	lua "github.com/yuin/gopher-lua"
)

func TestXMLSelectorsAndDispatch(t *testing.T) {
	w := newTestWorld(t)
	dir := t.TempDir()
	xmlFile := filepath.Join(dir, "audit.xml")
	if err := os.WriteFile(xmlFile, []byte(`<mod name="audit" enabled="yes">
  <talkaction words="!aud-one;!aud-two" channel="7" event="script"><![CDATA[ return false ]]></talkaction>
  <talkaction words="!aud-error" event="buffer"><![CDATA[ error("audit failure") ]]></talkaction>
  <talkaction words="!aud-syntax" event="buffer"><![CDATA[ local = ]]></talkaction>
  <talkaction words="!aud-native" function="housebuy"/>
  <movevent type="StepIn" itemid="7943-7944" override="yes" event="buffer"><![CDATA[ _result = true ]]></movevent>
</mod>`), 0o600); err != nil {
		t.Fatal(err)
	}
	w.d.ModsDir = dir + "/"
	if !w.m.LoadMods() {
		t.Fatal(w.log.String())
	}
	regs := w.m.AuditRegistrations()
	find := func(selector AuditSelector, index int, mode AuditMode) AuditRegistration {
		t.Helper()
		i := slices.IndexFunc(regs, func(reg AuditRegistration) bool {
			return filepath.Clean(reg.XMLFile) == filepath.Clean(xmlFile) && reg.Selector == selector
		})
		if i < 0 || regs[i].XMLIndex != index || regs[i].XMLLine != index+1 || regs[i].Mode != mode {
			t.Fatalf("unexpected registration for %+v at index %d", selector, i)
		}
		return regs[i]
	}
	first := find(AuditSelector{Kind: "words", Name: "!aud-one"}, 1, AuditScript)
	alias := find(AuditSelector{Kind: "words", Name: "!aud-two"}, 1, AuditScript)
	failed := find(AuditSelector{Kind: "words", Name: "!aud-error"}, 2, AuditBuffer)
	syntax := find(AuditSelector{Kind: "words", Name: "!aud-syntax"}, 3, AuditBuffer)
	native := find(AuditSelector{Kind: "words", Name: "!aud-native"}, 4, AuditNative)
	move := find(AuditSelector{Kind: "itemid", ID: 7944, MoveType: MoveEventStepIn}, 5, AuditBuffer)
	if first.Callback != "onSay" || native.Callback != "housebuy" {
		t.Fatalf("callbacks: %q, %q", first.Callback, native.Callback)
	}

	var calls []AuditCall
	w.m.SetAuditObserver(func(call AuditCall) { calls = append(calls, call) })
	say := func(channel uint16, words string) bool {
		return w.m.TalkActions.onPlayerSay(w.p, channel, words, false)
	}
	if say(1, "!aud-two") || len(calls) != 0 {
		t.Fatalf("wrong channel dispatched: %+v", calls)
	}
	check := func(reg AuditRegistration, result any, errText string, entered bool) {
		t.Helper()
		last := len(calls) - 1
		if last < 0 {
			t.Fatal("no output observed")
		}
		end := calls[last]
		if end.Phase != AuditExit || end.Registration != reg || end.Result != result ||
			(errText == "" && end.Error != "") || !strings.Contains(end.Error, errText) {
			t.Fatalf("output: %+v", end)
		}
		if entered {
			if last != 1 || calls[0].Phase != AuditEnter || calls[0].ID != end.ID || calls[0].Registration != reg {
				t.Fatalf("input/output pair: %+v", calls)
			}
		} else if last != 0 {
			t.Fatalf("callback did not run: %+v", calls)
		}
		calls = nil
	}
	if say(7, "!aud-two") {
		t.Fatal("the alias should return false")
	}
	check(alias, false, "", true)
	if !say(1, "!aud-error") || !strings.Contains(w.log.String(), "audit failure") {
		t.Fatal("original return value or warning from the buffer changed")
	}
	check(failed, true, "audit failure", true)
	if !say(1, "!aud-syntax") {
		t.Fatal("original return value for the invalid buffer changed")
	}
	check(syntax, true, "near", false)
	w.host.talkFn = func(string, Creature, string, string) bool { return true }
	if !say(1, "!aud-native") {
		t.Fatal("native return value changed")
	}
	check(native, true, "", true)

	tilePos := position.New(testPos.X+1, testPos.Y, testPos.Z)
	if err := w.host.g.LoadTile(tilePos, 0, 0, []otbm.ItemData{{ID: 7944}}); err != nil {
		t.Fatal(err)
	}
	creature := new(world.Creature)
	w.host.wrapped = map[*world.Creature]*fakeUnit{creature: w.p}
	if got := w.hooks.OnCreatureMove(nil, creature, nil, w.host.Tile(tilePos), true); got != 1 {
		t.Fatalf("StepIn = %d", got)
	}
	check(move, true, "", true)

	w.m.SetAuditObserver(nil)
	if say(7, "!aud-one") || len(calls) != 0 {
		t.Fatalf("observer was disabled: %+v", calls)
	}
}

func TestActionRange(t *testing.T) {
	w := newTestWorld(t)
	dir := t.TempDir()
	xmlFile := filepath.Join(dir, "range.xml")
	if err := os.WriteFile(xmlFile, []byte(`<mod name="range" enabled="yes">
  <action fromid="2545" toid="2547" override="yes" event="buffer"><![CDATA[ _result = item.itemid == 2546 ]]></action>
</mod>`), 0o600); err != nil {
		t.Fatal(err)
	}
	w.d.ModsDir = dir + "/"
	if !w.m.LoadMods() {
		t.Fatal(w.log.String())
	}
	regs := make(map[int32]AuditRegistration)
	for _, reg := range w.m.AuditRegistrations() {
		if filepath.Clean(reg.XMLFile) == filepath.Clean(xmlFile) && reg.Mechanism == "actions" && reg.Selector.Kind == "itemid" &&
			reg.XMLIndex == 1 && reg.XMLLine == 2 && reg.Mode == AuditBuffer && reg.Callback == "onUse" {
			regs[reg.Selector.ID] = reg
		}
	}
	if len(regs) != 3 || regs[2545].XMLIndex == 0 || regs[2546].XMLIndex == 0 || regs[2547].XMLIndex == 0 {
		t.Fatalf("range registrations: %+v", regs)
	}
	var calls []AuditCall
	w.m.SetAuditObserver(func(call AuditCall) { calls = append(calls, call) })
	item := w.host.CreateItem(2546, 1)
	if !w.hooks.UseItem(nil, item, position.NewEx(testPos.X, testPos.Y, testPos.Z, 0), 0) {
		t.Fatal(w.log.String())
	}
	checkAuditPair(t, calls, regs[2546], true)
	if calls[1].Error != "" {
		t.Fatal(calls[1].Error)
	}
}

const onUse = "function onUse(cid, item, frompos, item2, topos) return true end\n"

func TestActionsRegistration(t *testing.T) {
	f := newFixture(t)
	f.write("data/actions/scripts/a.lua", onUse)
	f.write("data/actions/actions.xml", `<actions>
	<action itemid="100;200-202" event="script" value="a.lua"/>
	<action fromid="300" toid="302" script="a.lua" allowfaruse="1" blockwalls="0"/>
	<action uniqueid="1000;1001" script="a.lua"/>
	<action fromuid="2000" touid="2001" script="a.lua"/>
	<action actionid="5" script="a.lua"/>
	<action fromaid="6" toaid="7" script="a.lua"/>
	<action default="1" script="a.lua"/>
	<action itemid="100" script="a.lua"/>
	<action itemid="400" function="increaseItemId"/>
	<action itemid="401" function="nope"/>
	<action itemid="402" script="missing.lua"/>
	<action itemid="403"><![CDATA[ return false ]]></action>
	<action itemid="404" script="cdata"><![CDATA[ return true ]]></action>
</actions>`)
	a := NewActions(f.d)
	if !a.LoadFromXml() {
		t.Fatalf("LoadFromXml failed:\n%s", f.log.String())
	}
	items, uniques, aids, def := a.Counts()
	if items != 10 {
		t.Errorf("itemid: %d", items)
	}
	if uniques != 4 || aids != 3 || !def {
		t.Errorf("unique=%d actionid=%d default=%v", uniques, aids, def)
	}
	if x := a.ByItemID(300); x == nil || !x.AllowFarUse() || x.CheckLineOfSight() {
		t.Errorf("attributes for 300: %+v", x)
	}
	if x := a.ByItemID(100); x == nil || x.AllowFarUse() || !x.CheckLineOfSight() || x.ScriptID() < luavm.EventIDUser {
		t.Errorf("action 100: %+v", x)
	}
	if x := a.ByItemID(400); x == nil || x.Function() != "increaseitemid" || x.IsScripted() {
		t.Errorf("action 400: %+v", x)
	}
	if x := a.ByItemID(403); x == nil || x.scripted != eventScriptBuffer || strings.TrimSpace(x.ScriptData()) != "return false" {
		t.Errorf("action 403 (node contents used as a buffer): %+v", x)
	}
	if x := a.ByItemID(404); x == nil || x.scripted != eventScriptTrue {
		t.Errorf("action 404 (script=cdata wraps the function): %+v", x)
	}
	f.wantLog(
		"[Warning - Actions::registerEvent] Duplicate registered item id: 100",
		"[Warning - Action::loadFunction] Function \"nope\" does not exist.",
		"[Error - LuaInterface::loadFile] cannot open ",
		"[Warning - Event::loadScript] Cannot load script (",
	)
	st := a.Stats()
	if st.Nodes != 13 || st.Configured != 13 || st.Loaded != 11 || st.Registered != 10 {
		t.Errorf("stats: %+v", st)
	}
}

func TestActionsOverrideAndDuplicates(t *testing.T) {
	f := newFixture(t)
	f.write("data/actions/scripts/a.lua", onUse)
	f.write("data/actions/actions.xml", `<actions>
	<action itemid="1" script="a.lua"/>
	<action itemid="1" script="a.lua" override="yes"/>
	<action fromid="1" toid="3" script="a.lua"/>
	<action itemid="1;2;3" script="a.lua"/>
	<action fromid="5" toid="1" script="a.lua"/>
	<action fromid="0" toid="2" script="a.lua"/>
	<action fromid="1;2" toid="3" script="a.lua"/>
	<action itemid="" script="a.lua"/>
</actions>`)
	a := NewActions(f.d)
	a.LoadFromXml()
	got := f.takeLog()
	for _, want := range []string{
		"Duplicate registered item with id: 1, in fromid: 1 and toid: 3",
		"Duplicate registered item id: 1",
		"Malformed entry (from item: \"0\", to item: \"2\")",
		"Malformed entry (from item: \"1;2\", to item: \"3\")",
		"Invalid itemid - ''",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("log missing %q:\n%s", want, got)
		}
	}
	if n, _, _, _ := a.Counts(); n != 3 {
		t.Errorf("registered item IDs = %d, want 3 (1,2,3)", n)
	}
	if x := a.ByItemID(2); x == nil {
		t.Error("2 was not registered")
	}
}

func TestActionIDRangeBounds(t *testing.T) {
	actions := make(map[uint16]*Action)
	var log strings.Builder
	registerIDRange(func(message string) { log.WriteString(message) },
		"65534;65536;-1;4294967297;42;100;0", "65535;65537;1;4294967297;41;2147483647;2",
		idLabels{}, actions, new(Action), false)
	if len(actions) != 2 || actions[65534] == nil || actions[65535] == nil {
		t.Fatalf("registered IDs: %v", actions)
	}
	if got := strings.Count(log.String(), "Malformed entry"); got != 6 {
		t.Fatalf("rejected ranges = %d, want 6", got)
	}
}

func setAID(it *world.Item, aid int32) { it.Attributes().SetInt("aid", aid) }

func (w *testWorld) loadActions(t *testing.T, xml string) {
	t.Helper()
	loadNodes(t, w, xml, func(n *tools.XMLNode) bool { return w.m.Actions.ParseEventNode(n, "", false) })
}

func TestNativeActionCopiesDispatch(t *testing.T) {
	f := newFixture(t)
	host := newFakeHost(nil)
	host.transformHook = func(*world.Item, uint16, int32) *world.Item { return nil }
	setTestPorts(f.d, host)
	f.write("data/actions/lib/empty.lua", "")
	f.write("data/actions/actions.xml", `<actions>
		<action itemid="1945;1946" function="increaseItemId"/>
		<action fromid="2162" toid="2163" function="increaseItemId"/>
	</actions>`)
	actions := NewActions(f.d)
	t.Cleanup(actions.Interface().Close)
	if !actions.LoadFromXml() {
		t.Fatal(f.log.String())
	}
	p := newFakePlayer(268435457, "Tester", testPos)
	for _, id := range []uint16{1945, 1946, 2162, 2163} {
		item := &world.Item{ID: id}
		host.transforms = nil
		if !actions.useItem(p, item, position.FromPosition(testPos, 1), 0) ||
			!slices.Equal(host.transforms, []transformCall{{item, id + 1, -1}}) {
			t.Errorf("item %d: expected native transform to %d, got %v", id, id+1, host.transforms)
		}
	}
}

func TestMailListenerPhases(t *testing.T) {
	w := newTestWorld(t)
	sender, receiver, offline := new(world.Player), new(world.Player), new(world.Player)
	ana := w.host.add(newFakePlayer(0x10000002, "Ana", moveFrom))
	w.host.players = map[*world.Player]*fakeUnit{sender: ana, receiver: w.p, offline: newFakePlayer(0, "Offline", testPos)}
	w.p.events = []string{"R1", "R2"}
	ana.events = []string{"S1"}
	w.writeCreatureXML(t, `<creaturescripts>
	<event type="receivemail" name="R1" event="script"><![CDATA[function onReceiveMail(cid, sender, item, openBox)
		trace = (trace or "") .. "R1"
		argsR = {cid, sender, item.uid ~= 0, item.itemid, item.type, item.actionid, openBox}
		assert(registerCreatureEvent(cid, "R3"))
		assert(registerCreatureEvent(sender, "S2"))
		doSendMagicEffect({x=65535,y=0,z=0}, 3)
		return false end]]></event>
	<event type="receivemail" name="R2" event="buffer"><![CDATA[
		trace = trace .. "R2"
		bufR = {cid, sender, item.uid ~= 0, item.itemid, item.type, item.actionid, openBox}
		_result = true ]]></event>
	<event type="receivemail" name="R3" event="buffer"><![CDATA[
		trace = (trace or "") .. "R3"
		argsR3 = {sender, item.uid, item.itemid, openBox}
		_result = true ]]></event>
	<event type="sendmail" name="S1" event="script"><![CDATA[function onSendMail(cid, receiver, item, openBox)
		trace = trace .. "S1"
		argsS = {cid, receiver, item.uid ~= 0, item.itemid, item.type, item.actionid, openBox}
		doSendMagicEffect({x=65535,y=0,z=0}, 3)
		return false end]]></event>
	<event type="sendmail" name="S2" event="buffer"><![CDATA[
		trace = trace .. "S2"
		bufS = {cid, receiver, item.uid, item.itemid, item.type, item.actionid, openBox}
		_result = true ]]></event>
</creaturescripts>`)
	state := w.m.CreatureEvents.Interface().State()
	letter := w.host.CreateItem(2598, 1)
	letter.Attributes().SetInt("aid", -7)
	w.host.Tile(testPos).InternalAddItem(letter)
	received := w.hooks.OnMailReceive(receiver, sender, letter, true)
	sent := w.hooks.OnMailSend(sender, receiver, letter, true)
	if received || sent {
		t.Fatal("R1 and S1 should return false in their respective phases")
	}
	if got := state.GetGlobal("trace").String(); got != "R1R2S1S2" {
		t.Fatalf("order = %q, log = %s", got, w.log)
	}
	wantR := []string{"268435457", "268435458", "true", "2598", "0", "-7", "true"}
	for _, key := range []string{"argsR", "bufR"} {
		if got := globalTable(state, key); !slices.Equal(got, wantR) {
			t.Errorf("%s = %v", key, got)
		}
	}
	if got := globalTable(state, "argsS"); !slices.Equal(got, []string{"268435458", "268435457", "true", "2598", "0", "-7", "true"}) {
		t.Errorf("argsS = %v", got)
	}
	if effects := w.host.effects; len(effects) != 2 || effects[0].pos != testPos || effects[1].pos != moveFrom {
		t.Errorf("realPos = %+v", effects)
	}

	locker := w.host.CreateItem(2589, 1)
	sealed := w.host.CreateItem(2596, 1)
	locker.AddItem(sealed)
	w.p.events = []string{"R3"}
	ana.events = []string{"S2"}
	if !w.hooks.OnMailReceive(receiver, nil, sealed, false) || !w.hooks.OnMailSend(sender, offline, sealed, false) {
		t.Fatalf("optional phases: %s", w.log)
	}
	if got := globalTable(state, "argsR3"); !slices.Equal(got, []string{"0", "0", "2596", "false"}) {
		t.Errorf("without a sender: %v", got)
	}
	if got := globalTable(state, "bufS"); !slices.Equal(got, []string{"268435458", "0", "0", "2596", "0", "0", "false"}) {
		t.Errorf("offline: %v", got)
	}
	if !w.hooks.OnMailReceive(offline, sender, sealed, false) || !w.hooks.OnMailSend(nil, receiver, sealed, false) || w.log.Len() != 0 {
		t.Errorf("without listeners: %s", w.log)
	}
}

func TestMailOriginalDatapackNotice(t *testing.T) {
	w := newTestWorld(t)
	receiver := new(world.Player)
	if !w.hooks.OnLogin(receiver) || !slices.Contains(w.p.events, "Mail") {
		t.Fatalf("login: %s", w.log)
	}
	w.p.texts = nil
	letter := w.host.CreateItem(2598, 1)
	closed := w.hooks.OnMailReceive(receiver, nil, letter, false)
	open := w.hooks.OnMailReceive(receiver, nil, letter, true)
	if !closed || !open || !slices.Equal(w.textsOf(w.p), []string{"25 New mail has arrived."}) {
		t.Errorf("messages = %q, log = %s", w.textsOf(w.p), w.log)
	}
}

func TestMailLuaAPIs(t *testing.T) {
	w := newTestWorld(t)
	receiver := new(world.Player)
	placed := w.host.CreateItem(2597, 1)
	placed.Attributes().SetInt("uid", 5300)
	w.host.Tile(testPos).InternalAddItem(placed)
	w.hooks.AddUniqueThing(placed)
	var towns []uint32
	var actors []Creature
	w.host.mail = func(actor Creature, name string, town uint32, item *world.Item) bool {
		wantID := uint16(2597)
		if len(towns) == 3 {
			wantID = 2160
		}
		if name != "Bia" || item.HasParent() || item.ID != wantID {
			t.Errorf("PlayerMail(%v, %q, %d, %v)", actor, name, town, item.ID)
		}
		towns, actors = append(towns, town), append(actors, actor)
		switch len(towns) {
		case 1:
			return false
		case 2:
			locker := w.host.CreateItem(2589, 1)
			locker.AddItem(item)
			w.hooks.OnMailReceive(receiver, nil, item, false)
			return false
		default:
			return true
		}
	}
	var depots []uint32
	w.host.depotItems = func(p Player, depotID uint32) (uint32, bool) {
		if p != w.p {
			t.Error("wrong player at the depot")
		}
		depots = append(depots, depotID)
		return 0xffffffff, depotID != 3
	}
	in := w.m.CreatureEvents.Interface()
	if !in.LoadBuffer(`
		local cid = 268435457
		assert(getPlayerDepotItems(cid, -1) == 4294967295)
		assert(getPlayerDepotItems(cid, 4294967299) == false)
		assert(getPlayerDepotItems(999, 0) == false)
		assert(doPlayerSendMailByName("Bia", 999) == false)
		assert(doPlayerSendMailByName("Bia", 5300) == false)
		local item = doCreateItemEx(2597)
		assert(doPlayerSendMailByName("Bia", item) == false)
		assert(doPlayerSendMailByName("Bia\000ignorado", item, 4294967298, cid) == false)
		assert(doPlayerSendMailByName("Bia", item) == false)
		assert(doPlayerSendMailByName("Bia", doCreateItemEx(2597), -1, 999) == true)
		assert(doPlayerSendMailByName("Bia", doCreateItemEx(2160), 7) == true)
	`) {
		t.Fatalf("APIs: %s", w.log)
	}
	if !slices.Equal(depots, []uint32{0xffffffff, 3}) || !slices.Equal(towns, []uint32{0, 2, 0xffffffff, 7}) ||
		!slices.Equal(actors, []Creature{nil, w.p, nil, nil}) {
		t.Errorf("ports: depots %v, towns %v, actors %v", depots, towns, actors)
	}
	if log := w.log.String(); !strings.Contains(log, "(luaGetPlayerDepotItems) Player not found") ||
		strings.Count(log, "(luaDoPlayerSendMailByName) Item not found") != 2 {
		t.Errorf("UID errors: %s", log)
	}
}

func TestMailGetItemAttributeAndDepotHelper(t *testing.T) {
	w := newTestWorld(t)
	locker := w.host.CreateItem(2589, 1)
	if !locker.UnserializeAttr(otb.NewPropStream([]byte{byte(world.ATTR_DEPOT_ID), 0xff, 0xff})) {
		t.Fatal("locker depotid attribute")
	}
	attrs := locker.Attributes()
	attrs.SetInt("uid", 5300)
	attrs.SetInt("signed", -2147483648)
	attrs.SetFloat("fraction", 0.1)
	attrs.SetBool("disabled", false)
	attrs.SetBool("enabled", true)
	attrs.SetString("Text", "Bia\x00ignorado")
	w.host.Tile(testPos).InternalAddItem(locker)
	w.hooks.AddUniqueThing(locker)
	w.host.depotItems = func(p Player, depotID uint32) (uint32, bool) {
		if p != w.p || depotID != 65535 {
			t.Errorf("counting port received %v, %d", p, depotID)
		}
		return 4, true
	}
	if !w.m.MoveEvents.Interface().LoadBuffer(`
		local locker = 5300
		assert(getDepotId(locker) == 65535)
		assert(getPlayerDepotItems(268435457, getDepotId(locker)) == 4)
		assert(getItemAttribute(locker, "signed") == -2147483648)
		assert(getItemAttribute(locker, "fraction") == 0.10000000149011612)
		assert(getItemAttribute(locker, "disabled") == false)
		assert(getItemAttribute(locker, "enabled") == true)
		assert(getItemAttribute(locker, "Text\000ignorado") == "Bia")
		assert(getItemAttribute(locker, "text") == nil)
		assert(getItemAttribute(locker, "missing") == nil)
		assert(getDepotId(doCreateItemEx(2589)) == false)
		assert(getItemAttribute(999, "depotid") == nil)
	`) {
		t.Fatalf("reading attributes: %s", w.log)
	}
	if got := w.log.String(); strings.Count(got, "(luaGetItemAttribute) Item not found") != 1 {
		t.Errorf("log for a missing UID: %s", got)
	}
}

func TestMailBufferFailureAndStackOverflow(t *testing.T) {
	w := newTestWorld(t)
	w.p.events = []string{"B"}
	w.writeCreatureXML(t, `<creaturescripts>
	<event type="receivemail" name="B" event="buffer"><![CDATA[ error("postal") ]]></event>
</creaturescripts>`)
	w.m.CreatureEvents.Interface().State().SetGlobal("_result", lua.LFalse)
	receiver := new(world.Player)
	if !w.hooks.OnMailReceive(receiver, nil, nil, false) || !strings.Contains(w.log.String(), "postal") {
		t.Fatal("buffer with an error should still return true")
	}
	for w.d.Stack.Reserve() {
		defer w.d.Stack.Release()
	}
	if w.hooks.OnMailReceive(receiver, nil, nil, false) || !strings.Contains(w.log.String(), "[Error - CreatureEvent::executeMailReceive] Call stack overflow.") {
		t.Error("stack exhaustion should return false and emit a warning")
	}
}
