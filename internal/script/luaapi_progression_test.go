// SPDX-License-Identifier: GPL-3.0-or-later

package script

import (
	"fmt"
	"math"
	"slices"
	"testing"

	"github.com/bitebait/otz/internal/enums"
)

type outfitRemoval struct {
	byLookType bool
	id, addons uint32
}

type skillLevel struct {
	skill enums.Skills
	value uint32
}

type progressionFake struct {
	learnedInstant   []string
	unlearnedInstant []string
	outfitRemovals   []outfitRemoval
	capacities       []float64
	magicLevels      []uint64
	skillLevels      []skillLevel
}

func TestPlayerSkillMagicAndSpellProgress(t *testing.T) {
	w := newTestWorld(t)
	w.loadSpells(t, `<spells>
		<instant name="Fixture Wizardry" words="!fixture wizardry" needlearn="1"
			selftarget="1" script="cdata"><![CDATA[return true]]></instant>
	</spells>`)
	w.assemble(t, fmt.Sprintf("local cid = %d\n", w.p.ID())+`
		assert(getPlayerInstantSpellCount(cid) == 0)
		assert(getPlayerLearnedInstantSpell(cid, "Fixture Wizardry") == false)
		assert(playerLearnInstantSpell(cid, "fixture wizardry"))
		assert(getPlayerLearnedInstantSpell(cid, "FIXTURE WIZARDRY"))
		assert(getPlayerInstantSpellCount(cid) == 1 and getPlayerInstantSpellInfo(cid, 0).name == "Fixture Wizardry")
		assert(doPlayerUnlearnInstantSpell(cid, "fixture wizardry"))
		assert(getPlayerInstantSpellCount(cid) == 0)
		assert(getPlayerLearnedInstantSpell(cid, "Fixture Wizardry") == false)
		assert(doPlayerUnlearnInstantSpell(cid, "Fixture Wizardry"))
		assert(doPlayerUnlearnInstantSpell(cid, "missing") == false)
		assert(doPlayerUnlearnInstantSpell(0, "Fixture Wizardry") == false)
		assert(doPlayerRemoveOutfit(cid, 4294967424.5))
		assert(doPlayerRemoveOutfit(cid, 0, 8) == false)
		assert(doPlayerRemoveOutfitId(cid, 1, -1))
		assert(doPlayerRemoveOutfitId(cid, 1, nil))
		assert(doPlayerRemoveOutfitId(cid, 2) == false)
		assert(doPlayerRemoveOutfit(0, 128) == false and doPlayerRemoveOutfitId(0, 1) == false)
		assert(doPlayerSetMaxCapacity(cid, "12.75"))
		assert(doPlayerSetMaxCapacity(cid, true))
		assert(doPlayerSetMagicLevel(cid, -1.75))
		assert(doPlayerSetSkillLevel(cid, 4294967296.9, -1.75))
		assert(doPlayerSetSkillLevel(cid, "6", "42.75"))
		for _, skill in ipairs({-1, 7, 8, 4294967295, 4294967303}) do
			assert(doPlayerSetSkillLevel(cid, skill, 10) == false)
		end
		assert(doPlayerSetMaxCapacity(0, 1) == false and doPlayerSetMagicLevel(0, 1) == false)
		assert(doPlayerSetSkillLevel(0, 0, 1) == false)
	`)
	canonical := "Fixture Wizardry"
	if got := w.p.unlearnedInstant; !slices.Equal(got, []string{canonical, canonical}) {
		t.Errorf("unlearn received %v", got)
	}
	outfitRemovals := []outfitRemoval{{true, 128, 0xFF}, {true, 0, 8}, {false, 1, math.MaxUint32}, {false, 1, 0}, {false, 2, 0xFF}}
	if got := w.p.outfitRemovals; !slices.Equal(got, outfitRemovals) {
		t.Errorf("outfit removal received %v", got)
	}
	if got := w.p.capacities; !slices.Equal(got, []float64{12.75, 0}) {
		t.Errorf("capacity received %v", got)
	}
	if got := w.p.magicLevels; !slices.Equal(got, []uint64{math.MaxUint64}) {
		t.Errorf("magic level received %v", got)
	}
	if got := w.p.skillLevels; !slices.Equal(got, []skillLevel{{0, math.MaxUint32}, {6, 42}}) {
		t.Errorf("skill received %v", got)
	}
	w.wantLog(t, "(luaDoPlayerUnlearnInstantSpell) Player not found", "(luaDoPlayerSetSkillLevel) Player not found")
}
