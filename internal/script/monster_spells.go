// SPDX-License-Identifier: GPL-3.0-or-later

package script

import (
	"slices"
	"strconv"

	lua "github.com/yuin/gopher-lua"

	"github.com/bitebait/otz/internal/datapack"
	"github.com/bitebait/otz/internal/position"
	"github.com/bitebait/otz/internal/world"
)

type monsterScript struct {
	event      Event
	combat     *combatModel
	generation uint64
}

// LoadMonsterSpellScript loads a monster spell from a Lua script.
func (s *Spells) LoadMonsterSpellScript(spell *datapack.MonsterSpell) (bool, []datapack.Warning) {
	return s.deps.captureLoadWarnings(func() bool {
		candidate := *spell
		candidate.ScriptRef = s.lastMonsterScript + 1
		if !s.bindMonsterSpell(candidate) {
			return false
		}
		s.lastMonsterScript = candidate.ScriptRef
		spell.ScriptRef = candidate.ScriptRef
		return true
	})
}

// SyncMonsterSpellScripts updates the loaded monster spell scripts.
func (s *Spells) SyncMonsterSpellScripts(catalog *datapack.Monsters) []datapack.Warning {
	generation := s.iface.StateGeneration()
	if generation == 0 {
		return nil
	}

	live := make(map[uint64]struct{})
	var warnings []datapack.Warning
	if catalog != nil {
		for monster := range catalog.All() {
			for _, list := range [2][]datapack.MonsterSpell{monster.Attacks, monster.Defenses} {
				for _, spell := range list {
					ref := spell.ScriptRef
					if spell.Kind != datapack.MonsterSpellScripted || ref == 0 {
						continue
					}
					if _, seen := live[ref]; seen {
						continue
					}
					live[ref] = struct{}{}
					if _, bound := s.monsterScript(ref); bound {
						continue
					}

					delete(s.monsterScripts, ref)
					ok, logs := s.deps.captureLoadWarnings(func() bool { return s.bindMonsterSpell(spell) })
					if !ok {
						logs = append(logs, datapack.Warning{Msg: "Cannot rebind monster spell " + spell.Script + " (" + monster.RegisteredName + ")"})
					}
					warnings = append(warnings, logs...)
				}
			}
		}
	}
	for ref, binding := range s.monsterScripts {
		if _, used := live[ref]; used {
			continue
		}
		if binding.generation == generation {
			s.iface.DiscardEvent(binding.event.scriptID)
		}
		delete(s.monsterScripts, ref)
	}
	return warnings
}

func (s *Spells) monsterScript(ref uint64) (monsterScript, bool) {
	binding, ok := s.monsterScripts[ref]
	return binding, ok && binding.generation == s.iface.StateGeneration()
}

func (s *Spells) bindMonsterSpell(spell datapack.MonsterSpell) bool {
	generation := s.iface.StateGeneration()
	if generation == 0 {
		return false
	}
	event := newInstantSpell(s.deps, s.iface)
	L := s.iface.State()
	callback := event.scriptEventName()
	rt := s.deps.runtime()
	ids := rt.objectsFor(s.iface)
	previous := len(ids.objects)
	L.SetGlobal(callback, lua.LNil)
	if !loadScript(event, s.deps.DataDir+"spells/scripts/"+spell.Script, true) {
		L.SetGlobal(callback, lua.LNil)
		return false
	}
	event.audit.Mechanism = s.scriptBaseName()
	event.audit.Callback = callback
	event.audit.Mode = AuditScript

	var model *combatModel
	for _, id := range slices.Backward(ids.objects[previous:]) {
		if model = rt.combats[id]; model != nil {
			break
		}
	}
	if model == nil {
		s.iface.DiscardEvent(event.scriptID)
		return false
	}
	model.combat.Formula = world.CombatFormula{
		Type: world.FORMULA_VALUE, MinA: float64(spell.MinCombatValue), MaxA: float64(spell.MaxCombatValue),
	}
	if s.monsterScripts == nil {
		s.monsterScripts = make(map[uint64]monsterScript)
	}
	s.monsterScripts[spell.ScriptRef] = monsterScript{event: event.Event, combat: model, generation: generation}
	return true
}

// CastMonsterSpell invokes a loaded monster spell for a creature.
func (h *Hooks) CastMonsterSpell(caster, target *world.Creature, spell datapack.MonsterSpell, _, _ int32) bool {
	if caster == nil {
		return false
	}
	if h.d.EntityLookup == nil {
		return spell.IsCombatSpell
	}
	c := h.d.EntityLookup.WrapCreature(caster)
	var t Creature
	if target != nil {
		t = h.d.EntityLookup.WrapCreature(target)
	}
	return h.castMonsterSpell(c, t, spell)
}

func (h *Hooks) castMonsterSpell(caster, target Creature, spell datapack.MonsterSpell) bool {
	var runeSpell *RuneSpell
	var instant *InstantSpell
	if spell.Kind == datapack.MonsterSpellRegistered {
		spells := h.m.Spells
		runeSpell = spells.getRuneSpellByName(spell.Name)
		if runeSpell == nil {
			instant = spells.GetInstantSpellByName(spell.Name)
			if instant != nil && instant.Conjure() != nil {
				return false
			}
		}
	}
	if !h.m.CreatureEvents.monsterCast(caster, target) {
		return false
	}
	switch spell.Kind {
	case datapack.MonsterSpellRegistered:
		if runeSpell != nil {
			id := caster.ID()
			if target != nil {
				id = target.ID()
			}
			return runeSpell.IsScripted() && runeSpell.execVariant("RuneSpell::executeCastSpell", caster, luaVariant{kind: variantNumber, number: id})
		}
		if instant != nil {
			return h.castMonsterInstant(instant, caster, target)
		}
	case datapack.MonsterSpellScripted:
		script, ok := h.m.Spells.monsterScript(spell.ScriptRef)
		if !ok {
			return false
		}
		v := monsterSpellPosition(caster, spell.NeedDirection)
		if target != nil {
			if script.combat.combat.Area == nil {
				v = luaVariant{kind: variantNumber, number: target.ID()}
			} else if spell.NeedTarget {
				v = luaVariant{kind: variantPosition, pos: target.Position()}
			}
		}
		return script.event.execVariant("CombatSpell::executeCastSpell", caster, v)
	default:
		return target == nil || spell.Area.Kind == datapack.MonsterAreaNone || spell.NeedTarget ||
			h.m.CreatureEvents.monsterCast(caster, nil)
	}
	return false
}

func (h *Hooks) castMonsterInstant(spell *InstantSpell, caster, target Creature) bool {
	if target != nil && !spell.needTarget {
		if !h.m.CreatureEvents.monsterCast(caster, nil) {
			return false
		}
		target = nil
	}
	if target != nil {
		return spell.IsScripted() && spell.executeCast(caster, luaVariant{kind: variantNumber, number: target.ID()})
	}
	v, ok := spell.creatureCastVariant(h.d.Monster, caster)
	return ok && spell.IsScripted() && spell.executeCast(caster, v)
}

func monsterSpellPosition(caster Creature, forward bool) luaVariant {
	pos := caster.Position()
	if forward {
		offset := [...]struct{ x, y int32 }{
			position.NORTH: {0, -1}, position.EAST: {1, 0}, position.SOUTH: {0, 1}, position.WEST: {-1, 0},
			position.SOUTHWEST: {-1, 1}, position.SOUTHEAST: {1, 1}, position.NORTHWEST: {-1, -1}, position.NORTHEAST: {1, -1},
		}
		if d := caster.Direction(); d >= 0 && int(d) < len(offset) {
			pos.X = uint16(int32(pos.X) + offset[d].x)
			pos.Y = uint16(int32(pos.Y) + offset[d].y)
		}
	}
	return luaVariant{kind: variantPosition, pos: pos}
}

func (events *CreatureEvents) monsterCast(caster, target Creature) bool {
	ok := true
	for _, event := range events.creatureEventsOf(caster, CreatureEventCast) {
		if !event.execEvent("CreatureEvent::executeCast", caster.Position(),
			func(env *scriptEnv) string {
				cid := env.addThing(creatureThing(caster))
				value := "nil"
				if target != nil {
					value = strconv.FormatUint(uint64(env.addThing(creatureThing(target))), 10)
				}
				return "local cid = " + strconv.FormatUint(uint64(cid), 10) + "\nlocal target = " + value + "\n"
			},
			func(L *lua.LState, env *scriptEnv) int {
				L.Push(lua.LNumber(env.addThing(creatureThing(caster))))
				L.Push(lua.LNumber(env.addThing(creatureThing(target))))
				return 2
			}) {
			ok = false
		}
	}
	return ok
}

func (i *InstantSpell) castCreature(m *ScriptManager, caster Creature) bool {
	if i.Conjure() != nil || !m.CreatureEvents.monsterCast(caster, nil) {
		return false
	}
	v, ok := i.creatureCastVariant(m.deps.Monster, caster)
	if !ok {
		return false
	}
	if i.IsScripted() {
		return i.executeCast(caster, v)
	}
	p := caster.AsPlayer()
	return p != nil && i.castNative(m.deps.Spell, m.deps.Monster, p, p.ID(), i.rules(), v.text)
}

type monsterSpellRange interface {
	MonsterCanThrowSpell(caster, target Creature, distance int32, checkLineOfSight bool) bool
}

func (i *InstantSpell) creatureCastVariant(host monsterSpellRange, caster Creature) (luaVariant, bool) {
	if i.casterTargetOrDirection {
		target := caster.Target()
		if target == nil || target.Health() <= 0 || !host.MonsterCanThrowSpell(caster, target, i.rng, i.checkLineOfSight) {
			return luaVariant{}, false
		}
		return luaVariant{kind: variantNumber, number: target.ID()}, true
	}
	return monsterSpellPosition(caster, i.needDirection), true
}
