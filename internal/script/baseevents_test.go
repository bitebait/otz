// SPDX-License-Identifier: GPL-3.0-or-later

package script

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	lua "github.com/yuin/gopher-lua"
)

const (
	reloadActionsXML = "data/actions/actions.xml"
	reloadActionFile = "data/actions/scripts/action.lua"
	reloadActionXML  = `<actions><action itemid="100" script="action.lua"/></actions>`
	reloadActionOld  = "\xef\xbb\xbf#!/usr/bin/env lua\n" + `function onUse() return "old" end`
	reloadActionNew  = `function onUse() return "new" end`
	reloadBrokenLua  = `function broken(`
)

func TestSyntaxErrorAndMissingHandlerKeepAction(t *testing.T) {
	for _, tc := range []struct{ name, script string }{
		{"L328aSyntax", reloadBrokenLua},
		{"L328bMissingHandler", `function anotherHandler() return true end`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f, a := loadReloadActions(t)
			f.write(reloadActionFile, tc.script)
			checkActionFallback(t, f, a)
		})
	}
}

func TestMalformedXMLKeepsActiveSystem(t *testing.T) {
	f, a := loadReloadActions(t)
	before, generation := a.Stats(), a.Interface().StateGeneration()
	f.write(reloadActionsXML, `<actions><action itemid="200" script="action.lua"></actions>`)
	if a.Reload() || !a.IsLoaded() || a.Stats() != before || a.Interface().StateGeneration() != generation {
		t.Fatalf("malformed XML changed the loaded system: loaded=%t stats=%+v", a.IsLoaded(), a.Stats())
	}
	if items, uniques, ids, hasDefault := a.Counts(); items != 1 || uniques != 0 || ids != 0 || hasDefault {
		t.Fatalf("unexpected action counts: %d %d %d %t", items, uniques, ids, hasDefault)
	}
	checkReloadHandler(t, a.ByItemID(100), "old")
}

func TestCorrectedActionReplacesFallback(t *testing.T) {
	f, a := loadReloadActions(t)
	f.write(reloadActionFile, reloadBrokenLua)
	checkActionFallback(t, f, a)
	f.write(reloadActionFile, reloadActionNew)
	if !a.Reload() || a.Stats().Failed != 0 {
		t.Fatalf("fixed action failed to reload: %+v", a.Stats())
	}
	checkReloadHandler(t, a.ByItemID(100), "new")
}

func TestNewBrokenActionStaysAbsent(t *testing.T) {
	f, a := loadReloadActions(t)
	f.write(reloadActionsXML, `<actions>
		<action itemid="200" script="broken.lua"/>
		<action itemid="100" script="action.lua"/>
	</actions>`)
	f.write("data/actions/scripts/broken.lua", reloadBrokenLua)
	if a.Reload() || a.ByItemID(200) != nil || a.Stats().Failed != 1 {
		t.Fatalf("unexpected reload result: action=%v stats=%+v", a.ByItemID(200), a.Stats())
	}
	checkReloadHandler(t, a.ByItemID(100), "old")
}

func TestBootReportsScriptFailureInStats(t *testing.T) {
	f := newFixture(t)
	f.write(reloadActionsXML, reloadActionXML)
	f.write(reloadActionFile, reloadBrokenLua)
	a := NewActions(f.d)
	t.Cleanup(a.Interface().Close)
	if !a.LoadFromXml() || !a.IsLoaded() || a.Stats().Failed != 1 || a.ByItemID(100) != nil {
		t.Fatalf("unexpected boot result: loaded=%t stats=%+v", a.IsLoaded(), a.Stats())
	}
}

func TestTalkAndMoveKeepPreviousHandler(t *testing.T) {
	t.Run("TalkActions", func(t *testing.T) {
		f := newFixture(t)
		const path = "data/talkactions/scripts/talk.lua"
		f.write("data/talkactions/talkactions.xml", `<talkactions><talkaction words="!test" script="talk.lua"/></talkactions>`)
		f.write(path, `function onSay() return "old" end`)
		s := NewTalkActions(f.d)
		t.Cleanup(s.Close)
		if !s.LoadFromXml() {
			t.Fatal("loading talk actions failed")
		}
		f.takeLog()
		f.write(path, reloadBrokenLua)
		checkReloadFailure(t, s.Reload(), s.Stats().Failed, f.takeLog(), filepath.Join(f.dir, path))
		checkReloadHandler(t, s.ByWords("!test"), "old")
	})
	t.Run("MoveEvents", func(t *testing.T) {
		f := newFixture(t)
		const path = "data/movements/scripts/move.lua"
		f.write("data/movements/movements.xml", `<movements><movevent type="StepIn" itemid="100" script="move.lua"/></movements>`)
		f.write(path, `function onStepIn() return "old" end`)
		s := NewMoveEvents(f.d)
		t.Cleanup(s.Interface().Close)
		if !s.LoadFromXml() {
			t.Fatal("loading move events failed")
		}
		f.takeLog()
		f.write(path, reloadBrokenLua)
		checkReloadFailure(t, s.Reload(), s.Stats().Failed, f.takeLog(), filepath.Join(f.dir, path))
		got := s.ByItemID(100, MoveEventStepIn)
		if len(got) != 1 {
			t.Fatalf("expected one movement event after reload, got %d", len(got))
		}
		checkReloadHandler(t, got[0], "old")
	})
}

func TestFallbackAcrossFailuresAndRemoval(t *testing.T) {
	f, a := loadReloadActions(t)
	f.write(reloadActionFile, `function onUse() return "broken" end
error("during load")`)
	checkActionFallback(t, f, a)
	if err := os.Remove(filepath.Join(f.dir, reloadActionFile)); err != nil {
		t.Fatal(err)
	}
	checkActionFallback(t, f, a)

	f.write(reloadActionsXML, `<actions/>`)
	if !a.Reload() || a.ByItemID(100) != nil {
		t.Fatal("removing the action from XML failed")
	}
	f.write(reloadActionsXML, reloadActionXML)
	if a.Reload() || a.ByItemID(100) != nil || a.Stats().Failed != 1 {
		t.Fatalf("removed action was restored: %+v", a.Stats())
	}
}

func TestBrokenInlineActionHasNoFallback(t *testing.T) {
	f, a := loadReloadActions(t)
	f.write(reloadActionsXML, `<actions>
		<action itemid="100" script="cdata"><![CDATA[local value = ]]></action>
	</actions>`)
	if a.Reload() || a.ByItemID(100) != nil || a.Stats().Failed != 1 {
		t.Fatalf("failed inline action was registered: %+v", a.Stats())
	}
}

func loadReloadActions(t *testing.T) (*fixture, *Actions) {
	t.Helper()
	f := newFixture(t)
	f.write(reloadActionsXML, reloadActionXML)
	f.write(reloadActionFile, reloadActionOld)
	a := NewActions(f.d)
	t.Cleanup(a.Interface().Close)
	if !a.LoadFromXml() {
		t.Fatal("loading actions failed")
	}
	checkReloadHandler(t, a.ByItemID(100), "old")
	f.takeLog()
	return f, a
}

func checkActionFallback(t *testing.T, f *fixture, a *Actions) {
	t.Helper()
	checkReloadFailure(t, a.Reload(), a.Stats().Failed, f.takeLog(), filepath.Join(f.dir, reloadActionFile))
	checkReloadHandler(t, a.ByItemID(100), "old")
}

func checkReloadFailure(t *testing.T, ok bool, failed int, log, path string) {
	t.Helper()
	if ok || failed != 1 {
		t.Fatalf("reload=%t, Failed=%d, want false and 1", ok, failed)
	}
	warning := "[Warning - BaseEvents::reload] Keeping previous version of " + filepath.ToSlash(path) + "\n"
	if strings.Count(filepath.ToSlash(log), warning) != 1 {
		t.Fatalf("expected one fallback warning for %s, got %q", path, log)
	}
}

func checkReloadHandler[T interface {
	*Action | *TalkAction | *MoveEvent
	core() *Event
}](t *testing.T, ev T, want string) {
	t.Helper()
	if ev == nil {
		t.Fatal("event is not registered")
	}
	in, id := ev.core().iface, ev.core().scriptID
	if !in.ReserveEnv() {
		t.Fatal("cannot reserve the script environment")
	}
	defer in.ReleaseEnv()
	in.Env().SetScriptID(id, in)
	if !in.PushFunction(id) {
		t.Fatal("handler is absent from the Lua event table")
	}
	state := in.State()
	if err := state.PCall(0, 1, nil); err != nil {
		t.Fatal(err)
	}
	got := state.Get(-1)
	state.Pop(1)
	if got != lua.LString(want) {
		t.Errorf("handler returned %v, want %q", got, want)
	}
}
