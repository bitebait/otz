// SPDX-License-Identifier: GPL-3.0-or-later

package script

import (
	"slices"
	"strings"
	"testing"

	"github.com/bitebait/otz/internal/items"
	"github.com/bitebait/otz/internal/world"
)

func TestCastSpectatorListRoundTrip(t *testing.T) {
	d, log := realDeps(t)
	fake := newFakeHost(d.Items.(*items.Catalog))
	player := fake.add(newFakePlayer(0x10000001, "Caster", testPos))
	fake.add(&fakeUnit{id: 0x40000001, monster: true})
	h := &mockCastHost{
		fakeHost: fake,
		details:  world.CastDetails{Active: true, Password: "pw"},
		viewers: []world.CastViewerEntry{
			{Name: "Ann"},
			{Name: "Bob"},
		},
		mutes: []world.CastAccessEntry{{Name: "Ann"}},
		bans:  []world.CastAccessEntry{{Name: "Zoe"}},
	}
	setTestPorts(d, h)
	m := NewScriptManager(d)
	t.Cleanup(m.TalkActions.Close)
	in := m.TalkActions.Interface()
	run := func(body string) {
		t.Helper()
		log.Reset()
		if !in.LoadBuffer("local cid = 0x10000001\n" + body) {
			t.Fatalf("Lua: %s", log)
		}
	}
	run(`
		local data = getPlayerSpectators(cid)
		assert(data.broadcast == true and data.password == "pw" and data.auth == false)
		assert(data.names[1] == "Ann" and data.names[2] == "Bob" and data.names[3] == nil)
		assert(data.mutes[1] == "Ann" and data.bans[1] == "Zoe" and data.kick[1] == nil)
		data.broadcast = false
		data.password = ""
		assert(doPlayerSetSpectators(cid, data) == true)
	`)
	if log.Len() != 0 || !slices.Equal(h.states, []bool{false}) || h.details.Password != "" || h.details.Active {
		t.Fatalf("stop states=%v details=%+v log=%s", h.states, h.details, log)
	}
	h.states = nil
	h.details = world.CastDetails{Active: true, Password: "pw"}
	run(`
		local data = getPlayerSpectators(cid)
		data.kick = {"bob"}
		data.mutes = {}
		assert(doPlayerSetSpectators(cid, data) == true)
	`)
	if !slices.Equal(h.kicked, []string{"Bob"}) {
		t.Fatalf("kicked = %v", h.kicked)
	}
	if !slices.Equal(h.access, []castAccessCall{{"Ann", false, false}}) {
		t.Fatalf("access = %+v", h.access)
	}
	if len(h.states) != 0 || h.details.Password != "pw" {
		t.Fatalf("unchanged cast changed: states=%v password=%q", h.states, h.details.Password)
	}
	log.Reset()
	run(`assert(getPlayerSpectators(0x40000001) == false and doPlayerSetSpectators(0x10000002, {}) == false)`)
	if strings.Count(log.String(), "Player not found") != 2 {
		t.Fatalf("log = %s", log)
	}
	for _, receiver := range h.players {
		if receiver != player {
			t.Fatal("binding dispatched to another player")
		}
	}
}

func TestCastBindings(t *testing.T) {
	d, log := realDeps(t)
	fake := newFakeHost(d.Items.(*items.Catalog))
	player := fake.add(newFakePlayer(0x10000001, "Caster", testPos))
	fake.add(&fakeUnit{id: 0x40000001, monster: true})
	h := &mockCastHost{fakeHost: fake, details: world.CastDetails{Password: "initial\x00suffix"}}
	setTestPorts(d, h)
	m := NewScriptManager(d)
	t.Cleanup(m.TalkActions.Close)
	pending := d.Binder.Pending()
	for _, name := range []string{
		"doPlayerSetCastDescription", "doPlayerSetCastPassword", "doPlayerSetCastState", "getPlayerCast",
		"doPlayerAddCastMute", "doPlayerRemoveCastMute", "doPlayerAddCastBan", "doPlayerRemoveCastBan",
		"getCastMutes", "getCastBans", "getCastViewers",
	} {
		if slices.Contains(pending, name) {
			t.Errorf("Cast binding is still pending with a Host: %s", name)
		}
	}
	in := m.TalkActions.Interface()
	run := func(body string) {
		t.Helper()
		if !in.LoadBuffer("local cid = 0x10000001\n" + body) {
			t.Fatalf("Lua: %s", log)
		}
	}
	log.Reset()
	run(`
		local details = getPlayerCast(cid + 0x100000000)
		assert(details.status == false and details.password == "initial" and details.description == "")
		assert(doPlayerSetCastPassword(cid, "updated\000suffix") == true)
		assert(doPlayerSetCastDescription(cid, 12.5) == true)
		details = getPlayerCast(cid)
		assert(details.password == "updated" and details.description == "12.5")
		assert(doPlayerSetCastState(cid, true) == true and getPlayerCast(cid).status == true)
		assert(doPlayerSetCastState(cid, 0) == true and getPlayerCast(cid).status == false)
		assert(doPlayerSetCastState(cid, "-1.75") == true and getPlayerCast(cid).status == true)
		assert(doPlayerSetCastState(cid, 0.75) == true and getPlayerCast(cid).status == false)
		assert(doPlayerSetCastState(cid, {}) == true and getPlayerCast(cid).status == false)
		assert(doPlayerAddCastMute(cid, "listener\000suffix") == true)
		assert(doPlayerRemoveCastMute(cid, "listener") == true)
		assert(doPlayerAddCastBan(cid, 42) == true)
		assert(doPlayerRemoveCastBan(cid, "42") == true)
		for _, fn in ipairs({doPlayerAddCastMute, doPlayerRemoveCastMute, doPlayerAddCastBan, doPlayerRemoveCastBan}) do
			assert(fn(cid, "rejected") == false)
		end
		assert(next(getCastBans(cid)) == nil and next(getCastMutes(cid)) == nil and next(getCastViewers(cid)) == nil)
	`)
	if h.details.Password != "updated" || h.details.Description != "12.5" || !slices.Equal(h.states, []bool{true, false, true, false, false}) {
		t.Fatalf("text and state coercions: %+v, %v", h.details, h.states)
	}
	wantAccess := []castAccessCall{
		{"listener", false, true}, {"listener", false, false}, {"42", true, true}, {"42", true, false},
		{"rejected", false, true}, {"rejected", false, false}, {"rejected", true, true}, {"rejected", true, false},
	}
	if !slices.Equal(h.access, wantAccess) {
		t.Fatalf("access commands = %+v, want %+v", h.access, wantAccess)
	}
	h.bans = []world.CastAccessEntry{
		{Name: "previous", IP: 0xFF000001},
		{Name: "último\x00suffix", IP: 0xFF000001},
		{Name: "other", IP: 5},
	}
	h.mutes = []world.CastAccessEntry{{Name: "listener", IP: 7}}
	run(`local mutes = getCastMutes(cid); assert(mutes[1].name == "listener" and mutes[1].ip == 7 and #mutes == 1)`)
	h.mutes = append(h.mutes, world.CastAccessEntry{Name: "local", IP: 7})
	h.viewers = []world.CastViewerEntry{
		{ID: 0, IP: 9, Name: "first"},
		{ID: 0xFFFFFFFF, IP: 0x80000001, Name: "current\x00suffix"},
		{ID: 16777343, IP: 16777343, Name: "distant"},
	}
	run(`
		local bans, mutes, viewers = getCastBans(cid), getCastMutes(cid), getCastViewers(cid)
		assert(bans[1].name == "previous" and bans[1].ip == -16777215)
		assert(bans[2].name == "último" and bans[2].ip == bans[1].ip)
		assert(bans[3].name == "other" and bans[3].ip == 5)
		assert(mutes[1].name == "listener" and mutes[2].name == "local" and mutes[2].ip == mutes[1].ip)
		assert(bans[-16777215] == nil and mutes[7] == nil)
		assert(viewers[0].name == "first" and viewers[0].ip == 9)
		assert(viewers[-1].name == "current" and viewers[-1].ip == -2147483647 and viewers[4294967295] == nil)
		assert(rawget(viewers, 16777343).name == "distant" and viewers[16777343].ip == 16777343)
		for _, case in ipairs({{bans, 3}, {mutes, 2}}) do
			local list, want = case[1], case[2]
			local count = 0
			for key, row in ipairs(list) do
				assert(row == list[key])
				count = count + 1
			end
			assert(count == want and #list == want)
		end
		assert(#viewers == 0 and ipairs(viewers)(viewers, 0) == nil)
	`)
	if log.Len() != 0 {
		t.Fatalf("diagnostic for a valid CID: %s", log)
	}
	for _, receiver := range h.players {
		if receiver != player {
			t.Fatal("binding dispatched to a different player")
		}
	}
	before := len(h.players)
	run(`
		local missing, monster = 0x10000002, 0x40000001
		for _, fn in ipairs({getPlayerCast, getCastBans, getCastMutes, getCastViewers}) do
			assert(fn(monster) == false)
		end
		for _, fn in ipairs({doPlayerSetCastDescription, doPlayerSetCastPassword, doPlayerSetCastState,
				doPlayerAddCastMute, doPlayerRemoveCastMute, doPlayerAddCastBan, doPlayerRemoveCastBan}) do
			assert(fn(missing, "1") == false)
		end
	`)
	if len(h.players) != before || strings.Count(log.String(), "Player not found") != 11 {
		t.Fatalf("invalid CID should produce 11 errors without dispatching: %s", log)
	}
	log.Reset()
	if !in.LoadFile(d.DataDir + "talkactions/scripts/cast.lua") {
		t.Fatalf("original talk action: %s", log)
	}
	run(`
		assert(onSay(cid, "!cast", "on", 0) == true and getPlayerCast(cid).status == true)
		assert(onSay(cid, "!cast", "off", 0) == true and getPlayerCast(cid).status == false)
	`)
	if !slices.Equal(h.states[len(h.states)-2:], []bool{true, false}) || log.Len() != 0 {
		t.Fatalf("talk action dispatched states %v: %s", h.states, log)
	}
}

func TestCastRequiresHost(t *testing.T) {
	w := newTestWorld(t)
	w.mustCast(t, `
		local ok, err = pcall(getPlayerCast, cid)
		assert(ok == false and err:find("getPlayerCast: lua function not implemented", 1, true))
	`)
}
