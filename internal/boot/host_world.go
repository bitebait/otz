// SPDX-License-Identifier: GPL-3.0-or-later

package boot

import (
	"time"

	"github.com/bitebait/otz/internal/config"
	"github.com/bitebait/otz/internal/datapack"
	"github.com/bitebait/otz/internal/dispatch"
	"github.com/bitebait/otz/internal/enums"
	"github.com/bitebait/otz/internal/position"
	"github.com/bitebait/otz/internal/script"
	"github.com/bitebait/otz/internal/tools"
	"github.com/bitebait/otz/internal/world"
)

// World state and administration.

// ExecuteRaid starts the named raid and reports whether it ran or was missing.
func (h host) ExecuteRaid(name string) (started, missing bool) { return h.s.Game.ExecuteRaid(name) }

// RefreshMap restores map state from the loaded reference tiles.
func (h host) RefreshMap() { h.s.Game.RefreshMap() }

// HighscoreString returns the formatted highscore for the requested skill.
func (h host) HighscoreString(skill uint16) (string, bool) { return h.s.Game.HighscoreString(skill) }

// SaveServer requests a world save and passes through the shallow selection.
func (h host) SaveServer(shallow bool) { h.s.Game.SaveServer(shallow) }

// CleanMap removes eligible items from the map and returns the count.
func (h host) CleanMap() uint32 { return h.s.Game.CleanMap() }

// GameState returns the server state used by game admission and scripts.
func (h host) GameState() world.GameState { return h.s.Game.GameState() }

// SetGameState transitions the game to the requested state.
func (h host) SetGameState(st world.GameState) { h.s.Game.SetGameState(st) }

// ReloadInfo queues the requested game subsystem reload.
func (h host) ReloadInfo(kind world.ReloadKind, pid uint32) { h.s.Game.ReloadInfo(kind, pid) }

// WorldUpTime returns the elapsed world uptime in whole seconds.
func (h host) WorldUpTime() uint32 { return h.s.Game.WorldUpTime() }

// WorldType returns the configured player combat mode.
func (h host) WorldType() uint8 { return uint8(h.s.Game.WorldType()) }

// SetWorldType changes the live player combat mode.
func (h host) SetWorldType(t uint8) { h.s.Game.SetWorldType(world.WorldType(t)) }

// TalkFunction runs a named native talk action with the supplied words and parameters.
func (h host) TalkFunction(name string, c script.Creature, words, param string) bool {
	return h.s.Game.TalkFunction(name, unwrapCreature(c), words, param)
}

// TalkFunctionFrom runs a native talk action with the origin of its parameter.
func (h host) TalkFunctionFrom(name string, c script.Creature, words, param string, source tools.NameSource) bool {
	return h.s.Game.TalkFunctionFrom(name, unwrapCreature(c), words, param, source)
}

// WorldLight returns the current ambient light visible to the game client.
func (h host) WorldLight() enums.LightInfo {
	if h.s.Game == nil {
		return enums.LightInfo{Level: 250, Color: 0xD7}
	}
	return h.s.Game.WorldLight()
}

// WorldCreatureCount counts the kind of creature selected by the script.
func (h host) WorldCreatureCount(kind uint32) uint32 {
	if h.s.Game == nil {
		return 0
	}
	return h.s.Game.WorldCreatureCount(kind)
}

// WorldTime returns the current minute of the in-game day.
func (h host) WorldTime() int32 {
	if h.s.Game == nil {
		return world.InitialWorldTime
	}
	return h.s.Game.WorldTime()
}

// Moderation exposes the persistent operations for script moderation.
func (h host) Moderation() script.ModerationStore { return h.s.Game.Moderation }

// Map access and movement.

// Tile looks up a tile at pos after the game has initialized.
func (h host) Tile(pos position.Position) *world.Tile {
	if h.s.Game == nil {
		return nil
	}
	return h.s.Game.Map.TileAt(pos)
}

// TileQueryAdd checks whether an item or creature may enter the tile.
func (h host) TileQueryAdd(pos position.Position, it *world.Item, c script.Creature, flags uint32) enums.ReturnValue {
	return h.s.Game.TileQueryAdd(pos, it, unwrapCreature(c), flags)
}

// MoveCreature attempts a directional step using the given movement flags.
func (h host) MoveCreature(c script.Creature, dir position.Direction, flags uint32) enums.ReturnValue {
	return h.s.Game.MoveCreature(unwrapCreature(c), dir, flags)
}

// TurnCreature changes direction and publishes the turn to spectators.
func (h host) TurnCreature(c script.Creature, dir position.Direction) {
	h.s.Game.TurnCreature(unwrapCreature(c), dir)
}

// TeleportThing moves an item or creature to the destination using the requested teleport mode.
func (h host) TeleportThing(creatureID uint32, it *world.Item, to position.Position, pushMove, fullTeleport bool) enums.ReturnValue {
	var c *world.Creature
	if creatureID != 0 {
		c = h.s.Game.CreatureByID(creatureID)
	}
	return h.s.Game.TeleportThing(c, it, to, pushMove, fullTeleport)
}

// InternalGetThing resolves the item or creature at a protocol stack position.
func (h host) InternalGetThing(pid uint32, pos position.Position, stackpos int32) (*world.Item, script.Creature) {
	it, c := h.s.Game.InternalGetThing(pid, pos, stackpos)
	return it, h.WrapCreature(c)
}

// Relocate moves items and optionally creatures between two tiles.
func (h host) Relocate(from, to position.Position, creatures, unmovable bool) bool {
	return h.s.Game.Relocate(from, to, creatures, unmovable)
}

// Temple resolves a town's fallback spawn position.
func (h host) Temple(townID uint32) (position.Position, bool) { return h.s.Game.Temple(townID) }

// ClosestFreeTile searches for a nearby destination suitable for the creature.
func (h host) ClosestFreeTile(c script.Creature, pos position.Position, extended, ignoreHouse bool) (position.Position, bool) {
	return h.s.Game.ClosestFreeTile(unwrapCreature(c), pos, extended, ignoreHouse)
}

// Waypoint looks up the map position attached to a name.
func (h host) Waypoint(name string) (position.Position, bool) { return h.s.Game.Waypoint(name) }

// Waypoints enumerates the named positions loaded in the game.
func (h host) Waypoints() []world.Waypoint { return h.s.Game.Waypoints() }

// AddWaypoint registers a named position for script lookup.
func (h host) AddWaypoint(name string, pos position.Position) { h.s.Game.AddWaypoint(name, pos) }

// CleanTile removes eligible items from one tile, with optional forced cleanup.
func (h host) CleanTile(pos position.Position, force bool) bool {
	return h.s.Game.CleanTile(pos, force)
}

// TileAddItem places an existing item on the supplied tile.
func (h host) TileAddItem(pos position.Position, it *world.Item) (enums.ReturnValue, bool) {
	return h.s.Game.TileAddItem(pos, it)
}

// CreaturePathTo returns the route to a position within the search limit.
func (h host) CreaturePathTo(c script.Creature, to position.Position, maxSearchDist int32) ([]position.Direction, bool) {
	return h.s.Game.CreaturePathTo(unwrapCreature(c), to, maxSearchDist)
}

// IsSightClear tests visibility between two positions with optional floor checking.
func (h host) IsSightClear(from, to position.Position, floorCheck bool) bool {
	if h.s.Game == nil {
		return !floorCheck || from.Z == to.Z
	}
	return h.s.Game.IsSightClear(from, to, floorCheck)
}

// PlayerFollowCreature changes the player's follow target.
func (h host) PlayerFollowCreature(playerID, targetID uint32) bool {
	return h.s.Game.PlayerFollowCreature(playerID, targetID)
}

// SearchString describes the direction and distance between two positions.
func (h host) SearchString(from, to position.Position, fromIsCreature, toIsCreature bool) string {
	return h.s.Game.SearchString(from, to, fromIsCreature, toIsCreature)
}

// World item operations.

// ItemHasProperty reports whether the item has the requested world property.
func (h host) ItemHasProperty(it *world.Item, prop world.ItemProperty) bool {
	return h.s.Game.ItemHasProperty(it, prop)
}

// PlayerItemByID searches inventory and optionally nested containers for a matching item.
func (h host) PlayerItemByID(p script.Player, id uint16, deep bool, subType int32) *world.Item {
	wp := unwrapPlayer(p)
	if wp == nil {
		return nil
	}
	return h.s.Game.FindItemOfType(wp, id, deep, subType)
}

// CanUse checks whether the player can use an item at the position.
func (h host) CanUse(pid uint32, pos position.Position) enums.ReturnValue {
	return h.s.Game.CanUse(pid, pos)
}

// CanUseFar checks ranged item use, optionally requiring line of sight.
func (h host) CanUseFar(pid uint32, pos position.Position, checkLineOfSight bool) enums.ReturnValue {
	return h.s.Game.CanUseFar(pid, pos, checkLineOfSight)
}

// TransformItem changes an item type or count and returns the resulting item.
func (h host) TransformItem(it *world.Item, id uint16, count int32) *world.Item {
	return h.s.Game.TransformItem(it, id, count)
}

// StartDecay schedules the existing item for normal world decay.
func (h host) StartDecay(it *world.Item) { h.s.Game.StartDecay(it) }

// RemoveItem removes some or all of an item stack through the world.
func (h host) RemoveItem(it *world.Item, count int32) enums.ReturnValue {
	return h.s.Game.RemoveItem(it, count)
}

// EquipItem runs the equipment checks or effects for the item and slot.
func (h host) EquipItem(pid uint32, it *world.Item, slot world.Slot, isCheck bool, w world.WieldReq) bool {
	return h.s.Game.EquipItem(pid, it, slot, isCheck, w)
}

// DeEquipItem runs the effects of removing equipment from the slot.
func (h host) DeEquipItem(pid uint32, it *world.Item, slot world.Slot, isRemoval bool) bool {
	return h.s.Game.DeEquipItem(pid, it, slot, isRemoval)
}

// CreateItemAt creates an item and attempts to place it at the destination.
func (h host) CreateItemAt(id uint16, count uint32, pos position.Position) (*world.Item, world.CreateItemResult) {
	return h.s.Game.CreateItemAt(id, count, pos)
}

// ItemOwner returns the player carrying the item, including items in nested containers.
func (h host) ItemOwner(item *world.Item) script.Player {
	if item == nil {
		return nil
	}
	if p := item.HoldingPlayer(); p != nil {
		return hPlayer{p}
	}
	return nil
}

// CreateItem creates an item from the catalog without placing it.
func (h host) CreateItem(id uint16, count uint16) *world.Item { return h.s.Game.CreateItem(id, count) }

// AddPlayerItem places the item in inventory or optionally on the map.
func (h host) AddPlayerItem(p script.Player, item *world.Item, canDropOnMap bool, slot world.Slot) (enums.ReturnValue, bool) {
	wp := unwrapPlayer(p)
	if wp == nil || item == nil {
		return enums.RET_NOTPOSSIBLE, false
	}
	return h.s.Game.AddPlayerItem(wp, item, canDropOnMap, slot)
}

// AddContainerItem attempts to insert the item into the target container.
func (h host) AddContainerItem(container, item *world.Item) (enums.ReturnValue, bool) {
	if container == nil || item == nil {
		return enums.RET_NOTPOSSIBLE, false
	}
	return h.s.Game.AddContainerItem(container, item)
}

// ItemIDByName resolves an item name to its catalog ID.
func (h host) ItemIDByName(name string) (uint16, bool) { return h.s.Game.ItemIDByName(name) }

// AddTeleport sets the teleport destination and adds it to the tile.
func (h host) AddTeleport(tile *world.Tile, teleport *world.Item, destination position.Position) (enums.ReturnValue, bool) {
	return h.s.Game.AddTeleport(tile, teleport, destination)
}

// ItemParent returns the containing item when the parent is an item container.
func (h host) ItemParent(item *world.Item) *world.Item { return h.s.Game.ItemParent(item) }

// ItemRaidUnref removes the association between an item and the raid that spawned it.
func (h host) ItemRaidUnref(item *world.Item) bool { return h.s.Game.ItemRaidUnref(item) }

// Appearance and visible effects.

// SetCreatureOutfit changes a creature's outfit for the requested duration in milliseconds.
func (h host) SetCreatureOutfit(c script.Creature, outfit enums.Outfit, durationMS int32) bool {
	return h.s.Game.SetCreatureOutfit(unwrapCreature(c), outfit, durationMS)
}

// SetHideHealth toggles visibility of the creature's health bar.
func (h host) SetHideHealth(c script.Creature, hide bool) {
	h.s.Game.SetHideHealth(unwrapCreature(c), hide)
}

// ChangeOutfit changes the creature's current appearance.
func (h host) ChangeOutfit(c script.Creature, o enums.Outfit) {
	if wc := unwrapCreature(c); wc != nil {
		h.s.Game.ChangeOutfit(wc, o)
	}
}

// IllusionItem widens the script uint16 item ID to uint32 for Spell::CreateIllusion.
func (h host) IllusionItem(c script.Creature, id uint16, time int32) enums.ReturnValue {
	return h.s.Game.IllusionItem(unwrapCreature(c), uint32(id), time)
}

// IllusionMonster applies the named monster's appearance for the requested duration.
func (h host) IllusionMonster(c script.Creature, name string, time int32) enums.ReturnValue {
	return h.s.Game.IllusionMonster(unwrapCreature(c), name, time)
}

// AddMagicEffect sends a magic effect to the selected creature or surrounding spectators.
func (h host) AddMagicEffect(pos position.Position, effect uint8, to script.Creature) {
	if to == nil {
		h.s.Game.AddMagicEffect(pos, effect)
		return
	}
	if p := unwrapPlayer(to.AsPlayer()); p != nil {
		p.SendMagicEffect(pos, effect)
	}
}

// SayAt sends speech from a creature, optionally using a target or explicit position.
func (h host) SayAt(cid uint32, class enums.SpeakClasses, text string, ghost bool, targetID uint32, pos *position.Position) bool {
	return h.s.Game.SayAt(cid, class, text, ghost, targetID, pos)
}

// AddCreatureSquare marks the target for the selected observer or nearby spectators.
func (h host) AddCreatureSquare(target script.Creature, color uint8, to script.Creature) {
	h.s.Game.AddCreatureSquare(unwrapCreature(target), color, unwrapCreature(to))
}

// AnimatedText sends floating text to the selected creature or nearby spectators.
func (h host) AnimatedText(pos position.Position, text string, color uint8, to script.Creature) {
	h.s.Game.AnimatedText(pos, text, color, unwrapCreature(to))
}

// DistanceShoot sends a projectile effect between positions to the selected audience.
func (h host) DistanceShoot(from, to position.Position, effect uint8, creature script.Creature) {
	h.s.Game.DistanceShoot(from, to, effect, unwrapCreature(creature))
}

// Monsters, spells and combat.

// CreateMonster creates a named monster with the requested placement options.
func (h host) CreateMonster(name string, pos position.Position, extend, force bool) (uint32, world.MonsterCreateResult) {
	return h.s.Game.CreateMonster(name, pos, extend, force)
}

// SummonSpell attempts to summon the named monster under the spell rules.
func (h host) SummonSpell(pid uint32, rules world.SpellRules, name string) bool {
	return h.s.Game.SummonSpell(pid, rules, name)
}

// ConvinceSpell attempts to make the creature at the position a summon.
func (h host) ConvinceSpell(pid uint32, rules world.SpellRules, pos position.Position) bool {
	return h.s.Game.ConvinceSpell(pid, rules, pos)
}

// ConvinceCreature transfers control of a creature to the requested master.
func (h host) ConvinceCreature(master, target script.Creature) bool {
	m, t := unwrapCreature(master), unwrapCreature(target)
	if m == nil || t == nil {
		return false
	}
	return h.s.Game.ConvinceCreature(m, t)
}

// ChallengeCreature attempts to redirect a creature's attack toward the challenger.
func (h host) ChallengeCreature(challenger, target script.Creature) bool {
	c, t := unwrapCreature(challenger), unwrapCreature(target)
	if c == nil || t == nil {
		return false
	}
	return h.s.Game.ChallengeCreature(c, t)
}

// MonsterCanThrowSpell checks range and any required line of sight before casting.
func (h host) MonsterCanThrowSpell(caster, target script.Creature, distance int32, checkLineOfSight bool) bool {
	c, t := unwrapCreature(caster), unwrapCreature(target)
	if c == nil || t == nil {
		return false
	}
	return h.s.Game.MonsterCanThrowSpell(c, t, distance, checkLineOfSight)
}

// MonsterSetTarget selects the specified creature as the monster's target.
func (h host) MonsterSetTarget(monster, target script.Creature) bool {
	return h.s.Game.MonsterSetTarget(unwrapCreature(monster), unwrapCreature(target))
}

// MonsterChangeTarget asks the monster to select another attack target.
func (h host) MonsterChangeTarget(monster script.Creature) bool {
	return h.s.Game.MonsterChangeTarget(unwrapCreature(monster))
}

// PlaceSummon places the named summon under the given creature's control.
func (h host) PlaceSummon(c script.Creature, name string) enums.ReturnValue {
	return h.s.Game.PlaceSummon(unwrapCreature(c), name)
}

// MonsterType looks up the data record defining a monster.
func (h host) MonsterType(name string) (*datapack.MonsterType, bool) {
	return h.s.Game.MonsterType(name)
}

// CheckInstantTarget resolves the target of an instant spell under the given rules.
func (h host) CheckInstantTarget(pid uint32, r world.SpellRules, param string, hasParam, allowDirection bool) (uint32, bool) {
	return h.s.Game.CheckInstantTarget(pid, r, param, hasParam, allowDirection)
}

// SearchPlayerSpell reports the named player's position through the tracking spell.
func (h host) SearchPlayerSpell(pid uint32, param string) bool {
	return h.s.Game.SearchPlayerSpell(pid, param)
}

// LevitateSpell attempts to move the caster between floors.
func (h host) LevitateSpell(pid uint32, param string) bool { return h.s.Game.LevitateSpell(pid, param) }

// IllusionSpell attempts to apply the named creature illusion to the caster.
func (h host) IllusionSpell(pid uint32, param string) bool { return h.s.Game.IllusionSpell(pid, param) }

// ChameleonSpell attempts to copy an item's appearance at the position.
func (h host) ChameleonSpell(pid uint32, pos position.Position) bool {
	return h.s.Game.ChameleonSpell(pid, pos)
}

// CheckSelfSpell validates a spell aimed at the caster.
func (h host) CheckSelfSpell(pid uint32, rules world.SpellRules) bool {
	return h.s.Game.CheckSelfSpell(pid, rules)
}

// PostSpell applies spell costs and exhaustion after a successful cast.
func (h host) PostSpell(pid uint32, rules world.SpellRules) {
	h.s.Game.PostSpell(pid, rules)
}

// SaySpell publishes the words spoken by a player casting a spell.
func (h host) SaySpell(pid uint32, class enums.SpeakClasses, text string, pos *position.Position) bool {
	return h.s.Game.SaySpell(pid, class, text, pos)
}

// CheckPositionSpell checks the position an instant spell would affect.
func (h host) CheckPositionSpell(pid uint32, rules world.SpellRules) (position.Position, bool) {
	return h.s.Game.CheckPositionSpell(pid, rules)
}

// CheckSpell applies the common requirements for casting an instant spell.
func (h host) CheckSpell(pid uint32, rules world.SpellRules) bool {
	return h.s.Game.CheckSpell(pid, rules)
}

// CheckRuneSpell validates rune use at the destination.
func (h host) CheckRuneSpell(pid uint32, rules world.SpellRules, to position.Position) bool {
	return h.s.Game.CheckRuneSpell(pid, rules, to)
}

// ConjureItem attempts to create the item described by the conjure spell.
func (h host) ConjureItem(pid uint32, rules world.SpellRules, spec world.ConjureSpec) bool {
	return h.s.Game.ConjureItem(pid, rules, spec)
}

// RemoveConditions clears the selected conditions from the creature.
func (h host) RemoveConditions(c script.Creature, onlyPersistent bool) {
	h.s.Game.RemoveConditions(unwrapCreature(c), onlyPersistent)
}

// DoCombat executes a configured combat action with its script variant.
func (h host) DoCombat(casterID uint32, c *world.Combat, v world.CombatVariant) bool {
	return h.s.Game.DoCombat(casterID, c, v)
}

// CombatHealth applies a health change to a single target through combat.
func (h host) CombatHealth(casterID, targetID uint32, min, max int32, p world.CombatParams) bool {
	return h.s.Game.CombatHealth(casterID, targetID, min, max, p)
}

// CombatAreaHealth applies health changes to targets in the affected area.
func (h host) CombatAreaHealth(casterID uint32, pos position.Position, a *world.CombatArea, min, max int32, p world.CombatParams) bool {
	return h.s.Game.CombatAreaHealth(casterID, pos, a, min, max, p)
}

// CombatMana applies a mana change to a single target through combat.
func (h host) CombatMana(casterID, targetID uint32, min, max int32, p world.CombatParams) bool {
	return h.s.Game.CombatMana(casterID, targetID, min, max, p)
}

// CombatCondition applies the combat condition to a single target.
func (h host) CombatCondition(casterID, targetID uint32, p world.CombatParams) bool {
	return h.s.Game.CombatCondition(casterID, targetID, p)
}

// CombatAreaCondition applies the combat condition across the affected area.
func (h host) CombatAreaCondition(casterID uint32, pos position.Position, a *world.CombatArea, p world.CombatParams) bool {
	return h.s.Game.CombatAreaCondition(casterID, pos, a, p)
}

// CombatAreaDispel removes the selected condition from targets in the affected area.
func (h host) CombatAreaDispel(casterID uint32, pos position.Position, a *world.CombatArea, p world.CombatParams) bool {
	return h.s.Game.CombatAreaDispel(casterID, pos, a, p)
}

// CombatDispel removes the selected condition from a single target.
func (h host) CombatDispel(casterID, targetID uint32, p world.CombatParams) bool {
	return h.s.Game.CombatDispel(casterID, targetID, p)
}

// ChangeSpeed applies a relative movement speed adjustment.
func (h host) ChangeSpeed(c script.Creature, delta int32) {
	h.s.Game.ChangeSpeed(unwrapCreature(c), delta)
}

// CreatureAddHealth adjusts health with the specified visual effect and color.
func (h host) CreatureAddHealth(c script.Creature, change int32, effect enums.MagicEffect, color enums.Color, force bool) {
	h.s.Game.CreatureAddHealth(unwrapCreature(c), change, effect, color, force)
}

// CreatureAddMana adjusts mana with the requested aggression handling.
func (h host) CreatureAddMana(c script.Creature, change int32, aggressive bool) {
	h.s.Game.CreatureAddMana(unwrapCreature(c), change, aggressive)
}

// CombatAreaMana applies mana changes to targets in the affected area.
func (h host) CombatAreaMana(casterID uint32, pos position.Position, a *world.CombatArea, min, max int32, p world.CombatParams) bool {
	return h.s.Game.CombatAreaMana(casterID, pos, a, min, max, p)
}

// StepInField applies the effects of stepping into the field.
func (h host) StepInField(creatureID uint32, field *world.Item, purposeful bool) {
	h.s.Game.StepInField(creatureID, field, purposeful)
}

// ApplyCondition applies the condition described by the script to a live creature.
func (h host) ApplyCondition(cid uint32, spec world.ConditionSpec) bool {
	return h.s.Game.ApplyCondition(cid, spec)
}

// RemoveCondition removes the matching condition type and sub-ID from a live creature.
func (h host) RemoveCondition(cid, typ, subID uint32) bool {
	return h.s.Game.RemoveCondition(cid, typ, subID)
}

// CheckTargetSpell validates the target selected by a targeted spell.
func (h host) CheckTargetSpell(pid uint32, rules world.SpellRules) (uint32, bool) {
	return h.s.Game.CheckTargetSpell(pid, rules)
}

type scheduler struct{ q *dispatch.Queue }

// AddEvent schedules a Lua timer and returns its dispatch event ID.
func (s scheduler) AddEvent(delayMS int64, fn func()) uint64 {
	return uint64(s.q.AddEvent(time.Duration(delayMS)*time.Millisecond, fn))
}

// StopEvent cancels the pending event for the supplied script timer ID.
func (s scheduler) StopEvent(id uint64) bool { return s.q.StopEvent(dispatch.EventID(id)) }

var _ script.Scheduler = scheduler{}

var (
	_ script.WorldQueryHost          = host{}
	_ script.TeleportItemHost        = host{}
	_ script.ItemRelationsHost       = host{}
	_ script.SearchStringHost        = host{}
	_ script.PlayerStateHost         = host{}
	_ script.ExperienceStageListHost = host{}
	_ script.CreaturePathHost        = host{}
	_ script.PlayerFollowHost        = host{}
)

type reloader struct{ s *Server }

var _ world.MonsterRaidReloader = reloader{}

func (r reloader) xmlDir() string {
	return r.s.ConfigHolder.Load().String(config.DataDirectory) + "XML/"
}

// Channels reloads the channel definitions from the active datapack.
func (r reloader) Channels() (*datapack.Channels, bool) {
	ch, warns, err := datapack.LoadChannels(r.xmlDir()+"channels.xml", r.s.Game.Vocations)
	r.s.printWarnings(warns)
	if ch == nil {
		ch = &datapack.Channels{}
	}
	r.s.Channels = ch
	return ch, err == nil
}

// Quests reloads the quest definitions from the active datapack.
func (r reloader) Quests() (*datapack.Quests, bool) {
	qs, warns, err := datapack.ReloadQuests(r.xmlDir()+"quests.xml", r.s.Game.Quests)
	r.s.printWarnings(warns)
	r.s.Quests = qs
	return qs, err == nil
}

// Stages reloads the experience scaling table from the active datapack.
func (r reloader) Stages() (*datapack.Stages, bool) {
	cfg := r.s.ConfigHolder.Load()
	if !cfg.Bool(config.ExperienceStages) {
		return nil, true
	}
	st, warns, err := datapack.LoadStages(r.xmlDir()+"stages.xml", true, cfg.Number(config.WorldId))
	r.s.printWarnings(warns)
	return st, err == nil
}

// Vocations reloads the vocation definitions from the active datapack.
func (r reloader) Vocations() (*datapack.Vocations, bool) {
	voc, warns, err := datapack.LoadVocations(r.xmlDir() + "vocations.xml")
	r.s.printWarnings(warns)
	if err != nil {
		return nil, false
	}
	r.s.Vocations = voc
	return voc, true
}
