// SPDX-License-Identifier: GPL-3.0-or-later

package world

import (
	"slices"
	"testing"

	"github.com/bitebait/otz/internal/persist"
)

func TestHouseAuctionWithRentDisabledLeavesRentExpiryUnset(t *testing.T) {
	s, _, hs, h, _ := newHouseScenario(t, "houseRentPeriod = \"never\"\n")
	s.must(func() {
		g := s.g
		hs.auctions = []persist.Auction{{HouseID: 1, PlayerID: 1, Bid: 500}}
		g.UpdateHouseAuctions()
		if h.owner != 1 || h.paidUntil != 0 {
			t.Errorf("never: %s", houseDesc(h))
		}
	})
}

func TestHostHouseQueriesAndUpdatesUseLiveHouseState(t *testing.T) {
	s, _, _, h, _ := newHouseScenario(t, "guildHalls = true\n")
	s.must(func() {
		g := s.g
		h2, h3, hall := g.Houses.Get(2, true), g.Houses.Get(3, true), g.Houses.Get(4, true)
		h2.townID, h3.townID, hall.townID = 1, 2, 2
		hall.guild = true
		h.owner, hall.owner = 3, 3
		if got, ok := g.HouseByPlayerGUID(3); !ok || got != h {
			t.Errorf("HouseByPlayerGUID(3) = %v", got)
		}
		if got, ok := g.HouseByPlayerGUID(0); !ok || got != h2 {
			t.Errorf("HouseByPlayerGUID(0) is the first vacant house (not Hall): %v", got)
		}
		if _, ok := g.HouseByPlayerGUID(99); ok {
			t.Error("homeless → nil")
		}
		if got, ok := g.HouseByGuildID(3); !ok || got != hall {
			t.Errorf("HouseByGuildID(3) = %v", got)
		}
		if got := g.TownHouses(2); len(got) != 3 || got[0] != (HouseSlot{1, 1}) || got[1] != (HouseSlot{3, 3}) || got[2] != (HouseSlot{4, 4}) {
			t.Errorf("TownHouses(2) = %v (index 2 is the hole of the city house 1)", got)
		}
		if got := g.TownHouses(0); len(got) != 4 {
			t.Errorf("TownHouses(0) list all: %v", got)
		}
		var ids []uint32
		for _, tw := range g.TownList() {
			ids = append(ids, tw.ID())
		}
		if !slices.Equal(ids, []uint32{1, 2}) {
			t.Errorf("TownList in order of id: %v", ids)
		}
		if id, ok := g.TownIDByName("RHYVES"); !ok || id != 2 {
			t.Errorf("case-insensitive TownIDByName: %d %v", id, ok)
		}
		if name, ok := g.TownNameByID(2); !ok || name != "Rhyves" {
			t.Errorf("TownNameByID: %q %v", name, ok)
		}
		if ok, found := g.SetHouseOwner(1, 2, true); !ok || !found || h.owner != 2 {
			t.Errorf("SetHouseOwner: %v %v", ok, found)
		}
		if ok, found := g.SetHouseOwner(99, 2, true); ok || found {
			t.Error("missing house: false (and script gives named error)")
		}
		if !g.SetHouseAccessList(1, GuestList, "Alice") || g.SetHouseAccessList(99, GuestList, "Alice") {
			t.Error("SetHouseAccessList: true with house, false without")
		}
		if l, _ := h.AccessList(GuestList); l != "Alice" {
			t.Errorf("list = %q", l)
		}
	})
}
