// SPDX-License-Identifier: GPL-3.0-or-later

package testclient

import "github.com/bitebait/otz/internal/position"

// Count applies to stackable and fluid items.
type Item struct {
	ClientID uint16
	Count    uint8
	HasCount bool
}

// lookTypeEx is a client sprite ID.
type Outfit struct {
	LookType                       uint16
	Head, Body, Legs, Feet, Addons uint8
	LookTypeEx                     uint16
}

// Creature is one creature described on the wire.
type Creature struct {
	ID                     uint32
	Name                   string
	Health                 uint8 // Percent.
	Dir                    uint8
	Outfit                 Outfit
	LightLevel, LightColor uint8
	Speed                  uint16
	Skull, Shield, Emblem  uint8
	Blocking               bool
}

// Thing is an item or a creature id on a tile.
type Thing struct {
	Item     *Item
	Creature uint32 // Zero for an item.
}

// Container is one open container window.
type Container struct {
	ID        uint8
	ClientID  uint16
	Name      string
	Capacity  uint8
	HasParent bool
	Items     []Item
}

// Stats is the player status block.
type Stats struct {
	Health, MaxHealth        uint16
	Capacity                 uint32 // Hundredths of capacity.
	Experience               uint32
	Level                    uint16
	LevelPercent             uint8
	Mana, MaxMana            uint16
	MagicLevel, MagicPercent uint8
	Soul                     uint8
	Stamina                  uint16
}

// Skills holds level and percent for the seven skill slots.
type Skills [7][2]uint8

// ChannelInfo is one channel id and name.
type ChannelInfo struct {
	ID   uint16
	Name string
}

// OutfitChoice is one outfit the player may select.
type OutfitChoice struct {
	LookType uint16
	Name     string
	Addons   uint8
}

// Event is one decoded game message.
type Event struct {
	Quests    []QuestEntry
	Missions  []QuestMission
	Op        byte
	ID        uint32
	Flag      bool
	Name      string
	Text      string
	Class     byte
	Level     uint16
	Channel   uint16
	Dir       byte
	Value     uint32
	Color     byte
	Slot      int
	Stack     int
	Pos       position.Position
	Old       position.Position
	Thing     *Thing
	Item      *Item
	Stats     *Stats
	Skills    *Skills
	Current   *Outfit
	Outfits   []OutfitChoice
	Channels  []ChannelInfo
	Writer    string
	Date      string // An empty date means no timestamp.
	Things    []Thing
	CID       byte
	Container *Container
	Raw       []byte

	ShopOffers []ShopOffer
	ShopGoods  []ShopGood // Shop quantities. Value contains the gold amount.
	TradeItems []Item     // Trade root and children in breadth-first order. Name identifies the player.
}

// 8.60 autowalk direction codes.
var autoWalkCode = map[position.Direction]byte{
	position.EAST: 1, position.NORTHEAST: 2, position.NORTH: 3, position.NORTHWEST: 4,
	position.WEST: 5, position.SOUTHWEST: 6, position.SOUTH: 7, position.SOUTHEAST: 8,
}
