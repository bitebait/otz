// SPDX-License-Identifier: GPL-3.0-or-later

package script

import (
	"slices"
	"strings"
	"testing"
)

type partyLeaveCall struct {
	pid    uint32
	forced bool
}

type partyCastHost struct {
	*fakeHost
	leaders map[uint32]Player
	joins   [][2]uint32
	leaves  []partyLeaveCall
	casts   []Player
}

func TestPartyLua(t *testing.T) {
	f := newFixture(t)
	const leader, member, outsider = 0x10000001, 0x10000002, 0x10000003
	p := newFakePlayer(leader, "Party Leader", testPos)
	host := &partyCastHost{
		fakeHost: &fakeHost{units: map[uint32]*fakeUnit{
			leader:   p,
			member:   newFakePlayer(member, "Party Member", testPos),
			outsider: newFakePlayer(outsider, "Outsider", testPos),
		}},
		leaders: map[uint32]Player{leader: p, member: p},
	}
	setTestPorts(f.d, host)
	NewScriptRuntime(f.d)
	in := f.d.newInterface("Party API")
	in.InitState()
	defer in.CloseState()
	f.takeLog()

	if !in.LoadBuffer(`
		local leader, member, outsider = 0x10000001, 0x10000002, 0x10000003
		assert(getPlayerParty(leader) == leader)
		assert(getPlayerParty('4563402754.5') == leader)
		assert(select('#', getPlayerParty(outsider)) == 1 and getPlayerParty(outsider) == nil)
		assert(getPlayerParty(0) == false)
		assert(doPlayerJoinParty(outsider, leader) == true)
		assert(getPlayerParty(outsider) == nil)
		assert(doPlayerJoinParty(0, leader) == false)
		assert(doPlayerJoinParty(outsider, 0) == false)
		assert(doPlayerLeaveParty(member) == true)
		assert(doPlayerLeaveParty(member, nil) == true)
		assert(doPlayerLeaveParty(member, 'false') == true)
		assert(doPlayerLeaveParty(member, -0.75) == true)
		assert(doPlayerLeaveParty(member, true) == true)
		assert(doPlayerLeaveParty(member, '-3.75') == true)
		assert(doPlayerLeaveParty(member, 4294967296) == true)
		assert(doPlayerLeaveParty(outsider) == true)
		assert(doPlayerLeaveParty(0, true) == false)
	`) {
		t.Fatal(f.takeLog())
	}
	if want := [][2]uint32{{outsider, leader}}; !slices.Equal(host.joins, want) {
		t.Fatalf("join calls = %v, want %v", host.joins, want)
	}
	wantLeaves := []partyLeaveCall{
		{member, false}, {member, false}, {member, false}, {member, false},
		{member, true}, {member, true}, {member, true}, {outsider, false},
	}
	if !slices.Equal(host.leaves, wantLeaves) {
		t.Fatalf("leave calls = %v, want %v", host.leaves, wantLeaves)
	}
	log := f.takeLog()
	for fn, want := range map[string]int{
		"luaGetPlayerParty": 1, "luaDoPlayerJoinParty": 2, "luaDoPlayerLeaveParty": 1,
	} {
		if got := strings.Count(log, "("+fn+") Player not found"); got != want {
			t.Fatalf("log count for %s = %d, want %d:\n%s", fn, got, want, log)
		}
	}
}

func TestCastsOnlineLua(t *testing.T) {
	f := newFixture(t)
	alpha := newFakePlayer(0x10000003, "Alpha", testPos)
	zulu := newFakePlayer(0x10000001, "Zulu", testPos)
	host := &partyCastHost{fakeHost: &fakeHost{units: map[uint32]*fakeUnit{
		0x10000002: newFakePlayer(0x10000002, "Not casting", testPos),
	}}}
	setTestPorts(f.d, host)
	NewScriptRuntime(f.d)
	in := f.d.newInterface("Cast API")
	in.InitState()
	defer in.CloseState()
	f.takeLog()

	run := func(code string) {
		t.Helper()
		if !in.LoadBuffer(code) {
			t.Fatal(f.takeLog())
		}
	}
	run(`assert(select('#', getCastsOnline()) == 1 and next(getCastsOnline()) == nil)`)
	host.casts = []Player{zulu, alpha}
	run(`
		local casts = getCastsOnline()
		assert(#casts == 2 and casts[0] == nil and casts[3] == nil)
		assert(casts[1] == 0x10000001 and casts[2] == 0x10000003)
		assert(getCreatureName(casts[1]) == "Zulu" and getCreatureName(casts[2]) == "Alpha")
		casts[1] = nil
		assert(getCastsOnline()[1] == 0x10000001)
	`)
	host.casts = nil
	run(`assert(next(getCastsOnline()) == nil)`)
	if log := f.takeLog(); log != "" {
		t.Fatalf("unexpected diagnostics:\n%s", log)
	}
}

func TestPartyAndCastListsSkipLoggingOutPlayer(t *testing.T) {
	f := newFixture(t)
	const watcher, leaving = 0x10000001, 0x10000002
	member, gone := newFakePlayer(watcher, "Member", testPos), newFakePlayer(leaving, "Leaving", testPos)
	host := &partyCastHost{
		fakeHost: &fakeHost{units: map[uint32]*fakeUnit{watcher: member, leaving: gone}},
		leaders:  map[uint32]Player{watcher: gone},
		casts:    []Player{member, gone},
	}
	setTestPorts(f.d, host)
	NewScriptRuntime(f.d)
	in := f.d.newInterface("Party API")
	in.InitState()
	defer in.CloseState()
	f.takeLog()

	for _, tc := range []struct {
		name       string
		loggingOut bool
		code       string
	}{
		{"online", false, `assert(getPlayerParty(0x10000001) == 0x10000002 and #getCastsOnline() == 2)`},
		{"logging out", true, `assert(getPlayerParty(0x10000001) == nil and #getCastsOnline() == 1 and getCastsOnline()[1] == 0x10000001)`},
	} {
		gone.loggingOut = tc.loggingOut
		if !in.LoadBuffer(tc.code) {
			t.Fatalf("%s: %s", tc.name, f.takeLog())
		}
	}
}
