// SPDX-License-Identifier: GPL-3.0-or-later

package script

import (
	"slices"
	"strconv"

	lua "github.com/yuin/gopher-lua"

	"github.com/bitebait/otz/internal/config"
	"github.com/bitebait/otz/internal/enums"
	"github.com/bitebait/otz/internal/luavm"
	"github.com/bitebait/otz/internal/world"
)

const (
	combatParamType = iota + 1
	combatParamEffect
	combatParamDistanceEffect
	combatParamBlockedByShield
	combatParamBlockedByArmor
	combatParamTargetCasterOrTopMost
	combatParamCreateItem
	combatParamAggressive
	combatParamDispel
	combatParamUseCharges
	combatParamTargetPlayersOrSummons
	combatParamDifferentAreaDamage
	combatParamHitEffect
	combatParamHitColor
)

const (
	callbackLevelMagic = iota + 1
	callbackSkill
	callbackTargetTile
	callbackTargetCreature
)

func (a *luaAPI) createCombatObject(L *lua.LState) int {
	if !a.checkLoading("luaCreateCombatObject") {
		return pushBool(L, false)
	}
	rt := a.d.runtime()
	env := a.d.Stack.Env()
	script := a.d.envOf(env)
	id := rt.nextObjectID()
	rt.combats[id] = &combatModel{combat: world.Combat{Params: world.NewCombatParams()}, resources: script.resources}
	script.trackObject(env.Interface, id)
	return pushNum(L, float64(id))
}

func areaRows(v lua.LValue) (rows [][]uint32, ok bool) {
	t, isTable := v.(*lua.LTable)
	if !isTable {
		return nil, false
	}
	ok = true
	t.ForEach(func(_, row lua.LValue) {
		r, isRow := row.(*lua.LTable)
		if !isRow {
			ok = false
			return
		}
		cells := []uint32{}
		r.ForEach(func(_, cell lua.LValue) {
			cells = append(cells, uint32(int64(luavm.ToFloat(cell))))
		})
		rows = append(rows, cells)
	})
	return rows, ok
}

func (a *luaAPI) createCombatArea(L *lua.LState) int {
	if !a.checkLoading("luaCreateCombatArea") {
		return pushBool(L, false)
	}
	p := newPopper(L)
	var ext [][]uint32
	if L.GetTop() > 1 {
		var ok bool
		if ext, ok = areaRows(p.value()); !ok {
			return pushBool(L, false)
		}
	}
	rows, ok := areaRows(p.value())
	if !ok || len(rows) == 0 {
		return pushBool(L, false)
	}
	rt := a.d.runtime()
	id := rt.nextObjectID()
	rt.areas[id] = world.NewCombatArea(rows, ext)
	env := a.d.Stack.Env()
	a.d.envOf(env).trackObject(env.Interface, id)
	return pushNum(L, float64(id))
}

func (a *luaAPI) setCombatArea(L *lua.LState) int {
	const fn = "luaSetCombatArea"
	p := newPopper(L)
	areaID := p.uid()
	if !a.checkLoading(fn) {
		return pushBool(L, false)
	}
	c := a.combat(fn, p.uid())
	if c == nil {
		return pushBool(L, false)
	}
	area := a.d.runtime().areas[areaID]
	if area == nil {
		a.notFound(fn, luaErrAreaNotFound)
		return pushBool(L, false)
	}
	c.combat.Area = area
	return pushBool(L, true)
}

func hitValue(value uint32) uint16 {
	if value > 0xFFFF {
		return 0xFFFE
	}
	return uint16(value)
}

func (a *luaAPI) setCombatParam(L *lua.LState) int {
	const fn = "luaSetCombatParam"
	p := newPopper(L)
	value, key := p.uid(), p.uid()
	if !a.checkLoading(fn) {
		return pushBool(L, false)
	}
	c := a.combat(fn, p.uid())
	if c == nil {
		return pushBool(L, false)
	}
	params := &c.combat.Params
	switch key {
	case combatParamType:
		params.Type = enums.CombatType(int32(value))
	case combatParamEffect:
		params.Impact = uint8(value)
	case combatParamDistanceEffect:
		params.Distance = uint8(value)
	case combatParamBlockedByShield:
		params.BlockedByShield = value != 0
	case combatParamBlockedByArmor:
		params.BlockedByArmor = value != 0
	case combatParamTargetCasterOrTopMost:
		params.TargetCasterOrTopMost = value != 0
	case combatParamCreateItem:
		params.CreateItem = value
	case combatParamAggressive:
		params.Aggressive = value != 0
	case combatParamDispel:
		params.Dispel = value
	case combatParamUseCharges:
		params.UseCharges = value != 0
	case combatParamTargetPlayersOrSummons:
		params.TargetPlayersOrSummons = value != 0
	case combatParamDifferentAreaDamage:
		params.DifferentAreaDamage = value != 0
	case combatParamHitEffect:
		params.HitEffect = hitValue(value)
	case combatParamHitColor:
		params.HitColor = hitValue(value)
	}
	return pushBool(L, true)
}

func (a *luaAPI) setCombatCallback(L *lua.LState) int {
	const fn = "luaSetCombatCallBack"
	p := newPopper(L)
	name, key := p.str(), p.uid()
	if !a.checkLoading(fn) {
		return pushBool(L, false)
	}
	c := a.combat(fn, p.uid())
	if c == nil {
		return pushBool(L, false)
	}
	if key < callbackLevelMagic || key > callbackTargetCreature {
		a.d.log("Combat::setCallback - Unknown callback type: " + strconv.FormatUint(uint64(key), 10) + "\n")
		a.errorEx(fn, strconv.FormatUint(uint64(key), 10)+" is not a valid callback key.")
		return pushBool(L, false)
	}
	in := a.d.Stack.Env().Interface
	var callback CallBack
	loaded := callback.LoadCallBack(in, name)
	base := luaCallback{d: a.d, iface: in, generation: in.StateGeneration(), id: callback.ScriptID(), resources: c.resources}
	params := &c.combat.Params
	switch key {
	case callbackLevelMagic:
		discardCombatCallback(params.Value)
		params.Value = &valueCallback{luaCallback: base, formula: world.FORMULA_LEVELMAGIC}
	case callbackSkill:
		discardCombatCallback(params.Value)
		params.Value = &valueCallback{luaCallback: base, formula: world.FORMULA_SKILL}
	case callbackTargetTile:
		discardCombatCallback(params.Tile)
		params.Tile = &tileCallback{base}
	case callbackTargetCreature:
		discardCombatCallback(params.Target)
		params.Target = &targetCallback{base}
	}
	if !loaded {
		a.errorEx(fn, "Cannot load callback")
		return pushBool(L, false)
	}
	return pushBool(L, true)
}

func (a *luaAPI) configDouble(key config.DoubleKey, def float64) float64 {
	if cfg := a.d.cfg(); cfg != nil {
		return cfg.Double(key)
	}
	return def
}

func (a *luaAPI) setCombatFormula(L *lua.LState) int {
	const fn = "luaSetCombatFormula"
	if !a.checkLoading(fn) {
		return pushBool(L, false)
	}
	params := L.GetTop()
	p := newPopper(L)
	var minC, maxC int32
	if params > 11 {
		maxC = int32(p.number())
	}
	if params > 10 {
		minC = int32(p.number())
	}
	minM := a.configDouble(config.FormulaMagic, 1.0)
	maxM := minM
	minL := a.configDouble(config.FormulaLevel, 5.0)
	maxL := minL
	if params > 8 {
		maxM = luavm.ToFloat(p.value())
		minM = luavm.ToFloat(p.value())
	}
	if params > 6 {
		maxL = luavm.ToFloat(p.value())
		minL = luavm.ToFloat(p.value())
	}
	maxB, maxA := luavm.ToFloat(p.value()), luavm.ToFloat(p.value())
	minB, minA := luavm.ToFloat(p.value()), luavm.ToFloat(p.value())
	kind := uint8(p.number())
	c := a.combat(fn, p.uid())
	if c == nil {
		return pushBool(L, false)
	}
	c.combat.Formula = world.CombatFormula{
		Type: kind, MinA: minA, MinB: minB, MaxA: maxA, MaxB: maxB,
		MinL: minL, MaxL: maxL, MinM: minM, MaxM: maxM, MinC: minC, MaxC: maxC,
	}
	return pushBool(L, true)
}

func (a *luaAPI) setCombatCondition(L *lua.LState) int {
	const fn = "luaSetCombatCondition"
	p := newPopper(L)
	condition := p.uid()
	c := a.combat(fn, p.uid())
	if c == nil {
		return pushBool(L, false)
	}
	model, ok := a.d.runtime().conditions[condition]
	if !ok {
		a.notFound(fn, luaErrConditionNotFound)
		return pushBool(L, false)
	}
	c.combat.Params.Conditions = append(slices.Clip(c.combat.Params.Conditions), cloneCondition(model.spec))
	return pushBool(L, true)
}
