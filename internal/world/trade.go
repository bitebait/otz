// SPDX-License-Identifier: GPL-3.0-or-later

package world

import (
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/bitebait/otz/internal/enums"
	"github.com/bitebait/otz/internal/persist"
	"github.com/bitebait/otz/internal/position"
)

type tradePhase uint8

const (
	tradeNone tradePhase = iota
	tradeInitiated
	tradeAccept
	tradeAcknowledge
	tradeTransfer
)

type playerTrade struct {
	phase   tradePhase
	partner *Player
	item    *Item
	house   *House
}

// tradeItems produces the root and contents in breadth-first wire order.
func tradeItems(root *Item) []*Item {
	if root == nil {
		return nil
	}
	out := []*Item{root}
	for i := 0; i < len(out); i++ {
		out = append(out, out[i].Contents()...)
	}
	return out
}

func itemInTrade(a, b *Item) bool {
	for i := a; i != nil; i = i.parentContainer() {
		if i == b {
			return true
		}
	}
	return false
}

// PlayerRequestTrade handles a request to offer an item to another player.
func (g *Game) PlayerRequestTrade(pid uint32, pos position.Position, stack int16, partnerID uint32, spriteID uint16) {
	g.assertOnQueue("PlayerRequestTrade")
	p := g.livePlayer(pid)
	if p == nil {
		return
	}
	partner := g.livePlayer(partnerID)
	if partner == nil || partner == p || !p.CanSeeCreature(&partner.Creature) || !p.CanSee(partner.Position()) {
		p.SendTextMessage(enums.MSG_INFO_DESCR, "Sorry, not possible.")
		return
	}
	if !position.AreInRange3(2, 2, 0, p.Position(), partner.Position()) {
		p.SendTextMessage(enums.MSG_INFO_DESCR, partner.name+" tells you to move closer.")
		return
	}
	if !g.tradeCanThrow(p, partner) {
		return
	}
	it, _ := g.internalGetThing(p, pos, int32(stack), uint32(spriteID), stackposUse)
	if it == nil || it.Type().ClientID != spriteID || !it.Type().Pickupable || (it.IsLoadedFromMap() && (it.UniqueID() != 0 || it.ActionID() != 0 && it.IsContainer())) {
		p.SendCancelMessage(enums.RET_NOTPOSSIBLE)
		return
	}
	switch {
	case p.Position().Z > it.Position().Z:
		p.SendCancelMessage(enums.RET_FIRSTGOUPSTAIRS)
		return
	case p.Position().Z < it.Position().Z:
		p.SendCancelMessage(enums.RET_FIRSTGODOWNSTAIRS)
		return
	case !position.AreInRange3(1, 1, 0, it.Position(), p.Position()):
		client := p.client
		if !g.walkTo(p, pos, newFindPathParams().maxSearchDist, func() {
			if p.client == client {
				g.PlayerRequestTrade(pid, pos, stack, partnerID, spriteID)
			}
		}) {
			p.SendCancelMessage(enums.RET_THEREISNOWAY)
		}
		return
	}
	for _, owner := range g.playerOrder {
		if own := owner.trade.item; own != nil && (itemInTrade(it, own) || itemInTrade(own, it)) {
			p.SendTextMessage(enums.MSG_INFO_DESCR, "This item is already being traded.")
			return
		}
	}
	if limit := g.tradeLimit(); len(tradeItems(it)) > limit {
		p.SendTextMessage(enums.MSG_INFO_DESCR, fmt.Sprintf("You cannot trade more than %d items.", limit))
		return
	}
	if g.Scripts == nil || g.Scripts.OnTradeRequest(p, partner, it) {
		g.startTrade(p, partner, it, nil)
	}
}

func (g *Game) tradeLimit() int {
	const defaultLimit = 100
	cfg := g.cfg()
	if cfg == nil {
		return defaultLimit
	}
	var limit float64
	switch value := cfg.Raw("tradeLimit").(type) {
	case float64:
		limit = value
	case string:
		if parsed, err := strconv.ParseFloat(strings.TrimSpace(value), 64); err == nil {
			limit = parsed
		}
	}
	if !(limit >= 1) {
		return defaultLimit
	}
	return int(min(limit, 255)) // Opcodes 0x7D and 0x7E carry an 8-bit item count.
}

func (g *Game) tradeCanThrow(p, partner *Player) bool {
	if g.canThrowObjectTo(partner.Position(), p.Position(), true, maxClientRangeX, maxClientRangeY) || p.HasCustomFlag(enums.PlayerCustomFlag_CanThrowAnywhere) {
		return true
	}
	p.SendCancelMessage(enums.RET_CREATUREISNOTREACHABLE)
	return false
}

func (g *Game) startTrade(p, partner *Player, it *Item, house *House) bool {
	if g.sessionPlayerReserved(p) || g.sessionPlayerReserved(partner) {
		p.SendCancelMessage(enums.RET_NOTPOSSIBLE)
		return false
	}
	if p.trade.phase != tradeNone && !(p.trade.phase == tradeAcknowledge && p.trade.partner == partner) {
		p.SendCancelMessage(enums.RET_YOUAREALREADYTRADING)
		return false
	}
	if partner.trade.phase != tradeNone && partner.trade.partner != p {
		p.SendCancelMessage(enums.RET_THISPLAYERISALREADYTRADING)
		return false
	}
	p.trade = playerTrade{phase: tradeInitiated, partner: partner, item: it, house: house}
	p.sendTradeItem(p, true)
	if partner.trade.phase == tradeNone {
		partner.SendTextMessage(enums.MSG_INFO_DESCR, p.name+" wants to trade with you")
		partner.trade = playerTrade{phase: tradeAcknowledge, partner: p}
	} else {
		p.sendTradeItem(partner, false)
		partner.sendTradeItem(p, false)
	}
	return true
}

func (p *Player) sendTradeItem(owner *Player, ack bool) {
	if p.client != nil {
		p.client.SendTradeItem(owner.name, tradeItems(owner.trade.item), ack)
	}
}

// PlayerLookInTrade shows an item from the player's current trade.
func (g *Game) PlayerLookInTrade(pid uint32, counter bool, index int32) {
	g.assertOnQueue("PlayerLookInTrade")
	p := g.livePlayer(pid)
	if p == nil || p.trade.partner == nil || index < 0 {
		return
	}
	owner := p
	if counter {
		owner = p.trade.partner
	}
	root := owner.trade.item
	all := tradeItems(root)
	if int(index) >= len(all) {
		return
	}
	it := all[index]
	dist := max(abs32(int32(p.Position().X)-int32(root.Position().X)), abs32(int32(p.Position().Y)-int32(root.Position().Y)))
	text := "You see " + g.itemDescription(it.Type(), dist, it, -1, true)
	if p.HasCustomFlag(enums.PlayerCustomFlag_CanSeeItemDetails) {
		text += fmt.Sprintf("\nItemID: [%d]", it.ID)
		if id := it.ActionID(); id > 0 {
			text += fmt.Sprintf(", ActionID: [%d]", id)
		}
		if id := it.UniqueID(); id > 0 {
			text += fmt.Sprintf(", UniqueID: [%d]", id)
		}
		text += "."
		t := it.Type()
		name, suffix, id := "DecayTo", "", t.DecayTo
		if t.TransformEquipTo != 0 {
			name, suffix, id = "TransformTo", " (onEquip)", int32(t.TransformEquipTo)
		} else if t.TransformDeEquipTo != 0 {
			name, suffix, id = "TransformTo", " (onDeEquip)", int32(t.TransformDeEquipTo)
		}
		if id != -1 {
			if index == 0 {
				text += fmt.Sprintf("\n%s%s: [%d]", name, suffix, id)
			} else {
				text += fmt.Sprintf("\n%s: [%d]%s.", name, id, suffix)
			}
		}
	}
	p.SendTextMessage(enums.MSG_INFO_DESCR, text)
}

type tradeMove struct {
	from, to                         cyl
	item, stack, moved               *Item
	fromIndex, toIndex               int32
	slot                             Slot
	fromCount, stackBefore, stackAdd uint16
}

func (g *Game) prepareTradeMove(p *Player, it *Item) (tradeMove, enums.ReturnValue) {
	if it == nil {
		return tradeMove{}, enums.RET_NOTPOSSIBLE
	}
	to, index, count := cyl{p: p}, indexWhereever, uint32(it.ItemCount())
	var stack *Item
	var flags uint32
	for floor := 0; floor < MapMaxLayers; floor++ {
		dest := g.resolveItemDestination(to, &index, it, &stack, &flags, true)
		if dest == to {
			break
		}
		to, flags = dest, 0
	}
	outgoing := p.trade.item
	if to.c != nil && (!to.c.IsContainer() || to.c.HoldingPlayer() != p || itemInTrade(to.c, outgoing)) ||
		stack != nil && itemInTrade(stack, outgoing) {
		return tradeMove{}, enums.RET_NOTENOUGHROOM
	}
	if ret := g.queryAdd(to, index, it, count, flags); ret != enums.RET_NOERROR {
		return tradeMove{}, ret
	}
	from, _ := itemCyl(it)
	if ret := g.durableMoveCheck(from, to); ret != enums.RET_NOERROR {
		return tradeMove{}, ret
	}
	if it.HoldingPlayer() == p || itemInTrade(it, outgoing) {
		return tradeMove{}, enums.RET_NOTPOSSIBLE
	}
	if ret := g.tradePreRemove(from, it); ret != enums.RET_NOERROR {
		return tradeMove{}, ret
	}
	move := tradeMove{
		from: from, to: to, item: it, moved: it,
		toIndex: index, slot: g.slotBefore(from, it),
	}
	if it.IsStackable() && stack != nil && stack.ID == it.ID && stack.ItemCount() < 100 {
		move.stack, move.stackBefore = stack, stack.ItemCount()
		move.stackAdd = min(uint16(count), 100-move.stackBefore)
	}
	if it.IsStackable() {
		remaining := count - uint32(move.stackAdd)
		if remaining > 100 {
			return tradeMove{}, enums.RET_NOTENOUGHROOM
		}
		move.moved = nil
		if remaining != 0 {
			move.moved = g.CreateItem(it.ID, uint16(remaining))
			if move.moved == nil {
				return tradeMove{}, enums.RET_NOTPOSSIBLE
			}
		}
	}
	return move, move.destinationRoom()
}

func (m tradeMove) destinationRoom() enums.ReturnValue {
	if m.stack != nil && (!m.to.present(m.stack) || m.stack.ItemCount() != m.stackBefore) {
		return enums.RET_NOTENOUGHROOM
	}
	if m.moved == nil {
		return enums.RET_NOERROR
	}
	switch {
	case m.to.p != nil && (m.toIndex < int32(SLOT_FIRST) || m.toIndex >= int32(SLOT_LAST) || m.to.p.inventory[m.toIndex] != nil):
		return enums.RET_NOTENOUGHROOM
	case m.to.c != nil && (containerFull(m.to.c) || m.toIndex >= int32(m.to.c.ContainerCapacity())):
		return enums.RET_CONTAINERNOTENOUGHROOM
	}
	return enums.RET_NOERROR
}

func (g *Game) applyTradeMove(actor *Creature, m *tradeMove) bool {
	m.fromIndex = g.indexOfThing(m.from, m.item)
	if m.fromIndex == -1 || m.destinationRoom() != enums.RET_NOERROR {
		return false
	}
	g.removeThing(m.from, m.item, uint32(m.item.ItemCount()))
	if m.destinationRoom() != enums.RET_NOERROR {
		g.restoreTradeSource(*m)
		return false
	}
	if m.stack != nil {
		g.updateStack(m.to, m.stack, m.stackBefore+m.stackAdd)
	}
	if m.moved != nil && !g.addThing(actor, m.to, m.toIndex, m.moved) {
		if m.stack != nil {
			g.updateStack(m.to, m.stack, m.stackBefore)
		}
		g.restoreTradeSource(*m)
		return false
	}
	return true
}

func (g *Game) restoreTradeSource(m tradeMove) {
	index := m.fromIndex
	if m.from.c != nil {
		index = indexWhereever
	}
	if !g.addThing(nil, m.from, index, m.item) {
		g.warn("Trade rollback could not restore source item.")
		return
	}
	if c := m.from.c; c != nil && m.fromIndex > 0 && int(m.fromIndex) < len(c.Contents()) {
		order := c.Contents()
		copy(order[:m.fromIndex], order[1:m.fromIndex+1])
		order[m.fromIndex] = m.item
		containerViewers(c, g.containerSpectators(c), func(p *Player, cid uint8) {
			g.PlayerUpdateContainer(p.id, cid)
		})
	}
}

func (g *Game) undoTradeMove(m tradeMove) {
	if m.moved != nil {
		g.removeThing(m.to, m.moved, uint32(m.moved.ItemCount()))
	}
	if m.stack != nil {
		g.updateStack(m.to, m.stack, m.stackBefore)
	}
	if m.fromCount != 0 {
		m.item.SetItemCount(m.fromCount)
	}
	g.restoreTradeSource(m)
}

func (g *Game) notifyTradeMove(actor *Creature, m tradeMove) {
	g.postRemove(actor, m.from, m.to, m.item, m.slot, true)
	if m.moved != nil && m.to.present(m.moved) {
		g.postAdd(actor, m.to, m.from, m.moved)
	}
	if m.stack != nil && m.to.present(m.stack) {
		g.postAdd(actor, m.to, m.from, m.stack)
	}
}

func tradeRecord(p *Player, deed *Item) (persist.PlayerRecord, bool) {
	rec := p.toRecord()
	if deed == nil {
		return rec, true
	}
	// The house transfer callback consumes this document on success.
	var path []int
	root := deed
	for container := root.parentContainer(); container != nil; container = root.parentContainer() {
		path = append(path, slices.Index(container.Contents(), root))
		root = container
	}
	slot := int32(p.slotOf(root))
	items := &rec.Inventory
	index := slices.IndexFunc(*items, func(it persist.ItemRecord) bool { return it.Slot == slot })
	for _, child := range slices.Backward(path) {
		if index < 0 || index >= len(*items) {
			return rec, false
		}
		items, index = &(*items)[index].Items, child
	}
	if index < 0 || index >= len(*items) {
		return rec, false
	}
	*items = slices.Delete(*items, index, index+1)
	return rec, true
}

var errTradeMove = errors.New("trade items could not be moved")

// stageTrade adds both parties and any deed sale to the image after the swap.
func (g *Game) stageTrade(st *stage, p, partner *Player) (persist.TransferBatch, error) {
	var deedForPlayer, deedForPartner *Item
	if p.trade.house != nil {
		deedForPartner = p.trade.item
	}
	if partner.trade.house != nil {
		deedForPlayer = partner.trade.item
	}
	st.player(p, false, deedForPlayer)
	st.player(partner, false, deedForPartner)
	if err := g.stageTradeHouse(st, p, partner); err != nil {
		return persist.TransferBatch{}, err
	}
	if err := g.stageTradeHouse(st, partner, p); err != nil {
		return persist.TransferBatch{}, err
	}
	return st.build()
}

// stageTradeHouse hands the house of a deed to its buyer. The deed is consumed on publication.
func (g *Game) stageTradeHouse(st *stage, seller, buyer *Player) error {
	t := seller.trade
	if t.house == nil {
		return nil
	}
	if err := t.house.stageSetOwner(st, buyer.guid, true); err != nil {
		return err
	}
	st.after(func() {
		seller.trade.house, seller.trade.item = nil, nil
		g.internalRemoveItem(t.item, 1)
		if seller.transferContainer != nil {
			seller.transferContainer.setParentPlayer(nil)
		}
	})
	return nil
}

// applyTradeMove stages one side of the swap; a rollback undoes it.
func (st *stage) applyTradeMove(actor *Creature, m *tradeMove) bool {
	if !st.g.applyTradeMove(actor, m) {
		return false
	}
	st.onUndo(func() { st.g.undoTradeMove(*m) })
	if tile := m.from.notificationParent().t; tile != nil && st.g.HouseRecords != nil {
		if h := tile.House(); h != nil {
			st.house(h).items = true
		}
	}
	return true
}

// PlayerAcceptTrade records acceptance and completes the exchange when both players accept.
func (g *Game) PlayerAcceptTrade(pid uint32) {
	g.assertOnQueue("PlayerAcceptTrade")
	p := g.livePlayer(pid)
	if p == nil || (p.trade.phase != tradeAcknowledge && p.trade.phase != tradeInitiated) {
		return
	}
	partner := p.trade.partner
	if partner == nil || g.sessionPlayerReserved(partner) || !g.tradeCanThrow(p, partner) ||
		partner.trade.phase == tradeAccept && !g.prepareTransfer() {
		return
	}
	if p.trade.partner != partner || p.trade.phase != tradeAcknowledge && p.trade.phase != tradeInitiated {
		return
	}
	p.trade.phase = tradeAccept
	if partner.trade.phase != tradeAccept {
		return
	}
	a, b := p.trade.item, partner.trade.item
	if g.Scripts != nil && !g.Scripts.OnTradeAccept(p, partner, a, b) {
		return
	}
	if p.trade.phase != tradeAccept || partner.trade.phase != tradeAccept {
		return
	}
	p.trade.phase, partner.trade.phase = tradeTransfer, tradeTransfer
	moveA, retA := g.prepareTradeMove(partner, a)
	moveB, retB := g.prepareTradeMove(p, b)
	if retA == enums.RET_NOERROR && retB == enums.RET_NOERROR {
		outcome, err := g.durable(func(st *stage) (persist.TransferBatch, error) {
			if !st.applyTradeMove(&p.Creature, &moveA) {
				retA = enums.RET_NOTPOSSIBLE
				return persist.TransferBatch{}, errTradeMove
			}
			if !st.applyTradeMove(&partner.Creature, &moveB) {
				retB = enums.RET_NOTPOSSIBLE
				return persist.TransferBatch{}, errTradeMove
			}
			// Delay UID removal and notifications until both moves are durable.
			st.after(func() {
				g.itemOnRemoved(a)
				g.itemOnRemoved(b)
				g.notifyTradeMove(&p.Creature, moveA)
				g.notifyTradeMove(&partner.Creature, moveB)
			})
			return g.stageTrade(st, p, partner)
		})
		if outcome == persist.WorldSaveIndeterminate {
			return
		}
		if !g.durableOK(outcome, err, "trade", p.guid) && retA == enums.RET_NOERROR && retB == enums.RET_NOERROR {
			retA, retB = enums.RET_NOTPOSSIBLE, enums.RET_NOTPOSSIBLE
		}
	}
	if retA != enums.RET_NOERROR || retB != enums.RET_NOERROR {
		if b != nil {
			partner.SendTextMessage(enums.MSG_INFO_DESCR, tradeError(retA, a))
			g.finishTradeItem(partner)
		}
		if a != nil {
			p.SendTextMessage(enums.MSG_INFO_DESCR, tradeError(retB, b))
			g.finishTradeItem(p)
		}
	}
	for _, player := range []*Player{p, partner} {
		player.trade = playerTrade{}
		player.sendTradeClose()
	}
}

func (g *Game) tradePreRemove(from cyl, it *Item) enums.ReturnValue {
	ret := g.queryRemove(from, it, uint32(it.ItemCount()), 0)
	if ret != enums.RET_NOERROR {
		return ret
	}
	if !it.canRemove() {
		return enums.RET_NOTPOSSIBLE
	}
	return enums.RET_NOERROR
}

func tradeError(ret enums.ReturnValue, item *Item) string {
	if item == nil {
		return ""
	}
	object := " this object."
	if item.IsStackable() && item.ItemCount() > 1 {
		object = " these objects."
	}
	switch ret {
	case enums.RET_NOTENOUGHCAPACITY:
		return "You do not have enough capacity to carry" + object + "\n " + weightDescription(item.Weight(), item.IsStackable() && item.Type().ShowCount, uint32(item.ItemCount()))
	case enums.RET_NOTENOUGHROOM, enums.RET_CONTAINERNOTENOUGHROOM:
		return "You do not have enough room to carry" + object
	default:
		return "Trade could not be completed."
	}
}

func (p *Player) sendTradeClose() {
	if p.client != nil {
		p.client.SendCloseTrade()
	}
}

// PlayerCloseTrade cancels the player's current trade.
func (g *Game) PlayerCloseTrade(pid uint32) {
	g.assertOnQueue("PlayerCloseTrade")
	if p := g.livePlayer(pid); p != nil {
		g.closeTrade(p)
	}
}

func (g *Game) closeTrade(p *Player) {
	if g.staging() {
		g.deferFx(func() { g.closeTrade(p) })
		return
	}
	partner := p.trade.partner
	if p.trade.phase == tradeTransfer || (partner != nil && partner.trade.phase == tradeTransfer) {
		if partner != nil {
			g.warn(fmt.Sprintf("[Warning - Game::internalCloseTrade] TradeState == TRADE_TRANSFER, %s %d, %s %d",
				p.name, p.trade.phase, partner.name, partner.trade.phase))
		}
		return
	}
	for _, player := range []*Player{p, partner} {
		if player != nil {
			g.finishTradeItem(player)
			player.trade = playerTrade{}
			player.SendTextMessage(enums.MSG_STATUS_SMALL, "Trade cancelled.")
			player.sendTradeClose()
		}
	}
}

func (g *Game) checkTradeMove(p *Player) {
	t := p.trade
	if t.phase != tradeTransfer && ((t.item != nil && !position.AreInRange3(1, 1, 0, t.item.Position(), p.Position())) || (t.partner != nil && !position.AreInRange3(2, 2, 0, t.partner.Position(), p.Position()))) {
		g.closeTrade(p)
	}
}

func (g *Game) checkTradeState(p *Player, it *Item) {
	if p.trade.item != nil && p.trade.phase != tradeTransfer && itemInTrade(it, p.trade.item) {
		g.closeTrade(p)
	}
}

func (g *Game) checkTileRemovalTrade(p *Player, removed *Item) {
	g.checkRemovedItemTrade(p, removed)
}

func (g *Game) checkRemovedItemTrade(p *Player, removed *Item) {
	if p.trade.item == nil || p.trade.phase == tradeTransfer {
		return
	}
	g.checkTradeState(p, removed)
	if offer := p.trade.item; offer != nil && itemInTrade(offer.parentContainer(), removed) {
		g.closeTrade(p)
	}
}

func (g *Game) checkContainerRemovalTrade(p *Player, container, removed *Item) {
	if p.trade.item == nil || p.trade.phase == tradeTransfer {
		return
	}
	g.checkTradeState(p, removed)
	if offer := p.trade.item; offer != nil && offer != container && offer.parentContainer() != container && itemInTrade(offer, container) {
		g.closeTrade(p)
	}
}

// finishTradeItem drops the deed document of a trade that did not complete.
func (g *Game) finishTradeItem(seller *Player) {
	t := seller.trade
	if t.house == nil {
		return
	}
	if locker := seller.transferContainer; locker != nil {
		locker.setParentPlayer(nil)
		if t.item != nil {
			g.removeThing(cyl{c: locker}, t.item, uint32(t.item.ItemCount()))
		}
	}
}
