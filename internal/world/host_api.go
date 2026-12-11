// SPDX-License-Identifier: GPL-3.0-or-later

package world

import (
	"log"
	"sort"

	"github.com/bitebait/otz/internal/config"
	"github.com/bitebait/otz/internal/datapack"
	"github.com/bitebait/otz/internal/enums"
	"github.com/bitebait/otz/internal/persist"
	"github.com/bitebait/otz/internal/position"
	"github.com/bitebait/otz/internal/tools"
)

// PlayerByNameWildcard resolves an online player's name with wildcard matching.
func (g *Game) PlayerByNameWildcard(name string) (*Player, enums.ReturnValue) {
	return g.PlayerByNameWildcardFrom(name, tools.NameSourceInternal)
}

// PlayerByNameWildcardFrom resolves an online player selector using its origin.
func (g *Game) PlayerByNameWildcardFrom(name string, source tools.NameSource) (*Player, enums.ReturnValue) {
	g.assertOnQueue("PlayerByNameWildcard")
	var p *Player
	var status tools.NameStatus
	if len(name) > 0 && (name[len(name)-1] == '~' || name[len(name)-1] == '*') {
		p, status = g.resolveOnlinePrefix(name[:len(name)-1], source)
	} else {
		p, status = g.resolveOnlineName(name, source, nil)
	}
	switch status {
	case tools.NameFound:
		return p, enums.RET_NOERROR
	case tools.NameAmbiguous:
		return nil, enums.RET_NAMEISTOOAMBIGUOUS
	default:
		return nil, enums.RET_PLAYERWITHTHISNAMEISNOTONLINE
	}
}

// CreatureByName looks up a creature by name.
func (g *Game) CreatureByName(name string) *Creature {
	return g.CreatureByNameFrom(name, tools.NameSourceInternal)
}

// CreatureByNameFrom applies player name resolution while retaining ordinary creature lookup.
func (g *Game) CreatureByNameFrom(name string, source tools.NameSource) *Creature {
	g.assertOnQueue("CreatureByName")
	if name == "" {
		return nil
	}
	var creature *Creature
	for _, c := range g.creatures {
		if !c.removed && c.player == nil && equalFoldASCII(c.name, name) &&
			(creature == nil || c.autoID < creature.autoID) {
			creature = c
		}
	}
	if p, status := g.resolveOnlineName(name, source, nil); status == tools.NameFound {
		if creature == nil || p.autoID < creature.autoID {
			return &p.Creature
		}
	}
	return creature
}

// PlayerGUIDByName resolves a character name to its persistent identifier.
func (g *Game) PlayerGUIDByName(name string, multiworld bool) (uint32, bool) {
	return g.PlayerGUIDByNameFrom(name, multiworld, tools.NameSourceInternal)
}

// PlayerGUIDByNameFrom resolves a player selector in the requested world scope.
func (g *Game) PlayerGUIDByNameFrom(name string, multiworld bool, source tools.NameSource) (uint32, bool) {
	g.assertOnQueue("PlayerGUIDByName")
	p, status := g.resolveOnlineName(name, source, nil)
	if _, ok := g.Directory.(persist.PlayerNameResolver); !ok {
		if status == tools.NameFound {
			return p.guid, true
		}
		if status != tools.NameAbsent {
			return 0, false
		}
	}
	// An exact stored name is unique. A non-ASCII Latin-1 selector can also match another spelling offline.
	if status == tools.NameFound && p.name == name && (source != tools.NameSourceLatin1 || isASCIIName(name)) {
		return p.guid, true
	}
	hit, status, err := g.resolveDirectoryName(name, source, multiworld)
	if err != nil || status != tools.NameFound {
		return 0, false
	}
	return hit.GUID, true
}

// NameByGUID looks up the character name for a persistent player identifier.
func (g *Game) NameByGUID(guid uint32, multiworld bool) (string, bool) {
	g.assertOnQueue("NameByGUID")
	if g.Directory == nil {
		return "", false
	}
	return g.Directory.GetNameByGUID(guid, multiworld)
}

// IPByName returns the stored address for the named character.
func (g *Game) IPByName(name string) uint32 {
	g.assertOnQueue("IPByName")
	if p := g.PlayerByName(name); p != nil {
		return p.IP()
	}
	if g.Directory == nil {
		return 0
	}
	if lookup, ok := g.Directory.(persist.PlayerAccountLookup); ok {
		guid, _, found := g.Directory.GetGUIDByName(name, true)
		if !found {
			return 0
		}
		return lookup.GetLastIPByGUID(guid)
	}
	return g.Directory.GetLastIPByName(name)
}

// AccountIDByName resolves a character name to its account identifier.
func (g *Game) AccountIDByName(name string) uint32 {
	g.assertOnQueue("AccountIDByName")
	if p := g.PlayerByName(name); p != nil {
		return p.accountID
	}
	return g.offlineAccountIDByName(name)
}

func (g *Game) offlineAccountIDByName(name string) uint32 {
	if g.Accounts == nil {
		return 0
	}
	if lookup, ok := g.Accounts.(persist.PlayerAccountLookup); ok && g.Directory != nil {
		guid, _, found := g.Directory.GetGUIDByName(name, true)
		if !found {
			return 0
		}
		return lookup.GetAccountIDByGUID(guid)
	}
	return g.Accounts.GetAccountIDByName(name)
}

// AccountIDByAccount resolves an account name to its identifier.
func (g *Game) AccountIDByAccount(account string) uint32 {
	g.assertOnQueue("AccountIDByAccount")
	if g.Accounts == nil {
		return 0
	}
	if id, ok := g.Accounts.GetAccountID(account); ok {
		return id
	}
	return 0
}

// The account and online player may have different balances. Update the player only after persisting the account.
func (g *Game) AddPremiumDays(p *Player, days int32) {
	g.assertOnQueue("AddPremiumDays")
	if p.premiumDays >= 65535 {
		return
	}
	if g.Accounts != nil {
		acc := g.Accounts.LoadAccount(p.accountID, false)
		acc.PremiumDays = uint32(min(65534, max(0, int64(acc.PremiumDays)+int64(days))))
		if acc.Number != p.accountID || !g.Accounts.SaveAccount(acc) {
			g.warn("AddPremiumDays: account update failed")
			return
		}
	}
	p.premiumDays = int32(min(65534, max(0, int64(p.premiumDays)+int64(days))))
}

// Money totals the coins held by the player.
func (p *Player) Money() uint64 { return p.g.getMoney(cyl{p: p}) }

// AddMoney puts the requested value of coins into the player's possession.
func (g *Game) AddMoney(p *Player, money int64) {
	g.assertOnQueue("AddMoney")
	g.addMoney(cyl{p: p}, money, 0)
}

// RemoveMoney attempts to pay the requested amount from the player's coins.
func (g *Game) RemoveMoney(p *Player, money int64) bool {
	g.assertOnQueue("RemoveMoney")
	return g.removeMoney(cyl{p: p}, money, 0)
}

// ClosestFreeTile looks for a nearby tile the creature can occupy.
func (g *Game) ClosestFreeTile(c *Creature, pos position.Position, extended, ignoreHouse bool) (position.Position, bool) {
	g.assertOnQueue("ClosestFreeTile")
	if c == nil {
		return position.Position{}, false
	}
	to := g.getClosestFreeTile(c, pos, extended, ignoreHouse)
	return to, to.X != 0
}

// ChangeOutfit requests a player outfit change subject to outfit rules.
func (g *Game) ChangeOutfit(c *Creature, o enums.Outfit) {
	g.assertOnQueue("ChangeOutfit")
	if p := c.player; p != nil {
		p.changeOutfit(o, false)
	} else {
		c.defaultOutfit = o
	}
	if !c.HasCondition(conditionOutfit, 1) {
		g.internalCreatureChangeOutfit(c, o, false)
	}
}

func (p *Player) changeOutfit(o enums.Outfit, checkList bool) bool {
	outfits := p.g.Outfits
	var id uint32
	if outfits != nil {
		id = outfits.OutfitID(uint32(o.LookType))
	}
	if checkList && (outfits == nil || !p.requestedOutfit || !p.canWearOutfit(id, uint32(o.LookAddons))) {
		return false
	}
	p.requestedOutfit = false
	if outfits != nil && p.outfitAttributes {
		p.applyOutfitAttributes(outfits.OutfitID(uint32(p.defaultOutfit.LookType)), true)
	}
	p.defaultOutfit = o
	p.outfitAttributes = p.applyOutfitAttributes(id, false)
	return true
}

func (g *Game) illusion(c *Creature, o enums.Outfit, ticks int32) enums.ReturnValue {
	c.addCondition(ConditionSpec{Type: conditionOutfit, ID: enums.CONDITIONID_COMBAT, Ticks: ticks, Outfits: []enums.Outfit{o}})
	return enums.RET_NOERROR
}

// SetCreatureOutfit applies a creature outfit, optionally with a time limit.
func (g *Game) SetCreatureOutfit(c *Creature, outfit enums.Outfit, durationMS int32) bool {
	g.assertOnQueue("SetCreatureOutfit")
	return g.illusion(c, outfit, durationMS) == enums.RET_NOERROR
}

// Lua accepts a uint32 item ID, looks it up as int32 and stores the outfit sprite as uint16.
// Duration is signed milliseconds.
func (g *Game) IllusionItem(c *Creature, itemID uint32, ticks int32) enums.ReturnValue {
	g.assertOnQueue("IllusionItem")
	if g.Items.Get(int32(itemID)).ID == 0 {
		return enums.RET_NOTPOSSIBLE
	}
	return g.illusion(c, enums.Outfit{LookTypeEx: uint16(itemID)}, ticks)
}

// IllusionMonster temporarily gives a creature the appearance of the named monster.
func (g *Game) IllusionMonster(c *Creature, name string, ticks int32) enums.ReturnValue {
	g.assertOnQueue("IllusionMonster")
	var mt *datapack.MonsterType
	if g.Monsters != nil {
		mt = g.Monsters.Get(name)
	}
	if mt == nil {
		return enums.RET_CREATUREDOESNOTEXIST
	}
	if p := c.player; p != nil && !p.HasFlag(enums.PlayerFlag_CanIllusionAll) && !mt.IsIllusionable {
		return enums.RET_NOTPOSSIBLE
	}
	return g.illusion(c, mt.Outfit, ticks)
}

// PlaceSummon creates a creature under the player's control and places it on the map.
func (g *Game) PlaceSummon(c *Creature, name string) enums.ReturnValue {
	g.assertOnQueue("PlaceSummon")
	if g.MonsterSummoner != nil {
		return g.MonsterSummoner(c, name)
	}
	return g.placeMonsterSummon(c, name, true)
}

// An unknown group resolves to the default instead of returning nil.
func (g *Game) Group(id uint32) *datapack.Group {
	if g.Groups == nil {
		return &datapack.Group{}
	}
	if grp, ok := g.Groups.Lookup(id); ok {
		return grp
	}
	log.Printf("[Warning - Groups::getGroup] Group %d not found.", id)
	return g.Groups.Get(id)
}

// Vocation looks up the loaded vocation definition by ID.
func (g *Game) Vocation(id uint32) *datapack.Vocation {
	if g.Vocations == nil {
		return nil
	}
	if v, ok := g.Vocations.Lookup(id); ok {
		return v
	}
	log.Printf("[Warning - Vocations::getVocation] Vocation %d not found.", id)
	return g.Vocations.Get(id)
}

// MonsterType looks up the loaded monster definition by name.
func (g *Game) MonsterType(name string) (*datapack.MonsterType, bool) {
	if g.Monsters == nil {
		return nil, false
	}
	mt := g.Monsters.Get(name)
	return mt, mt != nil
}

// Item lookup begins at ID 100 and stops at the first gap.
func (g *Game) ItemIDByName(name string) (uint16, bool) {
	id := g.Items.IDByName(name)
	if id < 0 {
		return 0, false
	}
	return uint16(id), true
}

// Waypoint resolves a named waypoint to a map position.
func (g *Game) Waypoint(name string) (position.Position, bool) {
	if wp := g.Map.Waypoints.ByName(name); wp != nil {
		return wp.Pos, true
	}
	return position.Position{}, false
}

// Iterate waypoint names in byte order.
func (g *Game) Waypoints() []Waypoint {
	names := g.Map.Waypoints.Names()
	out := make([]Waypoint, 0, len(names))
	for _, n := range names {
		out = append(out, *g.Map.Waypoints.ByName(n))
	}
	return out
}

// Stage entries are float32, multiplied by a float64 divider.
func (g *Game) ExperienceStage(level uint32, divider float64) float64 {
	g.assertOnQueue("ExperienceStage")
	if !g.cfgBool(config.ExperienceStages) {
		return g.cfgDouble(config.RateExperience) * divider
	}
	if g.Stages == nil {
		g.noteStageZero(level)
		return 0
	}
	at := level
	if last := g.Stages.LastStageLevel(); last != 0 && level >= last {
		at = last
	}
	if g.Stages.Multiplier(int32(at)) == 0 { // Exact stage keys are uint32. Ranges use int32.
		g.noteStageZero(at)
	}
	return g.Stages.ExperienceStage(level, divider)
}

func (g *Game) noteStageZero(level uint32) {
	if g.stageZeros == nil {
		g.stageZeros = map[uint32]struct{}{}
	}
	g.stageZeros[level] = struct{}{}
}

// StageZeroLevels returns level boundaries where experience stages disable gains.
func (g *Game) StageZeroLevels() []uint32 {
	out := make([]uint32, 0, len(g.stageZeros))
	for l := range g.stageZeros {
		out = append(out, l)
	}
	sort.Slice(out, func(i, j int) bool { return out[i] < out[j] })
	return out
}

// AnimatedText sends floating text to spectators near a map position.
func (g *Game) AnimatedText(pos position.Position, text string, color uint8, to *Creature) {
	g.assertOnQueue("AnimatedText")
	if to != nil {
		if p := to.player; p != nil && p.CanSee(pos) {
			sendMapToCast(p, mapAnimatedText{pos: pos, color: color, text: text}, sendMapAnimatedText)
		}
		return
	}
	g.animatedText(pos, enums.Color(color), text)
}

// DistanceShoot sends a projectile effect between two positions.
func (g *Game) DistanceShoot(from, to position.Position, effect uint8, rcpt *Creature) {
	g.assertOnQueue("DistanceShoot")
	if rcpt != nil {
		if p := rcpt.player; p != nil {
			sendMapToCast(p, mapDistanceShoot{from: from, to: to, effect: effect}, sendMapDistanceShoot)
		}
		return
	}
	g.sendDistanceEffect(from, to, effect)
}

// The unsigned Lua range arguments become int32 before the spectator query.
func (g *Game) Spectators(pos position.Position, rangeX, rangeY int32, multifloor bool) []*Creature {
	g.assertOnQueue("Spectators")
	var list []*Creature
	g.getSpectators(&list, pos, false, multifloor, rangeX, rangeX, rangeY, rangeY)
	return list
}

// CleanTile attempts to remove eligible items and reports whether the tile exists.
func (g *Game) CleanTile(pos position.Position, force bool) bool {
	g.assertOnQueue("CleanTile")
	tile := g.Map.TileAt(pos)
	if tile == nil {
		return false
	}
	for i := int32(tile.ThingCount()) - 1; i >= 1; i-- {
		if it, _ := tile.GetThing(uint32(i)); it != nil && (!it.IsLoadedFromMap() || force) {
			g.internalRemoveItem(it, -1)
		}
	}
	return true
}

// The second result reports whether the item acquired a parent. It stays false if the item merged into a stack.
func (g *Game) TileAddItem(pos position.Position, it *Item) (enums.ReturnValue, bool) {
	g.assertOnQueue("TileAddItem")
	tile := g.Map.TileAt(pos)
	if tile == nil || it == nil {
		return enums.RET_NOTPOSSIBLE, false
	}
	var remainder uint32
	var stack *Item
	ret := g.internalAddItem(cyl{t: tile}, it, indexWhereever, 0, &remainder, &stack)
	return ret, hasParent(it)
}

// Relocate moves selected items and creatures from one tile to another.
func (g *Game) Relocate(from, to position.Position, creatures, unmovable bool) bool {
	g.assertOnQueue("Relocate")
	fromTile, toTile := g.Map.TileAt(from), g.Map.TileAt(to)
	if fromTile == nil || toTile == nil {
		return false
	}
	if fromTile == toTile {
		return true
	}
	for i := int(fromTile.ThingCount()) - 1; i >= 0; i-- {
		it, c := fromTile.GetThing(uint32(i))
		switch {
		case it != nil:
			ty := it.Type()
			if !ty.IsGroundTile() && !ty.AlwaysOnTop && !it.IsMagicField() {
				var flags uint32
				if unmovable {
					flags = FLAG_IGNORENOTMOVEABLE
				}
				g.internalTeleport(nil, it, to, true, flags, true)
			}
		case creatures && c != nil:
			g.internalTeleport(c, nil, to, false, FLAG_NOLIMIT, true)
		}
	}
	return true
}
