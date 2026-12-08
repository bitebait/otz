// SPDX-License-Identifier: GPL-3.0-or-later

package script

import (
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/bitebait/otz/internal/config"
	"github.com/bitebait/otz/internal/enums"
	"github.com/bitebait/otz/internal/position"
	"github.com/bitebait/otz/internal/tools"
	"github.com/bitebait/otz/internal/world"
	lua "github.com/yuin/gopher-lua"
)

func FuzzTalkActionsXML(f *testing.F) {
	const seed = `<talkactions>
		<talkaction words="!Mixed|!other" separator="|" case-sensitive="no" script="cdata"><![CDATA[return true]]></talkaction>
		<talkaction words="!Exact" script="cdata"><![CDATA[return true]]></talkaction>
		<talkaction words="!Mixed" buffer="return false"/>
		<talkaction words="!Channel" channel="65536" script="cdata"><![CDATA[return true]]></talkaction>
		<talkaction buffer="return true"/>
	</talkactions>`
	const fallback = `<talkactions><talkaction default="yes" buffer="return true"/></talkactions>`
	f.Add(seed)
	f.Add(fallback)
	f.Add(`<talkactions><talkaction`)
	f.Add(`<talkaction/>`)
	f.Fuzz(func(t *testing.T, source string) {
		if len(source) > maxXML {
			t.Skip()
		}
		d := fuzzDeps(t)
		ta := NewTalkActions(d)
		loaded := fuzzEvents(t, source, d, ta)
		if source == seed {
			mixed, exact := ta.ByWords("!Mixed"), ta.ByWords("!Exact")
			if !loaded || ta.Count() != 4 || ta.ByWords("!other") == nil ||
				mixed == nil || mixed.IsSensitive() || exact == nil || !exact.IsSensitive() {
				t.Fatal("separator, duplicate, or case-sensitive registration differs")
			}
			player := newFakePlayer(0x10000001, "Tester", position.New(100, 100, 7))
			if !ta.onPlayerSay(player, 0, "!MIXED", false) || !ta.onPlayerSay(player, 0, "!Exact", false) ||
				ta.onPlayerSay(player, 0, "!EXACT", false) || ta.onPlayerSay(player, 0, "!Channel", false) {
				t.Fatal("command dispatch ignored the registered case or channel policy")
			}
		}
		if source == fallback && (!loaded || ta.Default() == nil || ta.Count() != 0) {
			t.Fatal("expected only the default talk action")
		}
		for _, word := range ta.Words() {
			if action := ta.ByWords(word); action == nil || action.Words() != word {
				t.Fatalf("inconsistent lookup for %q", word)
			}
		}
	})
}

func TestChangeGenderParamIsNotExecuted(t *testing.T) {
	w := newTestWorld(t)
	cfg, err := w.d.Config.(*config.Config).WithBool(config.FreePremium, false)
	if err != nil {
		t.Fatal(err)
	}
	w.d.Config = cfg
	w.p.premiumDays, w.p.sex = 0, 0
	w.host.add(&fakeUnit{id: 0x10000009, name: "unused", pos: testPos})
	for _, words := range []string{"!changender", `!changender " injected = true --`} {
		w.p.texts = nil
		if !w.hooks.OnTalkAction(new(world.Player), 1, words, false) {
			t.Fatalf("%q: the speech should be consumed\n%s", words, w.log.String())
		}
		want := itoaClass(enums.MSG_INFO_DESCR) + " Sorry, not enough premium time - changing gender costs 3 premium days."
		if got := w.textsOf(w.p); len(got) != 1 || got[0] != want {
			t.Errorf("%q: texts %q, want %q\n%s", words, got, want, w.log.String())
		}
	}
	if got := w.globalOf(w.m.TalkActions.Interface().State(), "injected"); got != "<nil>" {
		t.Errorf("injected = %s: the param ran as code", got)
	}
}

func TestLuaTalkActionFirstMatch(t *testing.T) {
	w := newTestWorld(t)
	w.loadTalk(t, `<talkactions>
		<talkaction words="!alpha" event="script"><![CDATA[return true]]></talkaction>
		<talkaction words="!Alpha" sensitive="no" channel="7" event="script"><![CDATA[
			return words == "!alpha" and channel == 7
		]]></talkaction>
	</talkactions>`, "")
	for range 32 {
		otherChannel := w.hooks.OnTalkAction(nil, 1, "!alpha", false)
		matchingChannel := w.hooks.OnTalkAction(nil, 7, "!alpha", false)
		if otherChannel || !matchingChannel {
			t.Fatalf("first matching talkaction lost precedence: channels 1=%t, 7=%t, registered=%v: %s", otherChannel, matchingChannel, w.m.TalkActions.Words(), w.log)
		}
	}
}

type talkNameLookupCall struct {
	name   string
	source tools.NameSource
}

type talkNameLookupHost struct {
	*fakeHost
	calls []talkNameLookupCall
}

func (h *talkNameLookupHost) CreatureByNameFrom(name string, source tools.NameSource) Creature {
	h.calls = append(h.calls, talkNameLookupCall{name, source})
	return nil
}

func (h *talkNameLookupHost) PlayerByNameWildcardFrom(name string, source tools.NameSource) (Player, enums.ReturnValue) {
	h.calls = append(h.calls, talkNameLookupCall{name, source})
	return nil, enums.RET_NAMEISTOOAMBIGUOUS
}

// PlayerGUIDByNameFrom records the persistent lookup and accepts only the requested scope.
func (h *talkNameLookupHost) PlayerGUIDByNameFrom(name string, multiworld bool, source tools.NameSource) (uint32, bool) {
	h.calls = append(h.calls, talkNameLookupCall{name, source})
	return 42, multiworld
}

func TestTalkActionNameLookupPreservesArgumentBytes(t *testing.T) {
	d := fuzzDeps(t)
	host := &talkNameLookupHost{fakeHost: newFakeHost(nil)}
	d.EntityLookup = host
	d.PlayerDirectory = host
	d.installEnvHook()
	registerWorldAPI(&luaAPI{d: d})
	actions := NewTalkActions(d)
	t.Cleanup(actions.Close)
	source := `<talkactions>
		<talkaction words="/goto" event="buffer"><![CDATA[
			getCreatureByName(param)
			getPlayerByNameWildcard(param, true)
			getCreatureByName(string.char(195, 137) .. "loi")
		]]></talkaction>
		<talkaction words="/town" event="buffer"><![CDATA[
			getPlayerByNameWildcard(param:match(", (.+)$"))
		]]></talkaction>
		<talkaction words="/owner" event="buffer"><![CDATA[
			assert(getPlayerGUIDByName(param, true) == 42)
		]]></talkaction>
		<talkaction words="/kick" event="script"><![CDATA[
			local function selectPlayer()
				return getPlayerByNameWildcard(param, true)
			end
			return selectPlayer() ~= nil
		]]></talkaction>
	</talkactions>`
	d.ReadXML = func(path string) (*tools.XMLDoc, error) {
		return tools.ParseXML(path, []byte(source))
	}
	if !actions.LoadFromXml() || actions.Count() != 4 {
		t.Fatal("could not load talk actions")
	}
	player := newFakePlayer(0x10000001, "Tester", testPos)
	const legacy = "\xC9loi"
	for _, tc := range []struct {
		label, text string
		origin      tools.NameSource
		want        []talkNameLookupCall
	}{
		{"Latin-1 buffer keeps the argument encoding", "/goto " + legacy, tools.NameSourceLatin1, []talkNameLookupCall{
			{legacy, tools.NameSourceLatin1}, {legacy, tools.NameSourceLatin1}, {"\u00c9loi", tools.NameSourceInternal},
		}},
		{"raw buffer preserves UTF-8 bytes", "/goto \u00c9loi", tools.NameSourceRaw, []talkNameLookupCall{
			{"\u00c9loi", tools.NameSourceRaw}, {"\u00c9loi", tools.NameSourceRaw}, {"\u00c9loi", tools.NameSourceRaw},
		}},
		{"parsed buffer argument keeps Latin-1", "/town Thais, " + legacy, tools.NameSourceLatin1, []talkNameLookupCall{{legacy, tools.NameSourceLatin1}}},
		{"GUID lookup uses argument encoding", "/owner " + legacy, tools.NameSourceLatin1, []talkNameLookupCall{{legacy, tools.NameSourceLatin1}}},
		{"script callback keeps raw bytes", "/kick " + legacy, tools.NameSourceRaw, []talkNameLookupCall{{legacy, tools.NameSourceRaw}}},
		{"script callback keeps internal origin", "/kick " + legacy, tools.NameSourceInternal, []talkNameLookupCall{{legacy, tools.NameSourceInternal}}},
	} {
		t.Run(tc.label, func(t *testing.T) {
			host.calls = nil
			if ok := actions.onPlayerSayFrom(player, 0, tc.text, false, tc.origin); !ok || !slices.Equal(host.calls, tc.want) {
				t.Errorf("speech %q returned %t, lookups %v, want %v", tc.text, ok, host.calls, tc.want)
			}
		})
	}
}

func TestTalkActionsOnPlayerSay(t *testing.T) {
	w := newTestWorld(t)
	var efile []string
	w.d.EFile = func(file, text string, nl bool) { efile = append(efile, file+"|"+text) }
	dir := t.TempDir() + "/"
	if err := os.WriteFile(dir+"quote.lua", []byte("function onSay(cid, words, param, channel)\n\tdoPlayerSendTextMessage(cid, 24, \"w=\" .. words .. \"|p=\" .. param)\n\treturn true\nend\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	w.loadTalk(t, `<talkactions>
	<talkaction words="!echo" event="buffer"><![CDATA[ doPlayerSendTextMessage(cid, 24, "w=" .. words .. "|p=" .. param .. "|c=" .. channel) ]]></talkaction>
	<talkaction words="/gm" access="3" event="buffer"><![CDATA[ doPlayerSendTextMessage(cid, 24, "gm ok") ]]></talkaction>
	<talkaction words="!exc" access="3" exception="tester" event="buffer"><![CDATA[ doPlayerSendTextMessage(cid, 24, "exception ok") ]]></talkaction>
	<talkaction words="!say" filter="quotation" event="script" value="quote.lua"/>
	<talkaction words="!two x" filter="word-spaced" event="script" value="quote.lua"/>
	<talkaction words="!Ci" sensitive="no" event="buffer"><![CDATA[ doPlayerSendTextMessage(cid, 24, "ci ok") ]]></talkaction>
	<talkaction words="!chan" channel="7" event="buffer"><![CDATA[ doPlayerSendTextMessage(cid, 24, "chan ok") ]]></talkaction>
	<talkaction words="!log" log="yes" event="buffer"><![CDATA[ doPlayerSendTextMessage(cid, 24, "log ok") ]]></talkaction>
	<talkaction words="!deny" event="buffer"><![CDATA[ _result = false ]]></talkaction>
	<talkaction words="!native" function="housebuy"/>
</talkactions>`, dir)

	say := func(channel uint16, words string, ignore bool) (bool, []string) {
		w.p.texts = nil
		ok := w.hooks.OnTalkAction(nil, channel, words, ignore)
		return ok, w.textsOf(w.p)
	}
	check := func(name string, channel uint16, words string, ignore, wantOK bool, wantTexts ...string) {
		t.Helper()
		ok, got := say(channel, words, ignore)
		if ok != wantOK || strings.Join(got, "§") != strings.Join(wantTexts, "§") {
			t.Errorf("%s: %q → %v %q, want %v %q", name, words, ok, got, wantOK, wantTexts)
		}
	}

	check("word and parameter", 1, "!echo hello world", false, true, "24 w=!echo|p=hello world|c=1")
	check("without a parameter", 1, "!echo", false, true, "24 w=!echo|p=|c=1")
	check("unmatched word", 1, "!nothing", false, false)
	check("insufficient access", 1, "/gm x", false, false)
	check("ignoreAccess", 1, "/gm x", true, true, "24 gm ok")
	check("exception by name", 1, "!exc", false, true, "24 exception ok")
	check("quoted argument", 1, `!say "hi there"`, false, true, `24 w=!say|p=hi there"`)
	check("two-word command", 1, "!two x b c", false, true, "24 w=!two x|p=b c")
	check("case-insensitive comparison", 1, "!ci x", false, true, "24 ci ok")
	check("wrong channel", 1, "!chan", false, false)
	check("matching channel", 7, "!chan", false, true, "24 chan ok")

	check("log", 1, "!log now", false, true, "18 !log now", "24 log ok")
	if len(efile) != 1 || efile[0] != "talkactions/Tester.log|!log now" {
		t.Errorf("EFile = %q", efile)
	}

	w.p.customFlags[enums.PlayerCustomFlag_GamemasterPrivileges] = true
	check("gamemaster without access", 1, "/gm x", false, true, "26 You cannot execute this talkaction.")
	w.p.customFlags[enums.PlayerCustomFlag_GamemasterPrivileges] = false

	w.p.accountManager = 1
	check("account manager", 1, "!echo x", false, false)
	w.p.accountManager = 0

	check("native function declines", 1, "!native  p q ", false, false)
	w.host.talkFn = func(string, Creature, string, string) bool { return true }
	check("native function consumes the message", 1, "!native", false, true)
	if want := []string{`TalkFunction("housebuy",268435457,"!native"," p q ")`, `TalkFunction("housebuy",268435457,"!native","")`}; !slices.Equal(w.host.host4b.calls, want) {
		t.Errorf("TalkFunction = %q", w.host.host4b.calls)
	}

	check("script declines", 1, "!deny", false, false)
	w.m.TalkActions.Interface().State().SetGlobal("_result", lua.LNil)

	w.loadTalk(t, `<talkactions><talkaction default="yes" event="buffer"><![CDATA[ doPlayerSendTextMessage(cid, 24, "default:" .. words) ]]></talkaction></talkactions>`, "")
	check("default", 1, "good morning", false, true, "24 default:good")
	check("default, single word", 1, "hi", false, true, "24 default:hi")
}

func TestTalkReloadAndClose(t *testing.T) {
	f := newFixture(t)
	scheduler := newFakeScheduler()
	host := newFakeHost(nil)
	setTestPorts(f.d, host)
	f.d.Scheduler = scheduler
	talk := NewScriptManager(f.d).TalkActions
	t.Cleanup(talk.Close)
	f.write("data/talkactions/lib/empty.lua", "")
	f.write("data/talkactions/talkactions.xml", `<talkactions>
		<talkaction words="old" script="cdata"><![CDATA[return true]]></talkaction>
		<talkaction default="1" script="cdata"><![CDATA[return true]]></talkaction>
	</talkactions>`)
	if !talk.LoadFromXml() || talk.ByWords("old") == nil || talk.Default() == nil {
		t.Fatalf("load talk actions: %s", f.log)
	}
	vm, oldState, oldDefault := talk.Interface(), talk.Interface().State(), talk.Default()
	if !vm.LoadBuffer("oldGlobal = true") {
		t.Fatal(f.log)
	}
	f.write("data/talkactions/talkactions.xml", `<talkactions>
		<talkaction words="new" script="cdata"><![CDATA[return true]]></talkaction>
		<talkaction words="aleta som" filter="word-spaced" event="function" value="houseSubOwnerList"/>
		<talkaction default="1" script="cdata"><![CDATA[return false]]></talkaction>
	</talkactions>`)
	if !talk.Reload() || talk.Count() != 2 || talk.ByWords("new") == nil ||
		talk.Default() == nil || talk.Default() == oldDefault || talk.ByWords("old") != nil || vm.State() == oldState ||
		!vm.LoadBuffer("assert(oldGlobal == nil)") {
		t.Fatalf("reload retained references from the old VM: %s", f.log)
	}
	player := newFakePlayer(0x10000001, "Owner", position.New(100, 100, 7))
	if talk.onPlayerSay(player, 0, "aleta som", false) || len(host.host4b.calls) != 1 ||
		host.host4b.calls[0] != `TalkFunction("housesubownerlist",268435457,"aleta som","")` {
		t.Fatalf("aleta som: %v", host.host4b.calls)
	}
	if !vm.LoadBuffer(`assert(addEvent(function() error("late") end, 60000))`) || len(scheduler.pending) != 1 {
		t.Fatalf("talk action timer: %s", f.log)
	}
	talk.Close()
	if talk.Count() != 0 || talk.Default() != nil || vm.State() != nil ||
		len(vm.Timers) != 0 || len(scheduler.pending) != 0 || len(scheduler.stopped) != 1 {
		t.Fatal("Close retained records, VM or timer")
	}
}

func TestTalkActionCommandList(t *testing.T) {
	w := newTestWorld(t)
	w.p.access = 5
	vm := w.m.TalkActions.Interface()
	state := vm.State()
	if !vm.LoadBuffer("LISTDUMP = getTalkActionList()") {
		t.Fatal(w.log.String())
	}
	got := dumpTalkList(state)
	if os.Getenv("UPDATE_GOLDEN") != "" {
		if err := os.WriteFile("testdata/commands_list.lua", []byte(got), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	want, err := os.ReadFile("testdata/commands_list.lua")
	if err != nil {
		t.Fatal(err)
	}
	if got != string(want) {
		t.Fatal("the list of talkactions changed: UPDATE_GOLDEN=1 and regenerate testdata/commands_golden.txt with the Lua 5.1.5 (testdata/commands_harness.lua)")
	}

	w.log.Reset()
	if !w.hooks.OnTalkAction(new(world.Player), 1, "/commands", false) {
		t.Fatalf("the speech should be consumed\n%s", w.log.String())
	}
	if len(w.p.dialogs) != 1 {
		t.Fatalf("doShowTextDialog called %d times: %q\n%s", len(w.p.dialogs), w.p.calls, w.log.String())
	}
	wantText, err := os.ReadFile("testdata/commands_golden.txt")
	if err != nil {
		t.Fatal(err)
	}
	if d := w.p.dialogs[0]; d.itemID != 2160 || d.text != string(wantText) {
		t.Errorf("commands.lua (item %d)\n--- port ---\n%s\n--- Lua 5.1 ---\n%s", d.itemID, d.text, wantText)
	}
}
