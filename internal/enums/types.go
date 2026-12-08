// SPDX-License-Identifier: GPL-3.0-or-later

package enums

// War ports War_t. Its arrays have WAR_LAST+1 (2) entries.
type War struct {
	War     uint32
	Type    WarType
	IDs     [WAR_LAST + 1]uint32
	Names   [WAR_LAST + 1]string
	Frags   [WAR_LAST + 1]uint16
	Limit   uint16
	End     int64 // time_t
	Status  int8
	Payment uint64
}

// Outfit ports Outfit_t. Equality compares all fields, as in Outfit_t::operator==.
type Outfit struct {
	LookType, LookTypeEx                               uint16
	LookHead, LookBody, LookLegs, LookFeet, LookAddons uint8
}

// LightInfo ports the C++ LightInfo struct.
type LightInfo struct {
	Level, Color uint32
}

// ShopInfo ports the C++ ShopInfo struct. The constructor defaults are subType 1 and prices -1.
type ShopInfo struct {
	ItemID    uint32
	SubType   int32
	BuyPrice  int32
	SellPrice int32
	ItemName  string
}

// NewShopInfo uses the C++ defaults for ShopInfo(_itemId).
func NewShopInfo(itemID uint32) ShopInfo {
	return ShopInfo{ItemID: itemID, SubType: 1, BuyPrice: -1, SellPrice: -1}
}
