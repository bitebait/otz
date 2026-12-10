// SPDX-License-Identifier: GPL-3.0-or-later

package script

import (
	"errors"
	"io"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/bitebait/otz/internal/enums"
	"github.com/bitebait/otz/internal/luavm"
	"github.com/bitebait/otz/internal/position"
	"github.com/bitebait/otz/internal/tools"
	"github.com/bitebait/otz/internal/world"
	lua "github.com/yuin/gopher-lua"
)

const maxXML = 4096

func fuzzDeps(t testing.TB) *Deps {
	t.Helper()
	stack := luavm.NewEnvStack(io.Discard)
	return &Deps{
		Stack:     stack,
		Binder:    NewBinder(BinderOptions{Stack: stack, Stdout: io.Discard, Clog: io.Discard, Cerr: io.Discard}),
		Vocations: fakeVocations{},
		DataDir:   t.TempDir() + "/",
		Now:       func() time.Time { return time.Unix(1_700_000_000, 0) },
	}
}

func fuzzReadXML(path, source string) (*tools.XMLDoc, error) {
	doc, err := tools.ParseXML(path, []byte(source))
	if err != nil {
		return nil, err
	}
	for _, p := range doc.Root.Children {
		if p.Type != tools.ElementNode {
			continue
		}
		for _, attr := range []string{"itemid", "uniqueid", "actionid", "aid"} {
			value, _ := p.ReadString(attr)
			for _, part := range strings.Split(value, ";") {
				first, rest, rangeFound := strings.Cut(part, "-")
				last, _, _ := strings.Cut(rest, "-")
				if rangeFound && int64(tools.Atoi(last))-int64(tools.Atoi(first)) > 256 {
					return nil, errors.New("selector range exceeds fuzz budget")
				}
			}
		}
		for _, attrs := range [][2]string{{"fromid", "toid"}, {"fromuid", "touid"}, {"fromaid", "toaid"}} {
			from, _ := p.ReadString(attrs[0])
			to, _ := p.ReadString(attrs[1])
			start, end := strings.Split(from, ";"), strings.Split(to, ";")
			if len(start) != len(end) {
				continue
			}
			for i, first := range start {
				if int64(tools.Atoi(end[i]))-int64(tools.Atoi(first)) > 256 {
					return nil, errors.New("selector range exceeds fuzz budget")
				}
			}
		}

		// Keep fuzzed script sources and paths out of the Lua VM.
		event, hasEvent := p.ReadString("event")
		_, hasScript := p.ReadString("script")
		if (hasEvent && tools.AsLowerCaseString(event) == "script") || (!hasEvent && hasScript) {
			p.Attrs = slices.DeleteFunc(p.Attrs, func(a tools.XMLAttr) bool {
				return a.Name == "event" || a.Name == "value"
			})
			if _, defaultValue := p.ReadString("value"); defaultValue {
				return nil, errors.New("DTD script path in fuzz input")
			}
			p.Attrs = append(p.Attrs, tools.XMLAttr{Name: "event", Value: "script"})
			p.Children = slices.DeleteFunc(p.Children, func(n *tools.XMLNode) bool {
				return n.Name == "text" || n.Type == tools.CDataNode
			})
			p.Children = append(p.Children, &tools.XMLNode{Type: tools.CDataNode, Name: "text", Content: "return true"})
		}
	}
	return doc, nil
}

type fuzzEventLoader interface {
	eventSystem
	LoadFromXml() bool
	IsLoaded() bool
}

func fuzzEvents(t *testing.T, source string, d *Deps, sys fuzzEventLoader) bool {
	t.Helper()
	in := sys.getInterface()
	t.Cleanup(in.Close)
	var wantLoaded bool
	d.ReadXML = func(path string) (*tools.XMLDoc, error) {
		doc, err := fuzzReadXML(path, source)
		wantLoaded = err == nil && doc.Root.Name == sys.scriptBaseName()
		return doc, err
	}
	top := in.State().GetTop()
	loaded := sys.LoadFromXml()
	if loaded != wantLoaded || sys.IsLoaded() != wantLoaded {
		t.Fatalf("LoadFromXml = %t, IsLoaded = %t, want %t", loaded, sys.IsLoaded(), wantLoaded)
	}
	if in.State().GetTop() != top || d.Stack.Depth() != 0 {
		t.Fatal("XML load left an unbalanced Lua stack")
	}
	s := sys.eventStats()
	if !loaded && *s != (EventStats{}) {
		t.Fatalf("rejected XML registered events: %+v", s)
	}
	if s.Nodes < s.Configured || s.Configured < s.Loaded || s.Loaded < s.Registered {
		t.Fatalf("inconsistent event counts: %+v", s)
	}
	return loaded
}

func FuzzActionsXML(f *testing.F) {
	const seed = `<actions>
		<action itemid="100" actionid="200" uniqueid="300" function="increaseitemid"/>
		<action fromid="100" toid="102" function="decreaseitemid"/>
		<action fromid="65535" toid="65536" function="increaseitemid"/>
		<action fromuid="400" function="increaseitemid"/>
	</actions>`
	const lists = `<actions><action itemid="10-12;14" fromaid="20" toaid="22" function="decreaseitemid"/></actions>`
	f.Add(seed)
	f.Add(lists)
	f.Add(`<actions><action`)
	f.Add(`<action/>`)
	f.Fuzz(func(t *testing.T, source string) {
		if len(source) > maxXML {
			t.Skip()
		}
		d := fuzzDeps(t)
		a := NewActions(d)
		loaded := fuzzEvents(t, source, d, a)
		for _, entries := range []map[uint16]*Action{a.useItemMap, a.actionItemMap, a.uniqueItemMap} {
			for _, action := range entries {
				if action == nil || (!action.IsScripted() && action.native() == "") {
					t.Fatal("registered action has no handler")
				}
			}
		}
		if source == seed {
			first := a.ByItemID(100)
			if !loaded || first == nil || first.native() != "increaseitemid" ||
				a.ByActionID(200) != first || a.ByUniqueID(300) != first ||
				len(a.useItemMap) != 3 || len(a.actionItemMap) != 1 || len(a.uniqueItemMap) != 1 {
				t.Fatal("action selectors did not resolve to the first handler")
			}
			for _, id := range []uint16{101, 102} {
				if action := a.ByItemID(id); action == nil || action.native() != "decreaseitemid" {
					t.Fatalf("missing range handler for item %d", id)
				}
			}
		}
		if source == lists && (!loaded || len(a.useItemMap) != 4 || a.ByItemID(10) == nil ||
			a.ByItemID(11) == nil || a.ByItemID(12) == nil || a.ByItemID(14) == nil ||
			len(a.actionItemMap) != 3 || a.ByActionID(20) == nil || a.ByActionID(21) == nil || a.ByActionID(22) == nil) {
			t.Fatal("selector list or action ID range registered unexpected IDs")
		}
	})
}

func TestActionArguments(t *testing.T) {
	w := newTestWorld(t)
	w.loadActions(t, `<actions>
		<action itemid="2400" script="cdata"><![CDATA[
			seen = {cid = cid, item = item, from = fromPosition, itemEx = itemEx, to = toPosition} return false
		]]></action>
		<action itemid="2401" event="buffer"><![CDATA[
			seenBuffer = {cid = cid, item = item, from = fromPosition, itemEx = itemEx, to = toPosition} _result = false
		]]></action>
	</actions>`)
	L := w.m.Actions.Interface().State()
	field := func(table, key string) *lua.LTable {
		t.Helper()
		tbl, ok := L.GetGlobal(table).(*lua.LTable)
		if !ok {
			t.Fatalf("global %s missing; log: %s", table, w.log.String())
		}
		got, _ := tbl.RawGetString(key).(*lua.LTable)
		return got
	}
	check := func(table string, item *world.Item, wantEx *world.Item, wantTo position.PositionEx) {
		t.Helper()
		if cid := L.GetGlobal(table).(*lua.LTable).RawGetString("cid"); cid != lua.LNumber(w.p.id) {
			t.Errorf("%s: cid %v", table, cid)
		}
		it := field(table, "item")
		if it.RawGetString("itemid") != lua.LNumber(item.ID) || it.RawGetString("type") != lua.LNumber(0) || it.RawGetString("uid") == lua.LNumber(0) {
			t.Errorf("%s: item %v", table, it)
		}
		from := field(table, "from")
		if from.RawGetString("x") != lua.LNumber(0xFFFF) || from.RawGetString("y") != lua.LNumber(6) || from.RawGetString("stackpos") != lua.LNumber(3) {
			t.Errorf("%s: fromPosition %v", table, from)
		}
		ex, to := field(table, "itemEx"), field(table, "to")
		if wantEx == nil {
			if ex.RawGetString("uid") != lua.LNumber(0) || ex.RawGetString("itemid") != lua.LNumber(0) {
				t.Errorf("%s: itemEx should be empty: %v", table, ex)
			}
		} else if ex.RawGetString("itemid") != lua.LNumber(wantEx.ID) || ex.RawGetString("actionid") != lua.LNumber(wantEx.ActionID()) {
			t.Errorf("%s: itemEx %v", table, ex)
		}
		if to.RawGetString("x") != lua.LNumber(wantTo.X) || to.RawGetString("y") != lua.LNumber(wantTo.Y) ||
			to.RawGetString("z") != lua.LNumber(wantTo.Z) || to.RawGetString("stackpos") != lua.LNumber(wantTo.StackPos) {
			t.Errorf("%s: toPosition %v, expected %+v", table, to, wantTo)
		}
	}
	from := position.NewEx(0xFFFF, 6, 0, 3)
	to := position.NewEx(104, 100, 7, 2)
	other, item, buffered := w.host.CreateItem(2674, 1), w.host.CreateItem(2400, 1), w.host.CreateItem(2401, 1)
	setAID(other, 5)
	for _, it := range []*world.Item{other, item, buffered} {
		w.host.Tile(testPos).InternalAddItem(it)
	}

	w.host.thingAt = func(pid uint32, pos position.Position, stack int32) (*world.Item, Creature) {
		if pid != w.p.id || pos != to.Position || stack != 2 {
			t.Errorf("InternalGetThing(%d, %v, %d)", pid, pos, stack)
		}
		return other, nil
	}
	w.hooks.UseItemEx(nil, item, from, to, false, 0)
	check("seen", item, other, to)

	w.host.thingAt = func(uint32, position.Position, int32) (*world.Item, Creature) { return item, nil }
	w.hooks.UseItemEx(nil, item, from, to, true, 0)
	check("seen", item, nil, position.PositionEx{})
	w.hooks.UseItemEx(nil, item, from, to, false, 0)
	check("seen", item, item, to)
	w.host.thingAt = nil
	w.hooks.UseItemEx(nil, item, from, to, false, 0)
	check("seen", item, nil, position.PositionEx{})

	w.host.thingAt = func(uint32, position.Position, int32) (*world.Item, Creature) { return other, nil }
	w.hooks.UseItemEx(nil, buffered, from, to, false, 0)
	check("seenBuffer", buffered, other, to)

	w.loadActions(t, `<actions><action itemid="2402" script="cdata"><![CDATA[ error("action failure") ]]></action></actions>`)
	w.log.Reset()
	failing := w.host.CreateItem(2402, 1)
	w.host.Tile(testPos).InternalAddItem(failing)
	if ret := w.hooks.UseItemEx(nil, failing, from, to, false, 0); ret != enums.RET_CANNOTUSETHISOBJECT ||
		!strings.Contains(w.log.String(), "action failure") {
		t.Errorf("error of the script: %v, log: %s", ret, w.log.String())
	}
}

func TestActionNativeFunctions(t *testing.T) {
	w := newTestWorld(t)
	lever, pos := w.host.CreateItem(1945, 1), position.NewEx(100, 99, 7, 1)
	if !w.hooks.UseItem(nil, lever, pos, 0) || len(w.host.transforms) != 1 || w.host.transforms[0] != (transformCall{lever, 1946, -1}) ||
		len(w.host.decays) != 1 || w.host.decays[0] != lever {
		t.Fatalf("increaseItemId: %+v %v", w.host.transforms, w.host.decays)
	}
	back := w.host.CreateItem(1946, 1)
	w.hooks.UseItem(nil, back, pos, 0)
	if got := w.host.transforms[1]; got != (transformCall{back, 1945, -1}) {
		t.Errorf("decreaseItemId: %+v", got)
	}
	w.host.spellCalls = nil
	if ret := w.hooks.UseItemEx(nil, lever, pos, pos, false, 0); ret != enums.RET_CANNOTUSETHISOBJECT || !slices.Equal(w.host.spellCalls, []string{"canuse", "canuse"}) {
		t.Errorf("0x83 on the lever: %v, %v", ret, w.host.spellCalls)
	}
}

func TestLuaNativeActionDecayUsesTransformedItem(t *testing.T) {
	w := newTestWorld(t)
	pos := position.NewEx(100, 99, 7, 1)
	levers := []*world.Item{w.host.CreateItem(1945, 1), w.host.CreateItem(1946, 1)}
	for i, old := range levers {
		newID := levers[1-i].ID
		replacement := w.host.CreateItem(newID, 1)
		w.host.transforms, w.host.decays = nil, nil
		w.host.transformHook = func(*world.Item, uint16, int32) *world.Item { return replacement }
		if !w.hooks.UseItem(nil, old, pos, 0) ||
			!slices.Equal(w.host.transforms, []transformCall{{old, newID, -1}}) ||
			!slices.Equal(w.host.decays, []*world.Item{replacement}) {
			t.Errorf("action %d → %d: transforms %v, decay %v, new item %p", old.ID, newID, w.host.transforms, w.host.decays, replacement)
		}
	}
	w.host.decays = nil
	w.host.transformHook = func(*world.Item, uint16, int32) *world.Item { return nil }
	if !w.hooks.UseItem(nil, levers[0], pos, 0) || len(w.host.decays) != 0 {
		t.Errorf("action without a resulting item: decay %v", w.host.decays)
	}
}

func TestDoorWithDatapackScript(t *testing.T) {
	w := newTestWorld(t)
	doorPos := position.New(testPos.X, testPos.Y-1, testPos.Z)
	w.tile(doorPos, 0)
	tile := w.host.Tile(doorPos)
	door := w.host.CreateItem(1213, 1)
	tile.InternalAddItem(door)
	posEx := position.FromPosition(doorPos, 1)
	w.host.thingAt = func(uint32, position.Position, int32) (*world.Item, Creature) { return door, nil }

	if !w.hooks.UseItem(nil, door, posEx, 0) || w.log.Len() != 0 {
		t.Fatalf("opening: log %s", w.log.String())
	}
	if len(w.host.transforms) != 1 || w.host.transforms[0] != (transformCall{door, 1214, -1}) || len(w.p.texts) != 0 {
		t.Fatalf("transform: %+v, texts %v", w.host.transforms, w.p.texts)
	}

	w.host.transforms = nil
	setAID(door, 5)
	if !w.hooks.UseItem(nil, door, posEx, 0) || len(w.host.transforms) != 0 ||
		len(w.p.texts) != 1 || w.p.texts[0] != (sentText{enums.MSG_INFO_DESCR, "It is locked."}) {
		t.Fatalf("locked: %+v, texts %v", w.host.transforms, w.p.texts)
	}
	setAID(door, 0)

	w.tile(position.New(doorPos.X+1, doorPos.Y, doorPos.Z), world.TILESTATE_PROTECTIONZONE)
	pzDoor := w.host.CreateItem(1213, 1)
	w.host.Tile(position.New(doorPos.X+1, doorPos.Y, doorPos.Z)).InternalAddItem(pzDoor)
	w.p.pzLocked = true
	w.host.thingAt = func(uint32, position.Position, int32) (*world.Item, Creature) { return pzDoor, nil }
	w.host.transforms = nil
	if !w.hooks.UseItem(nil, pzDoor, position.FromPosition(position.New(doorPos.X+1, doorPos.Y, doorPos.Z), 1), 0) ||
		len(w.host.transforms) != 0 || !slices.Equal(w.p.cancelCodes, []enums.ReturnValue{enums.RET_NOTPOSSIBLE}) {
		t.Fatalf("pzLocked: %+v, cancels %v", w.host.transforms, w.p.cancelCodes)
	}
	w.p.pzLocked = false

	openPos := position.New(testPos.X+2, testPos.Y-1, testPos.Z)
	w.tile(openPos, 0)
	w.tile(position.New(openPos.X, openPos.Y+1, openPos.Z), 0)
	opened, crate := w.host.CreateItem(1214, 1), w.host.CreateItem(2376, 1)
	w.host.Tile(openPos).InternalAddItem(opened)
	w.host.Tile(openPos).InternalAddItem(crate)
	w.host.thingAt = func(uint32, position.Position, int32) (*world.Item, Creature) { return opened, nil }
	w.host.transforms = nil
	if !w.hooks.UseItem(nil, opened, position.FromPosition(openPos, 0), 0) || w.log.Len() != 0 {
		t.Fatalf("closing: log %s", w.log.String())
	}
	if len(w.host.teleports) != 1 || w.host.teleports[0] != (teleportCall{0, crate, position.New(openPos.X, openPos.Y+1, openPos.Z), true, true}) ||
		len(w.host.transforms) != 1 || w.host.transforms[0] != (transformCall{opened, 1213, -1}) {
		t.Fatalf("close with occupant: %+v, %+v", w.host.teleports, w.host.transforms)
	}
}

func TestConvStreamThingSignedActionID(t *testing.T) {
	w, _ := moveWorld(t)
	item := w.host.CreateItem(2160, 1)
	item.Attributes().SetInt("aid", -7)
	if got := streamThing("item", itemThing(item), nil, 70000); !strings.Contains(got, "actionid = -7\n") {
		t.Fatalf("streamed action ID must preserve its sign: %s", got)
	}
}

func TestMissingEventLibKeepsXMLLoad(t *testing.T) {
	for _, tc := range []struct {
		name    string
		withLib bool
	}{{"missing", false}, {"present", true}} {
		t.Run(tc.name, func(t *testing.T) {
			f := newFixture(t)
			if tc.withLib {
				f.write("data/actions/lib/probe.lua", "actionLibraryLoaded = true")
			}
			f.write("data/actions/actions.xml", `<actions><action itemid="100" script="probe.lua"/></actions>`)
			f.write("data/actions/scripts/probe.lua", `
				actionSawLibrary = actionLibraryLoaded == true
				function onUse() return true end
			`)
			actions := NewActions(f.d)
			t.Cleanup(actions.Interface().Close)
			if !actions.LoadFromXml() || actions.ByItemID(100) == nil {
				t.Fatalf("XML load failed: %s", f.log.String())
			}
			const warning = "[Warning - BaseEvents::loadFromXml] Cannot load actions/lib/"
			wantWarnings := 0
			if !tc.withLib {
				wantWarnings = 1
			}
			if got := strings.Count(f.log.String(), warning); got != wantWarnings {
				t.Errorf("warnings of library = %d, expected %d", got, wantWarnings)
			}
			if got := actions.Interface().GlobalBool("actionSawLibrary", !tc.withLib); got != tc.withLib {
				t.Errorf("visible library to the load action = %t, expected %t", got, tc.withLib)
			}
		})
	}
}
