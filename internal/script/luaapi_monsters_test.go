// SPDX-License-Identifier: GPL-3.0-or-later

package script

import (
	"slices"
	"strings"
	"testing"

	"github.com/bitebait/otz/internal/position"
	"github.com/bitebait/otz/internal/world"
)

func TestMonsterRaidBindings(t *testing.T) {
	w := newTestWorld(t)
	in := w.m.TalkActions.Interface()
	run := func(code string) {
		t.Helper()
		if !in.LoadBuffer(code) {
			t.Fatalf("Lua:\n%s", w.log)
		}
	}
	rat := w.host.add(newFakePlayer(0x40000001, "Rat", testPos))
	rat.monster, rat.isPlayer = true, false
	w.host.monsterUID, w.host.monsterResult = rat.ID(), world.MonsterPlaced
	w.p.access = 4
	w.hooks.OnTalkAction(nil, 0, "/m Rat", false)
	run("assert(doCreateMonster('Rat', {x=65537,y=-1,z=65543}, 1, '2', 1) == 1073741825)")
	wantCreate := []monsterCreateCall{{"Rat", testPos, false, true}, {"Rat", position.New(1, 65535, 7), true, true}}
	if !slices.Equal(w.host.createMonsterCalls, wantCreate) {
		t.Fatalf("CreateMonster calls = %+v, want %+v", w.host.createMonsterCalls, wantCreate)
	}
	w.host.monsterResult = world.MonsterPlacementRefused
	run("assert(doCreateMonster('Rat', {x=1,y=2,z=7}) == true)")
	w.host.monsterResult = world.MonsterTypeMissing
	run("assert(doCreateMonster('quiet', {x=1,y=2,z=7}, 0, 0, false) == false)")
	run("assert(doCreateMonster('unknown', {x=1,y=2,z=7}, 0, 0, 1) == false)")
	if log := w.log.String(); strings.Contains(log, "name 'quiet'") ||
		!strings.Contains(log, "Cannot create monster: Rat") || !strings.Contains(log, "Monster with name 'unknown' not found") {
		t.Fatal(log)
	}

	w.log.Reset()
	run("assert(doExecuteRaid('busy') == false and doExecuteRaid('start') == true)")
	if w.log.Len() != 0 {
		t.Fatal(w.log.String())
	}
	run("assert(doExecuteRaid('missing') == false)")
	run("assert(getHighscoreString(65544.9) == 'skill 8' and getHighscoreString(-65536) == 'skill 0')")
	run("assert(getHighscoreString(9) == false and getHighscoreString(-1) == false)")
	run("local function onlyNil(...) return select('#', ...) == 1 and ... == nil end; assert(onlyNil(doRefreshMap()))")
	if !slices.Equal(w.host.raidNames, []string{"busy", "start", "missing"}) ||
		!strings.Contains(w.log.String(), "luaDoExecuteRaid") ||
		!strings.Contains(w.log.String(), "Raid with name missing does not exist.") ||
		!slices.Equal(w.host.rankingSkills, []uint16{8, 0}) || w.host.refreshCount != 1 {
		t.Fatalf("raid %v, skills %v, refresh %d, log %s", w.host.raidNames, w.host.rankingSkills, w.host.refreshCount, w.log)
	}

	offFloor := w.host.add(newFakePlayer(0x10000002, "Other", position.New(100, 100, 6)))
	w.p.summons = []Creature{rat}
	rat.targets = []Creature{nil, w.p}
	rat.friends = []Creature{offFloor, w.p}
	run("local m,p = 1073741825,268435457; assert(getCreatureMaster(m) == nil); " +
		"assert(doConvinceCreature(p,m) and doChallengeCreature(p,m)); " +
		"assert(getCreatureMaster(m) == p and getCreatureSummons(p)[1] == m); " +
		"local t,f = getMonsterTargetList(m),getMonsterFriendList(m); " +
		"assert(#t == 1 and t[1] == p and #f == 1 and f[1] == p); " +
		"assert(getMonsterFriendList(p) == false and doConvinceCreature(p,123) == false)")
	if w.host.convinceCalls != 1 || w.host.challengeCalls != 1 {
		t.Fatalf("convince %d, challenge %d", w.host.convinceCalls, w.host.challengeCalls)
	}
}

func TestLuaMonsterRelationsSkipLoggingOutPlayer(t *testing.T) {
	w := newTestWorld(t)
	rat := w.host.add(&fakeUnit{id: 0x40000001, name: "Rat", pos: testPos, monster: true})
	leaving := w.host.add(newFakePlayer(0x10000002, "Leaving", testPos))
	rat.master = leaving
	rat.targets = []Creature{w.p, leaving}
	rat.friends = []Creature{leaving}
	for _, tc := range []struct {
		name       string
		loggingOut bool
		want       string
	}{
		{"online", false, "268435458 2 1"},
		{"logging out", true, "nil 1 0"},
	} {
		leaving.loggingOut = tc.loggingOut
		w.run(t, `_got = tostring(getCreatureMaster(0x40000001)) .. " " ..
			#getMonsterTargetList(0x40000001) .. " " .. #getMonsterFriendList(0x40000001)`)
		if got := w.globalStr("_got"); got != tc.want {
			t.Errorf("%s: master, targets and friends = %q, want %q", tc.name, got, tc.want)
		}
	}
}
