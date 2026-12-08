// SPDX-License-Identifier: GPL-3.0-or-later

package world

import (
	"fmt"
	"slices"

	"github.com/bitebait/otz/internal/config"
	"github.com/bitebait/otz/internal/enums"
	"github.com/bitebait/otz/internal/items"
)

const exhaustNPC = 3

type shopWindow struct {
	npc       *NPC
	offers    []ShopOffer
	buy, sell ShopRef
	catalog   *items.Catalog
	stock     map[uint32]*shopStock
	soldIDs   []uint32
	trading   int
}

type shopStock struct {
	all      bool
	subtypes map[int32]bool
	count    uint32
}

// OpenShop opens an NPC shop for the player with the supplied goods.
func (g *Game) OpenShop(npc *NPC, pid uint32, offers []ShopOffer, buy, sell ShopRef) bool {
	g.assertOnQueue("OpenShop")
	p := g.livePlayer(pid)
	if npc == nil || npc.removing || npc.tile == nil || npc.IsRemoved() || p == nil || p.shopClosing || g.closingNPCShops {
		return false
	}
	g.closeShop(p, false)
	if npc.removing || npc.tile == nil || npc.IsRemoved() || g.livePlayer(pid) != p {
		return false
	}
	p.shop = &shopWindow{npc: npc, offers: slices.Clone(offers), buy: buy, sell: sell}
	npc.shopPlayers = append(npc.shopPlayers, p)
	if p.client != nil {
		p.client.SendShop(p.shop.offers)
		p.sendShopGoods()
	}
	return true
}

// CloseShop closes a shop owned by the given NPC and reports whether it received an NPC and a live player.
func (g *Game) CloseShop(npc *NPC, pid uint32) bool {
	g.assertOnQueue("CloseShop")
	p := g.livePlayer(pid)
	if npc == nil || p == nil {
		return false
	}
	if p.shop != nil && p.shop.npc == npc {
		g.closeShop(p, true)
	}
	return true
}

func (g *Game) closeShop(p *Player, send bool) {
	s := p.shop
	if s == nil {
		return
	}
	p.shop = nil
	if s.npc == nil {
		return
	}
	p.shopClosing = true
	defer func() { p.shopClosing = false }()
	if i := slices.Index(s.npc.shopPlayers, p); i >= 0 {
		s.npc.shopPlayers = slices.Delete(s.npc.shopPlayers, i, i+1)
	}
	if g.Scripts != nil {
		g.Scripts.ReleaseShopRefs(s.npc, s.buy, s.sell)
	}
	g.npcEvent(s.npc, p, "onplayershopclose")
	if g.Scripts != nil {
		g.Scripts.OnNPCEndTrade(s.npc, p)
	}
	if send && p.client != nil {
		p.client.SendCloseShop()
	}
}

// PlayerCloseShop handles a client's request to close the shop.
func (g *Game) PlayerCloseShop(pid uint32) {
	g.assertOnQueue("PlayerCloseShop")
	if p := g.livePlayer(pid); p != nil {
		g.closeShop(p, true)
	}
}

func (s *shopWindow) prepareStock(catalog *items.Catalog) {
	if s.stock != nil && s.catalog == catalog {
		return
	}
	s.catalog = catalog
	s.stock = make(map[uint32]*shopStock)
	s.soldIDs = nil
	for _, offer := range s.offers {
		stock, listed := s.stock[offer.ItemID]
		if offer.SellPrice < 0 {
			if !listed {
				s.stock[offer.ItemID] = nil
			}
			continue
		}
		if stock == nil {
			stock = new(shopStock)
			s.stock[offer.ItemID] = stock
			s.soldIDs = append(s.soldIDs, offer.ItemID)
		}
		t := catalog.Get(int32(offer.ItemID))
		sub := int32(-1)
		if offer.SubType != 0 && t.HasSubType() && !t.Stackable {
			sub = int32(int8(offer.SubType))
		}
		if sub == -1 {
			stock.all = true
		} else if !stock.all {
			if stock.subtypes == nil {
				stock.subtypes = make(map[int32]bool)
			}
			stock.subtypes[sub] = true
		}
	}
	slices.Sort(s.soldIDs)
}

// The 8.60 wire carries one count per item ID, across all accepted subtypes.
func (p *Player) shopInventory(s *shopWindow) (uint32, []ShopGoods) {
	s.prepareStock(p.g.Items)
	var money uint64
	p.visitInventoryItems(false, func(it *Item) {
		if !it.IsContainer() {
			money += uint64(itemWorth(it))
		}
		if stock := s.stock[uint32(it.ID)]; stock != nil && (stock.all || stock.subtypes[int32(it.SubType())]) {
			stock.count += uint32(it.ItemCount())
		}
	})
	out := make([]ShopGoods, 0, len(s.soldIDs))
	for _, id := range s.soldIDs {
		stock := s.stock[id]
		if count := stock.count; count > 0 || len(s.offers) < 5 {
			out = append(out, ShopGoods{ItemID: id, Count: count})
		}
		stock.count = 0
	}
	return uint32(money), out
}

func (p *Player) shopGoods(offers []ShopOffer) []ShopGoods {
	_, goods := p.shopInventory(&shopWindow{offers: offers})
	return goods
}

func (p *Player) sendShopGoods() {
	if s := p.shop; p.client != nil && s != nil && s.trading == 0 {
		money, goods := p.shopInventory(s)
		p.client.SendGoods(money, goods)
	}
}

func (p *Player) notifyShopGoods(it *Item) {
	s := p.shop
	if s == nil || s.trading != 0 || p.client == nil {
		return
	}
	s.prepareStock(p.g.Items)
	if _, listed := s.stock[uint32(it.ID)]; listed || it.Type().Worth != 0 {
		p.sendShopGoods()
	}
}

// PlayerLookInShop handles a client's request to inspect a shop item.
func (g *Game) PlayerLookInShop(pid uint32, spriteID uint16, count uint8) {
	g.assertOnQueue("PlayerLookInShop")
	p := g.livePlayer(pid)
	if p == nil {
		return
	}
	t := g.Items.ByClientID(int32(spriteID))
	if t.ID == 0 {
		return
	}
	sub := int32(count)
	if t.IsFluidContainer() {
		if count == 3 {
			sub = 11
		} else if v, ok := enums.ServerFluid(int(count)); ok {
			sub = int32(v)
		}
	}
	desc := "You see " + g.itemDescription(t, 1, nil, sub, true)
	if p.HasCustomFlag(enums.PlayerCustomFlag_CanSeeItemDetails) {
		desc += fmt.Sprintf("\nItemID: [%d].", t.ID)
	}
	p.SendTextMessage(enums.MSG_INFO_DESCR, desc)
}

// PlayerPurchaseItem handles a client's request to buy an item from the shop.
func (g *Game) PlayerPurchaseItem(pid uint32, spriteID uint16, subType, amount uint8, ignoreCapacity, backpacks bool) {
	g.assertOnQueue("PlayerPurchaseItem")
	g.playerShopTrade(pid, spriteID, subType, amount, ignoreCapacity, backpacks, true)
}

// PlayerSellItem handles a client's request to sell an item to the shop.
func (g *Game) PlayerSellItem(pid uint32, spriteID uint16, subType, amount uint8, ignoreEquipped bool) {
	g.assertOnQueue("PlayerSellItem")
	g.playerShopTrade(pid, spriteID, subType, amount, ignoreEquipped, false, false)
}

func (g *Game) playerShopTrade(pid uint32, spriteID uint16, subType, amount uint8, ignore, backpacks, buying bool) {
	p := g.livePlayer(pid)
	if p == nil {
		return
	}
	if p.HasCondition(conditionExhaust, exhaustNPC) {
		p.SendCancelMessage(enums.RET_YOUHAVETOWAIT)
		return
	}
	s := p.shop
	if s == nil || s.npc == nil {
		return
	}
	t := g.Items.ByClientID(int32(spriteID))
	if t.ID == 0 {
		return
	}
	if t.IsFluidContainer() {
		if v, ok := enums.ServerFluid(int(subType)); ok {
			subType = v
		}
	}
	fluid := t.IsFluidContainer() || t.IsSplash()
	if !slices.ContainsFunc(s.offers, func(o ShopOffer) bool {
		if o.ItemID != uint32(t.ID) {
			return false
		}
		if buying {
			return o.BuyPrice >= 0 && (!fluid || o.SubType == int32(subType))
		}
		return o.SellPrice >= 0
	}) {
		return
	}
	key, ref, event := config.ExhaustOnsell, s.sell, "onplayershopsell"
	if buying {
		key, ref, event = config.ExhaustOnbuy, s.buy, "onplayershopbuy"
		amount = max(amount, 1)
	}
	p.addCondition(ConditionSpec{Type: conditionExhaust, ID: enums.CONDITIONID_DEFAULT, SubID: exhaustNPC, Ticks: g.cfgNum(key)})
	state := s.npc.interaction(p.id)
	state.Amount, state.SubType, state.ItemID, state.Ignore = int32(amount), int32(subType), int32(t.ID), ignore
	if buying {
		state.BuyPrice = s.npc.listPrice(uint16(t.ID), true)
		state.InBackpacks = backpacks
	} else {
		state.SellPrice = s.npc.listPrice(uint16(t.ID), false)
	}
	s.trading++
	defer func() {
		s.trading--
		if p.shop == s {
			p.sendShopGoods()
		}
	}()
	g.npcEvent(s.npc, p, event)
	if g.Scripts != nil && ref.ID != -1 {
		g.Scripts.OnNPCShop(s.npc, ref, p, uint32(t.ID), subType, amount, ignore, backpacks)
	}
}
