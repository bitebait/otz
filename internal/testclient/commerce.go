// SPDX-License-Identifier: GPL-3.0-or-later

package testclient

import (
	"github.com/bitebait/otz/internal/enums"
	"github.com/bitebait/otz/internal/position"
)

// Weight is in hundredths of an ounce. -1 denotes an unavailable price.
type ShopOffer struct {
	ClientID            uint16
	SubType             uint8
	Name                string
	Weight              uint32
	BuyPrice, SellPrice int32
}

// ShopGood is one item quantity shown in a shop window.
type ShopGood struct {
	ClientID uint16
	Count    uint8
}

// PRIVATE_PN carries neither a receiver nor a channel on the wire.
func (g *Game) SayToNPC(text string) error { return g.Say(enums.SPEAK_PRIVATE_PN, text) }

// LookInShop sends the 0x79 look request for a shop row.
func (g *Game) LookInShop(sprite uint16, count uint8) error {
	return g.Raw(0x79, byte(sprite), byte(sprite>>8), count)
}

// PurchaseItem sends the 0x7A buy request.
func (g *Game) PurchaseItem(sprite uint16, subtype, amount uint8, ignoreCapacity, backpacks bool) error {
	return g.Raw(0x7A, byte(sprite), byte(sprite>>8), subtype, amount, flagByte(ignoreCapacity), flagByte(backpacks))
}

// SellItem sends the 0x7B sell request.
func (g *Game) SellItem(sprite uint16, subtype, amount uint8, ignoreEquipped bool) error {
	return g.Raw(0x7B, byte(sprite), byte(sprite>>8), subtype, amount, flagByte(ignoreEquipped))
}

// CloseShop sends the 0x7C request to leave the shop.
func (g *Game) CloseShop() error { return g.Raw(0x7C) }

// CloseNPCChannel sends the 0x9E request to close the NPC channel.
func (g *Game) CloseNPCChannel() error { return g.Raw(0x9E) }

// RequestTrade sends the 0x7D trade request for one item and partner.
func (g *Game) RequestTrade(pos position.Position, sprite uint16, stack int8, partnerID uint32) error {
	b := putU16(putPos([]byte{0x7D}, pos), sprite)
	return g.Raw(putU32(append(b, byte(stack)), partnerID)...)
}

// LookInTrade sends the 0x7E look request inside an open trade.
func (g *Game) LookInTrade(counter bool, index int8) error {
	return g.Raw(0x7E, flagByte(counter), byte(index))
}

// AcceptTrade sends the 0x7F request to accept the trade.
func (g *Game) AcceptTrade() error { return g.Raw(0x7F) }

// CloseTrade sends the 0x80 request to cancel the trade.
func (g *Game) CloseTrade() error { return g.Raw(0x80) }

// CloseContainer sends the 0x87 request to close one container.
func (g *Game) CloseContainer(cid uint8) error { return g.Raw(0x87, cid) }

// MoveUpContainer sends the 0x88 request to open the parent container.
func (g *Game) MoveUpContainer(cid uint8) error { return g.Raw(0x88, cid) }

// UpdateContainer sends the 0xCA request to refresh one container.
func (g *Game) UpdateContainer(cid uint8) error { return g.Raw(0xCA, cid) }

func flagByte(b bool) byte {
	if b {
		return 1
	}
	return 0
}

func (p *parser) commerce(op byte) {
	m := p.m
	e := Event{Op: op}
	switch op {
	case 0x7A:
		e.ShopOffers = make([]ShopOffer, int(m.GetU8()))
		for i := range e.ShopOffers {
			e.ShopOffers[i] = ShopOffer{ClientID: m.GetU16(), SubType: m.GetU8(), Name: m.GetString(),
				Weight: m.GetU32(), BuyPrice: int32(m.GetU32()), SellPrice: int32(m.GetU32())}
			if m.Overrun() {
				return
			}
		}
	case 0x7B:
		e.Value = m.GetU32()
		e.ShopGoods = make([]ShopGood, int(m.GetU8()))
		for i := range e.ShopGoods {
			e.ShopGoods[i] = ShopGood{ClientID: m.GetU16(), Count: m.GetU8()}
		}
	case 0x7D, 0x7E:
		e.Name = m.GetString()
		e.TradeItems = make([]Item, int(m.GetU8()))
		for i := range e.TradeItems {
			e.TradeItems[i] = p.item()
		}
	}
	if !m.Overrun() {
		p.add(e)
	}
}
