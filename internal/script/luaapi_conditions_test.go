// SPDX-License-Identifier: GPL-3.0-or-later

package script

import (
	"testing"

	"github.com/bitebait/otz/internal/enums"
	"github.com/bitebait/otz/internal/world"
)

func TestDirectConditionBindings(t *testing.T) {
	w := newTestWorld(t)
	w.p.party = []*world.Player{{}, {}}
	w.assemble(t, `
		condition = createConditionObject(CONDITION_PARALYZE)
		assert(setConditionParam(condition, CONDITION_PARAM_TICKS, 1500))
		area = createCombatArea({{3, 1}})
	`)
	if got := w.castBody(t, `
		local pos = {x=100,y=100,z=7}
		assert(doTargetCombatCondition(0, cid, condition, 7))
		assert(doCombatAreaCondition(cid, pos, area, condition, 8))
		assert(doCombatAreaDispel(cid, pos, 0, 0x80000020, 9))
		assert(not doTargetCombatCondition(123, cid, condition, 7))
		assert(not doCombatAreaCondition(cid, pos, 0, 123456, 8))
		assert(not doCombatAreaDispel(cid, pos, 123456, CONDITION_PARALYZE, 9))
		local members = getPartyMembers(cid)
		assert(#members == 2 and type(members[1]) == "number" and members[0] == nil)
		assert(getPartyMembers(123456) == false)
	`); got != enums.RET_NOERROR || len(w.host.directCombat) != 3 {
		t.Fatalf("calls=%+v log=%s", w.host.directCombat, w.log.String())
	}
	target, area, dispel := w.host.directCombat[0], w.host.directCombat[1], w.host.directCombat[2]
	if target.caster != 0 || target.target != w.p.ID() || target.params.Impact != 7 || len(target.params.Conditions) != 1 ||
		target.params.Conditions[0].Type != conditionParalyze || target.params.Conditions[0].Ticks != 1500 {
		t.Fatalf("target condition = %+v", target)
	}
	if area.caster != w.p.ID() || area.pos != testPos || area.area == nil || area.params.Impact != 8 || len(area.params.Conditions) != 1 {
		t.Fatalf("area condition = %+v", area)
	}
	if dispel.caster != w.p.ID() || dispel.pos != testPos || dispel.area != nil || dispel.params.Impact != 9 || dispel.params.Dispel != 0x80000020 {
		t.Fatalf("area dispel = %+v", dispel)
	}
	w.p.party = nil
	w.mustCast(t, `assert(getPartyMembers(cid) == false)`)
}
