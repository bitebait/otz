// SPDX-License-Identifier: GPL-3.0-or-later

package script

import (
	"fmt"
	"testing"

	"github.com/bitebait/otz/internal/enums"
)

func TestSpellbookConversionsAndFlags(t *testing.T) {
	w := newTestWorld(t)
	run := func(code string) {
		t.Helper()
		w.assemble(t, fmt.Sprintf("local cid = %d\n", w.p.ID())+code)
	}
	w.loadSpells(t, `<spells>
		<instant name="Fixture Percent Mana" words="!fixture percent mana" level="12" maglv="3"
			mana="40" manapercent="25" selftarget="1" script="cdata"><![CDATA[return true]]></instant>
		<instant name="Fixture Blocked" words="!fixture blocked" needlearn="1"
			selftarget="1" script="cdata"><![CDATA[return true]]></instant>
	</spells>`)
	w.p.maxMana = 103
	run(`
		local spell = getPlayerInstantSpellInfo(cid, 4294967296.9)
		assert(spell.name == "Fixture Percent Mana" and spell.words == "!fixture percent mana")
		assert(spell.level == 12 and spell.mlevel == 3 and spell.mana == 25 and spell.manapercent == 25)
		assert(getInstantSpellInfo(spell.name).mana == 40)
		assert(getPlayerInstantSpellInfo(cid, -1) == false)
		assert(getPlayerInstantSpellInfo(cid, getPlayerInstantSpellCount(cid)) == false)
		assert(getPlayerInstantSpellCount(0) == false and getPlayerInstantSpellInfo(0, 0) == false)
		assert(doPlayerLearnInstantSpell(0, spell.name) == false)
		assert(getPlayerLearnedInstantSpell(0, spell.name) == false)
	`)
	w.wantLog(t, "(luaGetPlayerInstantSpellInfo) Spell not found",
		"(luaGetPlayerInstantSpellCount) Player not found", "(luaGetPlayerInstantSpellInfo) Player not found",
		"(luaDoPlayerLearnInstantSpell) Player not found", "(luaGetPlayerLearnedInstantSpell) Player not found")

	w.p.maxMana = 100000003
	w.p.flags[enums.PlayerFlag_IgnoreSpellCheck] = true
	run(`
		assert(getPlayerInstantSpellInfo(cid, 0).name == "Fixture Blocked")
		assert(getPlayerInstantSpellInfo(cid, 1).mana == -17949673)
	`)
	w.p.flags[enums.PlayerFlag_CannotUseSpells] = true
	run(`
		assert(getPlayerInstantSpellCount(cid) == 0)
		assert(getPlayerInstantSpellInfo(cid, 0) == false)
	`)
}

func TestSpellInfoCoercion(t *testing.T) {
	w := newTestWorld(t)
	w.loadSpells(t, `<spells>
		<instant name="Percent Mana" words="test mana percent" manapercent="-1" selftarget="1" script="cdata"><![CDATA[return true]]></instant>
		<instant name="Fixed Mana" words="test mana static" mana="9" selftarget="1" script="cdata"><![CDATA[return true]]></instant>
	</spells>`)
	w.p.maxMana = 101
	w.assemble(t, fmt.Sprintf("local cid = %d\n", w.p.ID())+`
		local percent = getPlayerInstantSpellInfo(cid, false)
		assert(percent.name == "Percent Mana" and percent.manapercent == -1 and percent.mana == -2)
		assert(getPlayerInstantSpellInfo(cid, -0.875).name == "Percent Mana")
		local fixed = getPlayerInstantSpellInfo(cid, true)
		assert(fixed.name == "Fixed Mana" and fixed.mana == 9)
		assert(getPlayerInstantSpellInfo(cid, "4294967297.875").name == "Fixed Mana")
		assert(getPlayerInstantSpellInfo(cid, -1.875) == false)
	`)
}
