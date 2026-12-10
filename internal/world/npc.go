// SPDX-License-Identifier: GPL-3.0-or-later

package world

import (
	"slices"
	"strings"

	"github.com/bitebait/otz/internal/datapack"
	"github.com/bitebait/otz/internal/enums"
	"github.com/bitebait/otz/internal/position"
)

// NPC holds the runtime state of a non-player character.
type NPC struct {
	Creature
	def                 *datapack.NpcType
	responses           []datapack.NpcResponse
	lists               []datapack.NpcItemList
	voices              []datapack.NpcVoice
	states              map[uint32]*npcInteraction
	stateOrder, waiting []uint32
	focus               uint32
	idle, scriptedFocus bool
	lastVoice           int64
	removing            bool
	shopPlayers         []*Player // Shops close in opening order.
	shopsClosing        []*Player
	walkTicks           uint32 // XML walk interval in uint32 milliseconds. Failed loads keep the 1500 ms reset value.
	floorChange         bool

	xmlLoaded              bool
	talkRadius             int32
	idleTime, idleInterval int32 // Idle time is in seconds. idleInterval is the random divisor.

	followed                                             *Creature
	hasFollowPath, updatingFollowPath, forceFollowUpdate bool
	followTicks                                          uint32 // Follow refresh in uint32 milliseconds.
}

// Definition returns the datapack definition for the NPC.
func (n *NPC) Definition() *datapack.NpcType { return n.def }

// NPCState stores per-player conversation state for an NPC.
type NPCState struct {
	IsIdle, IsQueued, Ignore, InBackpacks                             bool
	Topic, Price, SellPrice, BuyPrice, Amount, ItemID, SubType, Level int32
	SpellName, ListName, ListPluralName                               string
	B1, B2, B3                                                        bool
	N1, N2, N3                                                        int32
	S1, S2, S3                                                        string
}

// NPCListItem describes an item from an NPC's configured item list.
type NPCListItem struct {
	ItemID, SubType, BuyPrice, SellPrice int32
	Keywords, Name, PluralName           string
}

// NPCActionContext holds the values available to the current dialogue action.
type NPCActionContext struct {
	// Action identifies the live NPC's catalog entry. It is nil for ad hoc and named calls.
	Action                 *datapack.NpcAction
	Code, Text, XMLFile    string
	Line                   int
	Temporary              bool
	IdleTime, IdleInterval int32
	Items                  []NPCListItem
	Params                 []string
	State                  NPCState
}

// ShopRef identifies an NPC shop interaction.
type ShopRef struct {
	Generation uint64
	ID         int32
}

// ShopOffer uses the internal item ID before it is mapped to a sprite.
type ShopOffer struct {
	ItemID                       uint32
	SubType, BuyPrice, SellPrice int32
	Name                         string
}

// ShopGoods describes the items and prices offered by an NPC shop.
type ShopGoods struct {
	ItemID uint32
	Count  uint32
}

const npcRangeID uint32 = 0x80000000

// Default NPC walk interval in milliseconds.
const npcResetWalkTicks uint32 = 1500

type npcInteraction struct {
	NPCState
	pending, previous string
	last              *datapack.NpcResponse
	lastInteraction   int64
	orderIndex        int
}

func (n *NPC) interaction(pid uint32) *npcInteraction {
	if s := n.states[pid]; s != nil {
		return s
	}
	s := &npcInteraction{
		NPCState:   NPCState{IsIdle: true, Topic: -1, Level: -1, SubType: -1, Amount: 1, BuyPrice: -1, SellPrice: -1},
		orderIndex: len(n.stateOrder),
	}
	n.states[pid] = s
	n.stateOrder = append(n.stateOrder, pid)
	return s
}

func (n *NPC) reset() {
	n.walkTicks, n.floorChange = npcResetWalkTicks, false
	n.talkRadius, n.idleTime, n.idleInterval = 2, 0, 5*60
	n.xmlLoaded = false
	n.responses, n.lists, n.voices = nil, nil, nil
	n.states, n.stateOrder, n.waiting = make(map[uint32]*npcInteraction), nil, nil
	n.focus, n.lastVoice = 0, n.g.now()
	n.idle, n.scriptedFocus = true, false
}

func (n *NPC) hasBusyReply() bool { return n.xmlLoaded && n.def.HasBusyReply() }

func (n *NPC) setDefinition(def *datapack.NpcType) {
	n.reset()
	n.def, n.xmlLoaded = def.WithPreviousWalkability(n.def), true
	n.walkTicks = def.WalkTicks()
	n.floorChange = def.FloorChange()
	n.talkRadius, n.idleTime, n.idleInterval = def.TalkRadius(), def.IdleTime(), def.IdleInterval()
	if def.HasRootAttribute(datapack.NpcNameAttribute) {
		n.name = def.Name()
	}
	n.nameDesc = n.name
	if def.HasRootAttribute(datapack.NpcNameDescriptionAttribute) {
		n.nameDesc = def.NameDescription()
	}
	if def.HasRootAttribute(datapack.NpcHideNameAttribute) {
		n.hideName = def.HideName()
	}
	if def.HasRootAttribute(datapack.NpcHideHealthAttribute) {
		n.hideHealth = def.HideHealth()
	}
	if def.HasRootAttribute(datapack.NpcSkullAttribute) {
		n.skull = def.Skull()
	}
	if def.HasRootAttribute(datapack.NpcShieldAttribute) {
		n.partyShield = def.Shield()
	}
	if def.HasRootAttribute(datapack.NpcEmblemAttribute) {
		n.guildEmblem = def.Emblem()
	}
	if def.HasHealth() {
		n.health, n.healthMax = def.Health(), def.HealthMax()
	}
	n.baseSpeed = def.BaseSpeed()
	if outfit, ok := def.ApplyOutfit(n.defaultOutfit); ok {
		n.defaultOutfit, n.currentOutfit = outfit, outfit
	}
	n.responses = def.MaterializeResponses(n.g.Items)
	n.lists = def.ItemLists()
	slices.SortStableFunc(n.lists, func(a, b datapack.NpcItemList) int { return strings.Compare(a.ID, b.ID) })
	n.voices = def.Voices()
}

func (g *Game) prepareNPC(def *datapack.NpcType, pos position.Position, radius int32) *NPC {
	if def == nil {
		return nil
	}
	n := &NPC{}
	g.initCreature(&n.Creature, def.Name())
	n.npc = n
	n.masterPos, n.masterRadius = pos, uint32(radius)
	n.direction = position.NORTH // NPCs start facing north before any scripted movement can turn them.
	n.setDefinition(def)
	if g.Scripts != nil && !g.Scripts.LoadNPC(n, def) {
		g.discardNPC(n)
		return nil
	}
	return n
}

func (g *Game) discardNPC(n *NPC) {
	if g.Scripts != nil {
		g.Scripts.DiscardNPC(n)
	}
	g.releaseAutoID(&n.Creature)
}

// PrepareNPC builds the NPC from its definition before placement.
func (g *Game) PrepareNPC(def *datapack.NpcType, pos position.Position, radius int32, _ position.Direction) bool {
	g.assertOnQueue("PrepareNPC")
	n := g.prepareNPC(def, pos, radius)
	if n == nil {
		return false
	}
	g.pendingNPCs = append(g.pendingNPCs, n)
	return true
}

func (g *Game) placePendingNPCs() {
	pending := g.pendingNPCs
	g.pendingNPCs = nil
	for _, n := range pending {
		if !g.placeCreature(&n.Creature, n.masterPos, true) {
			g.discardNPC(n)
		}
	}
}

// CreateNPC distinguishes definition or script loading failures from placement failures.
func (g *Game) CreateNPC(name string, pos position.Position) (uid uint32, loaded bool) {
	g.assertOnQueue("CreateNPC")
	if g.NPCLoader == nil {
		return 0, false
	}
	def, err := g.NPCLoader(name, "")
	if err != nil {
		return 0, false
	}
	n := g.prepareNPC(def, pos, -1)
	if n == nil {
		return 0, false
	}
	if !g.placeCreature(&n.Creature, pos, false) { // Script-created NPCs must pass the normal placement checks.
		g.discardNPC(n)
		return 0, true
	}
	return n.id, true
}

func (g *Game) updateNPCCount() {
	if g.Status != nil {
		g.Status.SetNpcsOnline(uint32(len(g.npcs)))
	}
}

func (g *Game) closeNPCShops(n *NPC) {
	// Reload and removal block new shops. Keep the pending order for nested closes.
	if len(n.shopPlayers) != 0 {
		n.shopsClosing, n.shopPlayers = n.shopPlayers, nil
	}
	for len(n.shopsClosing) != 0 {
		p := n.shopsClosing[0]
		n.shopsClosing[0] = nil
		n.shopsClosing = n.shopsClosing[1:]
		if p.shop != nil && p.shop.npc == n {
			g.closeShop(p, true)
		}
	}
	n.shopsClosing = nil
}

func (g *Game) reloadNPCs() {
	if g.closingNPCShops {
		return
	}
	g.closingNPCShops = true
	for _, n := range slices.Clone(g.npcs) {
		g.closeNPCShops(n)
	}
	if g.Scripts != nil {
		g.Scripts.ResetNPCVM()
	}
	g.closingNPCShops = false
	// EndTrade may remove NPCs before the second pass.
	for _, n := range slices.Clone(g.npcs) {
		if n.IsRemoved() {
			continue
		}
		def := n.def
		if g.NPCLoader != nil {
			fresh, err := g.NPCLoader(def.Key(), n.Name())
			if err != nil || fresh == nil {
				n.reset()
				n.addEventWalk(false)
				continue
			}
			def = fresh
		}
		n.setDefinition(def)
		loaded := g.Scripts == nil || g.Scripts.LoadNPC(n, def)
		// Reload calls the appear script before arming idle walk. Spawn arms idle walk first.
		// This lets a reload callback that starts following take its first step immediately.
		if loaded && g.Scripts != nil {
			g.Scripts.OnNPCAppear(n, &n.Creature)
		}
		if n.walkTicks > 0 {
			n.addEventWalk(false)
		}
	}
}

// NPCFocus sets or clears the creature that the NPC is focused on.
func (g *Game) NPCFocus(n *NPC, targetID uint32) {
	g.assertOnQueue("NPCFocus")
	target := g.CreatureByID(targetID)
	n.scriptedFocus = target != nil
	g.npcFocus(n, target)
}

func (g *Game) npcFocus(n *NPC, target *Creature) {
	if target == nil || target.tile == nil || n.tile == nil {
		n.focus = 0
		return
	}
	n.focus = target.id
	a, b := n.Position(), target.Position()
	dx, dy := int32(a.X)-int32(b.X), int32(a.Y)-int32(b.Y)
	dir := position.SOUTH
	if dx != 0 && dy/dx == 0 {
		dir = position.EAST
		if dx > 0 {
			dir = position.WEST
		}
	} else if dy > 0 {
		dir = position.NORTH
	}
	g.internalCreatureTurn(&n.Creature, dir)
}

// NPCSay sends speech from the NPC.
func (g *Game) NPCSay(n *NPC, text string, class enums.SpeakClasses, targetID uint32) {
	g.assertOnQueue("NPCSay")
	if n.tile == nil {
		return
	}
	if targetID == 0 {
		g.internalCreatureSay(&n.Creature, class, strings.NewReplacer("{", "", "}", "").Replace(text), false)
	} else if p := g.livePlayer(targetID); p != nil {
		pos := n.Position()
		p.sendCreatureSay(&n.Creature, class, text, &pos)
	}
}

// NPCTurn changes the NPC's facing direction.
func (g *Game) NPCTurn(n *NPC, dir position.Direction) {
	g.assertOnQueue("NPCTurn")
	if n.tile != nil {
		g.internalCreatureTurn(&n.Creature, dir)
	}
}

// NPCMove attempts one directional step for the NPC.
func (g *Game) NPCMove(n *NPC, dir position.Direction) {
	g.assertOnQueue("NPCMove")
	if n.tile != nil {
		g.internalMoveCreatureDir(&n.Creature, dir, 0)
	}
}

// NPCMoveTo starts the NPC moving toward a position.
func (g *Game) NPCMoveTo(n *NPC, pos position.Position) {
	g.assertOnQueue("NPCMoveTo")
	if n.tile == nil {
		return
	}
	fpp := newFindPathParams()
	fpp.minTargetDist, fpp.maxTargetDist = 1, 1
	if dirs, ok := g.getPathToEx(&n.Creature, pos, fpp); ok {
		n.startAutoWalk(dirs)
	}
}

// NPCFollow sets the target that the NPC follows.
func (g *Game) NPCFollow(n *NPC, targetID uint32) bool {
	g.assertOnQueue("NPCFollow")
	var target *Creature
	if targetID != 0 {
		if target = g.CreatureByID(targetID); target == nil {
			return false
		}
	}
	return n.setFollowCreature(target)
}

// NPCParameter looks up a named parameter from the NPC definition.
func (g *Game) NPCParameter(n *NPC, key string) (string, bool) {
	if !n.xmlLoaded {
		return "", false
	}
	return n.def.Param(key)
}

// NPCState reads the NPC's conversation state for the selected player.
func (g *Game) NPCState(n *NPC, pid uint32) NPCState { return n.interaction(pid).NPCState }

// SetNPCState updates the NPC's conversation state for the selected player.
func (g *Game) SetNPCState(n *NPC, pid uint32, state NPCState) { n.interaction(pid).NPCState = state }

// PlayerCloseNPCChannel handles a player's NPC channel close request.
func (g *Game) PlayerCloseNPCChannel(pid uint32) {
	g.assertOnQueue("PlayerCloseNPCChannel")
	p := g.livePlayer(pid)
	if p == nil || g.Scripts == nil {
		return
	}
	var spectators []*Creature
	g.getSpectators(&spectators, p.Position(), false, false, 0, 0, 0, 0)
	for _, c := range spectators {
		if c.npc != nil {
			g.Scripts.OnNPCCloseChannel(c.npc, p)
		}
	}
}

func npcCanSee(n *NPC, pos position.Position) bool {
	origin := n.Position()
	return origin.Z == pos.Z && creatureCanSee(origin, pos, maxClientViewportX, maxClientViewportY)
}

func (g *Game) npcAppear(n *NPC, c *Creature) {
	if c == &n.Creature && n.walkTicks > 0 {
		n.addEventWalk(false)
	}
	if g.Scripts != nil {
		g.Scripts.OnNPCAppear(n, c)
	}
	if c.player != nil && npcCanSee(n, c.Position()) {
		g.npcEvent(n, c.player, "onplayerenter")
	}
}

func (g *Game) npcDisappear(n *NPC, c *Creature) {
	if n.followed == c {
		n.setFollowCreature(nil) // Clear the follow target before invoking the NPC script.
	}
	if c == &n.Creature {
		g.closeNPCShops(n)
		return
	}
	if g.Scripts != nil {
		g.Scripts.OnNPCDisappear(n, c)
	}
	if p := c.player; p != nil {
		g.npcLeave(n, p)
	}
}

func (g *Game) npcMoveEvent(n *NPC, c *Creature, from, to position.Position) {
	if g.Scripts != nil {
		g.Scripts.OnNPCMove(n, c, from, to)
	}
	if p := c.player; p != nil {
		before, after := npcCanSee(n, from), npcCanSee(n, to)
		switch {
		case after && !before:
			g.npcEvent(n, p, "onplayerenter")
		case before && !after:
			g.npcLeave(n, p)
		case before && after:
			g.npcEvent(n, p, "onplayermove")
		}
	}
}

func (g *Game) npcLeave(n *NPC, p *Player) {
	g.closeShop(p, true)
	g.npcEvent(n, p, "onplayerleave")
}

func (g *Game) npcHear(n *NPC, c *Creature, class enums.SpeakClasses, text string, pos position.Position) {
	if c.player == nil {
		return
	}
	if g.Scripts != nil {
		g.Scripts.OnNPCSay(n, c, class, text)
	}
	if class == enums.SPEAK_SAY || class == enums.SPEAK_PRIVATE_PN {
		at := n.Position()
		r := n.talkRadius
		if npcCanSee(n, pos) && abs32(int32(pos.X)-int32(at.X)) <= r && abs32(int32(pos.Y)-int32(at.Y)) <= r {
			n.interaction(c.id).pending = text
		}
	}
}

func (n *NPC) listPrice(item uint16, buy bool) int32 {
	for _, list := range n.lists {
		for _, entry := range list.Items {
			if entry.ItemID == int32(item) {
				if buy {
					return entry.BuyPrice
				}
				return entry.SellPrice
			}
		}
	}
	return 0
}
