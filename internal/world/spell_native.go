// SPDX-License-Identifier: GPL-3.0-or-later

package world

import (
	"math"
	"strings"

	"github.com/bitebait/otz/internal/enums"
	"github.com/bitebait/otz/internal/items"
	"github.com/bitebait/otz/internal/position"
)

// SearchPlayerSpell casts the named-player locator spell.
func (g *Game) SearchPlayerSpell(pid uint32, param string) bool {
	g.assertOnQueue("SearchPlayerSpell")
	p := g.livePlayer(pid)
	if p == nil {
		return false
	}
	target, rv := g.PlayerByNameWildcard(param)
	if rv != enums.RET_NOERROR || target == nil || target.IsRemoved() {
		return g.finishNativeSpell(p, rv, enums.MAGIC_EFFECT_WRAPS_BLUE, false)
	}
	if target.HasCustomFlag(enums.PlayerCustomFlag_NotSearchable) && !p.HasCustomFlag(enums.PlayerCustomFlag_GamemasterPrivileges) {
		return g.finishNativeSpell(p, enums.RET_PLAYERWITHTHISNAMEISNOTONLINE, enums.MAGIC_EFFECT_WRAPS_BLUE, false)
	}
	p.SendTextMessage(enums.MSG_INFO_DESCR, target.Name()+" "+searchCreatureString(p.Position(), target.Position())+".")
	return g.finishNativeSpell(p, enums.RET_NOERROR, enums.MAGIC_EFFECT_WRAPS_BLUE, false)
}

// Keep squared distance in int32 and compare the float32 tangent against float64 bounds.
func searchCreatureString(from, to position.Position) string {
	dx, dy, dz := int32(from.X)-int32(to.X), int32(from.Y)-int32(to.Y), int32(from.Z)-int32(to.Z)
	if abs32(dx) < 5 && abs32(dy) < 5 {
		switch {
		case dz > 0:
			return "is above you"
		case dz < 0:
			return "is below you"
		default:
			return "is standing next to you"
		}
	}

	tan := float32(10)
	if dx != 0 {
		tan = float32(dy) / float32(dx)
	}
	var dir string
	switch t := math.Abs(float64(tan)); {
	case t < 0.4142:
		dir = "east"
		if dx > 0 {
			dir = "west"
		}
	case t < 2.4142:
		switch {
		case tan > 0 && dy > 0:
			dir = "north-west"
		case tan > 0:
			dir = "south-east"
		case dx > 0:
			dir = "south-west"
		default:
			dir = "north-east"
		}
	default:
		dir = "south"
		if dy > 0 {
			dir = "north"
		}
	}

	switch d := dx*dx + dy*dy; {
	case d >= 75625:
		return "is very far to the " + dir
	case d >= 10000:
		return "is far to the " + dir
	case dz > 0:
		return "is on a higher level to the " + dir
	case dz < 0:
		return "is on a lower level to the " + dir
	default:
		return "is to the " + dir
	}
}

// LevitateSpell attempts to move the caster up or down a floor.
func (g *Game) LevitateSpell(pid uint32, param string) bool {
	g.assertOnQueue("LevitateSpell")
	p := g.livePlayer(pid)
	if p == nil {
		return false
	}
	return g.finishNativeSpell(p, g.levitate(p, strings.ToLower(param)), enums.MAGIC_EFFECT_TELEPORT, p.IsGhost())
}

func (g *Game) levitate(p *Player, param string) enums.ReturnValue {
	from := p.Position()
	dest := nextPosition(p.direction, from)
	var gap position.Position
	switch {
	case param == "up" && from.Z != 8:
		gap = from
		gap.Z--
		dest.Z--
	case param == "down" && from.Z != 7:
		gap = dest
		dest.Z++
	default:
		return enums.RET_NOTPOSSIBLE
	}

	if tile := g.Map.TileAt(gap); tile != nil && (tile.ground != nil || tile.hasProperty(IMMOVABLEBLOCKSOLID)) {
		return enums.RET_NOTPOSSIBLE
	}
	fromTile, destTile := p.tile, g.Map.TileAt(dest)
	if fromTile == nil || destTile == nil || destTile.ground == nil || destTile.hasProperty(IMMOVABLEBLOCKSOLID) ||
		destTile.floorChange(items.ChangeNone) || fromTile.HasFlag(TILESTATE_HOUSE) != destTile.HasFlag(TILESTATE_HOUSE) ||
		fromTile.HasFlag(TILESTATE_PROTECTIONZONE) != destTile.HasFlag(TILESTATE_PROTECTIONZONE) {
		return enums.RET_NOTPOSSIBLE
	}
	return g.internalMoveCreatureTo(nil, &p.Creature, fromTile, destTile, FLAG_IGNOREBLOCKITEM|FLAG_IGNOREBLOCKCREATURE, false)
}

// The illusion duration is in milliseconds.
func (g *Game) IllusionSpell(pid uint32, param string) bool {
	g.assertOnQueue("IllusionSpell")
	p := g.livePlayer(pid)
	if p == nil {
		return false
	}
	return g.finishNativeSpell(p, g.IllusionMonster(&p.Creature, param, 60000), enums.MAGIC_EFFECT_WRAPS_RED, false)
}

// The chameleon duration is in milliseconds.
func (g *Game) ChameleonSpell(pid uint32, pos position.Position) bool {
	g.assertOnQueue("ChameleonSpell")
	p := g.livePlayer(pid)
	if p == nil {
		return false
	}
	it, _ := g.internalGetThing(p, pos, 0, 0, stackposMove)
	rv := enums.RET_NOTPOSSIBLE
	if it != nil && it.IsMoveable() {
		rv = g.IllusionItem(&p.Creature, uint32(it.ID), 60000)
	}
	return g.finishNativeSpell(p, rv, enums.MAGIC_EFFECT_WRAPS_RED, false)
}

func (g *Game) finishNativeSpell(p *Player, rv enums.ReturnValue, effect enums.MagicEffect, ghost bool) bool {
	if rv != enums.RET_NOERROR {
		p.SendCancelMessage(rv)
		effect = enums.MAGIC_EFFECT_POFF
	}
	if !ghost {
		g.addMagicEffect(p.Position(), uint8(effect))
	}
	return rv == enums.RET_NOERROR
}
