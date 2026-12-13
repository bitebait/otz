// SPDX-License-Identifier: GPL-3.0-or-later

package protomanager

import (
	"crypto/subtle"
	"math"
	"slices"
	"time"

	"github.com/bitebait/otz/internal/config"
	"github.com/bitebait/otz/internal/dispatch"
	"github.com/bitebait/otz/internal/enums"
	"github.com/bitebait/otz/internal/netmsg"
	"github.com/bitebait/otz/internal/server"
	"github.com/bitebait/otz/internal/textlog"
	"github.com/bitebait/otz/internal/tools"
	"github.com/bitebait/otz/internal/world"
)

// Request and response opcodes are numbered independently.
const (
	login byte = iota + 1
	logout
	keepAlive
	ping
	lua
	userInfo
	chatRequest
	chatOpen
	chatClose
	chatTalk
)

const (
	errorReply byte = iota + 1
	success
	failure
	hello
	bye
	pong
	output
	users
	userAdd
	userRemove
	userData
	chatList
	chatUsers
	chatUserAdd
	chatUserRemove
	chatMessage
)

// Deps supplies the dispatcher, world interfaces, configuration, Lua executor, and clock.
type Deps struct {
	Queue      interface{ Post(dispatch.Task) bool }
	World      world.ManagerCommands
	Status     world.Status
	Config     *config.Holder
	ExecuteLua func(string) bool
	Now        func() time.Time
}

// The game dispatcher owns sessions. The transport queues their writes.
type Server struct {
	d       Deps
	clients map[*session]bool // The map includes pre-login sessions. True means authenticated.
	dirty   []*session        // Sessions with buffered output in this frame.
	stopped bool
}

var (
	_ world.ChatObserver     = (*Server)(nil)
	_ world.PresenceObserver = (*Server)(nil)
)

// New creates a manager server and defaults to the system clock when Now is nil.
func New(d Deps) *Server {
	if d.Now == nil {
		d.Now = time.Now
	}
	return &Server{d: d, clients: make(map[*session]bool)}
}

// Service returns the loopback-only manager protocol service.
func (s *Server) Service() server.Service {
	return server.Service{
		ID: 0xFD, Name: "manager protocol", LoopbackOnly: true,
		OnLoopbackRejected: s.logForbidden,
		New: func(c *server.Conn) server.Protocol {
			return &session{server: s, conn: c, start: uint32(s.d.Now().Unix())}
		},
	}
}

func (s *Server) logForbidden(c *server.Conn) {
	if s.d.Config.Load().Bool(config.ManagerLogs) {
		c.Log().Log("Manager::allow", textlog.LogTypeEvent, "forbidden connection attempt", "MANAGER "+c.Addr().String())
	}
}

// EndFrame flushes pending session output on the dispatcher.
func (s *Server) EndFrame() {
	// A rejected write can log a warning and queue more frames.
	for i := 0; i < len(s.dirty); i++ {
		p := s.dirty[i]
		p.queued = false
		p.conn.Flush()
	}
	clear(s.dirty)
	s.dirty = s.dirty[:0]
}

// Shutdown runs on the dispatcher after removing World observers.
func (s *Server) Shutdown() {
	s.stopped = true
	s.EndFrame()
	for p := range s.clients {
		p.conn.Close()
	}
	clear(s.clients)
}

type session struct {
	server   *Server
	conn     *server.Conn
	start    uint32 // Session start is Unix seconds.
	tries    uint8
	channels map[uint16]struct{}
	queued   bool
}

// OnConnect leaves admission and the greeting to the first message.
func (p *session) OnConnect(*server.Conn) {}

func (p *session) outputBuffer() *netmsg.OutputMessage {
	m := p.conn.OutputBuffer()
	if m != nil && !p.queued {
		p.queued = true
		p.server.dirty = append(p.server.dirty, p)
	}
	return m
}

// addLogLine emits constant text, including on login failure.
func (p *session) addLogLine(level textlog.LogType, message string) {
	if !p.server.d.Config.Load().Bool(config.ManagerLogs) {
		return
	}
	channel := "MANAGER"
	if addr := p.conn.Addr(); addr.IsValid() {
		channel += " " + addr.String()
	}
	p.conn.Log().Log("ProtocolManager::addLogLine", level, message, channel)
}

func (p *session) post(task dispatch.Task) {
	if !p.server.d.Queue.Post(task) {
		p.conn.Close()
	}
}

// OnRecvFirstMessage queues admission and greets accepted peers before authentication.
func (p *session) OnRecvFirstMessage(c *server.Conn, _ *netmsg.NetworkMessage) {
	s := p.server
	p.post(func() {
		cfg := s.d.Config.Load()
		limit := cfg.Number(config.ManagerConnectionsLimit)
		if c.Closing() || s.stopped || s.d.Status.State() == world.GAMESTATE_SHUTDOWN {
			c.Close()
			return
		}
		if cfg.String(config.ManagerPassword) == "" {
			p.addLogLine(textlog.LogTypeWarning, "Connection attempt on disabled protocol")
			c.Close()
			return
		}
		if cfg.Bool(config.ManagerLocalhostOnly) && c.IP() != 0x0100007F ||
			!cfg.Bool(config.ManagerLocalhostOnly) && c.Manager().IsDisabled(c.IP(), 0xFE) {
			if cfg.Bool(config.ManagerLocalhostOnly) {
				s.logForbidden(c)
			}
			p.addLogLine(textlog.LogTypeWarning, "IP not allowed")
			c.Close()
			return
		}
		if limit > 0 && len(s.clients) >= int(limit) {
			p.addLogLine(textlog.LogTypeWarning, "Cannot add more connections")
			c.Close()
			return
		}
		s.clients[p] = false
		m := p.outputBuffer()
		if m == nil {
			return
		}
		m.PutU8(hello)
		m.PutU32(1)
		m.PutString("TFMANAGER")
	})
}

// OnClose schedules session removal on the dispatcher.
func (p *session) OnClose(*server.Conn) {
	p.addLogLine(textlog.LogTypeEvent, "Closing protocol")
	p.server.d.Queue.Post(func() { delete(p.server.clients, p) })
}

type request struct {
	op      byte
	text    string
	name    string
	id      uint32
	channel uint16
	class   enums.SpeakClasses
	overrun bool
}

// ParsePacket decodes the request before handing it to the dispatcher.
func (p *session) ParsePacket(_ *server.Conn, m *netmsg.NetworkMessage) {
	r := readRequest(m)
	now := p.server.d.Now().Unix()
	p.post(func() { p.run(r, now) })
}

func readRequest(m *netmsg.NetworkMessage) request {
	r := request{op: m.GetU8()}
	switch r.op {
	case login, lua:
		r.text = m.GetString()
	case userInfo:
		r.id = m.GetU32()
	case chatOpen, chatClose:
		r.channel = m.GetU16()
	case chatTalk:
		r.name, r.channel, r.class, r.text = m.GetString(), m.GetU16(), enums.SpeakClasses(m.GetU8()), m.GetString()
	}
	r.overrun = m.Overrun()
	return r
}

func (p *session) run(r request, now int64) {
	s, c := p.server, p.conn
	authenticated, connected := s.clients[p]
	if !connected || c.Closing() || s.d.Status.State() == world.GAMESTATE_SHUTDOWN {
		c.Close()
		return
	}
	if !authenticated && !p.allowLoginRequest(r.op, now) {
		return
	}
	if r.overrun && (r.op != login || !authenticated) {
		c.Close()
		return
	}
	p.execute(r, authenticated)
}

func (p *session) allowLoginRequest(op byte, now int64) bool {
	switch {
	case now-int64(p.start) > 30000: // Login times out 30000 seconds after the session starts.
		p.addLogLine(textlog.LogTypeWarning, "Login timeout")
		p.conn.Close()
		return false
	case p.tries > 3:
		p.addLogLine(textlog.LogTypeWarning, "Too many login attempts")
		p.sendTextAndClose(errorReply, "Too many login attempts")
		return false
	case op != login:
		p.addLogLine(textlog.LogTypeWarning, "Wrong command while not logged in")
		p.sendTextAndClose(errorReply, "You are not logged in")
		return false
	}
	return true
}

func (p *session) execute(r request, authenticated bool) {
	switch r.op {
	case login:
		if authenticated {
			p.addLogLine(textlog.LogTypeError, "Wrong state at login")
			p.sendText(failure, "Cannot login right now!")
			return
		}
		p.authenticate(r.text)
	case logout:
		p.addLogLine(textlog.LogTypeEvent, "Logout")
		p.sendTextAndClose(bye, "Bye, bye!")
	case keepAlive:
	case ping:
		p.sendText(pong, "")
	case lua:
		p.executeLua(r.text)
	case userInfo, chatRequest:
		p.sendChatList(r)
	case chatOpen, chatClose, chatTalk:
		p.channelCommand(r)
	default:
		p.addLogLine(textlog.LogTypeWarning, "Unknown command")
		p.sendText(errorReply, "Unknown command")
	}
}

func (p *session) executeLua(text string) {
	execute := p.server.d.ExecuteLua
	if execute == nil || !execute(text) {
		p.sendText(failure, "Unable to reserve enviroment for Lua script")
		p.addLogLine(textlog.LogTypeError, "Unable to reserve enviroment for Lua script")
	} else {
		p.sendText(success, "")
		p.addLogLine(textlog.LogTypeEvent, "Executed Lua script")
	}
}

func (p *session) authenticate(password string) {
	s := p.server
	cfg := s.d.Config.Load()
	word := cfg.String(config.ManagerPassword)
	if word == "" || subtle.ConstantTimeCompare([]byte(password),
		[]byte(tools.Encrypt(word, enums.Encryption(cfg.Number(config.Encryption)), false))) != 1 {
		p.tries++
		p.addLogLine(textlog.LogTypeEvent, "Login failed due to wrong password")
		p.sendText(failure, "Wrong password")
		return
	}
	s.clients[p] = true
	p.addLogLine(textlog.LogTypeEvent, "Logged in, sending users")
	m := p.outputBuffer()
	if m == nil {
		return
	}
	list := netmsg.FittingPrefix(m, s.d.World.ManagerUsers(), math.MaxUint16, 3, func(user world.ManagerUser) (int, bool) {
		return netmsg.StringFieldsSize(4, user.Name)
	})
	m.PutU8(users)
	m.PutU16(uint16(len(list)))
	for _, user := range list {
		m.PutU32(user.ID)
		m.PutString(user.Name)
	}
}

func (p *session) sendText(op byte, text string) {
	m := p.outputBuffer()
	if m == nil {
		return
	}
	m.PutU8(op)
	if text != "" {
		m.PutString(text)
	}
}

func (p *session) sendTextAndClose(op byte, text string) {
	p.sendText(op, text)
	p.conn.Flush() // Close drains only frames already handed to the writer.
	p.conn.Close()
}

func (p *session) sendChatList(r request) {
	w := p.server.d.World
	m := p.outputBuffer()
	if m == nil {
		return
	}
	if r.op == userInfo {
		if u, ok := w.ManagerUser(r.id); ok {
			m.PutU8(userData)
			m.PutU32(u.ID)
			m.PutU32(u.Group)
			m.PutU32(u.Vocation)
			m.PutU32(u.Level)
			m.PutU32(u.MagicLevel)
		} else {
			m.PutU8(failure)
			m.PutString("Player not found")
		}
	}
	// r3777 USER_INFO falls through to CHAT_REQUEST and emits both replies.
	// The count is the prefix that fits, including the opcode still to be written.
	list := netmsg.FittingPrefix(m, w.ManagerChannels(), math.MaxUint16, 3, func(ch world.ManagerChannel) (int, bool) {
		return netmsg.StringFieldsSize(6, ch.Name)
	})
	m.PutU8(chatList)
	m.PutU16(uint16(len(list)))
	for _, ch := range list {
		m.PutU16(ch.ID)
		m.PutString(ch.Name)
		m.PutU16(ch.Flags)
		m.PutU16(ch.Users)
	}
}

func (p *session) channelCommand(r request) {
	if r.op == chatOpen {
		p.openChannel(r.channel)
		return
	}
	w := p.server.d.World
	if !slices.ContainsFunc(w.ManagerChannels(), func(ch world.ManagerChannel) bool { return ch.ID == r.channel }) {
		p.sendText(failure, "Invalid channel")
		return
	}
	if r.op == chatClose {
		delete(p.channels, r.channel)
	} else if !w.ManagerTalk(r.channel, r.name, r.class, r.text) {
		p.sendText(failure, "Could not talk to channel")
		return
	}
	p.sendText(success, "")
}

func (p *session) openChannel(channel uint16) {
	ids, ok := p.server.d.World.ManagerChannelUsers(channel)
	if !ok {
		p.sendText(failure, "Invalid channel")
		return
	}
	if p.channels == nil {
		p.channels = make(map[uint16]struct{})
	}
	p.channels[channel] = struct{}{}
	m := p.outputBuffer()
	if m == nil {
		return
	}
	ids = netmsg.FittingPrefix(m, ids, math.MaxUint16, 3, func(uint32) (int, bool) {
		return 4, true
	})
	m.PutU8(chatUsers)
	m.PutU16(uint16(len(ids)))
	for _, id := range ids {
		m.PutU32(id)
	}
}

func (s *Server) broadcast(op byte, channel *uint16, encode func(*netmsg.OutputMessage)) {
	for p, authenticated := range s.clients {
		if !authenticated {
			continue
		}
		if channel != nil {
			if _, subscribed := p.channels[*channel]; !subscribed {
				continue
			}
		}
		m := p.outputBuffer()
		if m == nil {
			continue
		}
		m.PutU8(op)
		encode(m)
	}
}

// PlayerAdded queues a player arrival notice for all authenticated sessions.
func (s *Server) PlayerAdded(pid uint32, name string) {
	s.broadcast(userAdd, nil, func(m *netmsg.OutputMessage) { m.PutU32(pid); m.PutString(name) })
}

// PlayerRemoved queues a player departure notice for all authenticated sessions.
func (s *Server) PlayerRemoved(pid uint32) {
	s.broadcast(userRemove, nil, func(m *netmsg.OutputMessage) { m.PutU32(pid) })
}

// Output queues manager output for all authenticated sessions.
func (s *Server) Output(message string) {
	s.broadcast(output, nil, func(m *netmsg.OutputMessage) { m.PutString(message) })
}

// World forwards only public channel events, including removal of the last user.
func (s *Server) AddUser(pid uint32, channel uint16) {
	s.broadcast(chatUserAdd, &channel, func(m *netmsg.OutputMessage) { m.PutU32(pid); m.PutU16(channel) })
}

// RemoveUser notifies authenticated subscribers when a player leaves their channel.
func (s *Server) RemoveUser(pid uint32, channel uint16) {
	s.broadcast(chatUserRemove, &channel, func(m *netmsg.OutputMessage) { m.PutU32(pid); m.PutU16(channel) })
}

// Talk forwards a chat message to authenticated subscribers of its channel.
func (s *Server) Talk(pid uint32, channel uint16, class enums.SpeakClasses, message string) {
	s.broadcast(chatMessage, &channel, func(m *netmsg.OutputMessage) {
		m.PutU32(pid)
		m.PutU16(channel)
		m.PutU8(uint8(class))
		m.PutString(message)
	})
}
