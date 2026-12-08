// SPDX-License-Identifier: GPL-3.0-or-later

package script

import (
	"fmt"
	"strings"
	"testing"

	"github.com/bitebait/otz/internal/tools"
	"github.com/bitebait/otz/internal/world"
	lua "github.com/yuin/gopher-lua"
)

func TestTalkActionsRegistration(t *testing.T) {
	f := newFixture(t)
	f.write("data/talkactions/scripts/t.lua", "function onSay(cid, words, param, channel) return true end\n")
	f.write("data/talkactions/talkactions.xml", `<talkactions>
	<talkaction words="!a; !b ;!c" filter="word-spaced" access="2" channel="5" log="yes" hide="1" case-sensitive="no" exception="Bob;ALICE" script="t.lua"/>
	<talkaction words="a-b|c-d" separator="|" script="t.lua"/>
	<talkaction words="!a" script="t.lua"/>
	<talkaction words="!d" filter="bogus" function="housebuy"/>
	<talkaction words="!e" function="nope"/>
	<talkaction default="1" script="t.lua"/>
	<talkaction default="1" script="t.lua"/>
	<talkaction script="t.lua"/>
</talkactions>`)
	ta := NewTalkActions(f.d)
	if !ta.LoadFromXml() {
		t.Fatal(f.log.String())
	}
	if got := strings.Join(ta.Words(), ","); got != "!a,!b,!c,!d,a-b,c-d" {
		t.Errorf("words = %q", got)
	}
	b := ta.ByWords("!b")
	if b == nil || b.Words() != "!b" || b.Filter() != TalkFilterWordSpaced || b.Access() != 2 || b.Channel() != 5 || !b.IsLogged() ||
		!b.IsHidden() || b.IsSensitive() || strings.Join(b.Exceptions(), ",") != "bob,alice" {
		t.Errorf("!b: %+v", b)
	}
	if d := ta.ByWords("!d"); d == nil || d.FunctionName() != "housebuy" || d.Filter() != TalkFilterWord || d.Channel() != -1 || !d.IsSensitive() {
		t.Errorf("!d: %+v", d)
	}
	if ta.Default() == nil {
		t.Error("no default talk action")
	}
	f.wantLog(
		"Duplicate registered talkaction with words: !a",
		"Unknown filter for TalkAction: bogus, using default.",
		"[Warning - TalkAction::loadFunction] Function \"nope\" does not exist.",
		"You cannot define more than one default talkAction.",
		"[Error - TalkAction::configureEvent] No words for TalkAction.",
	)
}

type castAccessCall struct {
	name        string
	ban, enable bool
}

type mockCastHost struct {
	*fakeHost
	players     []Player
	details     world.CastDetails
	states      []bool
	bans, mutes []world.CastAccessEntry
	viewers     []world.CastViewerEntry
	access      []castAccessCall
	kicked      []string
}

func (h *mockCastHost) CastDetails(p Player) world.CastDetails {
	h.players = append(h.players, p)
	return h.details
}

func (h *mockCastHost) SetCasting(p Player, active bool) {
	h.players = append(h.players, p)
	h.states = append(h.states, active)
	h.details.Active = active
}

func (h *mockCastHost) SetCastDescription(p Player, text string) {
	h.players = append(h.players, p)
	h.details.Description = text
}

func (h *mockCastHost) SetCastPassword(p Player, text string) {
	h.players = append(h.players, p)
	h.details.Password = text
}

func (h *mockCastHost) SetCastAccess(p Player, name string, ban, enable bool) bool {
	h.players = append(h.players, p)
	h.access = append(h.access, castAccessCall{name, ban, enable})
	return name != "rejected"
}

func (h *mockCastHost) CastAccess(p Player, ban bool) []world.CastAccessEntry {
	h.players = append(h.players, p)
	if ban {
		return h.bans
	}
	return h.mutes
}

func (h *mockCastHost) CastViewers(p Player) []world.CastViewerEntry {
	h.players = append(h.players, p)
	return h.viewers
}

func (h *mockCastHost) KickCastViewer(p Player, name string) bool {
	h.players = append(h.players, p)
	h.kicked = append(h.kicked, name)
	return name != ""
}

func (w *testWorld) loadTalk(t *testing.T, xml, scriptsPath string) {
	w.loadXML(t, xml, w.m.TalkActions.clear, func(n *tools.XMLNode) { w.m.TalkActions.ParseEventNode(n, scriptsPath, false) })
	w.log.Reset()
}

func dumpTalkList(L *lua.LState) string {
	tbl := L.GetGlobal("LISTDUMP").(*lua.LTable)
	var b strings.Builder
	b.WriteString("-- Fixture generated with UPDATE_GOLDEN=1 from getTalkActionList using the original datapack.\nreturn {\n")
	for i := 1; i <= tbl.Len(); i++ {
		e := tbl.RawGetInt(i).(*lua.LTable)
		f := func(k string) lua.LValue { return e.RawGetString(k) }
		fmt.Fprintf(&b, "\t{words = %s, access = %s, log = %s, logged = %s, hide = %s, hidden = %s, functionName = %s, channel = %s},\n",
			addQuoted(lua.LVAsString(f("words"))), f("access"), f("log"), f("logged"), f("hide"), f("hidden"),
			addQuoted(lua.LVAsString(f("functionName"))), f("channel"))
	}
	b.WriteString("}\n")
	return b.String()
}
