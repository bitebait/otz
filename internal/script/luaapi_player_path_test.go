// SPDX-License-Identifier: GPL-3.0-or-later

package script

import (
	"bytes"
	"slices"
	"strings"
	"testing"

	"github.com/bitebait/otz/internal/items"
	"github.com/bitebait/otz/internal/position"
	"github.com/bitebait/otz/internal/world"
)

type playerPathHost struct {
	*fakeHost
	locks       []bool
	tradeState  uint8
	partner     uint32
	stagesOn    bool
	stages      []world.ExperienceStageEntry
	paths       []luaPathCall
	sight       []luaSightCall
	followCalls [][2]uint32
	followOK    bool
}

func newPlayerPathHost(t *testing.T, withPorts bool) (*playerPathHost, func(string), *bytes.Buffer) {
	t.Helper()
	d, log := realDeps(t)
	base := newFakeHost(d.Items.(*items.Catalog))
	base.add(newFakePlayer(0x10000001, "Player", testPos))
	base.add(&fakeUnit{id: 0x40000001, name: "Monster", monster: true, pos: testPos})
	host := &playerPathHost{fakeHost: base}
	setTestPorts(d, base)
	if withPorts {
		setTestPorts(d, host)
	}
	NewScriptRuntime(d)
	in := d.newInterface("Player state and path API")
	if !in.InitState() {
		t.Fatalf("initializing VM: %s", log.String())
	}
	t.Cleanup(func() { in.CloseState() })
	run := func(code string) {
		t.Helper()
		log.Reset()
		if !in.LoadBuffer("local cid, monster = 0x10000001, 0x40000001\n" + code) {
			t.Fatalf("buffer Lua: %s", log.String())
		}
	}
	return host, run, log
}

func TestPlayerStateLua(t *testing.T) {
	h, run, log := newPlayerPathHost(t, true)
	h.tradeState, h.partner = 3, ^uint32(0)
	run(`
		assert(doPlayerSetPzLocked(cid, -1.9) == true and isPlayerPzLocked(cid) == true)
		assert(doPlayerSetPzLocked(cid, 4294967296) == true and isPlayerPzLocked(cid) == true)
		assert(doPlayerSetPzLocked(cid, "0.9") == true and isPlayerPzLocked(cid) == false)
		assert(doPlayerSetPzLocked(cid, false) == true and isPlayerPzLocked(cid) == false)
		assert(doPlayerSetPzLocked(monster, true) == false)
		assert(getPlayerTradeState(cid) == 3 and getPlayerTradeState(0) == false)
		assert(getPlayerPartner(cid + 4294967296) == 4294967295 and getPlayerPartner(monster) == false)
		local m = getPlayerModes(cid)
		assert(m.chase == 1 and m.fight == 2 and m.secure == 1)
		m.chase = 0
		assert(getPlayerModes(cid).chase == 1 and getPlayerModes(0) == false)
	`)
	if !slices.Equal(h.locks, []bool{true, false}) {
		t.Fatalf("protection-zone changes = %v", h.locks)
	}
	for _, want := range []string{
		"(luaDoPlayerSetPzLocked) Player not found", "(luaGetPlayerModes) Player not found",
		"(internalGetPlayerInfo) Player not found when requesting player info #38",
		"(internalGetPlayerInfo) Player not found when requesting player info #25",
	} {
		if !strings.Contains(log.String(), want) {
			t.Errorf("missing diagnostic: %q", want)
		}
	}
	h.tradeState, h.partner = 0, 0
	run(`assert(getPlayerTradeState(cid) == 0 and getPlayerPartner(cid) == 0)`)
}

func TestExperienceStagesLua(t *testing.T) {
	h, run, _ := newPlayerPathHost(t, true)
	run(`assert(getExperienceStageList() == false and select("#", getExperienceStageList()) == 1)`)
	h.stagesOn = true
	run(`assert(type(getExperienceStageList()) == "table" and next(getExperienceStageList()) == nil)`)
	h.stages = []world.ExperienceStageEntry{
		{Level: -1, Multiplier: 1.1},
		{Level: 0, Multiplier: 0},
		{Level: 3, Multiplier: 1.25},
		{Level: 100, Multiplier: 2.5},
	}
	run(`
		local s = getExperienceStageList()
		assert(#s == 4 and s[0] == nil and s[5] == nil)
		assert(s[1].level == -1 and s[1].multiplier == 1.100000023841858)
		assert(s[2].level == 0 and s[2].multiplier == 0)
		assert(s[3].level == 3 and s[3].multiplier == 1.25)
		assert(s[4].level == 100 and s[4].multiplier == 2.5)
		s[1].level = 15
		assert(getExperienceStageList()[1].level == -1)
	`)
}

func TestPathSightFollowLua(t *testing.T) {
	h, run, log := newPlayerPathHost(t, true)
	run(`
		local from = {x = 65537, y = "2", z = 65543, stackpos = 99}
		local to = {x = -1, y = 3.9, z = 8}
		local route = getCreaturePathTo(monster, to, 4294967295.5)
		assert(#route == 3 and route[0] == nil and route[1] == 7 and route[2] == 0 and route[3] == 3)
		route = getCreaturePathTo(cid, from, 0)
		assert(type(route) == "table" and next(route) == nil)
		assert(getCreaturePathTo(cid, from, -2147483648) == false)
		assert(getCreaturePathTo(0, from, 0) == nil and select("#", getCreaturePathTo(0, from, 0)) == 1)
		assert(isSightClear(from, to, 4294967296) == false)
		assert(isSightClear(to, from, "0.5") == true)
	`)
	if log.Len() != 0 {
		t.Fatalf("unexpected diagnostic: %s", log.String())
	}
	from, to := position.New(1, 2, 7), position.New(65535, 3, 8)
	if want := []luaPathCall{{0x40000001, to, -1}, {0x10000001, from, 0}, {0x10000001, from, -2147483648}}; !slices.Equal(h.paths, want) {
		t.Fatalf("queried paths = %v, want %v", h.paths, want)
	}
	if want := []luaSightCall{{from, to, true}, {to, from, false}}; !slices.Equal(h.sight, want) {
		t.Fatalf("visibility queries = %v, want %v", h.sight, want)
	}

	run(`assert(doPlayerFollowCreature(0, 0) == false)`)
	if s := log.String(); !strings.Contains(s, "(luaDoPlayerFollowCreature) Creature not found") || strings.Contains(s, "Player not found") {
		t.Fatalf("diagnostic for two invalid UIDs: %s", s)
	}
	run(`assert(doPlayerFollowCreature(monster, cid) == false)`)
	if !strings.Contains(log.String(), "(luaDoPlayerFollowCreature) Player not found") {
		t.Fatalf("diagnostic for an invalid follower: %s", log.String())
	}
	run(`assert(doPlayerFollowCreature(cid, monster) == false)`)
	h.followOK = true
	run(`assert(doPlayerFollowCreature(cid + 4294967296, monster) == true)`)
	if want := [][2]uint32{{0x10000001, 0x40000001}, {0x10000001, 0x40000001}}; !slices.Equal(h.followCalls, want) {
		t.Fatalf("follow actions = %v, want %v", h.followCalls, want)
	}
}

func TestPlayerStateAndPathWithoutPorts(t *testing.T) {
	_, run, _ := newPlayerPathHost(t, false)
	run(`
		for _, name in ipairs({
			"doPlayerSetPzLocked", "getPlayerTradeState", "getPlayerModes", "getPlayerPartner",
			"getExperienceStageList", "getCreaturePathTo", "isSightClear", "doPlayerFollowCreature",
		}) do
			local ok, err = pcall(_G[name])
			assert(not ok and string.find(err, name, 1, true) and string.find(err, "not implemented", 1, true))
		end
	`)
}
