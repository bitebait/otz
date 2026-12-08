// SPDX-License-Identifier: GPL-3.0-or-later

package world

import (
	"errors"
	"fmt"

	"github.com/bitebait/otz/internal/config"
	"github.com/bitebait/otz/internal/enums"
	"github.com/bitebait/otz/internal/persist"
	"github.com/bitebait/otz/internal/position"
	"github.com/bitebait/otz/internal/tools"
)

func init() {
	registerTalkNative("houseBuy", houseBuyNative)
	registerNamedTalkNative("houseSell", houseSellNative)
	registerNamedTalkNative("houseKick", houseKickNative)
	registerTalkNative("houseDoorList", houseDoorListNative)
	registerTalkNative("houseGuestList", houseGuestListNative)
	registerTalkNative("houseSubOwnerList", houseSubOwnerListNative)
}

func (g *Game) failHouse(p *Player, msg string) bool {
	p.SendCancel(msg)
	g.addMagicEffect(p.Position(), uint8(enums.MAGIC_EFFECT_POFF))
	return false
}

func houseBuyNative(g *Game, c *Creature, _, _ string) bool {
	p := c.player
	if p == nil || !g.cfgBool(config.HouseBuyAndSell) {
		return false
	}
	pos := nextPosition(p.direction, p.Position())
	const door = "You have to be looking at door of flat you would like to purchase."
	tile := g.Map.TileAt(pos)
	if tile == nil || tile.House() == nil {
		return g.failHouse(p, door)
	}
	house := tile.House()
	if house.doorByPosition(pos) == nil {
		return g.failHouse(p, door)
	}
	if !house.IsGuild() {
		if g.houseByPlayerID(p.guid) != nil {
			return g.failHouse(p, "You already rent another house.")
		}
		accountHouses := uint16(g.cfgNum(config.HousesPerAccount))
		if accountHouses > 0 && g.housesCount(p.accountID) >= uint32(accountHouses) {
			plural := ""
			if accountHouses != 1 {
				plural = "s"
			}
			return g.failHouse(p, fmt.Sprintf("You may own only %d house%s per account.", accountHouses, plural))
		}
		if g.cfgBool(config.HouseNeedPremium) && !p.IsPremium() {
			p.SendCancelMessage(enums.RET_YOUNEEDPREMIUMACCOUNT)
			g.addMagicEffect(p.Position(), uint8(enums.MAGIC_EFFECT_POFF))
			return false
		}
		levelToBuyHouse := uint32(g.cfgNum(config.LevelToBuyHouse))
		if p.level < levelToBuyHouse {
			return g.failHouse(p, fmt.Sprintf("You have to be at least Level %d to purchase a house.", int32(levelToBuyHouse)))
		}
	} else {
		if p.guildID == 0 || p.guildLevel != enums.GUILDLEVEL_LEADER {
			return g.failHouse(p, "You have to be at least a guild leader to purchase a hall.")
		}
		if g.houseByGuildID(p.guildID) != nil {
			return g.failHouse(p, "Your guild rents already another hall.")
		}
	}
	if house.owner != 0 {
		return g.failHouse(p, "This flat is already owned by someone else.")
	}
	if houseMoneyShort(g.getMoney(cyl{p: p}), house.price) {
		return g.failHouse(p, "You do not have enough money.")
	}
	outcome, err := g.durable(func(st *stage) (persist.TransferBatch, error) {
		if !st.removeMoney(cyl{p: p}, int64(house.price)) {
			return persist.TransferBatch{}, errNotEnoughMoney
		}
		if err := house.stageSetOwner(st, p.guid, true); err != nil {
			return persist.TransferBatch{}, err
		}
		st.player(p, false, nil)
		return st.build()
	})
	if errors.Is(err, errNotEnoughMoney) {
		return g.failHouse(p, "You do not have enough money.")
	}
	if !g.durableOK(outcome, err, "buy house", house.id) {
		p.SendCancelMessage(enums.RET_NOTPOSSIBLE)
		g.addMagicEffect(p.Position(), uint8(enums.MAGIC_EFFECT_POFF))
		return false
	}
	kind, owner, bank := "house", "", ""
	if house.IsGuild() {
		kind, owner = "hall", "guild owner "
	}
	if g.cfgBool(config.BankSystem) {
		bank = "bank or "
	}
	p.SendTextMessage(enums.MSG_INFO_DESCR, "You have successfully bought this "+kind+", remember to leave money at "+owner+bank+"depot of this town for rent.")
	g.addMagicEffect(p.Position(), uint8(enums.MAGIC_EFFECT_WRAPS_BLUE))
	return false
}

var errNotEnoughMoney = errors.New("not enough money")

func houseMoneyShort(money uint64, price uint32) bool { return money < uint64(price) }

func houseKickNative(g *Game, c *Creature, _, param string, source tools.NameSource) bool {
	p := c.player
	if p == nil {
		return false
	}
	target, ret := g.PlayerByNameWildcardFrom(param, source)
	if ret != enums.RET_NOERROR {
		target = p
	}
	house := g.houseByPlayer(target)
	if house == nil || !house.kickPlayer(p, target) {
		g.addMagicEffect(p.Position(), uint8(enums.MAGIC_EFFECT_POFF))
		p.SendCancelMessage(enums.RET_NOTPOSSIBLE)
	} else {
		g.addMagicEffect(p.Position(), uint8(enums.MAGIC_EFFECT_WRAPS_BLUE))
	}
	return false
}

func houseDoorListNative(g *Game, c *Creature, _, _ string) bool {
	p := c.player
	if p == nil {
		return false
	}
	house := g.houseByPlayer(p)
	if house == nil || !g.waitRentHouse(house.id) || p.IsRemoved() || g.houseByPlayer(p) != house {
		p.SendCancelMessage(enums.RET_NOTPOSSIBLE)
		g.addMagicEffect(p.Position(), uint8(enums.MAGIC_EFFECT_POFF))
		return false
	}
	door := house.doorByPosition(nextPosition(p.direction, p.Position()))
	if door != nil && house.canEditAccessList(door.id, p) {
		g.openHouseList(p, house, door.id)
	} else {
		p.SendCancelMessage(enums.RET_NOTPOSSIBLE)
		g.addMagicEffect(p.Position(), uint8(enums.MAGIC_EFFECT_POFF))
	}
	return false
}

func houseListNative(g *Game, c *Creature, listID uint32) bool {
	p := c.player
	if p == nil {
		return false
	}
	house := g.houseByPlayer(p)
	if house != nil && g.waitRentHouse(house.id) && !p.IsRemoved() &&
		g.houseByPlayer(p) == house && house.canEditAccessList(listID, p) {
		g.openHouseList(p, house, listID)
	} else {
		p.SendCancelMessage(enums.RET_NOTPOSSIBLE)
		g.addMagicEffect(p.Position(), uint8(enums.MAGIC_EFFECT_POFF))
	}
	return false
}

func houseGuestListNative(g *Game, c *Creature, _, _ string) bool {
	return houseListNative(g, c, GuestList)
}
func houseSubOwnerListNative(g *Game, c *Creature, _, _ string) bool {
	return houseListNative(g, c, SubOwnerList)
}

// PlayerUpdateHouseWindow updates a house access list from the player's open window.
func (g *Game) PlayerUpdateHouseWindow(pid uint32, listID uint8, windowTextID uint32, text string) {
	g.PlayerUpdateHouseWindowFrom(pid, listID, windowTextID, text, g.houseNameSource())
}

// PlayerUpdateHouseWindowFrom validates the editor and the source of its submitted text.
func (g *Game) PlayerUpdateHouseWindowFrom(pid uint32, listID uint8, windowTextID uint32, text string, source tools.NameSource) {
	g.assertOnQueue("PlayerUpdateHouseWindow")
	p := g.livePlayer(pid)
	if p == nil {
		return
	}
	house, win, list := p.getEditHouse()
	if house == nil || win != windowTextID || listID != 0 ||
		!g.waitRentHouse(house.id) || g.livePlayer(pid) != p {
		return
	}
	if current, currentWin, _ := p.getEditHouse(); current != house || currentWin != win {
		return
	}
	w := p.houseWindow
	p.setEditHouse(nil, 0)
	if house.canEditAccessList(list, p) {
		original, ok := house.AccessList(list)
		if !ok || source != g.houseNameSource() || !validHouseWindowText(text) ||
			w != nil && (source != w.source || original != w.original) {
			g.refuseHouseWindow(p, house, nil)
			return
		}
		now := g.now()
		if houseListCoolingDown(now, house.nextListUpdate) {
			p.SendCancelMessage(enums.RET_YOUAREEXHAUSTED)
			return
		}
		if w == nil {
			w = &houseWindowText{source: source, original: original, sent: original}
		}
		if text == w.sent {
			if list == GuestList || list == SubOwnerList {
				house.removePlayers(false)
			}
			return
		}
		house.nextListUpdate = now + houseListCooldown
		raw, lookup, err := g.resolveHouseWindow(w, text)
		if err != nil || !validHouseWindowText(raw) {
			g.refuseHouseWindow(p, house, err)
			return
		}
		house.SetAccessList(list, raw, lookup)
	}
}

func houseSellNative(g *Game, c *Creature, _, param string, source tools.NameSource) bool {
	g.houseSell(c.player, param, source)
	return false
}

// HouseSell initiates a house transfer from the owner to another player.
func (g *Game) HouseSell(p *Player, param string) {
	g.houseSell(p, param, tools.NameSourceInternal)
}

func (g *Game) houseSell(p *Player, param string, source tools.NameSource) {
	g.assertOnQueue("HouseSell")
	if p == nil || !g.cfgBool(config.HouseBuyAndSell) {
		return
	}
	h := g.houseByPlayerID(p.guid)
	if h == nil && p.guildID != 0 {
		h = g.houseByGuildID(p.guildID)
	}
	if h == nil || !g.waitRentHouse(h.id) || !g.waitRentPlayer(p.guid, "") || p.IsRemoved() ||
		h.owner == 0 || h.IsGuild() && h.owner != p.guildID || !h.IsGuild() && h.owner != p.guid {
		g.failHouse(p, "You do not rent any flat.")
		return
	}
	if h.IsGuild() && p.guildLevel != enums.GUILDLEVEL_LEADER {
		g.failHouse(p, "You have to be at least a guild leader to sell this hall.")
		return
	}
	buyer, ret := g.PlayerByNameWildcardFrom(param, source)
	if ret != enums.RET_NOERROR {
		p.SendCancelMessage(ret)
		g.addMagicEffect(p.Position(), magicEffectPoff)
		return
	}
	if g.sessionPlayerReserved(buyer) {
		p.SendCancelMessage(enums.RET_NOTPOSSIBLE)
		return
	}
	if buyer == p {
		g.failHouse(p, "You cannot trade with yourself.")
		return
	}
	if h.IsGuild() {
		if buyer.guildID == 0 || buyer.guildLevel != enums.GUILDLEVEL_LEADER {
			g.failHouse(p, "Trade player has to be at least a guild leader to buy a hall.")
			return
		}
		if g.houseByGuildID(buyer.guildID) != nil {
			g.failHouse(p, "Trade player's guild already rents another hall.")
			return
		}
	} else {
		if g.houseByPlayerID(buyer.guid) != nil {
			g.failHouse(p, "Trade player already rents another house.")
			return
		}
		if limit := uint16(g.cfgNum(config.HousesPerAccount)); limit != 0 && g.housesCount(buyer.accountID) >= uint32(limit) {
			s := ""
			if limit != 1 {
				s = "s"
			}
			g.failHouse(p, fmt.Sprintf("Trade player has reached limit of %d house%s per account.", limit, s))
			return
		}
		if !buyer.IsPremium() && g.cfgBool(config.HouseNeedPremium) {
			g.failHouse(p, "Trade player does not have a premium account.")
			return
		}
		if level := uint32(g.cfgNum(config.LevelToBuyHouse)); buyer.level < level {
			g.failHouse(p, fmt.Sprintf("Trade player has to be at least Level %d to buy house.", int32(level)))
			return
		}
	}
	if !position.AreInRange3(3, 3, 0, p.Position(), buyer.Position()) {
		g.failHouse(p, "Trade player is too far away.")
		return
	}
	if !g.payRent(p, h, 0, 0) {
		g.failHouse(p, "You have to pay a pre-rent first.")
		return
	}
	if p.transferContainer == nil {
		p.transferContainer = g.newItem(uint16(enums.ITEM_LOCKER), 0, kindContainer)
	}
	if p.transferContainer != nil {
		it := g.newItem(0, 0, kindItem)
		it.setID(uint16(enums.ITEM_HOUSE_TRANSFER))
		kind := "house"
		if h.IsGuild() {
			kind = "guild hall"
		}
		it.attrs.SetString("description", fmt.Sprintf("It is a %s transfer document for '%s'.", kind, h.name))
		it.SetSubType(1)
		it.setFlag(itemCannotTransform, true)
		p.transferContainer.setParentPlayer(p)
		p.transferContainer.internalAddThing(it)
		if !g.startTrade(p, buyer, it, h) {
			g.internalRemoveItem(it, 1)
			if p.trade.house == nil {
				p.transferContainer.setParentPlayer(nil)
			}
		}
	}
	g.addMagicEffect(p.Position(), uint8(enums.MAGIC_EFFECT_WRAPS_BLUE))
}
