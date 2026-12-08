// SPDX-License-Identifier: GPL-3.0-or-later

package script

import (
	"github.com/bitebait/otz/internal/world"
)

type combatModel struct {
	combat    world.Combat
	resources *eventResources
}

func registerCombatAPI(d *Deps) {
	a := &luaAPI{d: d}
	b := d.Binder
	_ = b.Set("", "createCombatObject", a.createCombatObject)
	_ = b.Set("", "setConditionFormula", a.setConditionFormula)
	_ = b.Set("", "createCombatArea", a.createCombatArea)
	_ = b.Set("", "setCombatArea", a.setCombatArea)
	_ = b.Set("", "setCombatFormula", a.setCombatFormula)
	_ = b.Set("", "setCombatParam", a.setCombatParam)
	_ = b.Set("", "setCombatCallback", a.setCombatCallback)
	_ = b.Set("", "createConditionObject", a.createConditionObject)
	_ = b.Set("", "addDamageCondition", a.addDamageCondition)
	_ = b.Set("", "setCombatCondition", a.setCombatCondition)
	_ = b.Set("", "setConditionParam", a.setConditionParam)
	_ = b.Set("", "addOutfitCondition", a.addOutfitCondition)
	_ = b.Set("", "doCombat", a.doCombat)
	if d.Combat != nil {
		_ = b.Set("", "doCombatAreaHealth", a.doCombatAreaHealth)
		_ = b.Set("", "doCombatAreaMana", a.doCombatAreaMana)
		_ = b.Set("", "doTargetCombatHealth", a.doTargetCombatHealth)
		_ = b.Set("", "doTargetCombatMana", a.doTargetCombatMana)
		_ = b.Set("", "doTargetCombatCondition", a.doTargetCombatCondition)
		_ = b.Set("", "doCombatAreaCondition", a.doCombatAreaCondition)
		_ = b.Set("", "doCombatAreaDispel", a.doCombatAreaDispel)
		_ = b.Set("", "doAddCondition", a.doAddCondition)
		_ = b.Set("", "doRemoveCondition", a.doRemoveCondition)
	}
	registerVariantAPI(b)
}

func (a *luaAPI) loading() bool {
	return a.d.Stack.Depth() != 0 && isScriptLoading(a.d.Stack.Env())
}

func (a *luaAPI) checkLoading(function string) bool {
	if a.loading() {
		return true
	}
	a.errorEx(function, "This function can only be used while loading the script.")
	return false
}

func (a *luaAPI) combat(function string, id uint32) *combatModel {
	c := a.d.runtime().combats[id]
	if c == nil {
		a.notFound(function, luaErrCombatNotFound)
	}
	return c
}
