// SPDX-License-Identifier: GPL-3.0-or-later

package script

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/bitebait/otz/internal/config"
	"github.com/bitebait/otz/internal/enums"
	"github.com/bitebait/otz/internal/position"
	"github.com/bitebait/otz/internal/world"
	lua "github.com/yuin/gopher-lua"
)

func newLoginTestWorld(t *testing.T) *testWorld {
	t.Helper()
	d, log := realDeps(t)
	source, err := os.ReadFile(d.Config.String(config.ConfigFile))
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "config.lua")
	if err := os.WriteFile(path, append(source, `
loginMessage = "Welcome to OTZ!"
`...), 0o600); err != nil {
		t.Fatal(err)
	}
	d.Config, err = config.Load(path)
	if err != nil {
		t.Fatal(err)
	}
	return newTestWorldWithDeps(t, d, log)
}

func TestLoginRunsDatapackScripts(t *testing.T) {
	w := newLoginTestWorld(t)
	if !w.hooks.OnLogin(nil) {
		t.Fatalf("OnLogin returned false:\n%s", w.log.String())
	}
	if w.log.Len() != 0 {
		t.Errorf("login log:\n%s", w.log.String())
	}

	wantDate := time.Unix(1700000000, 0).Format("Mon Jan 02 15:04:05 2006")
	got := w.textsOf(w.p)
	want := []string{"24 Welcome to OTZ!", "24 Your last visit was on " + wantDate + "."}
	if len(got) != 2 || got[0] != want[0] || got[1] != want[1] {
		t.Errorf("messages = %q, want %q", got, want)
	}
	if w.p.outfits != 0 {
		t.Error("outfit window should stay closed after the first login")
	}
	if len(w.host.effects) != 1 || w.host.effects[0].pos != testPos || w.host.effects[0].effect != 10 || w.host.effects[0].to != nil {
		t.Errorf("effects = %+v", w.host.effects)
	}
	if w.p.loss[enums.LOSS_EXPERIENCE] != 100 {
		t.Errorf("experience loss = %d", w.p.loss[enums.LOSS_EXPERIENCE])
	}
	if ev := w.p.Events(); strings.Join(ev, ",") != "Mail,GuildMotd,Idle,SkullCheck,AdvanceSave" {
		t.Errorf("registered events = %v", ev)
	}

	var ids []uint16
	for _, it := range w.p.items {
		ids = append(ids, it.ID)
	}
	if len(ids) != 4 || ids[0] != 2050 || ids[1] != 2382 || ids[2] != 2651 || ids[3] != 1987 {
		t.Errorf("player items = %v", ids)
	}
	if c := w.p.items[3].Contents(); len(c) != 1 || c[0].ID != 2674 {
		t.Errorf("backpack contents = %v", c)
	}
	if w.p.storage[30001] != "1" {
		t.Errorf("storage 30001 = %q", w.p.storage[30001])
	}

	n := len(w.p.items)
	w.p.texts = nil
	if !w.hooks.OnLogin(nil) {
		t.Fatal("second login failed")
	}
	if len(w.p.items) != n {
		t.Errorf("second login granted items again: %d → %d", n, len(w.p.items))
	}
	if w.log.Len() != 0 {
		t.Errorf("second login log:\n%s", w.log.String())
	}
}

func TestLoginFirstTimeAndAccountManager(t *testing.T) {
	w := newLoginTestWorld(t)
	w.p.lastLogin = 0
	w.hooks.OnLogin(nil)
	got := w.textsOf(w.p)
	if len(got) != 1 || got[0] != "24 Welcome to OTZ! Please choose your outfit." || w.p.outfits != 1 {
		t.Errorf("first login: messages %q, outfit %d", got, w.p.outfits)
	}

	w2 := newTestWorld(t)
	w2.p.accountManager = 3
	w2.hooks.OnLogin(nil)
	if got := w2.textsOf(w2.p); len(got) != 1 || !strings.HasPrefix(got[0], "20 Hello, it appears that your character has been namelocked") {
		t.Errorf("namelock: %q", got)
	}
}

func TestThinkIdleWarnsAndKicks(t *testing.T) {
	w := newTestWorld(t)
	w.p.events = []string{"Idle"}

	w.p.idleTime = 14*60*1000 - 1000
	w.hooks.OnThink(nil, 1000)
	if w.p.idleTime != 14*60*1000 {
		t.Errorf("idleTime = %d", w.p.idleTime)
	}
	want := "21 You have been idle for 14 minutes, you will be disconnected in one minute if you are still idle."
	if got := w.textsOf(w.p); len(got) != 1 || got[0] != want {
		t.Errorf("warning = %q", got)
	}
	if len(w.p.kicks) != 0 {
		t.Error("the player should not be kicked yet")
	}

	w.p.idleTime = 15*60*1000 + 1
	w.hooks.OnThink(nil, 1000)
	if len(w.p.kicks) != 1 || !w.p.kicks[0] {
		t.Errorf("kicks = %v", w.p.kicks)
	}

	w.p.idleTime = 0
	w.p.pos = position.Position{X: 101, Y: 100, Z: 7}
	w.tile(w.p.pos, world.TILESTATE_NOLOGOUT)
	w.hooks.OnThink(nil, 1000)
	if w.p.idleTime != 0 {
		t.Errorf("tile nologout: idleTime = %d", w.p.idleTime)
	}
	w.p.pos = testPos
	w.p.noMove = true
	w.hooks.OnThink(nil, 1000)
	w.p.noMove = false
	w.p.customFlags[enums.PlayerCustomFlag_AllowIdle] = true
	w.hooks.OnThink(nil, 1000)
	if w.p.idleTime != 0 {
		t.Errorf("noMove/allowIdle: idleTime = %d", w.p.idleTime)
	}
	if w.log.Len() != 0 {
		t.Errorf("log:\n%s", w.log.String())
	}
}

func TestThinkSkullCheck(t *testing.T) {
	w := newTestWorld(t)
	w.p.events = []string{"SkullCheck"}
	w.p.skull = enums.SKULL_RED
	w.p.skullEnd = 1

	w.p.conds[[2]uint32{1024, 0}] = true
	w.hooks.OnThink(nil, 1000)
	if len(w.p.skullEndSet) != 0 {
		t.Errorf("skull remains during combat: %+v", w.p.skullEndSet)
	}

	w.p.conds[[2]uint32{1024, 0}] = false
	w.hooks.OnThink(nil, 1000)
	if len(w.p.skullEndSet) != 1 || w.p.skullEndSet[0] != (skullSet{0, enums.SKULL_RED}) {
		t.Errorf("skullEnd = %+v", w.p.skullEndSet)
	}

	w.p.skull, w.p.skullEnd, w.p.skullEndSet = enums.SKULL_WHITE, 1, nil
	w.hooks.OnThink(nil, 1000)
	w.p.skull, w.p.events = enums.SKULL_RED, nil
	w.hooks.OnThink(nil, 1000)
	if len(w.p.skullEndSet) != 0 {
		t.Errorf("skullEnd = %+v", w.p.skullEndSet)
	}
	if w.log.Len() != 0 {
		t.Errorf("log:\n%s", w.log.String())
	}
}

func TestPrepareDeathAllRunAnyFalseVetoes(t *testing.T) {
	w, _ := deathWorld(t, "P1", "P2", "P3")
	w.writeCreatureXML(t, `<creaturescripts>
	<event type="preparedeath" name="P1" event="script"><![CDATA[function onPrepareDeath(cid, deathList)
		trace = (trace or "") .. "1" arg = cid list = deathList count = #deathList return false end]]></event>
	<event type="preparedeath" name="P2" event="script"><![CDATA[function onPrepareDeath(cid, deathList) trace = trace .. "2" return true end]]></event>
	<event type="preparedeath" name="P3" event="script"><![CDATA[function onPrepareDeath(cid, deathList) trace = trace .. "3" end]]></event>
	<event type="preparedeath" name="Other" event="script"><![CDATA[function onPrepareDeath(cid, deathList) trace = trace .. "X" return true end]]></event>
</creaturescripts>`)
	state := w.m.CreatureEvents.Interface().State()
	list := []world.DeathEntry{
		{CreatureID: 0x10000002, Damage: 30, Last: true},
		{CreatureID: 0x10000077, Damage: 20},
		{Name: "fire", Damage: 5},
	}
	if w.hooks.OnPrepareDeath(new(world.Creature), list) {
		t.Error("P1 vetoes the event")
	}
	if got := state.GetGlobal("trace").String(); got != "123" {
		t.Errorf("trace = %q, want 123", got)
	}
	if got := state.GetGlobal("arg").String(); got != "268435457" {
		t.Errorf("cid = %s", got)
	}
	if got := globalTable(state, "list"); !slices.Equal(got, []string{"268435458", "0", "fire"}) {
		t.Errorf("deathList = %v", got)
	}

	w.p.events = []string{"P2"}
	if !w.hooks.OnPrepareDeath(new(world.Creature), list) {
		t.Error("P2 allows the event")
	}
	w.p.events = nil
	if !w.hooks.OnPrepareDeath(new(world.Creature), list) || !w.hooks.OnPrepareDeath(nil, list) {
		t.Error("no events should return true")
	}
	if w.log.Len() != 0 {
		t.Errorf("log: %s", w.log.String())
	}
}

func TestPrepareDeathBufferQuirks(t *testing.T) {
	w, _ := deathWorld(t, "Buf")
	w.writeCreatureXML(t, `<creaturescripts>
	<event type="preparedeath" name="Buf" event="buffer"><![CDATA[ bufCid = cid bufLen = #deathList _result = false ]]></event>
</creaturescripts>`)
	state := w.m.CreatureEvents.Interface().State()
	if w.hooks.OnPrepareDeath(new(world.Creature), nil) {
		t.Error("empty list: the source runs and _result = false vetoes the event")
	}
	if state.GetGlobal("bufCid").String() != "268435457" || state.GetGlobal("bufLen").String() != "0" {
		t.Errorf("buffer: cid %v len %v", state.GetGlobal("bufCid"), state.GetGlobal("bufLen"))
	}
	if w.log.Len() != 0 {
		t.Errorf("log: %s", w.log.String())
	}

	state.SetGlobal("bufCid", lua.LNil)
	if !w.hooks.OnPrepareDeath(new(world.Creature), []world.DeathEntry{{CreatureID: 0x10000002, Damage: 1}}) {
		t.Error("with attackers, loading the source should fail and return true")
	}
	if !strings.Contains(w.log.String(), "insert") || state.GetGlobal("bufCid") != lua.LNil {
		t.Errorf("expected deathList:insert to fail without running the source: log %q cid %v", w.log.String(), state.GetGlobal("bufCid"))
	}

	w.log.Reset()
	if !w.hooks.OnPrepareDeath(new(world.Creature), []world.DeathEntry{{Name: "fire"}}) || !strings.Contains(w.log.String(), "insert") {
		t.Errorf("name without quotes: log %q", w.log.String())
	}
}

func TestKillFlagsAndSemantics(t *testing.T) {
	w := newTestWorld(t)
	w.p.events = []string{"K1", "K2"}
	victim := w.host.add(&fakeUnit{id: 0x40000001, name: "Rat", pos: moveFrom, monster: true})
	w.writeCreatureXML(t, `<creaturescripts>
	<event type="kill" name="K1" event="script"><![CDATA[function onKill(cid, target, damage, flags, war)
		trace = (trace or "") .. "1" args = {cid, target, damage, flags, war} return false end]]></event>
	<event type="kill" name="K2" event="script"><![CDATA[function onKill(cid, target, damage, flags, war) trace = trace .. "2" return true end]]></event>
	<event type="kill" name="Other" event="script"><![CDATA[function onKill(cid, target, damage, flags, war) trace = trace .. "X" return true end]]></event>
</creaturescripts>`)
	state := w.m.CreatureEvents.Interface().State()
	target := new(world.Creature)
	w.host.wrapped = map[*world.Creature]*fakeUnit{target: victim}

	cases := []struct {
		entry     world.DeathEntry
		wantFlags string
		want      bool
	}{
		{world.DeathEntry{Damage: 15, WarID: 9}, "0", true},
		{world.DeathEntry{Damage: 15, Last: true}, "1", false},
		{world.DeathEntry{Damage: 15, Last: true, Justify: true}, "3", false},
		{world.DeathEntry{Damage: 15, Last: true, Justify: true, Unjustified: true}, "7", false},
		{world.DeathEntry{Damage: 15, Justify: true, Unjustified: true, WarID: 4}, "6", true},
	}
	for _, c := range cases {
		state.SetGlobal("trace", lua.LString(""))
		if got := w.hooks.OnKill(new(world.Creature), target, c.entry); got != c.want {
			t.Errorf("%+v: OnKill = %v, want %v", c.entry, got, c.want)
		}
		if got := state.GetGlobal("trace").String(); got != "12" {
			t.Errorf("%+v: trace = %q, want 12 (all events run)", c.entry, got)
		}
		args := globalTable(state, "args")
		war := "0"
		if c.entry.WarID != 0 {
			war = itoa(int(c.entry.WarID))
		}
		if want := []string{"268435457", "1073741825", "15", c.wantFlags, war}; !slices.Equal(args, want) {
			t.Errorf("%+v: onKill(...) = %v, want %v", c.entry, args, want)
		}
	}

	w.p.events = []string{"K2"}
	if !w.hooks.OnKill(new(world.Creature), target, world.DeathEntry{Last: true}) {
		t.Error("K2 allows the event")
	}
	w.p.events = nil
	if !w.hooks.OnKill(new(world.Creature), target, world.DeathEntry{Last: true}) || !w.hooks.OnKill(nil, target, world.DeathEntry{Last: true}) {
		t.Error("missing events or attacker should return true")
	}
	if w.log.Len() != 0 {
		t.Errorf("log: %s", w.log.String())
	}

	w.p.events = []string{"B"}
	w.writeCreatureXML(t, `<creaturescripts>
	<event type="kill" name="B" event="buffer"><![CDATA[ bufArgs = {cid, target, damage, flags, war} _result = (flags ~= 1) ]]></event>
</creaturescripts>`)
	state = w.m.CreatureEvents.Interface().State()
	if w.hooks.OnKill(new(world.Creature), target, world.DeathEntry{Damage: 7, Last: true, WarID: 2}) {
		t.Error("a buffer with _result = false should veto the last hit")
	}
	if got := globalTable(state, "bufArgs"); !slices.Equal(got, []string{"268435457", "1073741825", "7", "1", "2"}) {
		t.Errorf("buffer = %v", got)
	}
	if !w.hooks.OnKill(new(world.Creature), target, world.DeathEntry{Damage: 7}) {
		t.Error("the buffer should never veto a hit before the last one")
	}
}

func TestOnMoveItemAllowsStreetAndHouseAdmins(t *testing.T) {
	w, sword := moveWorld(t)
	if !w.hooks.OnMoveItem(new(world.Creature), sword, moveFrom, moveTo) || w.log.Len() != 0 || len(w.p.cancels) != 0 {
		t.Fatalf("outside the house: log %q, cancels %v", w.log.String(), w.p.cancels)
	}

	house := position.Position{X: 103, Y: 100, Z: 7}
	if err := w.host.g.LoadTile(house, 0, 1, nil); err != nil {
		t.Fatal(err)
	}
	w.p.groupID = 6
	if !w.hooks.OnMoveItem(new(world.Creature), sword, moveFrom, house) || w.log.Len() != 0 {
		t.Fatalf("group 6 inside the house: log %q", w.log.String())
	}
}

func TestOnMoveItemChecksHouseAccess(t *testing.T) {
	cases := []struct {
		name         string
		owner        uint32
		guests, subs string
		group        uint32
		allowed      bool
	}{
		{"name absent from the lists", 100, "# Guests\nOther", "Someone", 1, false},
		{"unowned house with empty lists", 0, "", "", 1, false},
		{"name in guest list text", 100, "# Guests\nTester", "", 1, true},
		{"lowercase name", 100, "tester", "", 1, true},
		{"name in subowner list", 100, "", "Tester", 1, true},
		{"the owner (GUID 1)", 1, "", "", 1, true},
		{"group 6 bypasses the house check", 100, "", "", 6, true},
	}
	for _, c := range cases {
		w, sword, to := houseWorld(t, c.owner, c.guests, c.subs)
		w.p.groupID = c.group
		if got := w.hooks.OnMoveItem(new(world.Creature), sword, moveFrom, to); got != c.allowed {
			t.Errorf("%s: OnMoveItem = %v, want %v (log %q)", c.name, got, c.allowed, w.log.String())
		}
		wantCancels := []string(nil)
		if !c.allowed {
			wantCancels = []string{"You cannot throw there."}
		}
		if !slices.Equal(w.p.cancels, wantCancels) || w.log.Len() != 0 {
			t.Errorf("%s: cancels %v, log %q", c.name, w.p.cancels, w.log.String())
		}
	}
}

func TestOnMoveItemPassesArgumentsAndStopsAtFirstVeto(t *testing.T) {
	w, sword := moveWorld(t)
	w.writeCreatureXML(t, `<creaturescripts>
	<event type="moveitem" name="A" event="script"><![CDATA[
		function onMoveItem(moveItem, frompos, position, cid)
			trace = (trace or "") .. "A"
			seen = {moveItem.itemid, moveItem.type, moveItem.uid ~= 0, moveItem.actionid,
				frompos.x, frompos.y, frompos.z, frompos.stackpos, position.x, position.y, position.z, position.stackpos, cid}
			here = getThingPosition(moveItem.uid)
			return true
		end]]></event>
	<event type="moveitem" name="B" event="script"><![CDATA[function onMoveItem(...) trace = trace .. "B" return false end]]></event>
	<event type="moveitem" name="C" event="script"><![CDATA[function onMoveItem(...) trace = trace .. "C" return true end]]></event>
	<event type="moveitem" name="D" event="script"><![CDATA[function onMoveItem(...) trace = trace .. "D" end]]></event>
</creaturescripts>`)
	state := w.m.CreatureEvents.Interface().State()
	if got := w.hooks.OnMoveItem(new(world.Creature), sword, moveFrom, moveTo); got {
		t.Fatal("event B vetoes the move, want false")
	}
	if trace := state.GetGlobal("trace").String(); trace != "AB" {
		t.Errorf("trace = %q, want AB (the veto stops dispatch)", trace)
	}
	seen := state.GetGlobal("seen").(*lua.LTable)
	var got []string
	seen.ForEach(func(_, v lua.LValue) { got = append(got, v.String()) })
	if len(got) != 13 {
		t.Fatalf("seen: %v", got)
	}
	want := []string{"2376", "0", "true", "0", "101", "100", "7", "0", "102", "100", "7", "0", "268435457"}
	if !slices.Equal(got, want) {
		t.Errorf("arguments = %v, want %v", got, want)
	}
	if w.log.Len() != 0 {
		t.Errorf("log: %s", w.log.String())
	}

	w.writeCreatureXML(t, `<creaturescripts>
	<event type="moveitem" name="C" event="script"><![CDATA[function onMoveItem(...) trace = "C" return true end]]></event>
	<event type="moveitem" name="D" event="script"><![CDATA[function onMoveItem(...) trace = trace .. "D" end]]></event>
	<event type="moveitem" name="E" event="script"><![CDATA[function onMoveItem(...) trace = trace .. "E" return true end]]></event>
</creaturescripts>`)
	state = w.m.CreatureEvents.Interface().State()
	if w.hooks.OnMoveItem(new(world.Creature), sword, moveFrom, moveTo) || state.GetGlobal("trace").String() != "CD" {
		t.Errorf("without a return: trace %q", state.GetGlobal("trace").String())
	}

	w.writeCreatureXML(t, `<creaturescripts>
	<event type="moveitem" name="C" event="script"><![CDATA[function onMoveItem(...) trace = "C" return true end]]></event>
	<event type="moveitem" name="E" event="script"><![CDATA[function onMoveItem(...) trace = trace .. "E" return 1 end]]></event>
</creaturescripts>`)
	state = w.m.CreatureEvents.Interface().State()
	if !w.hooks.OnMoveItem(new(world.Creature), sword, moveFrom, moveTo) || state.GetGlobal("trace").String() != "CE" {
		t.Errorf("all events allow the action: trace %q", state.GetGlobal("trace").String())
	}
}

func TestOnMoveItemBufferArgumentsAndVeto(t *testing.T) {
	w, sword := moveWorld(t)
	w.writeCreatureXML(t, `<creaturescripts>
	<event type="moveitem" name="Buf" event="buffer"><![CDATA[
		bufSeen = {frompos == nil, position.x, position.y, position.z, moveItem.itemid, cid, moveItem.uid ~= 0, getThing(moveItem.uid).itemid}
	]]></event>
</creaturescripts>`)
	state := w.m.CreatureEvents.Interface().State()
	if !w.hooks.OnMoveItem(new(world.Creature), sword, moveFrom, moveTo) {
		t.Fatalf("buffer without _result should evaluate to true; log %q", w.log.String())
	}
	var got []string
	state.GetGlobal("bufSeen").(*lua.LTable).ForEach(func(_, v lua.LValue) { got = append(got, v.String()) })
	if want := []string{"true", "102", "100", "7", "2376", "268435457", "true", "0"}; !slices.Equal(got, want) {
		t.Errorf("buffer = %v, want %v", got, want)
	}

	w.writeCreatureXML(t, `<creaturescripts>
	<event type="moveitem" name="Deny" event="buffer"><![CDATA[ _result = (position.x == 999) ]]></event>
</creaturescripts>`)
	if w.hooks.OnMoveItem(new(world.Creature), sword, moveFrom, moveTo) {
		t.Error("_result = false should veto the action")
	}
}

func TestOnMoveItemSkipsClearedHandler(t *testing.T) {
	w, sword := moveWorld(t)
	w.writeCreatureXML(t, `<creaturescripts>
	<event type="moveitem" name="Deny" event="buffer"><![CDATA[ _result = false ]]></event>
</creaturescripts>`)
	if w.hooks.OnMoveItem(new(world.Creature), sword, moveFrom, moveTo) {
		t.Fatal("the loaded event should veto the action")
	}
	w.m.CreatureEvents.clear()
	if got := w.m.CreatureEvents.Events(); len(got) != 1 || got[0].isLoaded {
		t.Fatalf("after clear: %+v", got)
	}
	if !w.hooks.OnMoveItem(new(world.Creature), sword, moveFrom, moveTo) {
		t.Error("the unloaded event should be skipped")
	}
}

func TestOnPushRunsActorEventsAfterVeto(t *testing.T) {
	w := newTestWorld(t)
	target := w.host.add(&fakeUnit{id: 0x40000001, name: "Rat", pos: moveFrom, monster: true})
	w.writeCreatureXML(t, `<creaturescripts>
	<event type="push" name="P1" event="script"><![CDATA[function onPush(cid, target) trace = (trace or "") .. "1" args = {cid, target} return false end]]></event>
	<event type="push" name="P2" event="script"><![CDATA[function onPush(cid, target) trace = trace .. "2" return true end]]></event>
	<event type="push" name="Other" event="script"><![CDATA[function onPush(cid, target) trace = trace .. "X" return true end]]></event>
</creaturescripts>`)
	w.p.events = []string{"P1", "P2"}
	state := w.m.CreatureEvents.Interface().State()
	victim := new(world.Creature)
	w.host.wrapped = map[*world.Creature]*fakeUnit{victim: target}
	if w.hooks.OnPush(new(world.Creature), victim) {
		t.Error("P1 vetoes the event")
	}
	if got := state.GetGlobal("trace").String(); got != "12" {
		t.Errorf("trace = %q, want 12 (both actor events run despite the veto)", got)
	}
	args := state.GetGlobal("args").(*lua.LTable)
	if args.RawGetInt(1).String() != "268435457" || args.RawGetInt(2).String() != "1073741825" {
		t.Errorf("onPush(cid, target) = %v %v", args.RawGetInt(1), args.RawGetInt(2))
	}

	w.p.events = []string{"P2"}
	if !w.hooks.OnPush(new(world.Creature), victim) {
		t.Error("no veto should return true")
	}
	w.p.events = []string{"P1", "P2"}
	w.host.current = target
	if !w.hooks.OnPush(new(world.Creature), victim) || !w.hooks.OnPush(nil, victim) {
		t.Error("a missing or non-player actor should return true")
	}
	if w.log.Len() != 0 {
		t.Errorf("log: %s", w.log.String())
	}
}
