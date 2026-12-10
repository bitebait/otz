// SPDX-License-Identifier: GPL-3.0-or-later

package world

import (
	"slices"

	"github.com/bitebait/otz/internal/config"
	"github.com/bitebait/otz/internal/enums"
	"github.com/bitebait/otz/internal/items"
	"github.com/bitebait/otz/internal/position"
	"github.com/bitebait/otz/internal/tools"
)

type combatFuncT func(caster, target *Creature, p *CombatParams, v *combat2Var) bool

// DoCombat resolves the variant and applies the combat operation at its target.
func (g *Game) DoCombat(casterID uint32, c *Combat, v CombatVariant) bool {
	g.assertOnQueue("DoCombat")
	caster, ok := g.combatCaster(casterID)
	if !ok || c == nil {
		return false
	}
	switch v.Kind {
	case VARIANT_NUMBER:
		target := g.CreatureByID(v.Number)
		if !g.combatCanTarget(caster, target) {
			return false
		}
		if c.Area != nil {
			g.combatAtPos(caster, c, target.Position())
		} else {
			g.combatAtTarget(caster, c, target)
		}
	case VARIANT_POSITION:
		g.combatAtPos(caster, c, v.Pos)
	case VARIANT_TARGETPOSITION:
		if c.Area == nil {
			g.postCombatEffects(caster, v.Pos, &c.Params)
			g.addMagicEffect(v.Pos, uint8(enums.MAGIC_EFFECT_POFF))
		} else {
			g.combatAtPos(caster, c, v.Pos)
		}
	case VARIANT_STRING:
		p := g.PlayerByName(v.Text)
		if p == nil || !g.combatCanTarget(caster, &p.Creature) {
			return false
		}
		g.combatAtTarget(caster, c, &p.Creature)
	default:
		return false
	}
	return true
}

func (g *Game) combatCaster(id uint32) (*Creature, bool) {
	if id == 0 {
		return nil, true
	}
	c := g.CreatureByID(id)
	return c, c != nil && !c.IsRemoved() && c.tile != nil
}

func (g *Game) combatCanTarget(caster, target *Creature) bool {
	return target != nil && !target.IsRemoved() && target.tile != nil && caster != nil && caster.CanSeeCreature(target)
}

// CombatHealth applies a health change to one target through combat rules.
func (g *Game) CombatHealth(casterID, targetID uint32, min, max int32, p CombatParams) bool {
	g.assertOnQueue("CombatHealth")
	return g.combatDirect(casterID, targetID, min, max, &p, g.combatHealthFunc)
}

// CombatMana applies a mana change to one target through combat rules.
func (g *Game) CombatMana(casterID, targetID uint32, min, max int32, p CombatParams) bool {
	g.assertOnQueue("CombatMana")
	return g.combatDirect(casterID, targetID, min, max, &p, g.combatManaFunc)
}

// CombatAreaHealth applies a health change to targets in the selected area.
func (g *Game) CombatAreaHealth(casterID uint32, pos position.Position, a *CombatArea, min, max int32, p CombatParams) bool {
	g.assertOnQueue("CombatAreaHealth")
	caster, ok := g.combatCaster(casterID)
	if !ok {
		return false
	}
	g.combatFunc(caster, pos, a, &p, g.combatHealthFunc, &combat2Var{minChange: min, maxChange: max})
	return true
}

// CombatAreaMana applies a mana change to targets in the selected area.
func (g *Game) CombatAreaMana(casterID uint32, pos position.Position, a *CombatArea, min, max int32, p CombatParams) bool {
	g.assertOnQueue("CombatAreaMana")
	caster, ok := g.combatCaster(casterID)
	if !ok {
		return false
	}
	g.combatFunc(caster, pos, a, &p, g.combatManaFunc, &combat2Var{minChange: min, maxChange: max})
	return true
}

// CombatCondition applies a condition to one target through combat rules.
func (g *Game) CombatCondition(casterID, targetID uint32, p CombatParams) bool {
	g.assertOnQueue("CombatCondition")
	return g.combatDirect(casterID, targetID, 0, 0, &p, g.combatConditionFunc)
}

// CombatAreaCondition applies a condition to targets in the selected area.
func (g *Game) CombatAreaCondition(casterID uint32, pos position.Position, a *CombatArea, p CombatParams) bool {
	g.assertOnQueue("CombatAreaCondition")
	caster, ok := g.combatCaster(casterID)
	if !ok {
		return false
	}
	g.combatFunc(caster, pos, a, &p, g.combatConditionFunc, nil)
	return true
}

// CombatAreaDispel removes a condition type from targets in the selected area.
func (g *Game) CombatAreaDispel(casterID uint32, pos position.Position, a *CombatArea, p CombatParams) bool {
	g.assertOnQueue("CombatAreaDispel")
	caster, ok := g.combatCaster(casterID)
	if !ok {
		return false
	}
	g.combatFunc(caster, pos, a, &p, g.combatDispelFunc, nil)
	return true
}

func (g *Game) combatDirect(casterID, targetID uint32, min, max int32, p *CombatParams, fn combatFuncT) bool {
	caster, ok := g.combatCaster(casterID)
	target := g.CreatureByID(targetID)
	if !ok || target == nil || target.IsRemoved() || target.tile == nil {
		return false
	}
	g.doCombatTarget(caster, target, min, max, p, fn)
	return true
}

func (g *Game) doCombatTarget(caster, target *Creature, min, max int32, p *CombatParams, fn combatFuncT) {
	if p.Aggressive && (caster == target || g.canCombat(caster, target) != enums.RET_NOERROR) {
		return
	}
	fn(caster, target, p, &combat2Var{minChange: min, maxChange: max})
	if p.Target != nil {
		p.Target.OnTarget(caster, target)
	}
	g.combatImpact(caster, target.Position(), p.Impact, nil)
	if caster != nil && p.Distance != combatShootNone {
		g.addDistanceEffect(caster, caster.Position(), target.Position(), p.Distance)
	}
}

func (g *Game) combatAtTarget(caster *Creature, c *Combat, target *Creature) {
	p := &c.Params
	if p.Type == enums.COMBAT_NONE {
		g.doCombatDefault(caster, target, p)
		return
	}
	min, max, _ := g.getMinMaxValues(c, caster, target)
	if p.Type != enums.COMBAT_MANADRAIN {
		g.doCombatTarget(caster, target, min, max, p, g.combatHealthFunc)
	} else {
		g.doCombatTarget(caster, target, min, max, p, g.combatManaFunc)
	}
}

func (g *Game) combatAtPos(caster *Creature, c *Combat, pos position.Position) {
	p := &c.Params
	if p.Type == enums.COMBAT_NONE {
		g.combatFunc(caster, pos, c.Area, p, g.combatNullFunc, nil)
		return
	}
	min, max, _ := g.getMinMaxValues(c, caster, nil)
	v := &combat2Var{minChange: min, maxChange: max}
	if p.Type != enums.COMBAT_MANADRAIN {
		g.combatFunc(caster, pos, c.Area, p, g.combatHealthFunc, v)
	} else {
		g.combatFunc(caster, pos, c.Area, p, g.combatManaFunc, v)
	}
}

func (g *Game) doCombatDefault(caster, target *Creature, p *CombatParams) {
	if p.Aggressive && (caster == target || g.canCombat(caster, target) != enums.RET_NOERROR) {
		return
	}
	g.combatNullFunc(caster, target, p, nil)
	g.combatTileEffects(caster, target.tile, p, nil)
	if p.Target != nil {
		p.Target.OnTarget(caster, target)
	}
	g.combatImpact(caster, target.Position(), p.Impact, nil)
	if caster != nil && p.Distance != combatShootNone {
		g.addDistanceEffect(caster, caster.Position(), target.Position(), p.Distance)
	}
}

func (g *Game) combatHealthFunc(caster, target *Creature, p *CombatParams, v *combat2Var) bool {
	var change int32
	if v != nil {
		change = v.change
		if change == 0 {
			change = g.roll(v.minChange, v.maxChange, tools.DistroNormal)
		}
	}
	if g.combatBlockHit(p.Type, caster, target, &change, p.BlockedByShield, p.BlockedByArmor) {
		return false
	}
	if change < 0 && caster != nil && caster.player != nil && target.player != nil && target.player.Skull() != enums.SKULL_BLACK {
		change /= 2
	}
	if !g.combatChangeHealth(p.Type, caster, target, change, enums.MagicEffect(p.HitEffect), enums.Color(p.HitColor), false) {
		return false
	}
	g.combatConditionFunc(caster, target, p, nil)
	g.combatDispelFunc(caster, target, p, nil)
	return true
}

func (g *Game) combatManaFunc(caster, target *Creature, p *CombatParams, v *combat2Var) bool {
	var change int32
	if v != nil {
		change = v.change
		if change == 0 {
			change = g.roll(v.minChange, v.maxChange, tools.DistroNormal)
		}
	}
	if change < 0 && caster != nil && caster.player != nil && target.player != nil && target.player.Skull() != enums.SKULL_BLACK {
		change /= 2
	}
	if !g.combatChangeMana(caster, target, change) {
		return false
	}
	g.combatConditionFunc(caster, target, p, nil)
	g.combatDispelFunc(caster, target, p, nil)
	return true
}

func (g *Game) combatConditionFunc(caster, target *Creature, p *CombatParams, _ *combat2Var) bool {
	if len(p.Conditions) == 0 {
		return false
	}
	result := true
	for _, spec := range p.Conditions {
		if caster != target && target.isImmuneCondition(spec.Type) {
			continue
		}
		if caster != nil {
			spec.Owner = caster.id
		}
		if !target.addCombatCondition(spec) && result {
			result = false
		}
	}
	return result
}

func (c *Creature) isImmuneCondition(kind uint32) bool {
	if c.npc != nil {
		return true
	}
	if c.monster != nil {
		return uint32(c.monster.typ().ConditionImmunities)&kind != 0
	}
	return c.player != nil && c.player.HasCustomFlag(enums.PlayerCustomFlag_IsImmune)
}

func (g *Game) combatDispelFunc(caster, target *Creature, p *CombatParams, _ *combat2Var) bool {
	if p.Dispel == 0 || !target.HasCondition(p.Dispel, 0) {
		return false
	}
	target.dispelConditions(p.Dispel)
	return true
}

func (g *Game) combatNullFunc(caster, target *Creature, p *CombatParams, _ *combat2Var) bool {
	g.combatConditionFunc(caster, target, p, nil)
	g.combatDispelFunc(caster, target, p, nil)
	return true
}

func (g *Game) combatFunc(caster *Creature, pos position.Position, area *CombatArea, p *CombatParams, fn combatFuncT, v *combat2Var) {
	center := pos
	if caster != nil {
		center = caster.Position()
	}
	tiles := g.combatTiles(center, pos, area)
	if v != nil && !p.DifferentAreaDamage {
		v.change = g.roll(v.minChange, v.maxChange, tools.DistroNormal)
	}
	var spectators []*Creature
	if p.Impact != combatEffectNone {
		// Callbacks can move spectators, so freeze membership before visiting any tile.
		spectators = g.combatImpactSpectators(pos, tiles)
	}
	for _, tile := range tiles {
		if tile == nil || g.canDoCombatTile(caster, tile, p.Aggressive) != enums.RET_NOERROR {
			continue
		}
		skip := true
		creatures := append([]*Creature(nil), tile.Creatures()...)
		isPresent := func(cr *Creature) bool { return !cr.IsRemoved() && slices.Contains(tile.Creatures(), cr) }
		for i := 0; skip && i < len(creatures); i++ {
			cr := creatures[i]
			if !isPresent(cr) {
				continue
			}
			if p.TargetPlayersOrSummons && cr.player == nil && !cr.isPlayerSummon() {
				continue
			}
			if p.TargetCasterOrTopMost {
				if caster != nil && caster.tile == tile {
					if cr == caster {
						skip = false
					}
				} else if len(tile.Creatures()) > 0 && cr == tile.Creatures()[0] {
					skip = false
				}
				if skip {
					continue
				}
			}
			if p.Aggressive && (caster == cr || g.canCombat(caster, cr) != enums.RET_NOERROR || !isPresent(cr)) {
				continue
			}
			fn(caster, cr, p, v)
			if p.Target != nil && isPresent(cr) {
				p.Target.OnTarget(caster, cr)
			}
		}
		g.combatTileEffects(caster, tile, p, spectators)
	}
	g.postCombatEffects(caster, pos, p)
}

func (g *Game) combatTiles(center, target position.Position, area *CombatArea) []*Tile {
	if area != nil {
		return area.getList(g, center, target)
	}
	if int32(target.Z) < MapMaxLayers {
		return []*Tile{g.tileOrCreate(target)}
	}
	return nil
}

func (g *Game) tileOrCreate(pos position.Position) *Tile {
	t := g.Map.TileAt(pos)
	if t == nil {
		t = newTile(pos, false, nil)
		g.SetTile(pos.X, pos.Y, pos.Z, t)
	}
	return t
}

// Iterate west to east and require sight from the area center.
func (a *CombatArea) getList(g *Game, center, target position.Position) []*Tile {
	m := a.area(center, target)
	if m == nil {
		return nil
	}
	tmpX, tmpY := target.X-m.centerX, target.Y-m.centerY
	var list []*Tile
	for y := 0; y < m.rows; y++ {
		for x := 0; x < m.cols; x++ {
			if m.data[y][x] {
				to := position.Position{X: tmpX, Y: tmpY, Z: target.Z}
				if int32(target.Z) < MapMaxLayers && g.combatSight(target, to) {
					list = append(list, g.tileOrCreate(to))
				}
			}
			tmpX++
		}
		tmpX -= uint16(m.cols)
		tmpY++
	}
	return list
}

func (g *Game) canDoCombatTile(caster *Creature, tile *Tile, aggressive bool) enums.ReturnValue {
	if tile.hasProperty(BLOCKPROJECTILE) || tile.floorChange(items.ChangeNone) || tile.HasFlag(TILESTATE_TELEPORT) {
		return enums.RET_NOTENOUGHROOM
	}
	if caster != nil {
		if g.Scripts != nil && !g.Scripts.OnAreaCombat(caster, tile, aggressive) {
			return enums.RET_NOTPOSSIBLE
		}
		cz := caster.Position().Z
		switch {
		case cz < tile.pos.Z:
			return enums.RET_FIRSTGODOWNSTAIRS
		case cz > tile.pos.Z:
			return enums.RET_FIRSTGOUPSTAIRS
		}
		if !aggressive {
			return enums.RET_NOERROR
		}
		if caster.player != nil && caster.player.HasFlag(enums.PlayerFlag_IgnoreProtectionZone) {
			return enums.RET_NOERROR
		}
	}
	if aggressive && tile.HasFlag(TILESTATE_PROTECTIONZONE) {
		return enums.RET_ACTIONNOTPERMITTEDINPROTECTIONZONE
	}
	return enums.RET_NOERROR
}

func (g *Game) combatImpactSpectators(center position.Position, tiles []*Tile) []*Creature {
	var maxX, maxY int32
	for _, tile := range tiles {
		if tile != nil {
			maxX = max(maxX, abs32(int32(tile.pos.X)-int32(center.X)))
			maxY = max(maxY, abs32(int32(tile.pos.Y)-int32(center.Y)))
		}
	}
	rangeX, rangeY := maxX+maxViewportX, maxY+maxViewportY
	var nearby [16]*Creature
	return g.collectSpectators(nearby[:0], center, false, true, rangeX, rangeX, rangeY, rangeY)
}

func (g *Game) combatImpact(caster *Creature, pos position.Position, impact uint8, spectators []*Creature) {
	if impact == combatEffectNone || (caster != nil && caster.IsGhost() && !g.cfgBool(config.GhostSpellEffects)) {
		return
	}
	if spectators == nil {
		g.addMagicEffect(pos, impact)
		return
	}
	for _, spectator := range spectators {
		if player := spectator.player; player != nil {
			player.sendMapToCast(func(client MapCreatureClient) {
				if !spectator.IsRemoved() && player.CanSee(pos) {
					client.SendMagicEffect(pos, impact)
				}
			})
		}
	}
}

const (
	itemFireField, itemPoisonField, itemEnergyField, itemMagicWall, itemWildGrowth = 1492, 1496, 1495, 1497, 1499
)

func safeFieldID(id uint16) uint16 {
	switch id {
	case itemFireField:
		return 1500
	case itemPoisonField:
		return 1503
	case itemEnergyField:
		return 1504
	case itemMagicWall:
		return 11098
	case itemWildGrowth:
		return 11099
	}
	return id
}

// Apply tile effects after processing creatures on that tile.
func (g *Game) combatTileEffects(caster *Creature, tile *Tile, p *CombatParams, spectators []*Creature) {
	if p.CreateItem != 0 {
		var player *Player
		if caster != nil {
			if caster.player != nil {
				player = caster.player
			} else if caster.isPlayerSummon() {
				player = caster.master.player
			}
		}
		itemID := uint16(p.CreateItem)
		if player != nil {
			pzLock := false
			if (g.worldType == WORLDTYPE_OPTIONAL && !tile.HasFlag(TILESTATE_HARDCOREZONE)) || tile.HasFlag(TILESTATE_OPTIONALZONE) {
				itemID = safeFieldID(itemID)
			} else if p.Aggressive && !g.Items.Get(int32(itemID)).BlockPathFind {
				pzLock = true
			}
			player.addInFightTicks(pzLock)
		}
		if it := g.CreateItem(itemID, 0); it != nil {
			if caster != nil {
				it.setOwner(caster.id)
			}
			var remainder uint32
			var stack *Item
			if g.addItemWithActor(caster, cyl{t: tile}, it, indexWhereever, 0, &remainder, &stack) == enums.RET_NOERROR {
				g.StartDecay(it)
			}
		}
	}
	if p.Tile != nil {
		p.Tile.OnTile(caster, tile.pos)
	}
	g.combatImpact(caster, tile.pos, p.Impact, spectators)
}

func (g *Game) postCombatEffects(caster *Creature, pos position.Position, p *CombatParams) {
	if caster != nil && p.Distance != combatShootNone {
		g.addDistanceEffect(caster, caster.Position(), pos, p.Distance)
	}
}

func (g *Game) addDistanceEffect(caster *Creature, from, to position.Position, effect uint8) {
	if effect == combatShootWeapon {
		effect = combatShootNone
		if p := caster.player; p != nil {
			switch p.weaponType() {
			case enums.WEAPON_AXE:
				effect = uint8(enums.SHOOT_EFFECT_WHIRLWINDAXE)
			case enums.WEAPON_SWORD:
				effect = uint8(enums.SHOOT_EFFECT_WHIRLWINDSWORD)
			case enums.WEAPON_CLUB:
				effect = uint8(enums.SHOOT_EFFECT_WHIRLWINDCLUB)
			case enums.WEAPON_FIST:
				effect = uint8(enums.SHOOT_EFFECT_LARGEROCK)
			}
		}
	}
	if caster != nil && effect != combatShootNone {
		g.sendDistanceEffect(from, to, effect)
	}
}

func (g *Game) sendDistanceEffect(from, to position.Position, effect uint8) {
	list := spectatorBuffers.Get().(*[]*Creature)
	defer releaseSpectators(list)
	g.getSpectators(list, from, false, false, 0, 0, 0, 0)
	g.getSpectators(list, to, true, false, 0, 0, 0, 0)
	for _, s := range *list {
		if p := s.player; p != nil {
			p.sendMapToCast(func(c MapCreatureClient) { c.SendDistanceShoot(from, to, effect) })
		}
	}
}

// CheckPositionSpell checks a spell aimed at a position and returns its validated destination.
func (g *Game) CheckPositionSpell(pid uint32, r SpellRules) (position.Position, bool) {
	g.assertOnQueue("CheckPositionSpell")
	p := g.livePlayer(pid)
	if p == nil {
		return position.Position{}, false
	}
	to := p.Position()
	if r.NeedDirection {
		to = nextPosition(p.direction, to)
	}
	if !g.checkSpell(p, r) {
		return to, false
	}
	if to.X == 0xFFFF {
		return to, true
	}
	refuse := func(rv enums.ReturnValue) (position.Position, bool) {
		p.SendCancelMessage(rv)
		g.addMagicEffect(p.Position(), uint8(enums.MAGIC_EFFECT_POFF))
		return to, false
	}
	switch pz := p.Position().Z; {
	case pz > to.Z:
		return refuse(enums.RET_FIRSTGOUPSTAIRS)
	case pz < to.Z:
		return refuse(enums.RET_FIRSTGODOWNSTAIRS)
	}
	tile := g.tileOrCreate(to)
	if rv := g.canDoCombatTile(&p.Creature, tile, r.Aggressive); rv != enums.RET_NOERROR {
		return refuse(rv)
	}
	if r.BlockingCreature && tile.topVisibleCreature(&p.Creature) != nil {
		return refuse(enums.RET_NOTENOUGHROOM)
	}
	if r.BlockingSolid && tile.hasProperty(BLOCKSOLID) {
		return refuse(enums.RET_NOTENOUGHROOM)
	}
	if p.Skull() == enums.SKULL_BLACK && r.Aggressive && r.Range == -1 {
		return refuse(enums.RET_YOUMAYNOTCASTAREAONBLACKSKULL)
	}
	return to, true
}

func (t *Tile) topVisibleCreature(viewer *Creature) *Creature {
	for _, c := range t.Creatures() {
		if viewer.CanSeeCreature(c) {
			return c
		}
	}
	return nil
}

func (c *Creature) isPlayerSummon() bool { return c.master != nil && c.master.player != nil }
