// SPDX-License-Identifier: GPL-3.0-or-later

package script

import (
	"slices"
	"strings"
	"testing"

	"github.com/bitebait/otz/internal/enums"
	"github.com/bitebait/otz/internal/tools"
)

func TestProgressBindings(t *testing.T) {
	w := newTestWorld(t)
	w.p.ChangeSoul(23)
	w.mustCast(t, `
		assert(doCreatureAddHealth(cid, 0))
		assert(doCreatureAddHealth(cid, 7))
		assert(doCreatureAddHealth(cid, -42, 65536 + 7, 65536 + 180, true))
		assert(doCreatureAddMana(cid, -31))
		assert(doCreatureAddMana(cid, 42, false))
		assert(doPlayerAddSpentMana(cid, -1))
		assert(doPlayerAddSpentMana(cid, 8, false))
		assert(doPlayerAddSkillTry(cid, SKILL_SWORD, 2147483649))
		assert(doPlayerAddSkillTry(cid, SKILL_SWORD, 12, 0))
		assert(doPlayerAddExperience(cid, 4294967301))
		assert(doPlayerAddExperience(cid, -4294967301))
		assert(not doPlayerAddExperience(cid, 0))
		assert(getPlayerExperience(cid) == -9223372036854771712)
		assert(getPlayerSoul(cid) == 23 and getPlayerSpentMana(cid) == 4294967419)
		assert(getPlayerSkillTries(cid, SKILL_SWORD) == 2147483653)
		assert(getPlayerSkillTries(cid, -1) == false)
		assert(getPlayerRequiredMana(cid, -1) == 8589934591)
		assert(getPlayerRequiredSkillTries(cid, 4294967295, 4294967294) == 123)
		assert(doPlayerSetRate(cid, 8, "1.3") and not doPlayerSetRate(cid, 9, 1.7))
		assert(doPlayerSetStamina(cid, -1) and getPlayerStamina(cid) == 4294967295)
	`)
	health := []healthChange{{w.p, 7, enums.MAGIC_EFFECT_UNKNOWN, enums.COLOR_UNKNOWN, false}, {w.p, -42, 65543, 65716, true}}
	mana := []manaChange{{w.p, -31, true}, {w.p, 42, false}}
	if !slices.Equal(w.host.healthChanges, health) || !slices.Equal(w.host.manaChanges, mana) {
		t.Fatalf("health=%+v mana=%+v", w.host.healthChanges, w.host.manaChanges)
	}
	wantMana := []manaAdvance{{^uint32(0), true}, {8, false}}
	wantSkill := []skillAdvance{{uint32(enums.SKILL_SWORD), 1<<31 + 1, true}, {uint32(enums.SKILL_SWORD), 12, false}}
	if !slices.Equal(w.p.manaAdvances, wantMana) || !slices.Equal(w.p.skillAdvances, wantSkill) {
		t.Fatalf("mana advances=%+v skill advances=%+v", w.p.manaAdvances, w.p.skillAdvances)
	}
	if !slices.Equal(w.p.expChanges, []int64{4294967301, -4294967301, 0}) || w.p.rate != float32(1.3) {
		t.Fatalf("experience=%v rate=%v", w.p.expChanges, w.p.rate)
	}
}

func TestPlayerAddSoul(t *testing.T) {
	w := newTestWorld(t)
	result := w.castBody(t, `
		assert(doPlayerAddSoul(cid, 50) and getPlayerSoul(cid) == 50)
		assert(doPlayerAddSoul(cid, -65.9) and getPlayerSoul(cid) == 0)
		assert(doPlayerAddSoul(cid, 20) and getPlayerSoul(cid) == 5)
		assert(doPlayerAddSoul(cid, 0xFFFFFFFF) and getPlayerSoul(cid) == 4)
		assert(doPlayerAddSoul(cid, 2147483643) and getPlayerSoul(cid) == 100)
		assert(doPlayerAddSoul(cid, -2147483648) and getPlayerSoul(cid) == 0)
		assert(doPlayerAddSoul(0, 1) == false)
	`)
	if result != enums.RET_NOERROR || !strings.Contains(w.log.String(), "(luaDoPlayerAddSoul) Player not found") {
		t.Fatalf("result = %d; log: %s", result, w.log.String())
	}
}

func TestPlayerModifierFlags(t *testing.T) {
	w := newTestWorld(t)
	p := w.p
	p.skills = map[uint32]uint32{uint32(enums.SKILL_SWORD): 7, uint32(enums.SKILL_AXE): 8}
	p.effectiveSkills = map[uint32]uint32{uint32(enums.SKILL_SWORD): 12, uint32(enums.SKILL_AXE): 0}
	p.maxHealth, p.baseMaxHealth = 1, 20
	p.maxMana, p.baseMaxMana = 0, 15
	p.ChangeSoul(9)
	p.soulBonus = 4
	w.host.add(&fakeUnit{id: 0x40000001, monster: true, maxHealth: 4, maxMana: 2})

	w.mustCast(t, `
		assert(getPlayerSkillLevel(cid, SKILL_SWORD) == 7)
		assert(getPlayerSkillLevel(cid, SKILL_SWORD, nil) == 7)
		assert(getPlayerSkillLevel(tostring(cid), tostring(SKILL_SWORD), false) == 12)
		assert(getPlayerSkillLevel(cid, SKILL_SWORD, true) == 7)
		assert(getPlayerSkillLevel(cid, SKILL_AXE, 0) == 8)
		assert(getPlayerSkillLevel(cid, SKILL_AXE, false) == 0)
		assert(getPlayerSkillLevel(cid, -1, false) == false)
		assert(getPlayerSkillLevel(cid, 7, false) == false)

		assert(getCreatureMaxHealth(cid) == 1)
		assert(getCreatureMaxHealth(cid, nil) == 1)
		assert(getCreatureMaxHealth(cid, false) == 1)
		assert(getCreatureMaxHealth(tostring(cid), true) == 20)
		assert(getCreatureMaxMana(cid) == 0)
		assert(getCreatureMaxMana(cid, nil) == 0)
		assert(getCreatureMaxMana(cid, false) == 0)
		assert(getCreatureMaxMana(cid, 0) == 15)
		assert(getCreatureMaxHealth(0x40000001, true) == 4)
		assert(getCreatureMaxMana(0x40000001, true) == 2)
		assert(getPlayerSoul(cid) == 13)
		assert(getPlayerSoul(cid, nil) == 13)
		assert(getPlayerSoul(cid, false) == 13)
		assert(getPlayerSoul(cid, true) == 9)
	`)

	result := w.castBody(t, `
		assert(getPlayerSkillLevel(0x40000001, SKILL_SWORD, false) == false)
		assert(getPlayerSoul(0x40000001, true) == false)
		assert(getCreatureMaxHealth(0, true) == false)
		assert(getCreatureMaxMana(0, false) == false)
	`)
	if result != enums.RET_NOERROR {
		t.Fatal(w.log.String())
	}
	for _, want := range []string{
		"(luaGetPlayerSkillLevel) Player not found",
		"(internalGetPlayerInfo) Player not found when requesting player info #9",
		"(luaGetCreatureMaxHealth) Creature not found",
		"(luaGetCreatureMaxMana) Creature not found",
	} {
		if !strings.Contains(w.log.String(), want) {
			t.Errorf("missing %q in %s", want, w.log.String())
		}
	}
}

func TestGetInstantSpellTieOrder(t *testing.T) {
	w := newTestWorld(t)
	w.loadXML(t, `<spells>
	<instant name="Lower" words="exura" lvl="1" mana="1" event="buffer"><![CDATA[ return true ]]></instant>
	<instant name="Upper" words="EXURA" lvl="1" mana="1" event="buffer"><![CDATA[ return true ]]></instant>
	<instant name="Long" words="exura gran" lvl="1" mana="1" event="buffer"><![CDATA[ return true ]]></instant>
</spells>`, w.m.Spells.clear, func(n *tools.XMLNode) { w.m.Spells.ParseEventNode(n, "", false) })
	for i := 0; i < 50; i++ {
		if got := w.m.Spells.getInstantSpell("exura").words; got != "EXURA" {
			t.Fatalf("tie: %q, want EXURA", got)
		}
		if got := w.m.Spells.getInstantSpell("Exura Gran").words; got != "exura gran" {
			t.Fatalf("the longest match should win: %q", got)
		}
	}
	w.loadXML(t, `<spells><instant name="Z" words="AAA" lvl="1" mana="1" event="buffer"><![CDATA[ return true ]]></instant></spells>`,
		func() {}, func(n *tools.XMLNode) { w.m.Spells.ParseEventNode(n, "", false) })
	if got := w.m.Spells.getInstantSpell("aaa"); got == nil || got.words != "AAA" {
		t.Errorf("lookup did not find the new registration: %v", got)
	}
	if allocs := testing.AllocsPerRun(50, func() {
		w.m.Spells.getInstantSpell("EXURA GrAn")
	}); allocs != 0 {
		t.Errorf("allocations in getInstantSpell = %v", allocs)
	}
}
