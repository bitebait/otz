// SPDX-License-Identifier: GPL-3.0-or-later

// Combat definitions are immutable once loaded.

package world

import (
	"math"

	"github.com/bitebait/otz/internal/config"
	"github.com/bitebait/otz/internal/datapack"
	"github.com/bitebait/otz/internal/enums"
	"github.com/bitebait/otz/internal/position"
)

const (
	FORMULA_UNDEFINED  = 0
	FORMULA_LEVELMAGIC = 1
	FORMULA_SKILL      = 2
	FORMULA_VALUE      = 3

	VARIANT_NONE           = 0
	VARIANT_NUMBER         = 1
	VARIANT_POSITION       = 2
	VARIANT_TARGETPOSITION = 3
	VARIANT_STRING         = 4
)

// CombatFormula selects how a combat damage range is calculated.
type CombatFormula struct {
	Type                                           uint8
	MinA, MinB, MaxA, MaxB, MinL, MaxL, MinM, MaxM float64
	MinC, MaxC                                     int32
}

// CombatParams holds the effects and targeting rules for a combat operation.
type CombatParams struct {
	Type                   enums.CombatType
	Impact, Distance       uint8
	HitEffect              uint16
	HitColor               uint16
	BlockedByArmor         bool
	BlockedByShield        bool
	TargetCasterOrTopMost  bool
	TargetPlayersOrSummons bool
	DifferentAreaDamage    bool
	Aggressive, UseCharges bool
	Dispel, CreateItem     uint32
	Conditions             []ConditionSpec
	Value                  ValueCallback
	Tile                   TileCallback
	Target                 TargetCallback
}

// The Lua callback pushes max first and min second. False signals a script error.
type ValueCallback interface {
	Formula() uint8
	Call(p *Player, args []float64) (r1, r2 float64, ok bool)
}

// TileCallback handles a tile selected by a combat operation.
type TileCallback interface {
	OnTile(caster *Creature, pos position.Position)
}

// TargetCallback handles a creature selected by a combat operation.
type TargetCallback interface {
	OnTarget(caster, target *Creature)
}

const (
	combatEffectNone   = uint8(enums.MAGIC_EFFECT_NONE)
	combatHitUnknown   = uint16(enums.MAGIC_EFFECT_UNKNOWN)
	combatColorUnknown = uint16(enums.COLOR_UNKNOWN)
	combatShootNone    = uint8(enums.SHOOT_EFFECT_NONE)
	combatShootWeapon  = uint8(enums.SHOOT_EFFECT_WEAPONTYPE)
)

// NewCombatParams returns the default combat settings.
func NewCombatParams() CombatParams {
	return CombatParams{
		Type: enums.COMBAT_NONE, Impact: combatEffectNone, Distance: combatShootNone,
		HitEffect: combatHitUnknown, HitColor: combatColorUnknown,
		Aggressive: true, UseCharges: true,
	}
}

// Combat describes a reusable combat operation with its area, formula, and effects.
type Combat struct {
	Params  CombatParams
	Formula CombatFormula
	Area    *CombatArea
}

// CombatVariant supplies the target of a combat operation.
type CombatVariant struct {
	Kind   uint8
	Number uint32
	Pos    position.Position
	Text   string
}

type matrixArea struct {
	rows, cols       int
	centerY, centerX uint16
	data             [][]bool
}

func newMatrixArea(rows, cols int) *matrixArea {
	m := &matrixArea{rows: rows, cols: cols, data: make([][]bool, rows)}
	for i := range m.data {
		m.data[i] = make([]bool, cols)
	}
	return m
}

func (m *matrixArea) set(y, x int, v bool) {
	if y >= 0 && y < m.rows && x >= 0 && x < m.cols {
		m.data[y][x] = v
	}
}

// CombatArea describes the tiles affected by a directional combat operation.
type CombatArea struct {
	areas      map[position.Direction]*matrixArea
	hasExtArea bool
}

// Area cells encode empty, hit, center or hit center as 0 through 3.
func NewCombatArea(area, ext [][]uint32) *CombatArea {
	a := &CombatArea{areas: make(map[position.Direction]*matrixArea)}
	a.setupArea(area)
	a.setupExtArea(ext)
	return a
}

func flatten(rows [][]uint32) (list []uint32, nrows int) {
	for _, r := range rows {
		list = append(list, r...)
	}
	return list, len(rows)
}

func createArea(list []uint32, rows int) *matrixArea {
	if rows == 0 {
		return newMatrixArea(0, 0)
	}
	cols := len(list) / rows
	m := newMatrixArea(rows, cols)
	var x, y int
	for _, v := range list {
		if v == 1 || v == 3 {
			m.set(y, x, true)
		}
		if v == 2 || v == 3 {
			m.centerY, m.centerX = uint16(y), uint16(x)
		}
		x++
		if cols != x {
			continue
		}
		x = 0
		y++
	}
	return m
}

func (a *CombatArea) setupArea(rows [][]uint32) {
	list, n := flatten(rows)
	north := createArea(list, n)
	a.areas[position.NORTH] = north
	maxOutput := max(north.cols, north.rows) * 2
	for _, d := range [...]struct {
		dir   position.Direction
		angle int
	}{{position.SOUTH, 180}, {position.EAST, 90}, {position.WEST, 270}} {
		out := newMatrixArea(maxOutput, maxOutput)
		copyAreaRotate(north, out, d.angle)
		a.areas[d.dir] = out
	}
}

func (a *CombatArea) setupExtArea(rows [][]uint32) {
	list, n := flatten(rows)
	if len(list) == 0 {
		return
	}
	nw := createArea(list, n)
	a.areas[position.NORTHWEST] = nw
	maxOutput := max(nw.cols, nw.rows) * 2
	ne := newMatrixArea(maxOutput, maxOutput)
	copyAreaMirror(nw, ne)
	a.areas[position.NORTHEAST] = ne
	sw := newMatrixArea(maxOutput, maxOutput)
	copyAreaFlip(nw, sw)
	a.areas[position.SOUTHWEST] = sw
	se := newMatrixArea(maxOutput, maxOutput)
	copyAreaMirror(sw, se)
	a.areas[position.SOUTHEAST] = se
	a.hasExtArea = true
}

func copyAreaMirror(in, out *matrixArea) {
	for y := 0; y < in.rows; y++ {
		rx := 0
		for x := in.cols - 1; x >= 0; x-- {
			out.set(y, rx, in.data[y][x])
			rx++
		}
	}
	out.centerY = in.centerY
	if int(in.centerX) < in.cols {
		out.centerX = uint16(in.cols - 1 - int(in.centerX))
	}
}

func copyAreaFlip(in, out *matrixArea) {
	for x := 0; x < in.cols; x++ {
		ry := 0
		for y := in.rows - 1; y >= 0; y-- {
			out.set(ry, x, in.data[y][x])
			ry++
		}
	}
	out.centerX = in.centerX
	if int(in.centerY) < in.rows {
		out.centerY = uint16(in.rows - 1 - int(in.centerY))
	}
}

// Use float32 sine and cosine. Round each product separately and round halves away from zero.
func copyAreaRotate(in, out *matrixArea, angle int) {
	rotateCenterX, rotateCenterY := out.cols/2-1, out.rows/2-1
	angleRad := 3.1416 * float64(angle) / 180.0
	a, b := float32(math.Cos(angleRad)), float32(-math.Sin(angleRad))
	c, d := float32(math.Sin(angleRad)), float32(math.Cos(angleRad))
	for x := 0; x < in.cols; x++ {
		for y := 0; y < in.rows; y++ {
			newX, newY := x-int(in.centerX), y-int(in.centerY)
			fx, fy := float32(newX), float32(newY)
			rotatedX := int(math.Round(float64(float32(fx*a) + float32(fy*b))))
			rotatedY := int(math.Round(float64(float32(fx*c) + float32(fy*d))))
			out.set(rotatedY+rotateCenterY, rotatedX+rotateCenterX, in.data[y][x])
		}
	}
	out.centerY, out.centerX = uint16(rotateCenterY), uint16(rotateCenterX)
}

func (a *CombatArea) area(center, target position.Position) *matrixArea {
	dx, dy := int32(target.X)-int32(center.X), int32(target.Y)-int32(center.Y)
	dir := position.NORTH
	switch {
	case dx < 0:
		dir = position.WEST
	case dx > 0:
		dir = position.EAST
	case dy < 0:
		dir = position.NORTH
	default:
		dir = position.SOUTH
	}
	if a.hasExtArea {
		switch {
		case dx < 0 && dy < 0:
			dir = position.NORTHWEST
		case dx > 0 && dy < 0:
			dir = position.NORTHEAST
		case dx < 0 && dy > 0:
			dir = position.SOUTHWEST
		case dx > 0 && dy > 0:
			dir = position.SOUTHEAST
		}
	}
	return a.areas[dir]
}

type combat2Var struct{ minChange, maxChange, change int32 }

func (p *Player) vocMult(which int) float32 {
	if p.vocation == nil {
		return 1
	}
	return p.vocation.FormulaMultipliers[which]
}

func absI32(v int32) int32 {
	if v < 0 {
		return -v
	}
	return v
}

// Separate multiplication from addition to preserve the original rounding.
func (g *Game) getMinMaxValues(c *Combat, caster, target *Creature) (min, max int32, ok bool) {
	f := &c.Formula
	if caster != nil && caster.monster != nil {
		m := caster.monster
		if m.minCombat != 0 || m.maxCombat != 0 {
			rate := m.combatRate()
			return cppInt32(float64(m.minCombat) * rate), cppInt32(float64(m.maxCombat) * rate), true
		}
	}
	if caster != nil && caster.player != nil {
		p := caster.player
		if cb := c.Params.Value; cb != nil {
			// Pop min before max. Narrow both toward zero.
			args := []float64{float64(p.level)}
			if cb.Formula() == FORMULA_SKILL {
				if weapon := p.getWeapon(false); weapon != nil {
					args = append(args, float64(p.weaponSkill(weapon)))
					if c.Params.UseCharges && weapon.hasCharges() && g.cfgBool(config.RemoveWeaponCharges) {
						g.transformItem(weapon, weapon.ID, max32(0, int32(weapon.Charges())-1))
					}
					args = append(args, float64(weapon.attackValue()+weapon.extraAttackValue()))
				} else {
					args = append(args, float64(p.skillLevel(enums.SKILL_FIST)), float64(g.cfgNum(config.FistBaseAttack)))
				}
				args = append(args, float64(p.attackFactor()))
			} else {
				args = append(args, float64(p.MagicLevel()))
			}
			if r1, r2, ok := cb.Call(p, args); ok {
				min, max = cppInt32(r2), cppInt32(r1)
				p.increaseCombatValues(&min, &max, c.Params.UseCharges, cb.Formula() != FORMULA_SKILL)
			}
			return min, max, true
		}
		switch f.Type {
		case FORMULA_LEVELMAGIC:
			lvl, mag := float64(p.level), float64(p.MagicLevel())
			x := lvl/f.MinL + float64(mag*f.MinM)
			min = cppInt32(float64((x*1.0)*f.MinA) + f.MinB)
			y := lvl/f.MaxL + float64(mag*f.MaxM)
			max = cppInt32(float64((y*1.0)*f.MaxA) + f.MaxB)
			if f.MinC != 0 && absI32(min) < absI32(f.MinC) {
				min = f.MinC
			}
			if f.MaxC != 0 && absI32(max) < absI32(f.MaxC) {
				max = f.MaxC
			}
			p.increaseCombatValues(&min, &max, c.Params.UseCharges, true)
			return min, max, true
		case FORMULA_SKILL:
			item := p.getWeapon(false)
			var spec *WeaponSpec
			if item != nil && g.Scripts != nil {
				spec = g.Scripts.Weapon(item.ID)
			}
			if spec != nil {
				max = cppInt32(float64(float64(g.weaponDamage(p, spec, target, item, true))*f.MaxA) + f.MaxB)
				if c.Params.UseCharges && item.hasCharges() && g.cfgBool(config.RemoveWeaponCharges) {
					g.transformItem(item, item.ID, max32(0, int32(item.Charges())-1))
				}
			} else {
				max = cppInt32(f.MaxB)
			}
			min = cppInt32(f.MinB)
			if f.MaxC != 0 && absI32(max) < absI32(f.MaxC) {
				max = f.MaxC
			}
			return min, max, true
		case FORMULA_VALUE:
			return cppInt32(f.MinB), cppInt32(f.MaxB), true
		}
		return 0, 0, false
	}
	if f.Type != FORMULA_VALUE {
		return 0, 0, false
	}
	return cppInt32(f.MinA), cppInt32(f.MaxA), true
}

func max32(a, b int32) int32 {
	if a > b {
		return a
	}
	return b
}

// Apply the vocation multiplier in float32 before truncation.
func (p *Player) increaseCombatValues(min, max *int32, useCharges, countWeapon bool) {
	pick := func(v int32) int32 {
		if v > 0 {
			return cppInt32(float64(float32(v) * p.vocMult(datapack.MultiplierHealing)))
		}
		return cppInt32(float64(float32(v) * p.vocMult(datapack.MultiplierMagic)))
	}
	*min, *max = pick(*min), pick(*max)
	var minValue, maxValue int32
	for slot := SLOT_FIRST; slot < SLOT_LAST; slot++ {
		item := p.inventory[slot]
		if item == nil || item.IsRemoved() || p.equipAbilityOff(slot, item) {
			continue
		}
		ab := &item.Type().Abilities
		scale := func(v *int32, pct int16) {
			if pct != 0 {
				*v = cppInt32(math.Ceil(float64(*v*int32(pct)) / 100.))
			}
		}
		if *min > 0 {
			minValue += int32(ab.Increment(enums.HEALING_VALUE))
			scale(min, ab.Increment(enums.HEALING_PERCENT))
		} else {
			minValue -= int32(ab.Increment(enums.MAGIC_VALUE))
			scale(min, ab.Increment(enums.MAGIC_PERCENT))
		}
		if *max > 0 {
			maxValue += int32(ab.Increment(enums.HEALING_VALUE))
			scale(max, ab.Increment(enums.HEALING_PERCENT))
		} else {
			maxValue -= int32(ab.Increment(enums.MAGIC_VALUE))
			scale(max, ab.Increment(enums.MAGIC_PERCENT))
		}
		removeCharges := false
		for j := enums.Increment(0); j <= enums.INCREMENT_LAST; j++ {
			if ab.Increment(j) != 0 {
				removeCharges = true
				break
			}
		}
		if useCharges && removeCharges && (countWeapon || item != p.weapon) && item.hasCharges() {
			p.g.transformItem(item, item.ID, max32(0, int32(item.Charges())-1))
		}
	}
	*min += minValue
	*max += maxValue
}

func (p *Player) equipAbilityOff(slot Slot, item *Item) bool {
	return p.g.Scripts != nil && p.g.Scripts.HasEquipEvent(item) && !p.abilityEnabled[slot]
}

func (it *Item) hasCharges() bool { return it.Charges() > 0 }
