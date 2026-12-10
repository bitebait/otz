// SPDX-License-Identifier: GPL-3.0-or-later

package world

import (
	"slices"
	"sync"

	"github.com/bitebait/otz/internal/enums"
	"github.com/bitebait/otz/internal/items"
	"github.com/bitebait/otz/internal/position"
)

func (g *Game) placeOnMap(c *Creature, center position.Position, forced bool) bool {
	return g.placeOnMapExtended(c, center, false, forced)
}

func (g *Game) placeOnMapExtended(c *Creature, center position.Position, extended, forced bool) bool {
	found, placeInPz := false, false
	tile := g.Map.TileAt(center)
	if tile != nil {
		placeInPz = tile.HasFlag(TILESTATE_PROTECTIONZONE)
		flags := FLAG_IGNOREBLOCKITEM
		if c.player != nil && c.player.IsAccountManager() {
			flags |= FLAG_IGNOREBLOCKCREATURE
		}
		ret := tile.queryAddCreature(c, flags)
		if forced || ret == enums.RET_NOERROR || ret == enums.RET_PLAYERISNOTINVITED {
			found = true
		}
	}

	rel := [][2]int32{{-1, -1}, {-1, 0}, {-1, 1}, {0, -1}, {0, 1}, {1, -1}, {1, 0}, {1, 1}}
	// Extended placement shuffles the four two-step offsets first, then only the suffix [8:12].
	start := 0
	if extended {
		outer := [][2]int32{{-2, 0}, {0, -2}, {0, 2}, {2, 0}}
		g.randShuffle(len(outer), func(i, j int) { outer[i], outer[j] = outer[j], outer[i] })
		rel = append(outer, rel...)
		start = 8
	}
	tail := rel[start:]
	g.randShuffle(len(tail), func(i, j int) { tail[i], tail[j] = tail[j], tail[i] })
	for _, r := range rel {
		if found {
			break
		}
		try := position.New(uint16(int32(center.X)+r[0]), uint16(int32(center.Y)+r[1]), center.Z)
		tile = g.Map.TileAt(try)
		if tile == nil || (placeInPz && !tile.HasFlag(TILESTATE_PROTECTIONZONE)) {
			continue
		}
		if tile.queryAddCreature(c, 0) == enums.RET_NOERROR && (!extended || g.isSightClear(center, try, false)) {
			found = true
		}
	}
	if !found {
		return false
	}

	var flags uint32
	dest := tile.queryDestination(g, c, &flags)
	if dest == nullTile {
		return false
	}
	dest.addCreature(c)
	g.leafAdd(c, dest.pos)
	return true
}

func (g *Game) internalPlaceCreature(c *Creature, pos position.Position, forced bool) bool {
	return g.internalPlaceCreatureExtended(c, pos, false, forced)
}

func (g *Game) internalPlaceCreatureExtended(c *Creature, pos position.Position, extended, forced bool) bool {
	if c.tile != nil {
		return false
	}
	if !g.placeOnMapExtended(c, pos, extended, forced) {
		return false
	}
	c.removed = false
	c.setID()
	g.creatures[c.id] = c
	if c.player != nil {
		c.player.addList()
	}
	if c.npc != nil {
		g.npcs = append(g.npcs, c.npc)
		g.updateNPCCount()
	}
	if c.monster != nil {
		g.setMonsterCount(1)
	}
	return true
}

func (g *Game) placeCreature(c *Creature, pos position.Position, forced bool) bool {
	return g.placeCreatureExtended(c, pos, false, forced)
}

func (g *Game) placeCreatureExtended(c *Creature, pos position.Position, extended, forced bool) bool {
	if !g.internalPlaceCreatureExtended(c, pos, extended, forced) {
		return false
	}
	if p := c.player; p != nil {
		p.restoreConditions()
	}
	list := g.spectators(c.Position())
	for _, s := range list {
		if p := s.player; p != nil {
			p.sendCreatureAppear(c)
		}
	}
	for _, s := range list {
		s.onCreatureAppear(c)
		if s.npc != nil {
			g.npcAppear(s.npc, c)
		}
	}
	c.lastPos = pos
	tile := c.tile
	if g.Scripts != nil {
		g.Scripts.OnCreatureMove(nil, c, nil, tile, true)
	}
	if tile != nil {
		g.tileRedirect(nil, tile, c, nil, nil)
	}
	g.addCreatureCheck(c)
	return true
}

// Player removal requires a successful save before announcing the departure.
func (g *Game) removeCreature(c *Creature, displayEffect bool) bool {
	if c.IsRemoved() || c.tile == nil {
		return false
	}
	if p := c.player; p != nil {
		if !g.waitRentPlayer(p.guid, "") {
			return false
		}
		effectPos := p.Position()
		showEffect := displayEffect && !p.IsGhost()
		if !p.saveForLogout() {
			p.SendCancelMessage(enums.RET_NOTPOSSIBLE)
			return false
		}
		// Logout's visual effect precedes the removal packet after the save commits.
		if showEffect {
			g.addMagicEffect(effectPos, magicEffectPoff)
		}
		p.closeLogoutTradeAndParty()
		p.finishLogout()
		if p.client != nil {
			p.client.Disconnect()
		}
	}
	return g.removePlacedCreature(c)
}

func (g *Game) removePlacedCreature(c *Creature) bool {
	if n := c.npc; n != nil {
		if n.removing {
			return false
		}
		n.removing = true
		defer func() { n.removing = false }()
	}
	tile := c.tile
	list := g.spectators(tile.pos)

	// Clear spectator targets before removing the creature from the map and sending 0x6C.
	// The logout flag suppresses the Target lost message.
	for _, s := range list {
		if p := s.player; p != nil {
			p.internalCreatureDisappear(c, true)
		}
		if m := s.monster; m != nil {
			m.disappear(c)
		}
		if s.npc != nil {
			g.npcDisappear(s.npc, c)
		}
	}
	if c.IsRemoved() || c.tile == nil {
		return false
	}
	if c.tile != tile {
		tile = c.tile
		list = g.spectators(tile.pos)
	}

	oldStack := g.borrowCreatureStack()
	defer g.releaseCreatureStack(oldStack)
	for _, s := range list {
		if p := s.player; p != nil && p.CanSeeCreature(c) {
			*oldStack = append(*oldStack, tile.clientIndexOfCreature(p, c))
		}
	}

	if !tile.removeCreature(c) {
		return false
	}
	g.leafRemove(c, tile.pos)

	i := 0
	for _, s := range list {
		if s != c {
			s.monster.cacheWalkTile(tile)
		}
		p := s.player
		if p == nil || !p.CanSeeCreature(c) {
			continue
		}
		p.sendCreatureDisappear(c, uint32((*oldStack)[i]))
		i++
	}
	if tile.ThingCount() > 8 {
		g.onUpdateTile(tile)
	}
	if g.Scripts != nil {
		g.Scripts.OnCreatureMove(nil, c, tile, nil, false)
	}
	c.onRemovedCreature()
	if c.npc != nil {
		g.npcs = slices.DeleteFunc(g.npcs, func(n *NPC) bool { return n == c.npc })
		g.updateNPCCount()
	}
	if c.monster != nil {
		g.setMonsterCount(-1)
		g.monsterRemoved(c)
	}
	for _, summon := range c.Summons() {
		g.removeCreature(summon, false)
	}
	c.setMaster(nil)
	delete(g.creatures, c.id)
	g.removeCreatureCheck(c)
	c.cleanupRemovedCreature()
	// Discard the instance after removal callbacks.
	if n := c.npc; n != nil {
		clear(n.states)
		n.stateOrder, n.waiting = nil, nil
		n.responses, n.lists, n.voices = nil, nil, nil
		g.discardNPC(n)
	} else if p := c.player; p != nil {
		// An attached session retains the player until ReleaseClient.
		if p.client == nil {
			p.discard()
		}
	} else {
		g.releaseAutoID(c)
	}
	return true
}

func (g *Game) moveCreatureTile(actor, c *Creature, from, to *Tile, forceTeleport bool) {
	g.moveCreatureOnTrajectory(actor, c, from, to, forceTeleport, nil)
}

var movementSpectatorSets = sync.Pool{New: func() any { return make(map[*Creature]struct{}) }}

func (g *Game) borrowCreatureStack() *[]int32 {
	if stack, ok := g.creatureStackBuffers.Get().(*[]int32); ok {
		return stack
	}
	stack := make([]int32, 0, 512)
	return &stack
}

func (g *Game) releaseCreatureStack(stack *[]int32) {
	clear(*stack)
	*stack = (*stack)[:0]
	g.creatureStackBuffers.Put(stack)
}

func (g *Game) borrowMovementSpectators(from, to position.Position) *[]*Creature {
	list := g.borrowSpectators(from)
	fromCount := len(*list)
	g.getSpectators(list, to, false, true, 0, 0, 0, 0)
	all := *list
	if fromCount == 0 || fromCount == len(all) {
		return list
	}

	merged, destination := all[:fromCount], all[fromCount:]
	if !slices.Equal(merged, destination) {
		seen := movementSpectatorSets.Get().(map[*Creature]struct{})
		for _, c := range merged {
			seen[c] = struct{}{}
		}
		// Each query visits a creature once, so only the two views can overlap.
		for _, c := range destination {
			if _, duplicate := seen[c]; !duplicate {
				merged = append(merged, c)
			}
		}
		clear(seen)
		movementSpectatorSets.Put(seen)
	}
	clear(all[len(merged):])
	*list = merged
	return list
}

func (g *Game) moveCreatureOnTrajectory(actor, c *Creature, from, to *Tile, forceTeleport bool, active teleportTrajectory) {
	if g.sessionPlayerReserved(c.player) {
		return
	}
	spectators := g.borrowMovementSpectators(from.pos, to.pos)
	defer releaseSpectators(spectators)
	list := *spectators

	teleport := forceTeleport || to.ground == nil || !position.AreInRange3(1, 1, 0, from.pos, to.pos)

	oldStack := g.borrowCreatureStack()
	defer g.releaseCreatureStack(oldStack)
	for _, s := range list {
		if p := s.player; p != nil {
			*oldStack = append(*oldStack, from.clientIndexOfCreature(p, c))
		}
	}
	from.removeCreature(c)
	if leafKey(int32(from.pos.X), int32(from.pos.Y)) != leafKey(int32(to.pos.X), int32(to.pos.Y)) {
		g.leafRemove(c, from.pos)
		g.leafAdd(c, to.pos)
	}
	to.addCreature(c)

	if !teleport {
		if from.pos.Y > to.pos.Y {
			c.direction = position.NORTH
		} else if from.pos.Y < to.pos.Y {
			c.direction = position.SOUTH
		}
		if from.pos.X < to.pos.X {
			c.direction = position.EAST
		} else if from.pos.X > to.pos.X {
			c.direction = position.WEST
		}
	}

	i := 0
	for _, s := range list {
		if p := s.player; p != nil {
			p.sendCreatureMove(c, to, to.pos, from, from.pos, uint32((*oldStack)[i]), teleport)
			i++
		}
	}
	for _, s := range list {
		s.onCreatureMoveEvent(c, to, to.pos, from, from.pos, teleport)
		if s.npc != nil {
			g.npcMoveEvent(s.npc, c, from.pos, to.pos)
		}
	}
	if from.ThingCount() > 8 {
		g.onUpdateTile(from)
	}
	if g.Scripts != nil {
		g.Scripts.OnCreatureMove(actor, c, from, to, false)
	}
	if pl := c.player; pl != nil {
		pl.closeFarContainers()
	}
	if g.Scripts != nil {
		g.Scripts.OnCreatureMove(actor, c, from, to, true)
	}
	g.tileRedirect(actor, to, c, nil, active)
}

func (g *Game) internalMoveCreatureDir(c *Creature, dir position.Direction, flags uint32) enums.ReturnValue {
	cur := c.Position()
	from := c.tile
	dest := nextPosition(dir, cur)
	if dir < position.SOUTHWEST && c.player != nil {
		if cur.Z != 8 && from.hasHeight(3) {
			up := g.Map.TileAt(position.New(cur.X, cur.Y, cur.Z-1))
			if up == nil || (up.ground == nil && !up.hasProperty(BLOCKSOLID)) {
				if t := g.Map.TileAt(position.New(dest.X, dest.Y, dest.Z-1)); t != nil && t.ground != nil && !t.hasProperty(BLOCKSOLID) {
					flags |= FLAG_IGNOREBLOCKITEM | FLAG_IGNOREBLOCKCREATURE
					if !t.floorChange(items.ChangeNone) {
						dest.Z--
					}
				}
			}
		} else if cur.Z != 7 {
			t := g.Map.TileAt(dest)
			if t == nil || (t.ground == nil && !t.hasProperty(BLOCKSOLID)) {
				if below := g.Map.TileAt(position.New(dest.X, dest.Y, dest.Z+1)); below != nil && below.hasHeight(3) {
					flags |= FLAG_IGNOREBLOCKITEM | FLAG_IGNOREBLOCKCREATURE
					dest.Z++
				}
			}
		}
	}

	ret := enums.RET_NOTPOSSIBLE
	if to := g.Map.TileAt(dest); to != nil {
		ret = g.internalMoveCreatureTo(nil, c, from, to, flags, false)
	}
	if ret == enums.RET_NOERROR {
		return enums.RET_NOERROR
	}
	if p := c.player; p != nil {
		p.SendCancelMessage(ret)
		p.sendCancelWalk()
	}
	return ret
}

// MoveCreature attempts to move a creature in the supplied direction.
func (g *Game) MoveCreature(c *Creature, dir position.Direction, flags uint32) enums.ReturnValue {
	g.assertOnQueue("MoveCreature")
	if c == nil || c.tile == nil || c.IsRemoved() {
		return enums.RET_NOTPOSSIBLE
	}
	return g.internalMoveCreatureDir(c, dir, flags)
}

// TurnCreature changes the creature's facing and notifies spectators.
func (g *Game) TurnCreature(c *Creature, dir position.Direction) {
	g.assertOnQueue("TurnCreature")
	if c != nil && c.tile != nil && !c.IsRemoved() {
		g.internalCreatureTurn(c, dir)
	}
}

// TileQueryAdd returns the result of checking whether a creature or item can enter the tile.
func (g *Game) TileQueryAdd(pos position.Position, it *Item, c *Creature, flags uint32) enums.ReturnValue {
	g.assertOnQueue("TileQueryAdd")
	if tile := g.Map.TileAt(pos); tile != nil {
		if c != nil {
			return tile.queryAddCreature(c, flags)
		}
		if it != nil {
			return g.tileQueryAddItem(tile, it, flags)
		}
	}
	return enums.RET_NOTPOSSIBLE
}

func (g *Game) internalMoveCreatureTo(actor, c *Creature, from, to *Tile, flags uint32, forceTeleport bool) enums.ReturnValue {
	if g.sessionPlayerReserved(c.player) {
		return enums.RET_NOTPOSSIBLE
	}
	if ret := to.queryAddCreature(c, flags); ret != enums.RET_NOERROR {
		return ret
	}
	g.moveCreatureTile(actor, c, from, to, forceTeleport)
	if c.tile != to {
		return enums.RET_NOERROR
	}
	n := 0
	for {
		var tmp uint32 = flags
		sub := to.queryDestination(g, c, &tmp)
		if sub == to || sub == nullTile {
			break
		}
		g.moveCreatureTile(actor, c, to, sub, false)
		if c.tile != sub {
			break
		}
		to = sub
		flags = 0
		if n++; n >= MapMaxLayers {
			break
		}
	}
	return enums.RET_NOERROR
}

func (g *Game) internalCreatureTurn(c *Creature, dir position.Direction) bool {
	if g.Scripts != nil && !g.Scripts.OnDirection(c, dir) || c.direction == dir {
		return false
	}
	c.direction = dir
	list := g.spectators(c.Position())
	for _, s := range list {
		if p := s.player; p != nil {
			p.sendCreatureTurn(c)
		}
	}
	return true
}

func (g *Game) livePlayer(id uint32) *Player {
	p := g.PlayerByID(id)
	if p == nil || g.sessionPlayerReserved(p) {
		return nil
	}
	return p
}

// PlayerMove handles a single directional step from a player.
func (g *Game) PlayerMove(playerID uint32, dir position.Direction) {
	p := g.livePlayer(playerID)
	if p == nil {
		return
	}
	p.idleTime = 0
	if p.cannotMove {
		p.sendCancelWalk()
		return
	}
	p.startAutoWalk([]position.Direction{dir})
}

// PlayerAutoWalk begins the route supplied by the player's client.
func (g *Game) PlayerAutoWalk(playerID uint32, path []position.Direction) {
	p := g.livePlayer(playerID)
	if p == nil {
		return
	}
	p.idleTime = 0
	if p.HasCondition(conditionGamemaster, gamemasterTeleport) {
		pos := p.Position()
		for _, d := range path {
			pos = nextPosition(d, pos)
		}
		pos = g.getClosestFreeTile(&p.Creature, pos, true, false)
		if pos.X == 0 || pos.Y == 0 {
			p.sendCancelWalk()
			return
		}
		g.internalCreatureTurn(&p.Creature, getDirectionTo(p.Position(), pos, false))
		g.internalTeleport(&p.Creature, nil, pos, true, FLAG_NOLIMIT, true)
		return
	}
	p.startAutoWalk(path)
}

func getDirectionTo(pos1, pos2 position.Position, extended bool) position.Direction {
	direction := position.NORTH
	switch {
	case pos1.X > pos2.X:
		direction = position.WEST
		if extended {
			if pos1.Y > pos2.Y {
				direction = position.NORTHWEST
			} else if pos1.Y < pos2.Y {
				direction = position.SOUTHWEST
			}
		}
	case pos1.X < pos2.X:
		direction = position.EAST
		if extended {
			if pos1.Y > pos2.Y {
				direction = position.NORTHEAST
			} else if pos1.Y < pos2.Y {
				direction = position.SOUTHEAST
			}
		}
	default:
		if pos1.Y > pos2.Y {
			direction = position.NORTH
		} else if pos1.Y < pos2.Y {
			direction = position.SOUTH
		}
	}
	return direction
}

// PlayerStopAutoWalk cancels the player's current walking route.
func (g *Game) PlayerStopAutoWalk(playerID uint32) {
	if p := g.livePlayer(playerID); p != nil {
		p.cancelNextWalk = true
	}
}

// PlayerTurn handles a directional turn from the player's client.
func (g *Game) PlayerTurn(playerID uint32, dir position.Direction) {
	p := g.livePlayer(playerID)
	if p == nil {
		return
	}
	if g.internalCreatureTurn(&p.Creature, dir) {
		p.idleTime = 0
		return
	}
	if p.direction != dir || !p.HasCustomFlag(enums.PlayerCustomFlag_CanTurnhop) {
		return
	}
	to := nextPosition(dir, p.Position())
	tile := g.Map.TileAt(to)
	if tile == nil || tile.ground == nil {
		return
	}

	p.idleTime = 0
	rv := tile.queryAddCreature(&p.Creature, FLAG_IGNOREBLOCKITEM)
	if rv == enums.RET_NOTENOUGHROOM ||
		(rv == enums.RET_NOTPOSSIBLE && !p.HasCustomFlag(enums.PlayerCustomFlag_CanMoveAnywhere)) ||
		(rv == enums.RET_PLAYERISNOTINVITED && !p.HasFlag(enums.PlayerFlag_CanEditHouses)) {
		p.SendCancelMessage(rv)
		return
	}
	g.internalTeleport(&p.Creature, nil, to, false, FLAG_NOLIMIT, false)
}

// PlayerCancelAttackAndFollow clears the player's attack and follow targets.
func (g *Game) PlayerCancelAttackAndFollow(playerID uint32) {
	g.assertOnQueue("PlayerCancelAttackAndFollow")
	if p := g.livePlayer(playerID); p != nil {
		g.PlayerSetAttackedCreature(playerID, 0)
		g.PlayerFollow(playerID, 0)
		p.cancelNextWalk = true
	}
}

// PlayerReceivePing handles the player's incoming keepalive message.
func (g *Game) PlayerReceivePing(playerID uint32) {
	if p := g.livePlayer(playerID); p != nil {
		p.lastPong = g.now()
	}
}

func (g *Game) playersNamed(name string) []*Player {
	var out []*Player
	for _, p := range g.playerOrder {
		if !p.IsRemoved() && equalFoldASCII(p.name, name) {
			out = append(out, p)
		}
	}
	return out
}

func (g *Game) playersByAccount(acc uint32) []*Player {
	var out []*Player
	for _, p := range g.playerOrder {
		if !p.IsRemoved() && p.accountID == acc {
			out = append(out, p)
		}
	}
	return out
}

func nextPosition(d position.Direction, p position.Position) position.Position {
	switch d {
	case position.NORTH:
		p.Y--
	case position.SOUTH:
		p.Y++
	case position.WEST:
		p.X--
	case position.EAST:
		p.X++
	case position.SOUTHWEST:
		p.X--
		p.Y++
	case position.NORTHWEST:
		p.X--
		p.Y--
	case position.SOUTHEAST:
		p.X++
		p.Y++
	case position.NORTHEAST:
		p.X++
		p.Y--
	}
	return p
}

func equalFoldASCII(a, b string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := 0; i < len(a); i++ {
		x, y := a[i], b[i]
		if x >= 'A' && x <= 'Z' {
			x += 'a' - 'A'
		}
		if y >= 'A' && y <= 'Z' {
			y += 'a' - 'A'
		}
		if x != y {
			return false
		}
	}
	return true
}
