// SPDX-License-Identifier: GPL-3.0-or-later

package protogame

import (
	"context"
	"sync/atomic"
	"time"

	"github.com/bitebait/otz/internal/config"
	"github.com/bitebait/otz/internal/enums"
	"github.com/bitebait/otz/internal/netmsg"
	"github.com/bitebait/otz/internal/persist"
	"github.com/bitebait/otz/internal/server"
	"github.com/bitebait/otz/internal/world"
)

// The dispatcher owns game state. The reader accesses the atomic fields.
type Session struct {
	srv  *Server
	d    *Deps
	conn *server.Conn

	inflight chan struct{}

	debugAssertSent bool      // Reader-owned.
	charName        string    // Reader-owned character name for bot logs.
	unknownBytes    uint8     // Reader-owned.
	oversizedSays   uint8     // Reader-owned.
	extInit         bool      // Reader-owned. Distinguishes a full 0x32 bucket from a drained one.
	extCredit       int64     // Reader-owned nanosecond credits.
	extLast         time.Time // Reader-owned clock of the last 0x32 refill.

	// Reader-owned. ctx follows the connection, which cancels it as soon as closing starts;
	// attempt adds the read deadline fixed at the first packet.
	ctx     context.Context
	attempt context.Context
	cancel  context.CancelFunc

	pid      atomic.Uint32 // Zero until Accept or initial creature output.
	accepted atomic.Bool   // m_acceptPackets
	viewer   atomic.Bool   // Cast spectator session.
	acctMgr  atomic.Bool
	removed  atomic.Bool // Death limits inbound packets to logout (0x14).

	// A refused PlayerLogout clears the close reason before the next command.
	logoutClose atomic.Bool

	// Dispatcher-owned.
	player     *world.Player
	known      []uint32           // knownCreatureList
	queued     bool               // Registered with EndFrame.
	statements []pendingStatement // Speech statements staged with the pending frame.

	loginOutputHeld bool
	loginFrames     []loginFrame
	loginVIPNames   map[uint32]string
}

type loginFrame struct {
	message    *netmsg.OutputMessage
	statements []pendingStatement
}

type pendingStatement struct {
	id       uint32
	emission world.StatementEmission
}

var (
	_ server.Protocol  = (*Session)(nil)
	_ world.GameClient = (*Session)(nil)
)

// OnConnect enables the checksum and sends the login challenge.
func (s *Session) OnConnect(c *server.Conn) {
	s.ctx, s.cancel = context.WithCancel(c.Context())
	c.EnableChecksum()
	o := netmsg.GetOutputMessage()
	o.PutU8(0x1F)
	o.PutU16(uint16(s.d.Rand(0, 0xFFFF)))
	o.PutU16(0x00)
	o.PutU8(uint8(s.d.Rand(0, 0xFF)))
	c.Send(o)
}

// OnRecvFirstMessage parses the login frame on the reader goroutine.
func (s *Session) OnRecvFirstMessage(c *server.Conn, msg *netmsg.NetworkMessage) {
	s.parseFirstPacket(c, msg)
}

// Closing reports that the socket is already shutting down, so the dispatcher can skip a player who dropped.
func (s *Session) Closing() bool { return s.conn.Closing() }

// Cancel off the queue first so in-flight admission work stops before the release is posted.
func (s *Session) OnClose(c *server.Conn) {
	if s.cancel != nil {
		s.cancel()
	}
	s.d.Queue.Post(s.release)
}

// Drop a pending login, then detach by player ID and client identity. Repeated releases have no effect.
func (s *Session) release() {
	s.discardLoginOutput()
	s.d.Cmds.CancelLogin(s)
	if pid := s.pid.Load(); pid != 0 {
		s.d.Cmds.ClientDetached(pid, s)
	}
	if s.player != nil {
		s.player.ReleaseClient(s)
	}
}

// Send the refusal directly to the writer before closing.
func (s *Session) disconnectClient(code uint8, text string) {
	o := netmsg.GetOutputMessage()
	o.SetClientLatin1(s.useLatin1())
	o.PutU8(code)
	o.PutText(text)
	s.conn.Send(o)
	s.conn.CloseWith(server.CloseLoginReject)
}

func (s *Session) parseFirstPacket(c *server.Conn, msg *netmsg.NetworkMessage) bool {
	d := s.d
	s.startAttempt(c)
	if d.Status.State() == world.GAMESTATE_SHUTDOWN {
		c.CloseWith(server.CloseServerStop)
		return false
	}

	packet, ok := s.readLoginPacket(c, msg)
	if !ok {
		return false
	}
	if packet.version < ClientVersionMin || packet.version > ClientVersionMax {
		s.disconnectClient(0x14, ClientVersionString)
		return false
	}

	castAccount := false
	if packet.name == "" {
		if d.Config.Load().Bool(config.EnableCast) {
			castAccount = true
		} else {
			if !d.Config.Load().Bool(config.AccountManager) {
				s.disconnectClient(0x0A, "Invalid account name.") // Use refusal opcode 0x0A even on the game socket.
				return false
			}
			packet.name, packet.password = "1", "1"
		}
	}

	switch st := d.Status.State(); {
	case st < world.GAMESTATE_NORMAL:
		s.disconnectClient(0x14, "Gameworld is just starting up, please wait.")
		return false
	case st == world.GAMESTATE_MAINTAIN:
		s.disconnectClient(0x14, "Gameworld is under maintenance, please re-connect in a while.")
		return false
	}

	m := c.Manager()
	ip := c.IP()
	if m.IsDisabled(ip, ProtocolID) {
		s.disconnectClient(0x14, "Too many connections attempts from your IP address, please try again later.")
		return false
	}
	if d.Store.IsIPBanished(ip, persist.MaskAll) {
		s.disconnectClient(0x14, "Your IP is banished!")
		return false
	}

	req := world.LoginRequest{Name: packet.character, OS: packet.os, Version: packet.version, GameMaster: packet.gamemaster, IP: ip}
	if castAccount {
		return s.postCastLogin(c, req, packet.password)
	}
	return s.loginCharacter(c, req, packet.name, packet.password)
}

type loginPacket struct {
	os                        enums.OperatingSystem
	version                   uint16
	gamemaster                bool
	name, character, password string
}

func (s *Session) readLoginPacket(c *server.Conn, msg *netmsg.NetworkMessage) (loginPacket, bool) {
	os := enums.OperatingSystem(msg.GetU16())
	version := msg.GetU16()
	if err := msg.RSADecrypt(s.d.RSA); err != nil {
		c.Manager().ReportRSADecryptFailure(c.Log(), c.IP(), err)
		c.CloseWith(server.CloseDecodeInvalid)
		return loginPacket{}, false
	}

	var key [4]uint32
	for i := range key {
		key[i] = msg.GetU32()
	}
	c.EnableXTEA(key)

	if os >= enums.CLIENTOS_OTCLIENT_LINUX {
		s.sendExtendedOpcodeNow(0x00, "")
	}

	gamemaster := msg.GetU8() != 0
	name, character, password := msg.GetString(), msg.GetString(), msg.GetString()
	s.charName = character
	msg.Skip(6) // The r3777 handshake ignores these trailing bytes.
	if msg.Overrun() {
		c.CloseWith(server.CloseDecodeInvalid)
		return loginPacket{}, false
	}
	return loginPacket{os: os, version: version, gamemaster: gamemaster, name: name, character: character, password: password}, true
}

func (s *Session) postCastLogin(c *server.Conn, req world.LoginRequest, password string) bool {
	d, m, ip := s.d, c.Manager(), req.IP
	// The mode is fixed when the packet is decoded. A reload before the task runs must not relabel it.
	source := s.nameSource()
	if !d.Queue.Post(func() {
		if c.Closing() {
			return
		}
		ticket, failure := d.Cmds.AuthenticateCastFrom(req.Name, password, source)
		if failure != "" {
			m.AddAttempt(ip, ProtocolID, false)
			s.disconnectClient(0x14, failure)
			return
		}
		const castAccountID = 1
		if s.refuseBannedAccount(castAccountID) {
			return
		}
		m.AddAttempt(ip, ProtocolID, true)
		req.Mode, req.Cast, req.AccountID = world.LoginViewer, ticket, castAccountID
		// Login revalidates the ticket across the authentication and attach boundary.
		if !d.Queue.Post(func() {
			if !c.Closing() {
				d.Cmds.Login(req, s)
			}
		}) {
			c.CloseWith(server.CloseGameQueueFull)
		}
	}) {
		c.CloseWith(server.CloseGameQueueFull)
		return false
	}
	return true
}

func (s *Session) loginCharacter(c *server.Conn, req world.LoginRequest, name, password string) bool {
	d, m, ip := s.d, c.Manager(), req.IP
	// The mode is fixed before the account lookup. A reload during that read must not relabel the selector.
	source := s.nameSource()
	id, found := d.Store.GetAccountID(name)
	if !found {
		m.AddAttempt(ip, ProtocolID, false)
		s.disconnectClient(0x14, "Invalid account name.")
		return false
	}

	cfg := d.Config.Load()
	if auth, ok := d.Store.(persist.WorldCharacterAuthenticator); ok {
		// The wire name stays in req.Name so admission can recheck the same selector.
		identity, accepted, err := auth.AuthenticateWorldCharacter(s.attempt, id, req.Name, password, source, cfg)
		if err != nil || !accepted {
			if s.ctx.Err() != nil {
				return false // The connection closed during authentication; release cancels the login.
			}
			m.AddAttempt(ip, ProtocolID, false)
			text := "Invalid password."
			if err != nil {
				// Same refusal admission sends when the character row cannot be read.
				text = "Your character could not be loaded."
			}
			s.disconnectClient(0x14, text)
			return false
		}
		req.Identity = identity
		req.NameSource = &source
		s.charName = identity.Name
	} else if !persist.CheckWorldPassword(d.Store, id, req.Name, password, cfg) {
		m.AddAttempt(ip, ProtocolID, false)
		s.disconnectClient(0x14, "Invalid password.")
		return false
	}

	if s.refuseBannedAccount(id) {
		return false
	}

	m.AddAttempt(ip, ProtocolID, true)
	req.AccountID = id
	if req.Name == "Account Manager" {
		req.Mode = world.LoginManager
	}
	if s.ctx.Err() != nil {
		return false // The connection closed during authentication; release cancels the login.
	}
	// An empty identity keeps NameSource unset. Admission treats that pair as not loaded
	// and resolves the character on its own worker.
	req.Ctx = s.attempt
	if !d.Queue.Post(func() { d.Cmds.Login(req, s) }) {
		c.CloseWith(server.CloseGameQueueFull)
		return false
	}
	return true
}

// startAttempt fixes the read deadline of the login attempt when its first packet arrives,
// before any authentication query, and never renews it.
func (s *Session) startAttempt(c *server.Conn) {
	if s.ctx == nil {
		s.ctx, s.cancel = context.WithCancel(c.Context())
	}
	var cancelAttempt context.CancelFunc
	s.attempt, cancelAttempt = context.WithTimeout(s.ctx, c.ReadTimeout())
	cancelSession := s.cancel
	s.cancel = func() { cancelAttempt(); cancelSession() }
}

func (s *Session) refuseBannedAccount(id uint32) bool {
	ban, banned := s.d.Store.GetBanData(persist.BanRecord{Value: id, Type: persist.BanAccount})
	if !banned || s.d.Store.HasFlag(id, enums.PlayerFlag_CannotBeBanned) {
		return false
	}
	s.disconnectClient(0x14, s.banText(ban))
	return true
}

// During login, send directly to the writer before attaching a player.
func (s *Session) sendExtendedOpcodeNow(opcode uint8, buffer string) {
	o := netmsg.GetOutputMessage()
	putExtendedOpcode(o, opcode, buffer)
	s.conn.Send(o)
}

// SendExtendedOpcode writes an extended opcode. Clients below the extended-opcode operating-system range skip it.
func (s *Session) SendExtendedOpcode(opcode uint8, buffer string) {
	if s.player != nil && s.player.OperatingSystem() < enums.CLIENTOS_OTCLIENT_LINUX {
		return
	}
	if m := s.out(); m != nil {
		putExtendedOpcode(m, opcode, buffer)
	}
}

func putExtendedOpcode(m *netmsg.OutputMessage, opcode uint8, buffer string) {
	m.PutU8(0x32)
	m.PutU8(opcode)
	m.PutString(buffer)
}
