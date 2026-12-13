// SPDX-License-Identifier: GPL-3.0-or-later

package protogame

import (
	"math"
	"sort"
	"strings"
	"time"

	"github.com/bitebait/otz/internal/enums"
	"github.com/bitebait/otz/internal/items"
	"github.com/bitebait/otz/internal/netmsg"
	"github.com/bitebait/otz/internal/position"
	"github.com/bitebait/otz/internal/textlog"
	"github.com/bitebait/otz/internal/world"
)

// Map server fluid types to client colors.
var fluidMap = [8]uint8{0x00, 0x01, 0x05, 0x03, 0x06, 0x08, 0x09, 0x02}

// Only stackables, fluids and splashes include a subtype byte.
func putItemRaw(m *netmsg.OutputMessage, clientID uint16, stackable, fluid bool, sub uint16) {
	m.PutU16(clientID)
	if stackable {
		m.PutU8(uint8(sub))
	} else if fluid {
		m.PutU8(fluidMap[sub%8])
	}
}

func putItem(m *netmsg.OutputMessage, it *world.Item) {
	t := it.Type()
	putItemRaw(m, t.ClientID, t.Stackable, t.IsSplash() || t.IsFluidContainer(), it.SubType())
}

// Compute the percentage in float32 before rounding up, as r3777 does.
func healthPercent(health, maxHealth int32, hidden bool) uint8 {
	if hidden {
		return 0
	}
	if maxHealth < 1 {
		maxHealth = 1
	}
	return uint8(int32(math.Ceil(float64(float32(health) * 100 / float32(maxHealth)))))
}

type outfitView struct {
	Show     bool // outfitWindow || !player || (!invisible && (!ghost || !ghostInvisibleEffect))
	Outfit   enums.Outfit
	ExClient uint16 // Client sprite ID for lookTypeEx.
}

func putOutfit(m *netmsg.OutputMessage, v outfitView) {
	if !v.Show {
		m.PutU32(0)
		return
	}
	m.PutU16(v.Outfit.LookType)
	switch {
	case v.Outfit.LookType != 0:
		m.PutU8(v.Outfit.LookHead)
		m.PutU8(v.Outfit.LookBody)
		m.PutU8(v.Outfit.LookLegs)
		m.PutU8(v.Outfit.LookFeet)
		m.PutU8(v.Outfit.LookAddons)
	case v.Outfit.LookTypeEx != 0:
		m.PutU16(v.ExClient) // putItemId
	default:
		m.PutU16(v.Outfit.LookTypeEx)
	}
}

type creatureView struct {
	ID         uint32
	Name       string
	HideName   bool
	HideHealth bool
	Health     int32
	MaxHealth  int32
	Direction  uint8
	Outfit     outfitView
	LightLevel uint8 // 0xFF when the observer has PlayerCustomFlag_HasFullLight.
	LightColor uint8
	StepSpeed  uint16
	Skull      uint8 // player->getSkullType(creature)
	Shield     uint8 // player->getPartyShield(creature)
	Emblem     uint8 // player->getGuildEmblem(creature)
	Blocking   bool  // !player->canWalkthrough(creature)
}

// An unknown creature entry includes the evicted ID and the name. A known entry supplies only the ID.
func putCreature(m *netmsg.OutputMessage, v creatureView, known bool, remove uint32) {
	if !known {
		m.PutU16(0x61)
		m.PutU32(remove)
		m.PutU32(v.ID)
		if v.HideName {
			m.PutString("")
		} else {
			m.PutString(m.NameBytes(v.Name))
		}
	} else {
		m.PutU16(0x62)
		m.PutU32(v.ID)
	}
	m.PutU8(healthPercent(v.Health, v.MaxHealth, v.HideHealth))
	m.PutU8(v.Direction)
	putOutfit(m, v.Outfit)
	m.PutU8(v.LightLevel)
	m.PutU8(v.LightColor)
	m.PutU16(v.StepSpeed)
	m.PutU8(v.Skull)
	m.PutU8(v.Shield)
	if !known {
		m.PutU8(v.Emblem)
	}
	m.PutU8(b2u(v.Blocking))
}

func b2u(b bool) uint8 {
	if b {
		return 1
	}
	return 0
}

type statsView struct {
	Health, MaxHealth int32
	FreeCap           float64
	Experience        uint64
	Level             uint32
	LevelPercent      int32
	Mana, MaxMana     int32
	MagLevel          uint32
	MagLevelPercent   int32
	Soul              int32
	StaminaMinutes    uint32
}

// Clamp high-rate stats to the wire widths.
func putStats(m *netmsg.OutputMessage, v statsView) {
	m.PutU8(0xA0)
	m.PutU16(uint16(min(max(v.Health, 0), math.MaxUint16)))
	m.PutU16(uint16(min(max(v.MaxHealth, 0), math.MaxUint16)))
	var capacity uint32
	if v.FreeCap > 0 {
		capacity = uint32(min(v.FreeCap*100, math.MaxUint32)) // Capacity in hundredths.
	}
	m.PutU32(capacity)
	if v.Experience > 0x7FFFFFFF { // The client hangs above 2,147,483,647.
		m.PutU32(0x7FFFFFFF)
	} else {
		m.PutU32(uint32(v.Experience))
	}
	m.PutU16(uint16(min(v.Level, math.MaxUint16)))
	m.PutU8(uint8(v.LevelPercent))
	m.PutU16(uint16(min(max(v.Mana, 0), math.MaxUint16)))
	m.PutU16(uint16(min(max(v.MaxMana, 0), math.MaxUint16)))
	m.PutU8(uint8(min(v.MagLevel, math.MaxUint8)))
	m.PutU8(uint8(v.MagLevelPercent))
	m.PutU8(uint8(v.Soul))
	m.PutU16(uint16(v.StaminaMinutes))
}

func putSkills(m *netmsg.OutputMessage, sk [7][2]int32) {
	m.PutU8(0xA1)
	for _, s := range sk {
		m.PutU8(uint8(min(max(s[0], 0), math.MaxUint8)))
		m.PutU8(uint8(min(max(s[1], 0), math.MaxUint8)))
	}
}

func putTextMessage(m *netmsg.OutputMessage, class enums.MessageClasses, text string) {
	m.PutU8(0xB4)
	m.PutU8(uint8(class))
	m.PutText(text)
}

// The client numbers effects from 1.
func putMagicEffect(m *netmsg.OutputMessage, pos position.Position, effect uint8) {
	m.PutU8(0x83)
	m.PutPosition(pos)
	m.PutU8(effect + 1)
}

func putCreatureOutfit(m *netmsg.OutputMessage, id uint32, v outfitView) {
	m.PutU8(0x8E)
	m.PutU32(id)
	putOutfit(m, v)
}

type containerView struct {
	ClientID  uint16
	Name      string
	Capacity  uint32
	HasParent bool
	Items     []*world.Item
}

// Container capacity is narrowed to a byte.
func putContainer(m *netmsg.OutputMessage, cid uint8, v containerView) {
	m.PutU8(0x6E)
	m.PutU8(cid)
	m.PutU16(v.ClientID)
	m.PutText(v.Name)
	m.PutU8(uint8(v.Capacity))
	m.PutU8(b2u(v.HasParent))
	n := min(len(v.Items), 255)
	m.PutU8(uint8(n))
	for _, it := range v.Items[:n] {
		putItem(m, it)
	}
}

// putShop emits the sendShop and AddShopItem layouts.
func putShop(m *netmsg.OutputMessage, catalog *items.Catalog, offers []world.ShopOffer) {
	m.PutU8(0x7A)
	n := min(len(offers), 255)
	m.PutU8(uint8(n))
	for _, offer := range offers[:n] {
		typ := catalog.Get(int32(offer.ItemID)) // Items::operator[](int32_t)
		m.PutU16(typ.ClientID)
		sub := uint8(1)
		switch {
		case typ.IsFluidContainer() || typ.IsSplash():
			index := offer.SubType % int32(len(fluidMap)) // Signed remainder in C++.
			sub = 0                                       // Negative remainders use CLIENTFLUID_EMPTY.
			if index >= 0 {
				sub = fluidMap[index]
			}
		case typ.Stackable || typ.Charges != 0:
			sub = uint8(offer.SubType)
		}
		m.PutU8(sub)
		m.PutText(offer.Name)
		m.PutU32(uint32(typ.Weight * 100)) // float32 ounces × 100, truncated to hundredths of an ounce.
		m.PutU32(uint32(offer.BuyPrice))
		m.PutU32(uint32(offer.SellPrice)) // Prices are i32 gold amounts. -1 is encoded as 0xffffffff.
	}
}

// World provides quantities in order of server item ID.
func putGoods(m *netmsg.OutputMessage, catalog *items.Catalog, money uint32, goods []world.ShopGoods) {
	m.PutU8(0x7B)
	m.PutU32(money) // Physical coins in units of gold.
	n := min(len(goods), 255)
	m.PutU8(uint8(n))
	for _, good := range goods[:n] {
		m.PutU16(catalog.Get(int32(uint16(good.ItemID))).ClientID) // putItemId(uint16_t)
		m.PutU8(uint8(min(good.Count, 255)))
	}
}

// World sends at most 100 items in breadth-first order from the root.
func putTradeItem(m *netmsg.OutputMessage, name string, offer []*world.Item, ack bool) {
	if ack {
		m.PutU8(0x7D)
	} else {
		m.PutU8(0x7E)
	}
	m.PutString(m.NameBytes(name))
	m.PutU8(uint8(len(offer)))
	for _, it := range offer {
		putItem(m, it)
	}
}

func putAddContainerItem(m *netmsg.OutputMessage, cid uint8, it *world.Item) {
	m.PutU8(0x70)
	m.PutU8(cid)
	putItem(m, it)
}

func putUpdateContainerItem(m *netmsg.OutputMessage, cid, slot uint8, it *world.Item) {
	m.PutU8(0x71)
	m.PutU8(cid)
	m.PutU8(slot)
	putItem(m, it)
}

func putRemoveContainerItem(m *netmsg.OutputMessage, cid, slot uint8) {
	m.PutU8(0x72)
	m.PutU8(cid)
	m.PutU8(slot)
}

// The client numbers projectile effects from 1.
func putDistanceShoot(m *netmsg.OutputMessage, from, to position.Position, effect uint8) {
	m.PutU8(0x85)
	m.PutPosition(from)
	m.PutPosition(to)
	m.PutU8(effect + 1)
}

func putAnimatedText(m *netmsg.OutputMessage, pos position.Position, color uint8, text string) {
	m.PutU8(0x84)
	m.PutPosition(pos)
	m.PutU8(color)
	m.PutText(text)
}

func putCreatureHealth(m *netmsg.OutputMessage, id uint32, health, maxHealth int32, hidden bool) {
	m.PutU8(0x8C)
	m.PutU32(id)
	m.PutU8(healthPercent(health, maxHealth, hidden))
}

// The skull code is relative to the observer.
func putCreatureSkull(m *netmsg.OutputMessage, id uint32, skull enums.Skulls) {
	m.PutU8(0x90)
	m.PutU32(id)
	m.PutU8(uint8(skull))
}

func putCreatureSquare(m *netmsg.OutputMessage, id uint32, color uint8) {
	m.PutU8(0x86)
	m.PutU32(id)
	m.PutU8(color)
}

// Light level and color are narrowed to a byte.
func putWorldLight(m *netmsg.OutputMessage, level, color uint32, fullLight bool) {
	m.PutU8(0x82)
	if fullLight {
		m.PutU8(0xFF)
	} else {
		m.PutU8(uint8(level))
	}
	m.PutU8(uint8(color))
}

func putCreatureLight(m *netmsg.OutputMessage, id uint32, level, color uint32, fullLight bool) {
	m.PutU8(0x8D)
	m.PutU32(id)
	if fullLight {
		m.PutU8(0xFF)
	} else {
		m.PutU8(uint8(level))
	}
	m.PutU8(uint8(color))
}

// The 8.60 client holds at most ten entries in a tile stack.
func putAddTileItem(m *netmsg.OutputMessage, pos position.Position, stackpos uint32, it *world.Item) {
	if stackpos >= 10 {
		return
	}
	m.PutU8(0x6A)
	m.PutPosition(pos)
	m.PutU8(uint8(stackpos))
	putItem(m, it)
}

func putUpdateTileItem(m *netmsg.OutputMessage, pos position.Position, stackpos uint32, it *world.Item) {
	if stackpos >= 10 {
		return
	}
	m.PutU8(0x6B)
	m.PutPosition(pos)
	m.PutU8(uint8(stackpos))
	putItem(m, it)
}

func putRemoveTileItem(m *netmsg.OutputMessage, pos position.Position, stackpos uint32) {
	if stackpos >= 10 {
		return
	}
	m.PutU8(0x6C)
	m.PutPosition(pos)
	m.PutU8(uint8(stackpos))
}

func putInventoryItem(m *netmsg.OutputMessage, slot world.Slot, it *world.Item) {
	if it == nil {
		putRemoveInventoryItem(m, slot)
		return
	}
	m.PutU8(0x78)
	m.PutU8(uint8(slot))
	putItem(m, it)
}

func putRemoveInventoryItem(m *netmsg.OutputMessage, slot world.Slot) {
	m.PutU8(0x79)
	m.PutU8(uint8(slot))
}

func putVIP(m *netmsg.OutputMessage, guid uint32, name string, online bool) {
	m.PutU8(0xD2)
	m.PutU32(guid)
	m.PutString(m.NameBytes(name))
	m.PutU8(b2u(online))
}

type speakView struct {
	GUID      uint32
	Viewer    bool
	Present   bool
	IsPlayer  bool
	Name      string
	HideName  bool
	SpeakType enums.SpeakClasses // A monster's non-NONE speech type overrides the requested type.
	Level     uint16
	NoLevel   bool // Account manager or PlayerCustomFlag_HideLevel.
	Pos       position.Position
}

// Only player speech increments the statement counter. An explicit position overrides the speaker's.
func putSpeak(m *netmsg.OutputMessage, v speakView, class enums.SpeakClasses, text string, channel uint16,
	pos *position.Position, statement func() uint32, nowSec uint32, since uint32) (uint32, world.StatementEmission, bool) {
	size, start := m.Size(), m.Position()
	var id uint32
	var level uint16
	var name string
	if v.Present {
		if v.IsPlayer {
			id = statement()
		}
		if v.SpeakType != enums.SPEAK_CLASS_NONE {
			class = v.SpeakType
		}
		switch class {
		case enums.SPEAK_CHANNEL_RA:
		case enums.SPEAK_RVR_ANSWER:
			name = "Gamemaster"
		default:
			if !v.HideName {
				name, _, _ = strings.Cut(v.Name, "\x00")
			}
		}
		if v.IsPlayer && class != enums.SPEAK_RVR_ANSWER && !v.NoLevel {
			level = v.Level
		}
	}
	text, _, _ = strings.Cut(text, "\x00")
	wireName := m.NameBytes(name)
	wireText := m.EncodeText(text)
	m.PutU8(0xAA)
	m.PutU32(id)
	m.PutString(wireName)
	m.PutU16(level)
	m.PutU8(uint8(class))
	// The size check uses the encoded length so a shorter wire value is not discarded.
	// StatementEmission keeps the stored name and the unconverted text.
	expected := 12 + len(wireName) + len(wireText) // Opcode, ID, two string prefixes, level and speech class.
	expected += putSpeakContext(m, class, channel, pos, v, nowSec, since)
	m.PutString(wireText)
	if int(m.Size()-size) != expected {
		m.SetSize(size)
		m.SetPosition(start)
		return 0, world.StatementEmission{}, false
	}
	return id, world.StatementEmission{AuthorGUID: v.GUID, Name: name, Class: class, Text: text,
		Reportable: v.IsPlayer && v.GUID != 0 && name != "" && !v.Viewer && class != enums.SPEAK_RVR_ANSWER}, true
}

func putSpeakContext(m *netmsg.OutputMessage, class enums.SpeakClasses, channel uint16,
	pos *position.Position, v speakView, nowSec, since uint32) int {
	switch class {
	case enums.SPEAK_SAY, enums.SPEAK_WHISPER, enums.SPEAK_YELL, enums.SPEAK_MONSTER_SAY,
		enums.SPEAK_MONSTER_YELL, enums.SPEAK_PRIVATE_NP:
		switch {
		case pos != nil:
			m.PutPosition(*pos)
		case v.Present:
			m.PutPosition(v.Pos)
		default:
			m.PutPosition(position.Position{X: 0, Y: 0, Z: 7})
		}
		return 5
	case enums.SPEAK_CHANNEL_Y, enums.SPEAK_CHANNEL_RN, enums.SPEAK_CHANNEL_RA, enums.SPEAK_CHANNEL_O,
		enums.SPEAK_CHANNEL_W:
		m.PutU16(channel)
		return 2
	case enums.SPEAK_RVR_CHANNEL:
		m.PutU32(nowSec - since)
		return 4
	}
	return 0
}

// The client interprets 0x0032 as draw speed.
func putLoginHeader(m *netmsg.OutputMessage, id uint32, canReportBugs bool, reasons int32, nameFlags, stmtFlags uint8) {
	m.PutU8(0x0A)
	m.PutU32(id)
	m.PutU16(0x32)
	m.PutU8(b2u(canReportBugs))
	if reasons > 1 {
		m.PutU8(0x0B)
		for i := int32(0); i < 20; i++ {
			switch {
			case i < 4:
				m.PutU8(nameFlags)
			case i < reasons:
				m.PutU8(stmtFlags)
			default:
				m.PutU8(0)
			}
		}
	}
}

// Channel messages carry a u16 channel for every speech type.
func putChannelMessage(m *netmsg.OutputMessage, author, text string, class enums.SpeakClasses, channel uint16) {
	m.PutU8(0xAA)
	m.PutU32(0)
	m.PutString(m.NameBytes(author))
	m.PutU16(0)
	m.PutU8(uint8(class))
	m.PutU16(channel)
	m.PutText(text)
}

// Keep the u8 count aligned with the encoded list.
func putChannelsDialog(m *netmsg.OutputMessage, list []world.ChannelEntry) {
	if !m.HasSpace(2) {
		return
	}
	list = netmsg.FittingPrefix(m, list, math.MaxUint8, 2, func(e world.ChannelEntry) (int, bool) {
		return netmsg.StringFieldsSize(2, m.EncodeText(e.Name))
	})
	m.PutU8(0xAB)
	m.PutU8(uint8(len(list)))
	for _, e := range list {
		m.PutU16(e.ID)
		m.PutString(m.EncodeText(e.Name))
	}
}

func putIDName(m *netmsg.OutputMessage, op uint8, id uint16, name string) {
	m.PutU8(op)
	m.PutU16(id)
	m.PutText(name)
}

func putName(m *netmsg.OutputMessage, op uint8, name string) {
	m.PutU8(op)
	m.PutString(m.NameBytes(name))
}

// World handles leaving channels 0 and 1.
func putClosePrivate(m *netmsg.OutputMessage, id uint16) {
	m.PutU8(0xB3)
	m.PutU16(id)
}

type textWindowView struct {
	WindowTextID uint32
	ClientID     uint16 // Client sprite ID from Item::items[id].
	MaxLen       uint16
	CanWrite     bool
	Text, Writer string
	Date         int64 // Item date as time_t. Zero means no date.
}

const (
	textWindowFixedSize  = 1 + 4 + 2 + 2 + 3*2 // Opcode, window ID, item ID, maximum or actual length, and three string prefixes.
	houseWindowFixedSize = 1 + 1 + 4 + 2       // Opcode, list selector, window ID and string prefix.
)

func limitWindowString(s string) string {
	s = s[:min(len(s), netmsg.MaxStringSize)]
	if end := strings.IndexByte(s, 0); end >= 0 { // PutString stops at the first NUL.
		return s[:end]
	}
	return s
}

// Reserve frame space for the remaining fields.
func fitWindowString(m *netmsg.OutputMessage, s string, reserved int) string {
	if m.HasSpace(reserved + len(s)) {
		return s
	}
	return s[:sort.Search(len(s), func(n int) bool { return !m.HasSpace(reserved + n + 1) })]
}

func (v textWindowView) strings() (text, writer, date string) {
	if v.Date > 0 {
		date = textlog.FormatLegacyDate(time.Unix(v.Date, 0))
	}
	return limitWindowString(v.Text), v.Writer, date
}

// Writable windows advertise maxLen. Read-only windows advertise the encoded text length.
func putTextWindow(m *netmsg.OutputMessage, v textWindowView) {
	v.Text = m.EncodeText(v.Text)
	text, writer, date := v.strings()
	writer, _, _ = strings.Cut(writer, "\x00")
	writer = limitWindowString(m.NameBytes(writer))
	reserved := textWindowFixedSize + len(date)
	if !m.HasSpace(reserved) {
		return
	}
	text = fitWindowString(m, text, reserved)
	writer = fitWindowString(m, writer, reserved+len(text))
	m.PutU8(0x96)
	m.PutU32(v.WindowTextID)
	m.PutU16(v.ClientID)
	if v.CanWrite {
		m.PutU16(v.MaxLen)
	} else {
		m.PutU16(uint16(len(text)))
	}
	m.PutString(text)
	m.PutString(writer)
	m.PutString(date)
}

// Raw dialog windows use empty writer and date fields.
func putTextWindowRaw(m *netmsg.OutputMessage, windowTextID uint32, clientID uint16, text string) {
	putTextWindow(m, textWindowView{WindowTextID: windowTextID, ClientID: clientID, Text: text})
}

// r3777 always sends a zero house-list selector.
func putHouseWindow(m *netmsg.OutputMessage, windowTextID uint32, text string) {
	if !m.HasSpace(houseWindowFixedSize) {
		return
	}
	text = fitWindowString(m, limitWindowString(text), houseWindowFixedSize)
	m.PutU8(0x97)
	m.PutU8(0)
	m.PutU32(windowTextID)
	m.PutString(text)
}
