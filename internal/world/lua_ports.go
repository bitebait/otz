// SPDX-License-Identifier: GPL-3.0-or-later

package world

import (
	"slices"
	"strings"

	"github.com/bitebait/otz/internal/config"
	"github.com/bitebait/otz/internal/enums"
	"github.com/bitebait/otz/internal/position"
)

// WorldCreatureCount returns the number of creatures of the requested category.
func (g *Game) WorldCreatureCount(kind uint32) uint32 {
	g.assertOnQueue("WorldCreatureCount")
	switch kind {
	case 0:
		return g.PlayersOnline()
	case 1:
		return g.monsterCount
	case 2:
		return uint32(len(g.npcs))
	case 3:
		// The registry retains removed creatures until summon callbacks finish.
		return g.PlayersOnline() + g.monsterCount + uint32(len(g.npcs))
	default:
		return 0
	}
}

// AddTeleport creates a teleport at one position pointing to another.
func (g *Game) AddTeleport(tile *Tile, teleport *Item, destination position.Position) (enums.ReturnValue, bool) {
	g.assertOnQueue("AddTeleport")
	if tile == nil || teleport == nil || !teleport.IsTeleport() {
		return enums.RET_NOTPOSSIBLE, false
	}
	// In-memory X/Y/Z are uint16. Only TeleportDest serialization narrows Z.
	teleport.ext.dest = destination
	var remainder uint32
	var stack *Item
	ret := g.internalAddItem(cyl{t: tile}, teleport, indexWhereever, FLAG_NOLIMIT, &remainder, &stack)
	return ret, teleport.HasParent()
}

// ItemParent returns the immediate container holding the item.
func (g *Game) ItemParent(item *Item) *Item {
	return item.parentContainer()
}

// ItemRaidUnref releases the item's reference to its raid.
func (g *Game) ItemRaidUnref(item *Item) bool {
	g.assertOnQueue("ItemRaidUnref")
	run := item.raidRun()
	if run == nil {
		return false
	}
	g.releaseRaidRef(run)
	item.ext.raid = nil
	return true
}

// SearchString describes the direction and distance between two positions.
func (g *Game) SearchString(from, to position.Position, fromIsCreature, toIsCreature bool) string {
	text := searchCreatureString(from, to)
	switch text {
	case "is above you", "is below you":
		if !fromIsCreature {
			return strings.TrimSuffix(text, "you")
		}
	case "is standing next to you":
		if !toIsCreature {
			return "is next to you"
		}
	}
	return text
}

// SetPlayerPzLocked sets the player's protection zone lock.
func (g *Game) SetPlayerPzLocked(p *Player, locked bool) {
	g.assertOnQueue("SetPlayerPzLocked")
	if p.pzLocked != locked {
		p.pzLocked = locked
		p.SendIcons()
	}
}

// PlayerTradeState reports the current state of the player's trade.
func (g *Game) PlayerTradeState(p *Player) uint8 { return uint8(p.trade.phase) }

// PlayerModes returns the player's chase, fight, and secure modes.
func (g *Game) PlayerModes(p *Player) (ChaseMode, FightMode, SecureMode) {
	return p.chase, p.fight, p.secure
}

// PlayerPartner returns the persistent identifier of the player's marriage partner.
func (g *Game) PlayerPartner(p *Player) uint32 { return p.rec.Marriage }

// ExperienceStageEntry uses an int32 key and a float32 multiplier.
type ExperienceStageEntry struct {
	Level      int32
	Multiplier float32
}

// ExperienceStageList returns the configured experience stages.
func (g *Game) ExperienceStageList() ([]ExperienceStageEntry, bool) {
	g.assertOnQueue("ExperienceStageList")
	if !g.cfgBool(config.ExperienceStages) {
		return nil, false
	}
	stages := make(map[int32]float32)
	if g.Stages != nil {
		for _, stage := range g.Stages.Ranges() {
			for level := int64(stage.Low); level <= int64(stage.High); level++ {
				stages[int32(level)] = stage.Mul
			}
		}
	}
	for level := range g.stageZeros {
		stages[int32(level)] = 0 // Convert the uint32 query to a signed stage key.
	}
	levels := make([]int32, 0, len(stages))
	for level := range stages {
		levels = append(levels, level)
	}
	slices.Sort(levels)
	out := make([]ExperienceStageEntry, 0, len(levels))
	for _, level := range levels {
		out = append(out, ExperienceStageEntry{Level: level, Multiplier: stages[level]})
	}
	return out, true
}

// CreaturePathTo finds a walkable route from the creature to a position.
func (g *Game) CreaturePathTo(c *Creature, destination position.Position, maxSearchDist int32) ([]position.Direction, bool) {
	g.assertOnQueue("CreaturePathTo")
	return g.getPathTo(c, destination, maxSearchDist)
}

// IsSightClear tests whether a straight line between positions is unobstructed.
func (g *Game) IsSightClear(from, to position.Position, floorCheck bool) bool {
	g.assertOnQueue("IsSightClear")
	return g.isSightClear(from, to, floorCheck)
}

// PlayerFollowCreature sets the creature that the player follows.
func (g *Game) PlayerFollowCreature(playerID, targetID uint32) bool {
	g.assertOnQueue("PlayerFollowCreature")
	p := g.livePlayer(playerID)
	if p == nil {
		return false
	}
	target := g.CreatureByID(targetID)
	p.setAttackedTarget(nil)
	g.postPlayerWalkUpdate(playerID)
	return p.setFollowCreature(target)
}
