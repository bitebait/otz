// SPDX-License-Identifier: GPL-3.0-or-later

package protogame

import (
	"github.com/bitebait/otz/internal/config"
	"github.com/bitebait/otz/internal/enums"
	"github.com/bitebait/otz/internal/netmsg"
	"github.com/bitebait/otz/internal/world"
)

// SendContainer opens a container window, including whether it has a parent.
func (s *Session) SendContainer(cid uint8, container *world.Item, hasParent bool) {
	if m := s.out(); m != nil {
		items := container.Contents()
		putContainer(m, cid, containerView{
			ClientID: container.Type().ClientID, Name: container.Name(),
			Capacity: container.ContainerCapacity(), HasParent: hasParent, Items: items,
		})
	}
}

// SendCloseContainer closes one container window.
func (s *Session) SendCloseContainer(cid uint8) {
	if m := s.out(); m != nil {
		m.PutU8(0x6F)
		m.PutU8(cid)
	}
}

// World already selected which container windows to update.
func (s *Session) SendAddContainerItem(cid uint8, it *world.Item) {
	if m := s.out(); m != nil {
		putAddContainerItem(m, cid, it)
	}
}

// SendUpdateContainerItem replaces one slot in an open container.
func (s *Session) SendUpdateContainerItem(cid, slot uint8, it *world.Item) {
	if m := s.out(); m != nil {
		putUpdateContainerItem(m, cid, slot, it)
	}
}

// SendRemoveContainerItem clears one slot in an open container.
func (s *Session) SendRemoveContainerItem(cid, slot uint8) {
	if m := s.out(); m != nil {
		putRemoveContainerItem(m, cid, slot)
	}
}

// SendShop opens the buy and sell list.
func (s *Session) SendShop(offers []world.ShopOffer) {
	if m := s.out(); m != nil {
		putShop(m, s.d.Game.Items, offers)
	}
}

// SendGoods sends the player's money and the goods the shop will buy.
func (s *Session) SendGoods(money uint32, goods []world.ShopGoods) {
	if m := s.out(); m != nil {
		putGoods(m, s.d.Game.Items, money, goods)
	}
}

// SendCloseShop closes the shop window.
func (s *Session) SendCloseShop() {
	if m := s.out(); m != nil {
		m.PutU8(0x7C)
	}
}

// SendTradeItem shows a trade offer. ack selects the confirmation opcode.
func (s *Session) SendTradeItem(name string, offer []*world.Item, ack bool) {
	if m := s.out(); m != nil {
		putTradeItem(m, name, offer, ack)
	}
}

// SendCloseTrade closes the trade window.
func (s *Session) SendCloseTrade() {
	if m := s.out(); m != nil {
		m.PutU8(0x7F)
	}
}

// OutfitEntry is one look type the player may choose, with its name and addons.
type OutfitEntry struct {
	LookType uint16
	Name     string
	Addons   uint8
}

const outfitsMaxNumber = 25

// SendOutfitWindow sends the current outfit and the choices allowed for this player.
func (s *Session) SendOutfitWindow() {
	if s.player == nil {
		return
	}
	m := s.out()
	if m == nil {
		return
	}
	p := s.player
	var list []OutfitEntry
	if s.d.Outfits != nil {
		list = s.d.Outfits(p)
	}
	putOutfitWindow(m, s.outfitView(&p.Creature, p.DefaultOutfit(), true), p.DefaultOutfit(), list,
		p.HasCustomFlag(enums.PlayerCustomFlag_CanWearAllAddons), !s.d.Config.Load().Bool(config.AddonsPremium) || p.IsPremium())
}

// Send at most 25 outfits. An empty list uses the default outfit.
func putOutfitWindow(m *netmsg.OutputMessage, cur outfitView, def enums.Outfit, list []OutfitEntry, wearAllAddons, addonsOK bool) {
	m.PutU8(0xC8)
	putOutfit(m, cur)
	if len(list) == 0 {
		m.PutU8(1)
		m.PutU16(def.LookType)
		m.PutString("Your outfit")
		m.PutU8(def.LookAddons)
		return
	}
	m.PutU8(uint8(min(outfitsMaxNumber, len(list))))
	for i, e := range list {
		if i >= outfitsMaxNumber {
			break
		}
		m.PutU16(e.LookType)
		m.PutText(e.Name)
		switch {
		case wearAllAddons:
			m.PutU8(0x03)
		case addonsOK:
			m.PutU8(e.Addons)
		default:
			m.PutU8(0x00)
		}
	}
}

// Rule violation speech includes the report age in seconds.
func (s *Session) SendToChannel(c *world.Creature, t enums.SpeakClasses, text string, ch uint16, rvrTime uint32) {
	m := s.out()
	if m == nil {
		return
	}
	s.putStatement(m, speakOf(c), t, text, ch, nil, uint32(world.StatusMillis(s.d.Now())/1000), rvrTime)
}

// SendChannelMessage writes speech in one channel.
func (s *Session) SendChannelMessage(author, text string, t enums.SpeakClasses, ch uint16) {
	if m := s.out(); m != nil {
		putChannelMessage(m, author, text, t, ch)
	}
}

// SendChannelsDialog opens the channel-selection window.
func (s *Session) SendChannelsDialog(list []world.ChannelEntry) {
	if m := s.outWithSpace(2); m != nil {
		putChannelsDialog(m, list)
	}
}

// SendChannel opens a channel.
func (s *Session) SendChannel(id uint16, name string) {
	if m := s.out(); m != nil {
		putIDName(m, 0xAC, id, name)
	}
}

// SendOpenPrivateChannel opens a private conversation.
func (s *Session) SendOpenPrivateChannel(name string) {
	if m := s.out(); m != nil {
		putName(m, 0xAD, name)
	}
}

// Send one speech packet per open report with a reporter, in World order.
func (s *Session) SendRuleViolationsChannel(ch uint16, open []world.RuleViolationEntry) {
	m := s.out()
	if m == nil {
		return
	}
	m.PutU8(0xAE)
	m.PutU16(ch)
	now := uint32(world.StatusMillis(s.d.Now()) / 1000) // OTSYS_TIME()/1000 & 0xFFFFFFFF
	for _, e := range open {
		if e.Reporter == nil {
			continue
		}
		s.putStatement(m, speakOf(e.Reporter), enums.SPEAK_RVR_CHANNEL, e.Text, ch, nil, now, e.Time)
	}
}

// SendRemoveReport drops one name from the report window.
func (s *Session) SendRemoveReport(name string) {
	if m := s.out(); m != nil {
		putName(m, 0xAF, name)
	}
}

// SendRuleViolationCancel cancels a rule-violation report.
func (s *Session) SendRuleViolationCancel(name string) {
	if m := s.out(); m != nil {
		putName(m, 0xB0, name)
	}
}

// SendLockRuleViolation locks the open report so another staff member does not take it.
func (s *Session) SendLockRuleViolation() {
	if m := s.out(); m != nil {
		m.PutU8(0xB1)
	}
}

// SendCreatePrivateChannel tells the client the id of its private channel.
func (s *Session) SendCreatePrivateChannel(id uint16, name string) {
	if m := s.out(); m != nil {
		putIDName(m, 0xB2, id, name)
	}
}

// World handles removal from channels 0 and 1 before this packet.
func (s *Session) SendClosePrivate(id uint16) {
	if m := s.out(); m != nil {
		putClosePrivate(m, id)
	}
}

// SendTextWindow opens editable item text.
func (s *Session) SendTextWindow(windowTextID uint32, it *world.Item, maxLen uint16, canWrite bool) {
	v := textWindowView{WindowTextID: windowTextID, ClientID: it.Type().ClientID, MaxLen: maxLen,
		CanWrite: canWrite, Text: it.Text(), Writer: it.Writer(), Date: it.Date()}
	text, writer, date := v.strings()
	if m := s.outWithSpace(textWindowFixedSize + len(text) + len(writer) + len(date)); m != nil {
		putTextWindow(m, v)
	}
}

// The Lua item ID is already narrowed to u16 before the client sprite lookup.
func (s *Session) SendTextWindowRaw(windowTextID uint32, itemID uint16, text string) {
	if m := s.outWithSpace(textWindowFixedSize + len(limitWindowString(text))); m != nil {
		putTextWindowRaw(m, windowTextID, s.d.Game.Items.Get(int32(itemID)).ClientID, text)
	}
}

// SendHouseWindow opens editable house text.
func (s *Session) SendHouseWindow(windowTextID uint32, text string) {
	if m := s.outWithSpace(houseWindowFixedSize + len(limitWindowString(text))); m != nil {
		putHouseWindow(m, windowTextID, text)
	}
}
