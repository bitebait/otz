// SPDX-License-Identifier: GPL-3.0-or-later

package world

import (
	"github.com/bitebait/otz/internal/config"
	"github.com/bitebait/otz/internal/dispatch"
	"github.com/bitebait/otz/internal/enums"
	"github.com/bitebait/otz/internal/persist"
	"github.com/bitebait/otz/internal/position"
)

// Creature state is owned by the game queue.
type Creature struct {
	g       *Game
	player  *Player
	npc     *NPC
	monster *monster

	id            uint32
	autoID        uint32
	name          string
	nameDesc      string
	tile          *Tile // A nil tile also occurs before placement.
	removed       bool
	direction     position.Direction
	health        int32
	healthMax     int32
	mana          int32
	manaMax       int32
	hideName      bool
	hideHealth    bool
	cannotMove    bool
	speakType     enums.SpeakClasses
	currentOutfit enums.Outfit
	defaultOutfit enums.Outfit
	baseSpeed     uint32
	varSpeed      int32
	internalLight enums.LightInfo
	skull         enums.Skulls
	partyShield   enums.PartyShields
	guildEmblem   enums.GuildEmblems
	masterPos     position.Position
	masterRadius  uint32
	lastPos       position.Position
	storage       map[uint32]string
	textStorage   map[persist.StorageKey]string
	events        []string // Event names are unique and in registration order.

	damageMap             map[uint32]countBlock
	lastHitID             uint32
	lastDamageSource      enums.CombatType
	lootDrop              lootDropKind
	skillLoss             bool
	healMap               map[uint32]countBlock
	master                *Creature
	summons               []*Creature
	conditions            []*activeCondition
	conditionSuppressions uint32
	blockTicks            uint32
	blockCount            uint8

	lastStep       int64
	lastStepCost   uint32
	walkDirs       []position.Direction
	eventWalk      dispatch.EventID
	cancelNextWalk bool
	checkVector    int32
	checked        bool
}

// ID returns the creature's runtime identifier.
func (c *Creature) ID() uint32 { return c.id }

// Name returns the creature's display name.
func (c *Creature) Name() string {
	if c.monster != nil {
		return c.monster.typ().Name
	}
	return c.name
}

// NameDescription returns the creature's name as used in look descriptions.
func (c *Creature) NameDescription() string {
	if c.monster != nil {
		return c.monster.typ().NameDescription
	}
	return c.nameDesc
}

// Player returns the player state, if this creature represents a player.
func (c *Creature) Player() *Player { return c.player }

// A newly constructed creature can be unplaced without being removed.
func (c *Creature) IsRemoved() bool { return c.removed }

// Tile returns the tile that currently contains the creature.
func (c *Creature) Tile() *Tile { return c.tile }

// Position returns the creature's current map coordinates.
func (c *Creature) Position() position.Position {
	if c.tile == nil {
		return position.Position{}
	}
	return c.tile.Position()
}

// Direction returns the creature's facing direction.
func (c *Creature) Direction() position.Direction { return c.direction }

// HideName reports whether clients should hide the creature's name.
func (c *Creature) HideName() bool { return c.hideName }

// HideHealth reports whether clients should hide the creature's health.
func (c *Creature) HideHealth() bool { return c.hideHealth }

// Health returns the creature's current hit points.
func (c *Creature) Health() int32 { return c.health }

// MaxHealth returns the creature's hit point limit.
func (c *Creature) MaxHealth() int32 {
	if c.player != nil {
		return c.player.maxHealth()
	}
	return c.healthMax
}

// BaseMaxHealth returns the unmodified hit point limit.
func (c *Creature) BaseMaxHealth() int32 { return c.healthMax }

// Mana returns the creature's current mana.
func (c *Creature) Mana() int32 { return c.mana }

// MaxMana returns the creature's mana limit.
func (c *Creature) MaxMana() int32 {
	if c.player != nil {
		return c.player.maxMana()
	}
	return c.manaMax
}

// BaseMaxMana returns the unmodified mana limit.
func (c *Creature) BaseMaxMana() int32 { return c.manaMax }

// CurrentOutfit returns the outfit currently visible on the creature.
func (c *Creature) CurrentOutfit() enums.Outfit { return c.currentOutfit }

// DefaultOutfit returns the outfit restored when a temporary outfit ends.
func (c *Creature) DefaultOutfit() enums.Outfit { return c.defaultOutfit }

// Speed returns the creature's current movement speed.
func (c *Creature) Speed() int32 { return int32(c.baseSpeed) + c.varSpeed }

// BaseSpeed returns the creature's movement speed before adjustments.
func (c *Creature) BaseSpeed() uint32 { return c.baseSpeed }

// StepSpeed returns the speed used to calculate step timing.
func (c *Creature) StepSpeed() int32 {
	s := c.Speed()
	if c.player != nil {
		if s > SPEED_MAX {
			return SPEED_MAX
		}
		if s < SPEED_MIN {
			return SPEED_MIN
		}
	}
	return s
}

// CreatureLight returns the creature's current light.
func (c *Creature) CreatureLight() enums.LightInfo {
	if c.player != nil && c.internalLight.Level <= c.player.itemsLight.Level {
		return c.player.itemsLight
	}
	return c.internalLight
}

// SpeakType returns the creature's speech class.
func (c *Creature) SpeakType() enums.SpeakClasses { return c.speakType }

// Skull returns the creature's skull marker.
func (c *Creature) Skull() enums.Skulls {
	if c.player != nil && (c.player.HasFlag(enums.PlayerFlag_NotGainInFight) || c.player.HasCustomFlag(enums.PlayerCustomFlag_NotGainSkull)) {
		return enums.SKULL_NONE
	}
	return c.skull
}

// Shield returns the creature's party shield marker.
func (c *Creature) Shield() enums.PartyShields { return c.partyShield }

// Emblem returns the creature's guild emblem marker.
func (c *Creature) Emblem() enums.GuildEmblems { return c.guildEmblem }

// Publish the shield even when its value is unchanged.
func (g *Game) SetCreaturePartyShield(c *Creature, shield enums.PartyShields) {
	g.assertOnQueue("SetCreaturePartyShield")
	c.partyShield = shield
	g.creatureClients(c, func(client MapCreatureClient) { client.SendCreatureShield(c) })
}

// Store the skull before notifying spectators.
func (g *Game) SetCreatureSkullType(c *Creature, skull enums.Skulls) {
	g.assertOnQueue("SetCreatureSkullType")
	c.skull = skull
	g.updateCreatureSkull(c)
}

// NoMove reports whether the creature's own movement is disabled.
func (c *Creature) NoMove() bool { return c.cannotMove }

// MasterPosition returns the creature's assigned home coordinates.
func (c *Creature) MasterPosition() position.Position { return c.masterPos }

// LastPosition returns the creature's previous map coordinates.
func (c *Creature) LastPosition() position.Position { return c.lastPos }

// IsInvisible reports whether the creature has an invisibility condition.
func (c *Creature) IsInvisible() bool {
	return c.hasCondition(conditionInvisible, anyConditionSubID, false)
}

// IsGhost reports whether the creature is in ghost mode.
func (c *Creature) IsGhost() bool {
	return c.player != nil && (c.player.HasFlag(enums.PlayerFlag_CannotBeSeen) || c.HasCondition(conditionGamemaster, 0))
}

// A finite end may be negative on a pre-epoch clock. Only zero represents no end.
func (c *Creature) ghostState() (permanent bool, until int64) {
	if c.player == nil {
		return false, 0
	}
	if c.player.HasFlag(enums.PlayerFlag_CannotBeSeen) {
		return true, 0
	}
	if c.conditionSuppressions&conditionGamemaster != 0 {
		return false, 0
	}
	var found bool
	for _, a := range c.conditions {
		if a.Type != conditionGamemaster || a.SubID != 0 {
			continue
		}
		end := a.endTime() // A permanent merged condition can still hold its old finite end.
		if end == 0 {
			return true, 0
		}
		if !found || end > until {
			until, found = end, true
		}
	}
	return false, until
}

// IsWalkable reports whether the creature lets others pass through its tile.
func (c *Creature) IsWalkable() bool {
	if c.npc != nil {
		return c.npc.def.Walkable()
	}
	if c.monster != nil {
		return c.monster.typ().IsWalkable
	}
	return c.player != nil && c.player.HasCustomFlag(enums.PlayerCustomFlag_IsWalkable)
}

// Storage returns the creature's value for the specified storage key.
func (c *Creature) Storage(key uint32) (string, bool) {
	v, ok := c.storage[key]
	return v, ok
}

// Events returns the script events registered on the creature.
func (c *Creature) Events() []string { return append([]string(nil), c.events...) }

// CanSeeCreature reports whether ghost and invisibility rules let this creature see another.
func (c *Creature) CanSeeCreature(o *Creature) bool {
	if o == c {
		return true
	}
	if c.player != nil {
		if op := o.player; op != nil {
			return !op.IsGhost() || c.player.GhostAccess() >= op.GhostAccess()
		}
		return !o.IsInvisible() || c.player.HasFlag(enums.PlayerFlag_CanSenseInvisibility)
	}
	return !o.IsGhost() && (c.npc != nil || !o.IsInvisible() || c.monster != nil && c.isImmuneCondition(conditionInvisible))
}

// CanWalkthrough reports whether this creature may walk through another.
func (c *Creature) CanWalkthrough(o *Creature) bool {
	if o == c {
		return true
	}
	p := c.player
	if p == nil {
		if master := o.master; master != nil && master != c && c.CanWalkthrough(master) {
			return true
		}
		return o.IsGhost() || o.IsWalkable() ||
			(c.master != nil && c.master != o && c.master.CanWalkthrough(o))
	}
	if p.HasCustomFlag(enums.PlayerCustomFlag_CanWalkthrough) || o.IsWalkable() ||
		(o.master != nil && o.master != c && c.CanWalkthrough(o.master)) {
		return true
	}
	op := o.player
	if op == nil {
		return false
	}
	// Optional PvP, protection zones and protected levels still require a stackable ground tile.
	// PROTECTION_LEVEL is read as int32 and converted to uint32.
	if tile := op.tile; tile != nil && tile.ground != nil && op.g.Items.Get(int32(tile.ground.ID)).WalkStack {
		attackable := op.vocation == nil || op.vocation.Attackable
		if ((op.g.worldType == WORLDTYPE_OPTIONAL && !op.isEnemy(p, true) && attackable) || tile.HasFlag(TILESTATE_PROTECTIONZONE) ||
			(attackable && op.level < uint32(op.g.cfgNum(config.ProtectionLevel)))) &&
			(!op.HasCustomFlag(enums.PlayerCustomFlag_GamemasterPrivileges) || op.Access() <= p.Access()) {
			return true
		}
	}
	return (op.IsGhost() && p.GhostAccess() < op.GhostAccess()) || (c.IsGhost() && p.GhostAccess() > op.GhostAccess())
}

// SkullType returns the observed creature's skull as seen by c.
func (c *Creature) SkullType(o *Creature) enums.Skulls {
	skull := o.Skull()
	if c.player != nil && o.player != nil {
		if c.g.WorldType() != WORLDTYPE_OPEN {
			return enums.SKULL_NONE
		}
		if c.skull != enums.SKULL_NONE && skull < enums.SKULL_RED && o.player.hasAttacked(c.id) && !o.player.isEnemy(c.player, false) {
			return enums.SKULL_YELLOW
		}
		if skull == enums.SKULL_NONE && (c.player.isPartner(o.player) || c.player.isAlly(o.player)) {
			return enums.SKULL_GREEN
		}
	}
	return skull
}

// PartyShield returns the party shield this creature sees for the other creature.
func (c *Creature) PartyShield(o *Creature) enums.PartyShields {
	if c.player != nil && o.player != nil {
		return c.player.partyShieldFor(o.player)
	}
	return o.partyShield
}

// GuildEmblem returns the guild emblem this creature sees for the other creature.
func (c *Creature) GuildEmblem(o *Creature) enums.GuildEmblems {
	if c.player != nil {
		return c.player.GuildEmblemFor(o)
	}
	return o.guildEmblem
}
