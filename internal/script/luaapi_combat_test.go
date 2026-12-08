// SPDX-License-Identifier: GPL-3.0-or-later

package script

import (
	"fmt"
	"math"
	"slices"
	"testing"

	"github.com/bitebait/otz/internal/enums"
	"github.com/bitebait/otz/internal/world"
)

type combatFake struct {
	hiddenHealth bool
	speakType    enums.SpeakClasses
	baseSpeed    uint32
	dropLoot     []bool
}

type combatHostFake struct {
	hideHealth []bool
	targets    [][2]uint32
	change     []uint32
	dispels    []combatDispel
	speedDelta []int32
}

type combatDispel struct {
	caster, target uint32
	params         world.CombatParams
}

func TestCreatureSpeedHealthLootAndTarget(t *testing.T) {
	w := newTestWorld(t)
	m := w.host.add(&fakeUnit{id: 0x40000001, name: "Monster", monster: true})
	w.p.health, w.p.mana, w.p.speed = 61, 32, 220
	w.p.baseSpeed = math.MaxUint32 - 1
	w.assemble(t, fmt.Sprintf("local cid, monster = %d, %d\n", w.p.ID(), m.ID())+`
		assert(getCreatureHideHealth(cid) == false)
		assert(doCreatureSetHideHealth(cid, -1) and getCreatureHideHealth(cid))
		assert(doCreatureSetHideHealth(cid, 1))
		assert(doCreatureSetHideHealth(cid, "0") and getCreatureHideHealth(cid) == false)
		assert(doCreatureSetSpeakType(cid, 4294967297.9) and getCreatureSpeakType(cid) == 1)
		assert(doCreatureSetSpeakType(cid, 20) and getCreatureSpeakType(cid) == 20)
		assert(doCreatureSetSpeakType(cid, 0) == false and doCreatureSetSpeakType(cid, 21) == false)
		assert(getCreatureSpeakType(cid) == 20)
		assert(setCreatureMaxHealth(cid, -1.9) and setCreatureMaxMana(cid, 4294967298.8))
		assert(doCreatureSetDropLoot(monster, false) and doCreatureSetDropLoot(monster, "2"))
		assert(getCreatureBaseSpeed(cid) == -2)
		assert(doChangeSpeed(cid, 4294967289.8) and getCreatureSpeed(cid) == 213)
		assert(doMonsterSetTarget(monster, cid))
		assert(doMonsterSetTarget(monster, monster) == false)
		assert(doMonsterSetTarget(monster, 0) == false)
		assert(doMonsterSetTarget(cid, monster) == false)
		assert(doMonsterSetTarget(0, monster) == false)
		assert(doMonsterChangeTarget(monster))
		assert(doMonsterChangeTarget(cid) == false and doMonsterChangeTarget(0) == false)
		assert(doTargetCombatDispel(0, cid, -1.9, 263.9))
		assert(doTargetCombatDispel(monster, cid, 4294967298, -1))
		assert(doTargetCombatDispel(987, cid, 1, 2) == false)
		assert(doTargetCombatDispel(0, 0, 1, 2) == false)
		assert(getCreatureHideHealth(0) == false and doCreatureSetHideHealth(0, 1) == false)
		assert(getCreatureSpeakType(0) == false and doCreatureSetSpeakType(0, 1) == false)
		assert(setCreatureMaxHealth(0, 1) == false and setCreatureMaxMana(0, 1) == false)
		assert(doCreatureSetDropLoot(0, 1) == false and getCreatureBaseSpeed(0) == false)
		assert(doChangeSpeed(0, 1) == false)
		assert(doSendCreatureSquare(cid, 263, cid))
	`)
	if w.p.health != 61 || w.p.mana != 32 || w.p.maxHealth != -1 || w.p.maxMana != 2 {
		t.Errorf("health and mana = %d/%d and %d/%d", w.p.health, w.p.maxHealth, w.p.mana, w.p.maxMana)
	}
	if !slices.Equal(w.host.hideHealth, []bool{true, true, false}) || !slices.Equal(m.dropLoot, []bool{false, true}) {
		t.Errorf("hidden health = %v, loot = %v", w.host.hideHealth, m.dropLoot)
	}
	if !slices.Equal(w.host.targets, [][2]uint32{{m.ID(), w.p.ID()}, {m.ID(), m.ID()}}) || !slices.Equal(w.host.change, []uint32{m.ID()}) {
		t.Errorf("target selection = %v, target change = %v", w.host.targets, w.host.change)
	}
	if !slices.Equal(w.host.speedDelta, []int32{-7}) {
		t.Errorf("speed delta = %v", w.host.speedDelta)
	}
	want := []struct {
		caster, mask uint32
		impact       uint8
	}{{0, math.MaxUint32, 7}, {m.ID(), 2, math.MaxUint8}}
	if len(w.host.dispels) != len(want) {
		t.Fatalf("dispel dispatches = %d", len(w.host.dispels))
	}
	for i, call := range w.host.dispels {
		if call.caster != want[i].caster || call.target != w.p.ID() ||
			call.params.Dispel != want[i].mask || call.params.Impact != want[i].impact || !call.params.Aggressive {
			t.Errorf("dispel %d = %+v", i, call)
		}
	}
	w.wantLog(t, "(luaDoMonsterSetTarget) Monster not found", "(luaDoMonsterChangeTarget) Creature not found",
		"(luaDoCreatureSetSpeakType) Invalid speak type!", "(luaDoTargetCombatDispel) Creature not found")
}
