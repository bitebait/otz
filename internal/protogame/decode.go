// SPDX-License-Identifier: GPL-3.0-or-later

// The reader validates and decodes requests. Only the game dispatcher accesses mutable world state.

package protogame

import (
	"strconv"
	"time"

	"github.com/bitebait/otz/internal/config"
	"github.com/bitebait/otz/internal/dispatch"
	"github.com/bitebait/otz/internal/enums"
	"github.com/bitebait/otz/internal/netmsg"
	"github.com/bitebait/otz/internal/position"
	"github.com/bitebait/otz/internal/server"
	"github.com/bitebait/otz/internal/textlog"
	"github.com/bitebait/otz/internal/tools"
	"github.com/bitebait/otz/internal/world"
)

// ParsePacket reads one client opcode. World work is posted to the dispatcher. After the death notice, only logout is accepted.
func (s *Session) ParsePacket(c *server.Conn, msg *netmsg.NetworkMessage) {
	if !s.accepted.Load() || s.d.Status.State() == world.GAMESTATE_SHUTDOWN || msg.Remaining() <= 0 {
		return
	}
	op := msg.GetU8()
	pid := s.pid.Load()

	// After the death notification, only logout is accepted.
	if s.removed.Load() && op != 0x14 {
		return
	}

	if s.viewer.Load() {
		s.parseViewer(c, msg, op)
		return
	}

	if s.acctMgr.Load() { // Account managers can log out or speak. Other opcodes get Cancel Walk.
		switch op {
		case 0x14:
			s.parseLogout(pid)
		case 0x96:
			s.parseSay(c, msg, pid)
		default:
			s.postCancelWalk()
		}
		return
	}

	switch {
	case op == 0x14:
		s.parseLogout(pid)
	case op == 0x1E:
		s.post(func() { s.d.Cmds.PlayerReceivePing(pid) })
	case op == 0x32:
		s.parseExtendedOpcode(c, msg, pid)
	case op >= 0x64 && op <= 0x6D, op >= 0x6F && op <= 0x72:
		s.parseMovement(c, msg, pid, op)
	case op == 0x78:
		s.parseThrow(c, msg, pid)
	case op >= 0x79 && op <= 0x80, op == 0x87, op == 0x88, op == 0x9E, op == 0xCA:
		s.parseCommerce(c, msg, pid, op)
	case op == 0x82:
		s.parseUseItem(c, msg, pid)
	case op == 0x83:
		s.parseUseItemEx(c, msg, pid)
	case op == 0x84:
		s.parseBattleWindow(c, msg, pid)
	case op == 0x89:
		s.parseTextWindow(c, msg, pid)
	case op == 0x8A:
		s.parseHouseWindow(c, msg, pid)
	case op == 0x8C:
		s.parseLookAt(c, msg, pid)
	case op >= 0x96 && op <= 0x9D, op >= 0xAA && op <= 0xAC:
		s.parseChat(c, msg, pid, op)
	case op == 0xA0:
		s.parseFightModes(c, msg, pid)
	case op == 0xA1:
		s.parseAttack(c, msg, pid)
	case op == 0xBE:
		s.post(func() { s.d.Cmds.PlayerCancelAttackAndFollow(pid) })
	case op == 0xE6:
		s.parseBugReport(c, msg, pid)
	case op == 0x85, op >= 0xA2 && op <= 0xA8, op == 0xC9, op == 0xD2, op == 0xD3,
		op == 0xDC, op == 0xDD, op == 0xE7, op == 0xE8, op == 0xF0, op == 0xF1:
		s.parseExtra(c, msg, pid, op)
	default:
		s.parseUnknownByte(c, pid, op)
	}
}

func (s *Session) parseMovement(c *server.Conn, msg *netmsg.NetworkMessage, pid uint32, op uint8) {
	switch {
	case op == 0x64:
		s.parseAutoWalk(c, msg, pid)
	case op >= 0x65 && op <= 0x68:
		s.parseMove(pid, position.Direction(op-0x65))
	case op == 0x69:
		s.post(func() { s.d.Cmds.PlayerStopAutoWalk(pid) })
	case op == 0x6A:
		s.parseMove(pid, position.NORTHEAST)
	case op == 0x6B:
		s.parseMove(pid, position.SOUTHEAST)
	case op == 0x6C:
		s.parseMove(pid, position.SOUTHWEST)
	case op == 0x6D:
		s.parseMove(pid, position.NORTHWEST)
	case op >= 0x6F && op <= 0x72:
		dir := position.Direction(op - 0x6F)
		s.postTimed(func() { s.d.Cmds.PlayerTurn(pid, dir) })
	}
}

func (s *Session) parseChat(c *server.Conn, msg *netmsg.NetworkMessage, pid uint32, op uint8) {
	switch op {
	case 0x96:
		s.parseSay(c, msg, pid)
	case 0x97:
		s.post(func() { s.d.Cmds.PlayerRequestChannels(pid) })
	case 0x98:
		s.parseChannelID(c, msg, func(ch uint16) { s.d.Cmds.PlayerOpenChannel(pid, ch) })
	case 0x99:
		s.parseChannelID(c, msg, func(ch uint16) { s.d.Cmds.PlayerCloseChannel(pid, ch) })
	case 0x9A:
		s.parseName(c, msg, func(n string, source tools.NameSource) {
			s.d.Cmds.PlayerOpenPrivateChannelFrom(pid, n, source)
		})
	case 0x9B:
		s.parseName(c, msg, func(n string, source tools.NameSource) {
			s.d.Cmds.PlayerProcessRuleViolationFrom(pid, n, source)
		})
	case 0x9C:
		s.parseName(c, msg, func(n string, source tools.NameSource) {
			s.d.Cmds.PlayerCloseRuleViolationFrom(pid, n, source)
		})
	case 0x9D:
		s.post(func() { s.d.Cmds.PlayerCancelRuleViolation(pid) })
	case 0xAA:
		s.post(func() { s.d.Cmds.PlayerCreatePrivateChannel(pid) })
	case 0xAB:
		s.parseName(c, msg, func(n string, source tools.NameSource) {
			s.d.Cmds.PlayerChannelInviteFrom(pid, n, source)
		})
	case 0xAC:
		s.parseName(c, msg, func(n string, source tools.NameSource) {
			s.d.Cmds.PlayerChannelExcludeFrom(pid, n, source)
		})
	}
}

func (s *Session) post(t dispatch.Task)      { s.postTask(t, false) }
func (s *Session) postTimed(t dispatch.Task) { s.postTask(t, true) }

// Only the reader posts gameplay tasks, so waiting for a slot preserves packet order.
func (s *Session) postTask(t dispatch.Task, timed bool) {
	ctx := s.conn.Context()
	select {
	case s.inflight <- struct{}{}:
	case <-ctx.Done():
		return
	}
	if ctx.Err() != nil {
		<-s.inflight
		return
	}

	var deadline time.Time
	if timed {
		deadline = time.Now().Add(dispatch.TaskExpiration)
	}
	if !s.d.Queue.Post(func() {
		defer func() { <-s.inflight }()
		if !deadline.IsZero() && deadline.Before(time.Now()) {
			queue, ok := s.d.Queue.(interface{ Flushing() bool })
			if !ok || !queue.Flushing() {
				return
			}
		}
		t()
	}) {
		<-s.inflight
		s.conn.CloseWith(server.CloseGameQueueFull)
	}
}

func closeInvalid(c *server.Conn) { c.CloseWith(server.CloseDecodeInvalid) }

// Cancel Walk writes on the game dispatcher.
func (s *Session) postCancelWalk() { s.post(func() { s.SendCancelWalk() }) }

// Check removal on the dispatcher. A detached player may no longer be reachable by ID.
func (s *Session) parseLogout(pid uint32) {
	s.post(func() {
		// removed is set when the death notice was queued, so that close stays distinct from logout.
		if s.removed.Load() || s.playerRemoved() {
			s.flush()
			reason := server.CloseSessionRemoved
			if s.removed.Load() {
				reason = server.CloseReloginWindow
			}
			s.conn.CloseWith(reason)
			return
		}
		if s.d.Cmds.IsCurrentPlayerClient(pid, s) {
			s.logoutClose.Store(true)
			// Clear on panic too. The dispatcher recovers the task and the session stays up.
			defer s.logoutClose.Store(false)
			s.d.Cmds.PlayerLogout(pid)
			if s.playerRemoved() && !s.conn.Closing() {
				s.conn.CloseWith(server.CloseLogout)
			}
		}
	})
}

func (s *Session) playerRemoved() bool { return s.player != nil && s.player.IsRemoved() }

func (s *Session) parseMove(pid uint32, dir position.Direction) {
	s.post(func() { s.d.Cmds.PlayerMove(pid, dir) })
}

func (s *Session) parseFightModes(c *server.Conn, msg *netmsg.NetworkMessage, pid uint32) {
	rawFight := msg.GetU8()
	rawChase := msg.GetU8()
	rawSecure := msg.GetU8()
	if msg.Overrun() {
		closeInvalid(c)
		return
	}

	fight := world.FIGHTMODE_ATTACK
	switch rawFight {
	case 2:
		fight = world.FIGHTMODE_BALANCED
	case 3:
		fight = world.FIGHTMODE_DEFENSE
	}
	chase := world.CHASEMODE_STANDSTILL
	if rawChase == 1 {
		chase = world.CHASEMODE_FOLLOW
	}
	secure := world.SECUREMODE_OFF
	if rawSecure == 1 {
		secure = world.SECUREMODE_ON
	}
	s.postTimed(func() { s.d.Cmds.PlayerSetFightModes(pid, fight, chase, secure) })
}

func (s *Session) parseAttack(c *server.Conn, msg *netmsg.NetworkMessage, pid uint32) {
	targetID := msg.GetU32()
	if msg.Overrun() {
		closeInvalid(c)
		return
	}
	// r3777 discards two reserved u32 fields without requiring them.
	for i := 0; i < 2 && msg.Remaining() >= 4; i++ {
		msg.GetU32()
	}
	s.post(func() { s.d.Cmds.PlayerSetAttackedCreature(pid, targetID) })
}

var autoWalkDirs = [...]position.Direction{
	1: position.EAST, 2: position.NORTHEAST, 3: position.NORTH, 4: position.NORTHWEST,
	5: position.WEST, 6: position.SOUTHWEST, 7: position.SOUTH, 8: position.SOUTHEAST,
}

func (s *Session) parseAutoWalk(c *server.Conn, msg *netmsg.NetworkMessage, pid uint32) {
	count := int(msg.GetU8())
	path := make([]position.Direction, 0, count)
	for i := 0; i < count; i++ {
		raw := msg.GetU8()
		if raw >= 1 && raw <= 8 {
			path = append(path, autoWalkDirs[raw])
		}
	}
	if msg.Overrun() {
		closeInvalid(c)
		return
	}
	s.post(func() { s.d.Cmds.PlayerAutoWalk(pid, path) })
}

// The 8.60 client encodes hotkey uses with this sentinel position.
func isHotkey(pos position.Position) bool { return pos.X == 0xFFFF && pos.Y == 0 && pos.Z == 0 }

// The stack position is signed char, so 255 becomes -1.
func (s *Session) parseUseItem(c *server.Conn, msg *netmsg.NetworkMessage, pid uint32) {
	pos := msg.GetPosition()
	sprite := msg.GetU16()
	stack := int16(msg.GetI8())
	index := msg.GetU8()
	if msg.Overrun() {
		closeInvalid(c)
		return
	}
	hotkey := isHotkey(pos)
	s.postTimed(func() { s.d.Cmds.PlayerUseItem(pid, pos, stack, index, sprite, hotkey) })
}

func (s *Session) parseUseItemEx(c *server.Conn, msg *netmsg.NetworkMessage, pid uint32) {
	from := msg.GetPosition()
	fromSprite := msg.GetU16()
	fromStack := int16(msg.GetI8())
	to := msg.GetPosition()
	toSprite := msg.GetU16()
	toStack := int16(msg.GetI8())
	if msg.Overrun() {
		closeInvalid(c)
		return
	}
	hotkey := isHotkey(from)
	s.postTimed(func() {
		s.d.Cmds.PlayerUseItemEx(pid, from, fromStack, fromSprite, to, toStack, toSprite, hotkey)
	})
}

func (s *Session) parseBattleWindow(c *server.Conn, msg *netmsg.NetworkMessage, pid uint32) {
	from := msg.GetPosition()
	sprite := msg.GetU16()
	fromStack := int16(msg.GetI8())
	creatureID := msg.GetU32()
	if msg.Overrun() {
		closeInvalid(c)
		return
	}
	hotkey := isHotkey(from)
	s.postTimed(func() { s.d.Cmds.PlayerUseBattleWindow(pid, from, fromStack, creatureID, sprite, hotkey) })
}

// The stack position is signed and the item count is unsigned.
func (s *Session) parseThrow(c *server.Conn, msg *netmsg.NetworkMessage, pid uint32) {
	from := msg.GetPosition()
	sprite := msg.GetU16()
	stack := int16(msg.GetI8())
	to := msg.GetPosition()
	count := msg.GetU8()
	if msg.Overrun() {
		closeInvalid(c)
		return
	}
	if to == from {
		return
	}
	s.postTimed(func() { s.d.Cmds.PlayerMoveThing(pid, from, sprite, stack, to, count) })
}

// A relogin can replace the player client before this task runs.
func (s *Session) postPlayerTask(pid uint32, timed bool, task dispatch.Task) {
	run := func() {
		if !s.removed.Load() && s.d.Cmds.IsCurrentPlayerClient(pid, s) {
			task()
		}
	}
	if timed {
		s.postTimed(run)
	} else {
		s.post(run)
	}
}

// Only the r3777 addGameTaskTimed operations expire in the queue.
func (s *Session) parseCommerce(c *server.Conn, msg *netmsg.NetworkMessage, pid uint32, op uint8) {
	var task dispatch.Task
	var timed bool
	commerce := world.CommerceCommands(s.d.Cmds)
	items := world.ItemCommands(s.d.Cmds)
	switch op {
	case 0x79:
		sprite, count := msg.GetU16(), msg.GetU8() // C++ widens char to u16, then narrows to u8 in Game.
		task = func() { commerce.PlayerLookInShop(pid, sprite, count) }
		timed = true
	case 0x7A:
		sprite, sub, amount := msg.GetU16(), msg.GetU8(), msg.GetU8() // char → u16 → u8
		ignore, backpacks := msg.GetU8() != 0, msg.GetU8() != 0
		task = func() { commerce.PlayerPurchaseItem(pid, sprite, sub, amount, ignore, backpacks) }
		timed = true
	case 0x7B:
		sprite, sub, amount := msg.GetU16(), msg.GetU8(), msg.GetU8() // char → u16 → u8
		ignore := msg.GetU8() != 0
		task = func() { commerce.PlayerSellItem(pid, sprite, sub, amount, ignore) }
		timed = true
	case 0x7C:
		task = func() { commerce.PlayerCloseShop(pid) }
	case 0x7D:
		pos, sprite := msg.GetPosition(), msg.GetU16()
		stack, partner := int16(msg.GetI8()), msg.GetU32() // signed char → i16
		task = func() { commerce.PlayerRequestTrade(pid, pos, stack, partner, sprite) }
	case 0x7E:
		counter, index := msg.GetU8() != 0, int32(msg.GetI8()) // signed char → i32
		task = func() { commerce.PlayerLookInTrade(pid, counter, index) }
		timed = true
	case 0x7F:
		task = func() { commerce.PlayerAcceptTrade(pid) }
	case 0x80:
		task = func() { commerce.PlayerCloseTrade(pid) }
	case 0x87:
		cid := msg.GetU8()
		task = func() { items.PlayerCloseContainer(pid, cid) }
	case 0x88:
		cid := msg.GetU8()
		task = func() { items.PlayerMoveUpContainer(pid, cid) }
	case 0x9E:
		task = func() { commerce.PlayerCloseNPCChannel(pid) }
	case 0xCA:
		cid := msg.GetU8()
		task = func() { items.PlayerUpdateContainer(pid, cid) }
	}
	if msg.Overrun() {
		closeInvalid(c)
		return
	}
	s.postPlayerTask(pid, timed, task)
}

func (s *Session) parseLookAt(c *server.Conn, msg *netmsg.NetworkMessage, pid uint32) {
	pos := msg.GetPosition()
	sprite := msg.GetU16()
	stack := int16(msg.GetI8())
	if msg.Overrun() {
		closeInvalid(c)
		return
	}
	s.postTimed(func() { s.d.Cmds.PlayerLookAt(pid, pos, sprite, stack) })
}

func (s *Session) parseChannelID(c *server.Conn, msg *netmsg.NetworkMessage, task func(ch uint16)) {
	ch := msg.GetU16()
	if msg.Overrun() {
		closeInvalid(c)
		return
	}
	s.post(func() { task(ch) })
}

func (s *Session) parseName(c *server.Conn, msg *netmsg.NetworkMessage, task func(name string, source tools.NameSource)) {
	name := msg.GetString()
	if msg.Overrun() {
		closeInvalid(c)
		return
	}
	source := s.nameSource()
	s.post(func() { task(name, source) })
}

func (s *Session) parseTextWindow(c *server.Conn, msg *netmsg.NetworkMessage, pid uint32) {
	id := msg.GetU32()
	text := msg.GetString()
	if msg.Overrun() {
		closeInvalid(c)
		return
	}
	s.post(func() { s.d.Cmds.PlayerWriteItem(pid, id, text) })
}

// The list selector is the raw byte called doorId in r3777.
func (s *Session) parseHouseWindow(c *server.Conn, msg *netmsg.NetworkMessage, pid uint32) {
	listID := msg.GetU8()
	id := msg.GetU32()
	text := msg.GetString()
	if msg.Overrun() {
		closeInvalid(c)
		return
	}
	source := s.nameSource()
	s.post(func() { s.d.Cmds.PlayerUpdateHouseWindowFrom(pid, listID, id, text, source) })
}

func (s *Session) parseBugReport(c *server.Conn, msg *netmsg.NetworkMessage, pid uint32) {
	comment := msg.GetString()
	if msg.Overrun() {
		closeInvalid(c)
		return
	}
	s.post(func() { s.d.Cmds.PlayerReportBug(pid, comment) })
}

func (s *Session) parseExtendedOpcode(c *server.Conn, msg *netmsg.NetworkMessage, pid uint32) {
	op := msg.GetU8()
	buf := msg.GetString()
	if msg.Overrun() {
		closeInvalid(c)
		return
	}
	s.post(func() { s.d.Cmds.PlayerExtendedOpcode(pid, op, buf) })
}

// The 8.60 client limit is 255 text bytes.
func (s *Session) parseSay(c *server.Conn, msg *netmsg.NetworkMessage, pid uint32) {
	var receiver string
	var channel uint16
	class := enums.SpeakClasses(msg.GetU8())
	switch class {
	case enums.SPEAK_PRIVATE, enums.SPEAK_PRIVATE_RED, enums.SPEAK_RVR_ANSWER:
		receiver = msg.GetString()
	case enums.SPEAK_CHANNEL_Y, enums.SPEAK_CHANNEL_RN, enums.SPEAK_CHANNEL_RA:
		channel = msg.GetU16()
	}
	text := msg.GetString()
	if msg.Overrun() {
		closeInvalid(c)
		return
	}
	if len(text) > 255 {
		s.rejectOversizedSay(c, len(text))
		return
	}
	if s.viewer.Load() {
		s.postTimed(func() { s.d.Cmds.ViewerSay(s, channel, class, text) })
		return
	}
	source := s.nameSource()
	task := func() { s.d.Cmds.PlayerSayFrom(pid, channel, class, receiver, text, source) }
	if s.acctMgr.Load() || class == enums.SPEAK_SAY || class == enums.SPEAK_PRIVATE_PN {
		s.postPlayerTask(pid, true, task)
		return
	}
	s.postTimed(task)
}

const (
	unknownByteLimit     = 8
	oversizedSayLimit    = 8
	parsePacketLogSource = "void ProtocolGame::parsePacket(NetworkMessage&)"
)

func (s *Session) rejectOversizedSay(c *server.Conn, size int) {
	s.oversizedSays++
	switch s.oversizedSays {
	case 1:
		c.Log().EFile("bots/"+s.charName+".log",
			"Attempt to send message with size "+strconv.Itoa(size)+" - client is limited to 255 characters.", true)
	case oversizedSayLimit:
		name := s.charName
		if s.viewer.Load() {
			name = "Cast viewer of " + name + " (" + c.PeerAddr().String() + ")"
		}
		c.Log().Log(parsePacketLogSource, textlog.LogTypeNotice,
			name+" disconnected after "+strconv.Itoa(oversizedSayLimit)+" oversized messages", "PLAYER")
		closeInvalid(c)
	}
}

func (s *Session) parseUnknownByte(c *server.Conn, pid uint32, op uint8) {
	s.unknownBytes++
	if s.unknownBytes == 1 {
		s.logUnknownByte(c, op)
	}
	if s.d.Config.Load().Bool(config.BanUnknownBytes) {
		if cmd, ok := s.d.Cmds.(interface {
			PlayerUnknownByte(uint32, world.SessionClient)
		}); ok {
			s.postPlayerTask(pid, false, func() { cmd.PlayerUnknownByte(pid, s) })
		}
	}
	if s.unknownBytes == unknownByteLimit {
		c.Log().Log(parsePacketLogSource, textlog.LogTypeNotice,
			s.charName+" disconnected after "+strconv.Itoa(unknownByteLimit)+" unknown bytes\n", "PLAYER")
		closeInvalid(c)
	}
}

func (s *Session) logUnknownByte(c *server.Conn, op uint8) {
	hex := "0x" + strconv.FormatUint(uint64(op), 16)
	lg := c.Log()
	lg.Log(parsePacketLogSource, textlog.LogTypeNotice,
		s.charName+" sent unknown byte: "+hex+"\n", "PLAYER")
	lg.EFile("bots/"+s.charName+".log", "["+textlog.FormatDate(s.d.Now())+"] Received byte "+hex, false)
}
