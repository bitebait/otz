// SPDX-License-Identifier: GPL-3.0-or-later

package protogame

import (
	"math"

	"github.com/bitebait/otz/internal/config"
	"github.com/bitebait/otz/internal/enums"
	"github.com/bitebait/otz/internal/netmsg"
	"github.com/bitebait/otz/internal/position"
	"github.com/bitebait/otz/internal/server"
	"github.com/bitebait/otz/internal/tools"
	"github.com/bitebait/otz/internal/world"
)

// Accept binds the session to the player the world accepted and records the account-manager flag.
func (s *Session) Accept(playerID uint32, accountManager bool) {
	if s.d.Game != nil {
		s.player = s.d.Game.PlayerByID(playerID)
	}
	s.acctMgr.Store(accountManager)
	s.pid.Store(playerID)
	s.accepted.Store(true)
	if s.loginOutputHeld {
		s.loginOutputHeld = false
		for _, frame := range s.loginFrames {
			if s.conn.Send(frame.message) {
				for _, st := range frame.statements {
					s.d.Cmds.RecordStatement(s, st.id, st.emission)
				}
			}
		}
		s.loginFrames = nil
		s.queueOutput()
	}
}

// HoldLoginOutput keeps the initial frame pending until the world accepts the login.
func (s *Session) HoldLoginOutput() { s.loginOutputHeld = true }

// SetLoginVIPNames installs the names resolved by the admission worker for the initial frame.
func (s *Session) SetLoginVIPNames(names map[uint32]string) { s.loginVIPNames = names }

// DisconnectClient sends a disconnect dialog and closes the connection.
func (s *Session) DisconnectClient(code uint8, text string) {
	s.disconnectClient(code, text)
	s.discardLoginOutput()
}

// DisconnectLogout marks a voluntary logout completed after the packet task returned.
func (s *Session) DisconnectLogout() {
	s.logoutClose.Store(true)
	s.Disconnect()
}

// Post release before the dispatcher can stop accepting tasks during shutdown.
func (s *Session) Disconnect() {
	reason := server.CloseServerDisconnect
	if s.logoutClose.CompareAndSwap(true, false) {
		reason = server.CloseLogout
	}
	s.conn.CloseWith(reason)
	s.discardLoginOutput()
	s.d.Queue.Post(s.release)
}

func (s *Session) discardLoginOutput() {
	if !s.loginOutputHeld {
		return
	}
	s.loginOutputHeld = false
	for _, frame := range s.loginFrames {
		frame.message.Release()
	}
	s.loginFrames = nil
	clear(s.statements)
	s.statements = s.statements[:0]
	s.conn.Flush() // The closed connection discards the pending frame.
}

// useLatin1 reports the encoding of the current config snapshot. A missing holder stays raw.
func (s *Session) useLatin1() bool {
	if s == nil || s.d == nil || s.d.Config == nil {
		return false
	}
	return s.d.Config.Load().ClientEncoding() == config.ClientEncodingLatin1
}

// nameSource is the wire mode in effect for a name field decoded on this read.
func (s *Session) nameSource() tools.NameSource {
	if s.useLatin1() {
		return tools.NameSourceLatin1
	}
	return tools.NameSourceRaw
}

// Register the session with EndFrame on its first write in a frame.
func (s *Session) out() *netmsg.OutputMessage {
	m := s.conn.OutputBuffer()
	if m != nil && !s.queued {
		if m.Size() == 0 {
			m.SetClientLatin1(s.useLatin1())
		}
		if !s.loginOutputHeld {
			s.queueOutput()
		}
	}
	return m
}

func (s *Session) queueOutput() {
	if !s.queued {
		s.queued = true
		s.srv.dirty = append(s.srv.dirty, s)
	}
}

// The initial creature update can bind the player before Accept.
func (s *Session) adopt(c *world.Creature) {
	if s.player == nil {
		if p := c.Player(); p != nil {
			s.player = p
			s.pid.Store(p.ID())
		}
	}
}

func (s *Session) isSelf(c *world.Creature) bool { return s.player != nil && c.Player() == s.player }

func (s *Session) fullLight() bool {
	return s.player.HasCustomFlag(enums.PlayerCustomFlag_HasFullLight)
}

// The first self update sends the login header, map and player state.
func (s *Session) SendAddCreature(c *world.Creature, pos position.Position, stackpos uint32) {
	s.adopt(c)
	if s.player == nil || !s.canSeeCreature(c) {
		return
	}
	m := s.out()
	if m == nil {
		return
	}
	if !s.isSelf(c) {
		s.putTileCreature(m, pos, stackpos, c)
		return
	}
	p := s.player
	var reasons int32
	var nameFlags, stmtFlags uint8
	if g := p.Group(); g != nil {
		reasons, nameFlags, stmtFlags = int32(g.ViolationReasons), uint8(g.NameViolationFlags), uint8(g.StatementViolationFlags)
	}
	putLoginHeader(m, p.ID(), p.HasFlag(enums.PlayerFlag_CanReportBugs), reasons, nameFlags, stmtFlags)

	s.putAddMapDescription(m, p.Position(), pos)
	for i := world.SLOT_FIRST; i < world.SLOT_LAST; i++ {
		putInventoryItem(m, i, p.InventoryItem(i))
	}
	putStats(m, s.statsView())
	putSkills(m, s.skillsView())

	wl := s.d.Game.WorldLight()
	putWorldLight(m, wl.Level, wl.Color, s.fullLight())
	cl := c.CreatureLight()
	putCreatureLight(m, c.ID(), cl.Level, cl.Color, s.fullLight())

	p.SendIcons() // Send icons to the owner and to cast viewers.
	names := s.loginVIPNames
	s.loginVIPNames = nil
	for _, guid := range p.VIPList() {
		name, ok := names[guid]
		if names == nil {
			name, ok = s.d.Store.GetNameByGUID(guid, false)
		}
		if !ok {
			continue
		}
		tmp := s.d.Game.PlayerByName(name)
		putVIP(m, guid, name, tmp != nil && s.player.CanSeeCreature(&tmp.Creature))
	}
}

func (s *Session) statsView() statsView {
	p := s.player
	return statsView{
		Health: p.Health(), MaxHealth: p.MaxHealth(), FreeCap: p.FreeCapacity(), Experience: p.Experience(),
		Level: p.Level(), LevelPercent: p.LevelPercent(), Mana: p.Mana(), MaxMana: p.MaxMana(),
		MagLevel: p.MagicLevel(), MagLevelPercent: p.MagicLevelPercent(), Soul: p.Soul(), StaminaMinutes: p.StaminaMinutes(),
	}
}

func (s *Session) skillsView() (sk [7][2]int32) {
	for i := range sk {
		sk[i][0] = s.player.Skill(enums.Skills(i), world.SKILL_LEVEL)
		sk[i][1] = s.player.Skill(enums.Skills(i), world.SKILL_PERCENT)
	}
	return
}

// SendCreatureSay writes speech. A cast viewer receives it only from the broadcaster.
func (s *Session) SendCreatureSay(c *world.Creature, t enums.SpeakClasses, text string, pos *position.Position) {
	if s.viewer.Load() && (c == nil || !s.isSelf(c)) {
		return // Cast viewers receive speech only from the broadcaster.
	}
	m := s.out()
	if m == nil {
		return
	}
	s.putStatement(m, speakOf(c), t, text, 0, pos, uint32(world.StatusMillis(s.d.Now())/1000), 0)
}

// A nil speaker has zero ID and level and an empty name.
func speakOf(c *world.Creature) (v speakView) {
	if c == nil {
		return
	}
	v = speakView{Present: true, Name: c.Name(), HideName: c.HideName(), SpeakType: c.SpeakType(), Pos: c.Position()}
	if sp := c.Player(); sp != nil {
		v.IsPlayer = true
		v.GUID = sp.GUID()
		v.Level = uint16(sp.Level())
		v.NoLevel = sp.IsAccountManager() || sp.HasCustomFlag(enums.PlayerCustomFlag_HideLevel)
	}
	return
}

// SendCreatureHealth updates the health bar of a visible creature.
func (s *Session) SendCreatureHealth(c *world.Creature) {
	if s.player == nil || !s.canSeeCreature(c) {
		return
	}
	if m := s.out(); m != nil {
		putCreatureHealth(m, c.ID(), c.Health(), c.MaxHealth(), c.HideHealth())
	}
}

// SendCreatureLight updates the light of a visible creature.
func (s *Session) SendCreatureLight(c *world.Creature) {
	if s.player == nil || !s.canSeeCreature(c) {
		return
	}
	if m := s.out(); m != nil {
		l := c.CreatureLight()
		putCreatureLight(m, c.ID(), l.Level, l.Color, s.fullLight())
	}
}

// SendChangeSpeed updates the speed of a visible creature.
func (s *Session) SendChangeSpeed(c *world.Creature, speed uint32) {
	if s.player == nil || !s.canSeeCreature(c) {
		return
	}
	if m := s.out(); m != nil {
		m.PutU8(0x8F)
		m.PutU32(c.ID())
		m.PutU16(uint16(min(speed, math.MaxUint16)))
	}
}

// SendMagicEffect draws an effect at a visible position. An effect id past the last known effect is ignored.
func (s *Session) SendMagicEffect(pos position.Position, effect uint8) {
	if s.player == nil || effect > uint8(enums.MAGIC_EFFECT_LAST) || !s.canSeePos(pos) {
		return
	}
	if m := s.out(); m != nil {
		putMagicEffect(m, pos, effect)
	}
}

// SendAnimatedText draws floating text at a visible position.
func (s *Session) SendAnimatedText(pos position.Position, color uint8, text string) {
	if s.player == nil || !s.canSeePos(pos) {
		return
	}
	if m := s.out(); m != nil {
		putAnimatedText(m, pos, color, text)
	}
}

// A projectile is visible when either endpoint is in view.
func (s *Session) SendDistanceShoot(from, to position.Position, effect uint8) {
	if s.player == nil || effect > uint8(enums.SHOOT_EFFECT_LAST) || (!s.canSeePos(from) && !s.canSeePos(to)) {
		return
	}
	if m := s.out(); m != nil {
		putDistanceShoot(m, from, to, effect)
	}
}

// SendCreatureSkull sends the skull this player assigns to a visible creature.
func (s *Session) SendCreatureSkull(c *world.Creature) {
	if s.player == nil || !s.canSeeCreature(c) {
		return
	}
	if m := s.out(); m != nil {
		putCreatureSkull(m, c.ID(), s.player.SkullType(c))
	}
}

// SendCreatureSquare marks a visible creature with a colored square.
func (s *Session) SendCreatureSquare(c *world.Creature, color uint8) {
	if s.player == nil || !s.canSeeCreature(c) {
		return
	}
	if m := s.out(); m != nil {
		putCreatureSquare(m, c.ID(), color)
	}
}

// SendWorldLight sends the ambient light, including the full-light override.
func (s *Session) SendWorldLight(l enums.LightInfo) {
	if m := s.out(); m != nil {
		putWorldLight(m, l.Level, l.Color, s.fullLight())
	}
}

// SendAddInventoryItem writes the item now in an inventory slot.
func (s *Session) SendAddInventoryItem(slot world.Slot, it *world.Item) {
	if m := s.out(); m != nil {
		putInventoryItem(m, slot, it)
	}
}

// SendUpdateInventoryItem replaces the item shown in an inventory slot.
func (s *Session) SendUpdateInventoryItem(slot world.Slot, it *world.Item) {
	if m := s.out(); m != nil {
		putInventoryItem(m, slot, it)
	}
}

// SendRemoveInventoryItem clears an inventory slot.
func (s *Session) SendRemoveInventoryItem(slot world.Slot) {
	if m := s.out(); m != nil {
		putRemoveInventoryItem(m, slot)
	}
}

// SendStats sends the player's bars and capacities.
func (s *Session) SendStats() {
	if m := s.out(); m != nil && s.player != nil {
		putStats(m, s.statsView())
	}
}

// SendSkills sends the player's skill levels.
func (s *Session) SendSkills() {
	if m := s.out(); m != nil && s.player != nil {
		putSkills(m, s.skillsView())
	}
}

// SendIcons sends the condition-icon bitmask.
func (s *Session) SendIcons(icons int32) {
	if m := s.out(); m != nil {
		m.PutU8(0xA2)
		m.PutU16(uint16(icons))
	}
}

// SendCancelTarget clears the client's attack target.
func (s *Session) SendCancelTarget() {
	if m := s.out(); m != nil {
		m.PutU8(0xA3)
		m.PutU32(0)
	}
}

// SendTextMessage writes a classified console message.
func (s *Session) SendTextMessage(class enums.MessageClasses, text string) {
	if m := s.out(); m != nil {
		putTextMessage(m, class, text)
	}
}

// SendCancel writes a small status message.
func (s *Session) SendCancel(text string) {
	if m := s.out(); m != nil {
		putTextMessage(m, enums.MSG_STATUS_SMALL, text)
	}
}

// SendCancelWalk tells the client to stop on the player's current direction.
func (s *Session) SendCancelWalk() {
	if s.player == nil {
		return
	}
	if m := s.out(); m != nil {
		m.PutU8(0xB5)
		m.PutU8(uint8(s.player.Direction()))
	}
}

// Queue the death notification before limiting incoming packets to logout.
func (s *Session) SendReLoginWindow() {
	if m := s.out(); m != nil {
		m.PutU8(0x28)
	}
	s.removed.Store(true)
}

// Empty FYI messages and messages over 1018 bytes can hang the 8.60 client.
func (s *Session) SendFYIBox(text string) {
	text = netmsg.EncodeClientText(text, s.useLatin1())
	if text == "" || len(text) > 1018 {
		s.conn.Log().Printf("[Warning - ProtocolGame::sendFYIBox] Trying to send an empty or oversized message.\n")
		return
	}
	if m := s.out(); m != nil {
		m.PutU8(0x15)
		m.PutString(text)
	}
}

// SendVIP adds one VIP entry and its online state.
func (s *Session) SendVIP(guid uint32, name string, online bool) {
	if m := s.out(); m != nil {
		putVIP(m, guid, name, online)
	}
}

// SendPing writes the keepalive opcode.
func (s *Session) SendPing() {
	if m := s.out(); m != nil {
		m.PutU8(0x1E)
	}
}

// Start a new frame if the next opcode would exceed the pending frame's capacity.
func (s *Session) outWithSpace(size int) *netmsg.OutputMessage {
	m := s.out()
	if m != nil && m.Size() != 0 && !m.HasSpace(size) {
		if s.loginOutputHeld {
			frame := netmsg.GetOutputMessage()
			copy(frame.Buffer()[frame.Position():], m.OutputBuffer())
			frame.SetSize(m.Size())
			s.loginFrames = append(s.loginFrames, loginFrame{frame, s.statements})
			s.statements = nil
			m.Free()
			m.SetClientLatin1(s.useLatin1())
			return m
		}
		s.flush()
		m = s.out()
	}
	return m
}
