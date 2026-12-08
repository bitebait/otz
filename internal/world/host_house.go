// SPDX-License-Identifier: GPL-3.0-or-later

package world

// HouseSlot pairs a house ID with its index in the world house list.
type HouseSlot struct{ Index, ID uint32 }

// HouseByPlayerGUID looks up the house owned by a character.
func (g *Game) HouseByPlayerGUID(guid uint32) (*House, bool) {
	g.assertOnQueue("HouseByPlayerGUID")
	h := g.houseByPlayerID(guid)
	return h, h != nil
}

// HouseByGuildID looks up the house owned by a guild.
func (g *Game) HouseByGuildID(guildID uint32) (*House, bool) {
	g.assertOnQueue("HouseByGuildID")
	h := g.houseByGuildID(guildID)
	return h, h != nil
}

// TownHouses lists the houses belonging to a town.
func (g *Game) TownHouses(townID uint32) []HouseSlot {
	g.assertOnQueue("TownHouses")
	var out []HouseSlot
	for i, id := range g.Houses.IDs() {
		if h := g.Houses.Get(id, false); townID == 0 || h.townID == townID {
			out = append(out, HouseSlot{Index: uint32(i + 1), ID: h.id})
		}
	}
	return out
}

// TownList returns towns in ascending ID order.
func (g *Game) TownList() []*Town {
	g.assertOnQueue("TownList")
	var out []*Town
	g.Towns.Each(func(t *Town) { out = append(out, t) })
	return out
}

// TownIDByName resolves a loaded town name to its identifier.
func (g *Game) TownIDByName(name string) (uint32, bool) {
	g.assertOnQueue("TownIDByName")
	if t := g.Towns.ByName(name); t != nil {
		return t.ID(), true
	}
	return 0, false
}

// TownNameByID looks up the name of a loaded town.
func (g *Game) TownNameByID(id uint32) (string, bool) {
	g.assertOnQueue("TownNameByID")
	if t := g.Towns.ByID(id); t != nil {
		return t.Name(), true
	}
	return "", false
}

// SetHouseOwner attempts to change the owner and reports success and whether the house exists.
func (g *Game) SetHouseOwner(houseID, owner uint32, clean bool) (ok, found bool) {
	g.assertOnQueue("SetHouseOwner")
	h := g.Houses.Get(houseID, false)
	if h == nil {
		return false, false
	}
	return h.SetOwnerEx(owner, clean), true
}

// SetHouseAccessList requests an access-list update and reports whether the house exists.
func (g *Game) SetHouseAccessList(houseID, listID uint32, text string) bool {
	g.assertOnQueue("SetHouseAccessList")
	h := g.Houses.Get(houseID, false)
	if h == nil {
		return false
	}
	h.SetAccessList(listID, text, g.houseLookup())
	return true
}

// CleanHouse attempts to clean the house and reports whether the house exists.
func (g *Game) CleanHouse(houseID uint32) bool {
	g.assertOnQueue("CleanHouse")
	h := g.Houses.Get(houseID, false)
	if h == nil {
		return false
	}
	h.clean()
	return true
}

// UpdateHouseAuctions applies completed house auctions.
func (g *Game) UpdateHouseAuctions() bool {
	g.assertOnQueue("UpdateHouseAuctions")
	return g.UpdateAuctions(g.nowSeconds())
}
