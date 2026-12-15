// SPDX-License-Identifier: GPL-3.0-or-later

package main

import (
	"sync/atomic"
	"testing"
	"time"

	"github.com/bitebait/otz/internal/enums"
	"github.com/bitebait/otz/internal/netmsg"
	"github.com/bitebait/otz/internal/server"
	"github.com/bitebait/otz/internal/testclient"
)

const (
	fixtureBagServer = 1987
	fixtureBagClient = 2853
)

func TestBagTradeView(t *testing.T) {
	catalog := realisticCatalog(t)
	bag := catalog.ByClientID(fixtureBagClient)
	if bag == nil || bag.ID != fixtureBagServer || !bag.IsContainer() {
		t.Fatalf("bag type = %+v", bag)
	}
	a := account{"first", "fixture", "First Merchant"}
	b := account{"second", "fixture", "Second Merchant"}
	for _, tc := range []struct {
		name          string
		clearAmmo     bool
		omitReceived  bool
		wantMismatch  int
		wantConfirmed int
		wantBagDelta  int64
		blameBag      bool
	}{
		{name: "bag stays in the ammo slot", wantConfirmed: 1},
		{name: "server clears the ammo slot", clearAmmo: true, wantMismatch: 1, wantBagDelta: -1, blameBag: true},
		{name: "missing good", omitReceived: true, wantMismatch: 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			first := make(chan *server.Conn, 1)
			offer := func(c *server.Conn, op byte) {
				put(c, func(o *netmsg.OutputMessage) {
					o.PutU8(op)
					o.PutString("fixture")
					o.PutU8(0)
				})
			}
			aAddr := loadgenFixture(t, "trade", a, new(atomic.Int32), func(c *server.Conn, op byte) {
				if op == 0x7D {
					first <- c
					offer(c, 0x7D)
				}
			})
			var firstConn *server.Conn
			bAddr := loadgenFixture(t, "trade", b, new(atomic.Int32), func(c *server.Conn, op byte) {
				switch op {
				case 0x7D:
					firstConn = <-first
					offer(firstConn, 0x7E)
				case 0x7F:
					put(firstConn, func(o *netmsg.OutputMessage) { o.PutU8(0x7F) })
					put(c, func(o *netmsg.OutputMessage) { o.PutU8(0x7F) })
					put(firstConn, func(o *netmsg.OutputMessage) {
						o.PutU8(0x72)
						o.PutU8(bagWindow)
						o.PutU8(0)
						fixtureBagItem(o, 303, 1)
						if tc.clearAmmo {
							o.PutU8(0x79)
							o.PutU8(byte(enums.SLOT_AMMO))
						}
					})
					put(c, func(o *netmsg.OutputMessage) {
						o.PutU8(0x72)
						o.PutU8(bagWindow)
						o.PutU8(0)
						if !tc.omitReceived {
							fixtureBagItem(o, fixtureLeatherHelmet, 1)
						}
					})
				}
			})
			p := realisticFixturePlayer(t, aAddr, a, catalog)
			peer := realisticFixturePlayer(t, bAddr, b, catalog)
			for _, player := range []*realPlayer{p, peer} {
				player.profile = merchant
				player.r.timeout = 300 * time.Millisecond
				dialRealisticFixture(t, player)
			}
			x := testclient.Item{ClientID: fixtureLeatherHelmet}
			y := testclient.Item{ClientID: 303}
			ammo := int(enums.SLOT_AMMO)
			p.game.V.Inventory[ammo] = &testclient.Item{ClientID: fixtureBagClient}
			peer.game.V.Inventory[ammo] = &testclient.Item{ClientID: fixtureBagClient}
			p.game.V.Containers[bagWindow] = &testclient.Container{Items: []testclient.Item{x}}
			peer.game.V.Containers[bagWindow] = &testclient.Container{Items: []testclient.Item{y}}
			offers := p.tradeItems()
			if len(offers) != 1 || offers[0].item.ClientID != fixtureLeatherHelmet || offers[0].slot != 0 {
				t.Fatalf("offers = %+v", offers)
			}
			beforeA, beforeB := p.carried(), peer.carried()
			if beforeA[fixtureBagClient] != 1 || beforeB[fixtureBagClient] != 1 {
				t.Fatalf("ammo bag was not counted: %v %v", beforeA, beforeB)
			}
			p.exchange(peer, offerItem{item: x}, offerItem{item: y})
			p.checkMerchant(false)
			peer.checkMerchant(false)
			got := p.carried().after(beforeA)
			got.add(peer.carried().after(beforeB), 1)
			if got[fixtureBagClient] != tc.wantBagDelta {
				t.Fatalf("client bag delta = %d, stock = %v", got[fixtureBagClient], got)
			}
			report := p.r.result
			mismatch := report.Conservation.FirstMismatch
			if report.Conservation.TradeItemMismatch != tc.wantMismatch ||
				report.Actions["trade"].Confirmed != tc.wantConfirmed ||
				report.Failures["merchant_unexpected_delta"] != 0 ||
				peer.r.result.Failures["merchant_unexpected_delta"] != 0 {
				t.Fatalf("trade result = %+v mismatch = %+v", report.Conservation, mismatch)
			}
			blamed := mismatch != nil && (mismatch.Item == fixtureBagServer || mismatch.ItemDelta[fixtureBagServer] != 0)
			if blamed != tc.blameBag {
				t.Fatalf("bag blame = %v, mismatch = %+v", blamed, mismatch)
			}
		})
	}
}
