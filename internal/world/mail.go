// SPDX-License-Identifier: GPL-3.0-or-later

package world

import (
	"errors"
	"strings"

	"github.com/bitebait/otz/internal/config"
	"github.com/bitebait/otz/internal/enums"
	"github.com/bitebait/otz/internal/persist"
	"github.com/bitebait/otz/internal/tools"
)

type playerDepot struct {
	locker *Item
	used   bool
}

func (it *Item) depotID() uint32 {
	id, _ := it.attrs.Int("depotid")
	return uint32(id)
}

func (p *Player) addDepot(id uint32, locker *Item) {
	if p.depots == nil {
		p.depots = make(map[uint32]playerDepot)
	}
	p.depots[id] = playerDepot{locker: locker}
	locker.ext.depotOwner = p
	if p.group != nil {
		locker.ext.depotLimit = p.group.DepotLimit(p.IsPremium())
	}
}

func (p *Player) depot(id uint32) *Item {
	if d, ok := p.depots[id]; ok {
		return d.locker
	}
	locker := p.g.CreateItem(uint16(enums.ITEM_LOCKER), 0)
	chest := p.g.CreateItem(uint16(enums.ITEM_DEPOT), 0)
	if locker == nil || !locker.IsDepot() || chest == nil {
		p.g.log.Error("Failure: Creating a new depot", "depot", id, "player", p.Name())
		return nil
	}
	locker.internalAddThing(chest)
	p.addDepot(id, locker)
	return locker
}

func itemHoldingCount(c *Item) uint32 {
	n := uint32(len(c.Contents()))
	walkContainers(c, func(sub *Item) { n += uint32(len(sub.Contents())) })
	return n
}

// PlayerDepotItems returns the number of items in the player's depot.
func (g *Game) PlayerDepotItems(p *Player, depotID uint32) (uint32, bool) {
	if p != nil {
		if locker := p.depot(depotID); locker != nil {
			return itemHoldingCount(locker), true
		}
	}
	return 0, false
}

func canSendMail(item *Item) bool {
	return item != nil && (enums.Item(item.ID) == enums.ITEM_PARCEL || enums.Item(item.ID) == enums.ITEM_LETTER)
}

func (g *Game) reserveOfflineMailbox(tile *Tile, item *Item) bool {
	if tile == nil || !canSendMail(item) || !tile.HasFlag(TILESTATE_MAILBOX) ||
		tile.HasFlag(TILESTATE_TELEPORT) || tile.HasFlag(TILESTATE_TRASHHOLDER) || tile.redirectItem(kindMailbox) == nil {
		return true
	}
	name, _, addressed := g.mailRecipient(item)
	return !addressed || g.PlayerByName(name) != nil || g.prepareTransfer()
}

func (g *Game) sendAtMailbox(actor *Creature, item *Item) {
	if !canSendMail(item) {
		return
	}
	if name, town, ok := g.mailRecipient(item); ok {
		from, _ := itemCyl(item)
		g.playerMail(actor, name, town, item, from)
	}
}

// offlineMailMove sends a parcel or letter to an offline recipient. The item leaves its
// origin only together with the durable delivery, so nothing is removed before the commit.
func (g *Game) offlineMailMove(actor *Creature, from, to cyl, item *Item) (enums.ReturnValue, *Item, bool) {
	if to.c == nil || !to.c.IsMailbox() || !canSendMail(item) {
		return enums.RET_NOERROR, nil, false
	}
	name, town, ok := g.mailRecipient(item)
	if !ok || g.PlayerByName(name) != nil {
		return enums.RET_NOERROR, nil, false
	}
	g.playerMail(actor, name, town, item, from)
	return enums.RET_NOERROR, item, true
}

func (g *Game) mailRecipient(item *Item) (string, uint32, bool) {
	text := item.text()
	if enums.Item(item.ID) == enums.ITEM_PARCEL {
		for _, child := range item.Contents() {
			if child.ID == uint16(enums.ITEM_LABEL) && child.text() != "" {
				text = child.text()
				break
			}
		}
	}
	name, rest, _ := strings.Cut(text, "\n")
	townName, _, _ := strings.Cut(rest, "\n")
	if townName == "" {
		return "", 0, false
	}
	name, townName = tools.TrimString(name), tools.TrimString(townName)
	if name == "" {
		return "", 0, false
	}
	town := g.Towns.ByName(townName)
	if town == nil || town.ID() == 0 {
		return "", 0, false
	}
	id := town.ID()
	if cfg := g.cfg(); cfg != nil {
		if disabled := cfg.String(config.MailboxDisabledTowns); disabled != "" {
			ids := tools.VectorAtoi(tools.ExplodeString(disabled, ","))
			if ids[0] != 0 {
				for _, v := range ids {
					if uint32(v) == id {
						return "", 0, false
					}
				}
			}
		}
	}
	return name, id, true
}

// PlayerMail sends an item through the mail system.
func (g *Game) PlayerMail(actor *Creature, name string, townID uint32, item *Item) bool {
	if item == nil {
		return false
	}
	from, attached := itemCyl(item)
	if !attached {
		from.virtual = true
	}
	return g.playerMail(actor, name, townID, item, from)
}

type mailOrigin struct {
	parent cyl
	owner  cyl
	index  int32
	ground []durableKey
}

func (g *Game) newMailOrigin(from cyl, index int32, item *Item) mailOrigin {
	origin := mailOrigin{parent: from, index: index}
	if from.c != nil {
		if depot := rootItem(from.c); depot.IsDepot() && depot.ext.depotOwner != nil {
			origin.owner = cyl{p: depot.ext.depotOwner}
			return origin
		}
	}
	root := from.notificationParent()
	if root.p != nil || root.t != nil && root.t.IsHouseTile() {
		origin.owner = root
	}
	if root.t != nil && (!root.t.IsHouseTile() || g.HouseRecords == nil) {
		g.saves.durable.visitGroundOrigins(from, item, func(k durableKey) {
			origin.ground = append(origin.ground, k)
		})
	}
	return origin
}

func (g *Game) loadMailReceiver(name string, rec *persist.PlayerRecord) *Player {
	p := g.newPlayer(name, nil)
	scripts := g.Scripts
	defer func() { g.Scripts = scripts }()
	// Do not register UIDs from an offline character in the live script index.
	g.Scripts = nil
	p.applyFull(rec)
	return p
}

func (g *Game) restoreMailOrigin(origin mailOrigin, item, locker *Item, id uint16) bool {
	current, attached := itemCyl(item)
	if attached && rootItem(item) != locker {
		return current == origin.parent
	}
	from, index := origin.parent, origin.index
	if from.p != nil && (index < int32(SLOT_FIRST) || index >= int32(SLOT_LAST) || from.p.inventory[index] != nil) {
		return false
	}
	if attached {
		g.removeThing(current, item, uint32(item.ItemCount()))
	}
	if item.ID != id {
		item.setID(id)
	}
	if from.virtual {
		item.SetVirtualParent()
		return true
	}
	if from.c != nil {
		index = indexWhereever
	}
	if !g.addThing(nil, from, index, item) {
		return false
	}
	if c := from.c; c != nil && origin.index > 0 && int(origin.index) < len(c.Contents()) {
		order := c.Contents()
		copy(order[:origin.index], order[1:origin.index+1])
		order[origin.index] = item
		containerViewers(c, g.containerSpectators(c), func(p *Player, cid uint8) {
			g.PlayerUpdateContainer(p.id, cid)
		})
	}
	if from.notificationParent().p != nil {
		g.postAdd(nil, from, current, item)
	}
	return true
}

func (g *Game) playerMail(actor *Creature, name string, townID uint32, item *Item, from cyl) bool {
	checkOrigin := g.rentReserved() && hasParent(item)
	if name == "" || !g.waitRentPlayer(0, name) || !g.waitRentCylinder(from) || checkOrigin && !from.present(item) {
		return false
	}
	receiver := g.PlayerByName(name)
	virtual := receiver == nil
	if virtual {
		if g.Players == nil || g.Directory == nil || !g.prepareTransfer() {
			return false
		}
		receiver, virtual = g.playerByNameEx(name)
		if receiver == nil {
			return false
		}
		if virtual {
			defer g.releaseVirtual(receiver)
			if receiver.frozen() {
				return false
			}
		}
	}
	if townID == 0 {
		townID = receiver.town
	}
	locker := receiver.depot(townID)
	if locker == nil {
		return false
	}
	var origin mailOrigin
	if virtual {
		// The mailbox redirect can run after a move onto a public tile.
		var tracked bool
		origin, tracked = g.mailOrigins[item]
		if !tracked {
			origin = g.newMailOrigin(from, g.indexOfThing(from, item), item)
		}
	}
	var delivered *Item
	if virtual {
		delivered = g.deliverOfflineMail(actor, from, origin, receiver, locker, item)
	} else {
		ret, moved := g.internalMoveItem(actor, from, cyl{c: locker}, item, indexWhereever, uint32(item.ItemCount()), FLAG_NOLIMIT)
		if ret != enums.RET_NOERROR {
			return false
		}
		delivered = moved
		if canSendMail(delivered) {
			delivered = g.transformItem(delivered, delivered.ID+1, -1)
		}
	}
	opened := receiver.containerID(locker) != -1
	ok := delivered != nil
	if ok && g.Scripts != nil {
		var sender *Player
		if actor != nil {
			sender = actor.player
		}
		ok = g.Scripts.OnMailReceive(receiver, sender, delivered, opened)
		if sender != nil {
			ok = g.Scripts.OnMailSend(sender, receiver, delivered, opened) && ok
		}
	}
	return ok
}

func (g *Game) deliverOfflineMail(actor *Creature, from cyl, origin mailOrigin, receiver *Player, locker, item *Item) *Item {
	var delivered *Item
	outcome, err := g.durable(func(st *stage) (persist.TransferBatch, error) {
		for _, k := range origin.ground {
			if g.saves.durable.debt[k] != 0 {
				st.origins = append(st.origins, k)
			}
		}
		originalID := item.ID
		var move tradeMove
		if from.virtual {
			move = tradeMove{from: from, to: cyl{c: locker}, item: item, moved: item}
			if !st.addThing(move.to, indexWhereever, item) {
				return persist.TransferBatch{}, errMailNotDelivered
			}
			st.onUndo(func() {
				if !g.restoreMailOrigin(origin, item, locker, originalID) {
					g.warn("Mail rollback could not restore the source item.")
				}
			})
		} else {
			var ok bool
			if move, ok = st.move(item, locker); !ok {
				return persist.TransferBatch{}, errMailNotDelivered
			}
		}
		delivered = move.moved
		if delivered == nil {
			delivered = move.stack
		}
		if canSendMail(delivered) {
			if delivered = st.transformItem(delivered, delivered.ID+1, -1); delivered == nil {
				return persist.TransferBatch{}, errMailNotDelivered
			}
			move.moved = delivered
		}
		st.player(receiver, true, nil)
		if p := origin.owner.p; p != nil {
			st.player(p, false, nil)
		}
		if tile := origin.owner.t; tile != nil && g.HouseRecords != nil {
			st.house(tile.House()).items = true
		}
		if !from.virtual {
			st.after(func() { g.notifyTradeMove(actor, move) })
		}
		return st.build()
	})
	if !g.durableOK(outcome, err, "offline mail", receiver.guid) {
		return nil
	}
	return delivered
}

var errMailNotDelivered = errors.New("mail could not be staged")
