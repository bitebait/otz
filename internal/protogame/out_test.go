// SPDX-License-Identifier: GPL-3.0-or-later

package protogame

import (
	"slices"
	"testing"

	"github.com/bitebait/otz/internal/enums"
	"github.com/bitebait/otz/internal/netmsg"
	"github.com/bitebait/otz/internal/world"
)

func BenchmarkOut_StatsAndSkills(b *testing.B) {
	stats := statsView{Health: 180, MaxHealth: 245, FreeCap: 121.75, Experience: 123456,
		Level: 20, LevelPercent: 40, Mana: 90, MaxMana: 120, MagLevel: 8, MagLevelPercent: 20,
		Soul: 100, StaminaMinutes: 2450}
	skills := [7][2]int32{{20, 25}, {22, 30}, {35, 60}, {10, 0}, {10, 0}, {33, 85}, {16, 10}}
	m := netmsg.GetOutputMessage()
	defer m.Release()
	for b.Loop() {
		m.Free()
		putStats(m, stats)
		putSkills(m, skills)
	}
}

func BenchmarkOut_Speak(b *testing.B) {
	speaker := speakView{Present: true, IsPlayer: true, GUID: 13, Name: "Knight", Level: 20}
	statement := func() uint32 { return 42 }
	m := netmsg.GetOutputMessage()
	defer m.Release()
	for b.Loop() {
		m.Free()
		putSpeak(m, speaker, enums.SPEAK_CHANNEL_Y, "Looking for a team for the quest.", 5, nil, statement, 0, 0)
	}
}

func TestPutShopEncodesOfferFieldsAndLimitsCount(t *testing.T) {
	cat := realCatalog(t)
	type shopTest struct {
		offer  world.ShopOffer
		sub    byte
		weight uint32
	}
	cases := []shopTest{
		{world.ShopOffer{ItemID: 2005, SubType: 9, Name: "bucket", BuyPrice: 7, SellPrice: -1}, 1, 2000},
		{world.ShopOffer{ItemID: 2005, SubType: -1, Name: "bucket", BuyPrice: 7, SellPrice: -1}, 0, 2000},
		{world.ShopOffer{ItemID: 2016, SubType: 9, Name: "pool", BuyPrice: -1, SellPrice: 1}, 1, 0},
		{world.ShopOffer{ItemID: 2016, SubType: -1, Name: "pool"}, 0, 0},
		{world.ShopOffer{ItemID: 2016, SubType: -8, Name: "pool"}, 0, 0},
		{world.ShopOffer{ItemID: 2006, SubType: -1, Name: "vial"}, 1, 180}, // XML weight 180 would encode as 179 with a float64 intermediate.
		{world.ShopOffer{ItemID: 2148, SubType: 258, Name: "gold coin"}, 2, 10},
		{world.ShopOffer{ItemID: 2164, SubType: -1, Name: "ring"}, 255, 100},
		{world.ShopOffer{ItemID: 2455, SubType: 258, Name: "crossbow", BuyPrice: 360, SellPrice: 150}, 1, 4000},
	}
	var offers []world.ShopOffer
	want := []byte{0x7A, byte(len(cases))}
	for _, tc := range cases {
		offers = append(offers, tc.offer)
		sprite := cat.Get(int32(tc.offer.ItemID)).ClientID
		want = append(want, join(le16(int(sprite)), []byte{tc.sub}, lstr(tc.offer.Name), le32(tc.weight),
			le32(uint32(tc.offer.BuyPrice)), le32(uint32(tc.offer.SellPrice)))...)
	}
	eq(t, "7A in offer order", payload(func(m *netmsg.OutputMessage) { putShop(m, cat, offers) }), want...)
	offer := offers[0]
	want = append([]byte{0x7A, 255}, slices.Repeat(want[2:2+17+len(offer.Name)], 255)...)
	offers = slices.Repeat([]world.ShopOffer{offer}, 256)
	eq(t, "7A limits the list", payload(func(m *netmsg.OutputMessage) { putShop(m, cat, offers) }), want...)
}

func TestPutGoodsEncodesBalanceAndClampsCounts(t *testing.T) {
	cat := realCatalog(t)
	vial := le16(int(cat.Get(2006).ClientID))
	coin := le16(int(cat.Get(2148).ClientID))
	goods := []world.ShopGoods{{ItemID: 2006}, {ItemID: 2148, Count: 300}, {ItemID: 0x10000 + 2006, Count: 0xFFFFFFFE}}
	eq(t, "7B gold u32, zeros, saturation, order and item-id reduction for putItemId",
		payload(func(m *netmsg.OutputMessage) { putGoods(m, cat, 0xF2345678, goods) }),
		join([]byte{0x7B, 0x78, 0x56, 0x34, 0xF2, 3}, vial, []byte{0}, coin, []byte{255}, vial, []byte{255})...)
	goods = slices.Repeat([]world.ShopGoods{{ItemID: 2148, Count: 70}}, 256)
	eq(t, "7B limits the list", payload(func(m *netmsg.OutputMessage) { putGoods(m, cat, 0, goods) }),
		append([]byte{0x7B, 0, 0, 0, 0, 255}, slices.Repeat(append(coin, 70), 255)...)...)
}
