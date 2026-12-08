// SPDX-License-Identifier: GPL-3.0-or-later

package script

import (
	"github.com/bitebait/otz/internal/enums"
	"github.com/bitebait/otz/internal/position"
	"github.com/bitebait/otz/internal/world"
)

type spellbookPlayer interface {
	HasFlag(enums.PlayerFlags) bool
	VocationID() uint32
	LearnedSpell(string) bool
}

func (i *InstantSpell) canCast(p spellbookPlayer) bool {
	if p.HasFlag(enums.PlayerFlag_CannotUseSpells) {
		return false
	}
	if p.HasFlag(enums.PlayerFlag_IgnoreSpellCheck) {
		return true
	}
	_, vocation := i.vocSpellMap[int32(p.VocationID())]
	return (!i.learnable && (len(i.vocSpellMap) == 0 || vocation)) || p.LearnedSpell(i.name)
}

func (s *Spells) instantCount(p spellbookPlayer) uint32 {
	if s == nil {
		return 0
	}
	var count uint32
	for _, words := range s.instantWords() {
		if s.instants[words].canCast(p) {
			count++
		}
	}
	return count
}

func (s *Spells) instantByIndex(p spellbookPlayer, index uint32) *InstantSpell {
	if s == nil {
		return nil
	}
	for _, words := range s.instantWords() {
		spell := s.instants[words]
		if !spell.canCast(p) {
			continue
		}
		if index == 0 {
			return spell
		}
		index--
	}
	return nil
}

func (i *InstantSpell) rules() world.SpellRules {
	return world.SpellRules{
		Name: i.name, Enabled: i.enabled, Aggressive: i.isAggressive, Premium: i.premium,
		Learnable: i.learnable, NeedWeapon: i.needWeapon, NeedTarget: i.needTarget, NeedDirection: i.needDirection,
		BlockingCreature: i.blockingCreature, BlockingSolid: i.blockingSolid,
		BlockWalls: i.checkLineOfSight, LimitRange: i.limitRange,
		Level: i.level, MagicLevel: i.magLevel, Mana: i.mana, ManaPercent: i.manaPercent,
		Soul: i.soul, Range: i.rng, Exhaustion: i.exhaustion, Vocations: i.vocSpellMap,
	}
}

func (r *RuneSpell) rules() world.SpellRules {
	return world.SpellRules{
		Name: r.name, Enabled: r.enabled, Aggressive: r.isAggressive, Premium: r.premium,
		Learnable: r.learnable, NeedWeapon: r.needWeapon, NeedTarget: r.needTarget,
		BlockingCreature: r.blockingCreature, BlockingSolid: r.blockingSolid,
		Rune: true, BlockWalls: r.checkLineOfSight,
		Level: r.level, MagicLevel: r.magLevel, Mana: r.mana, ManaPercent: r.manaPercent,
		Soul: r.soul, Range: r.rng, Exhaustion: r.exhaustion, Vocations: r.vocSpellMap,
	}
}

func (r *RuneSpell) canExecuteAction(p Player, to position.Position) enums.ReturnValue {
	if p.HasFlag(enums.PlayerFlag_CannotUseSpells) {
		return enums.RET_CANNOTUSETHISOBJECT
	}
	if ret := r.Action.canExecuteAction(p, to); ret != enums.RET_NOERROR {
		return ret
	}
	if to.X == 0xFFFF {
		if r.needTarget {
			return enums.RET_CANONLYUSETHISRUNEONCREATURES
		}
		if !r.selfTarget {
			return enums.RET_NOTENOUGHROOM
		}
	}
	return enums.RET_NOERROR
}
