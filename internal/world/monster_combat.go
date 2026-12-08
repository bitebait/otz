// SPDX-License-Identifier: GPL-3.0-or-later

package world

import (
	"runtime"
	"sync"
	"weak"

	"github.com/bitebait/otz/internal/config"
	"github.com/bitebait/otz/internal/datapack"
	"github.com/bitebait/otz/internal/enums"
	"github.com/bitebait/otz/internal/position"
)

func (m *monster) combatRate() float64 {
	if m.maxCombat > 0 {
		return m.c.g.cfgDouble(config.RateMonsterDefense)
	}
	return m.c.g.cfgDouble(config.RateMonsterAttack)
}

func (g *Game) postMonsterFollowUpdate(id uint32) {
	g.postTask(func() {
		if c := g.CreatureByID(id); c != nil && c.monster != nil && c.health > 0 {
			c.monster.updateFollowPath()
		}
	})
}

// The attack task captures only the uint32 ID and resolves the current attack target when dispatched.
func (g *Game) postMonsterSwing(id uint32) {
	g.postTask(func() {
		if c := g.CreatureByID(id); c != nil && c.monster != nil && c.health > 0 {
			c.monster.attack(0)
		}
	})
}

// attack applies the configured attack rate before combat applies it again.
// The step checks position, and the think cycle checks visibility.
// A swing queued by movement or target selection can still reach
// a target that just became invisible. Only isSightClear gates it.
func (m *monster) attack(interval uint32) {
	c, target, g := m.c, m.attacked, m.c.g
	if target == nil || target == c {
		return
	}
	if g.Scripts != nil {
		g.Scripts.OnAttack(c, func() { c.setAttackedCreature(nil) })
		target = m.attacked
		if target == nil {
			return
		}
	}
	c.onAttacked()
	target.onAttacked()
	if !g.isSightClear(c.Position(), target.Position(), true) {
		return
	}
	m.attackTicks += interval
	// getPosition() returns a value in r3777; later spells keep the origin even if a cast moves the monster.
	origin := c.Position()
	// An immediate swing uses a zero interval and preserves accumulated attack time.
	// A spell that is still waiting also prevents the timer from resetting.
	reset, turned := interval != 0, false
	for _, spell := range m.typ().Attacks {
		target = m.attacked
		if target == nil || target.removed || c.removed {
			break
		}
		// The low-health melee guard also applies to summoned monsters.
		if spell.IsMelee && c.health <= m.typ().RunAwayHealth {
			continue
		}
		if !spell.IsMelee || !m.extraMelee {
			if spell.Interval > m.attackTicks {
				reset = false
				continue
			}
			if spell.Interval != 0 && m.attackTicks%spell.Interval >= interval {
				continue
			}
		}
		if spell.Range != 0 && distanceXY(origin, target.Position()) > int32(spell.Range) {
			if spell.IsMelee {
				m.extraMelee = true
			}
			continue
		}
		if spell.Chance < uint32(g.monsterRoll(1, 100)) {
			continue
		}
		if !turned {
			m.turnTo(target)
			turned = true
		}
		m.minCombat, m.maxCombat = spell.MinCombatValue, spell.MaxCombatValue
		rate := m.combatRate()
		m.minCombat = cppInt32(float64(m.minCombat) * rate)
		m.maxCombat = cppInt32(float64(m.maxCombat) * rate)
		g.castMonsterSpell(c, target, spell)
		if spell.IsMelee {
			m.extraMelee = false
		}
	}
	if !turned && m.attacked != nil {
		m.turnTo(m.attacked)
	}
	if reset {
		m.attackTicks = 0
	}
}

// At the same position, keep the direction or adjust it from the existing direction.
func (m *monster) turnTo(target *Creature) {
	c := m.c
	p, dest := c.Position(), target.Position()
	dx, dy := int32(dest.X)-int32(p.X), int32(dest.Y)-int32(p.Y)
	dir := c.direction
	switch {
	case abs32(dx) > abs32(dy):
		if dx < 0 {
			dir = position.WEST
		} else {
			dir = position.EAST
		}
	case abs32(dx) < abs32(dy):
		if dy < 0 {
			dir = position.NORTH
		} else {
			dir = position.SOUTH
		}
	case dx < 0 && dy < 0:
		if dir == position.SOUTH {
			dir = position.WEST
		} else if dir == position.EAST {
			dir = position.NORTH
		}
	case dx < 0 && dy > 0:
		if dir == position.NORTH {
			dir = position.WEST
		} else if dir == position.EAST {
			dir = position.SOUTH
		}
	case dx > 0 && dy < 0:
		if dir == position.SOUTH {
			dir = position.EAST
		} else if dir == position.WEST {
			dir = position.NORTH
		}
	default:
		if dir == position.NORTH {
			dir = position.EAST
		} else if dir == position.WEST {
			dir = position.SOUTH
		}
	}
	c.g.internalCreatureTurn(c, dir)
}

func (m *monster) defend(interval uint32) {
	g, c, t := m.c.g, m.c, m.typ()
	canDefend := func() bool { return !c.removed && c.health > 0 && c.tile != nil }
	if !canDefend() {
		return
	}
	m.defenseTicks += interval
	reset := true
	ready := func(speed uint32) bool {
		if speed > m.defenseTicks {
			reset = false
			return false
		}
		return speed == 0 || m.defenseTicks%speed < interval
	}
	for _, spell := range t.Defenses {
		if ready(spell.Interval) && spell.Chance >= uint32(g.monsterRoll(1, 100)) {
			// Defense spells apply the rate once, when combat reads the unscaled values.
			m.minCombat, m.maxCombat = spell.MinCombatValue, spell.MaxCombatValue
			g.castMonsterSpell(c, c, spell)
			if !canDefend() {
				return
			}
		}
	}
	if c.master == nil {
		for _, summon := range t.Summons {
			if int32(len(c.summons)) >= t.MaxSummons {
				break
			}
			if !ready(summon.Interval) {
				continue
			}
			var count uint32
			for _, existing := range c.summons {
				if !existing.removed && existing.monster != nil && existing.Name() == summon.Name {
					count++
				}
			}
			if count >= summon.Amount || summon.Chance < uint32(g.monsterRoll(1, 100)) {
				continue
			}
			if typ := g.monsterType(summon.Name); typ != nil {
				next := g.newMonster(typ)
				next.setMaster(c)
				placed := g.placeNewMonster(next, c.Position(), false, false, false)
				if !canDefend() {
					return
				}
				if placed {
					g.addMagicEffect(c.Position(), uint8(enums.MAGIC_EFFECT_WRAPS_BLUE))
				}
			}
		}
	}
	if reset {
		m.defenseTicks = 0
	}
}

func (g *Game) castMonsterSpell(caster, target *Creature, spell datapack.MonsterSpell) {
	m := caster.monster
	if g.Scripts != nil && !g.Scripts.CastMonsterSpell(caster, target, spell, m.minCombat, m.maxCombat) {
		return
	}
	if !spell.IsCombatSpell {
		return
	}
	var area *CombatArea
	if spell.Area.Kind != datapack.MonsterAreaNone {
		area = cachedMonsterSpellArea(m.typ(), spell.Area)
	}
	combat := Combat{Params: NewCombatParams(), Area: area}
	p := &combat.Params
	p.Type, p.Aggressive, p.Impact, p.Distance = spell.CombatType, spell.Aggressive, uint8(spell.Effect), uint8(spell.DistanceEffect)
	p.BlockedByArmor, p.BlockedByShield, p.CreateItem = spell.BlockedByArmor, spell.BlockedByShield, spell.CreateItem
	if cond := spell.Condition; cond != nil {
		c := ConditionSpec{Type: uint32(cond.Type), ID: enums.CONDITIONID_COMBAT, Ticks: cond.Duration,
			Buff: cond.Buff, SubID: cond.SubID, Outfits: cond.Outfits}
		switch cond.Kind {
		case datapack.MonsterConditionDamage:
			c.Delayed = true
			c.Damage = &DamageSpec{Min: cond.MinDamage, Max: cond.MaxDamage, Start: cond.StartDamage, TickInterval: int32(cond.TickInterval)}
		case datapack.MonsterConditionSpeed:
			c.MinA, c.MaxA = float32(cond.SpeedChange)/1000, float32(cond.SpeedChange)/1000
		case datapack.MonsterConditionAttributes:
			_ = applyMonsterAttribute(&c, cond.Param, cond.Value)
		}
		p.Conditions = []ConditionSpec{c}
	}
	if combat.Area == nil {
		g.combatAtTarget(caster, &combat, target)
		return
	}
	pos := caster.Position()
	if spell.NeedTarget {
		pos = target.Position()
	} else if spell.NeedDirection {
		pos = nextPosition(caster.direction, pos)
	}
	g.combatAtPos(caster, &combat, pos)
}

func applyMonsterAttribute(c *ConditionSpec, param enums.ConditionParam, value int32) bool {
	switch {
	case param >= enums.CONDITIONPARAM_SKILL_MELEE && param <= enums.CONDITIONPARAM_SKILL_FISHING:
		switch param {
		case enums.CONDITIONPARAM_SKILL_MELEE:
			for i := enums.SKILL_CLUB; i <= enums.SKILL_AXE; i++ {
				c.Skills[i] = value
			}
		default:
			c.Skills[param-enums.CONDITIONPARAM_SKILL_FIST] = value
		}
	case param >= enums.CONDITIONPARAM_STAT_MAXHEALTH && param <= enums.CONDITIONPARAM_STAT_SOUL:
		c.Stats[param-enums.CONDITIONPARAM_STAT_MAXHEALTH] = value
	case param == enums.CONDITIONPARAM_STAT_MAGICLEVEL:
		c.Stats[enums.STAT_MAGICLEVEL] = value
	case param >= enums.CONDITIONPARAM_STAT_MAXHEALTHPERCENT && param <= enums.CONDITIONPARAM_STAT_SOULPERCENT:
		c.StatsPercent[param-enums.CONDITIONPARAM_STAT_MAXHEALTHPERCENT] = max(0, value)
	case param == enums.CONDITIONPARAM_STAT_MAGICLEVELPERCENT:
		c.StatsPercent[enums.STAT_MAGICLEVEL] = max(0, value)
	case param == enums.CONDITIONPARAM_SKILL_MELEEPERCENT:
		for i := enums.SKILL_CLUB; i <= enums.SKILL_AXE; i++ {
			c.SkillsPercent[i] = max(0, value)
		}
	case param >= enums.CONDITIONPARAM_SKILL_FISTPERCENT && param <= enums.CONDITIONPARAM_SKILL_FISHINGPERCENT:
		c.SkillsPercent[param-enums.CONDITIONPARAM_SKILL_FISTPERCENT] = max(0, value)
	default:
		return false
	}
	return true
}

var monsterSpellAreas = struct {
	sync.Mutex
	byType map[weak.Pointer[datapack.MonsterType]]map[datapack.MonsterSpellArea]*CombatArea
}{byType: make(map[weak.Pointer[datapack.MonsterType]]map[datapack.MonsterSpellArea]*CombatArea)}

func cachedMonsterSpellArea(t *datapack.MonsterType, shape datapack.MonsterSpellArea) *CombatArea {
	if t == nil {
		return monsterSpellArea(shape)
	}
	key := weak.Make(t)
	monsterSpellAreas.Lock()
	defer monsterSpellAreas.Unlock()
	areas := monsterSpellAreas.byType[key]
	if areas == nil {
		areas = make(map[datapack.MonsterSpellArea]*CombatArea)
		monsterSpellAreas.byType[key] = areas
		// A retired definition's geometry can be collected with the definition.
		runtime.AddCleanup(t, func(key weak.Pointer[datapack.MonsterType]) {
			monsterSpellAreas.Lock()
			delete(monsterSpellAreas.byType, key)
			monsterSpellAreas.Unlock()
		}, key)
	}
	area, ok := areas[shape]
	if !ok {
		area = monsterSpellArea(shape)
		areas[shape] = area
	}
	return area
}

func monsterSpellArea(a datapack.MonsterSpellArea) *CombatArea {
	var rows [][]uint32
	switch a.Kind {
	case datapack.MonsterAreaLength:
		cols := int32(1)
		if a.Spread != 0 {
			cols = (a.Length/a.Spread)*2 + 1
		}
		if a.Length < 1 || a.Length > 256 || cols < 1 || cols > 513 {
			return nil
		}
		rows = make([][]uint32, a.Length)
		var inset int32
		for y := range rows {
			rows[y] = make([]uint32, cols)
			for x := inset; x < cols-inset; x++ {
				rows[y][x] = 1
			}
			if a.Spread > 0 && int32(y+1)%a.Spread == 0 {
				inset++
			}
		}
		rows[len(rows)-1][cols/2] = 3
	case datapack.MonsterAreaRadius:
		const radiusRows = "0000008000000" +
			"0000887880000" + "0008766678000" + "0087655567800" + "0876544456780" +
			"0865432345680" + "8765421245678" + "0865432345680" + "0876544456780" +
			"0087655567800" + "0008766678000" + "0000887880000" + "0000008000000"
		rows = make([][]uint32, 13)
		for y := range rows {
			rows[y] = make([]uint32, 13)
			for x := range rows[y] {
				distance := int32(radiusRows[y*13+x] - '0')
				switch {
				case distance == 1:
					rows[y][x] = 3
				case distance > 0 && distance <= a.Radius:
					rows[y][x] = 1
				}
			}
		}
	default:
		return nil
	}
	return NewCombatArea(rows, nil)
}
