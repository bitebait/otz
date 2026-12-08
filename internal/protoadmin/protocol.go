package protoadmin

import (
	"crypto/sha256"
	"crypto/subtle"

	"github.com/bitebait/otz/internal/config"
	"github.com/bitebait/otz/internal/dispatch"
	"github.com/bitebait/otz/internal/enums"
	"github.com/bitebait/otz/internal/netmsg"
	"github.com/bitebait/otz/internal/server"
	"github.com/bitebait/otz/internal/tools"
	"github.com/bitebait/otz/internal/world"
)

// Client and server opcode numbers are independent.
const (
	apMsgLogin       uint8 = 1
	apMsgEncryption  uint8 = 2
	apMsgKeyExchange uint8 = 3
	apMsgCommand     uint8 = 4
	apMsgPing        uint8 = 5
	apMsgKeepAlive   uint8 = 6

	apMsgHello             uint8 = 1
	apMsgKeyExchangeOK     uint8 = 2
	apMsgKeyExchangeFailed uint8 = 3
	apMsgLoginOK           uint8 = 4
	apMsgLoginFailed       uint8 = 5
	apMsgCommandOK         uint8 = 6
	apMsgCommandFailed     uint8 = 7
	apMsgEncryptionOK      uint8 = 8
	apMsgEncryptionFailed  uint8 = 9
	apMsgPingOK            uint8 = 10
	apMsgMessage           uint8 = 11 // declared by r3777, without an active sender
	apMsgError             uint8 = 12
)

const (
	cmdBroadcast   uint8 = 1
	cmdCloseServer uint8 = 2
	cmdPayHouses   uint8 = 3
	cmdOpenServer  uint8 = 4
	cmdShutdown    uint8 = 5
	cmdReload      uint8 = 6
	cmdKick        uint8 = 9
	cmdSave        uint8 = 13
	cmdSendMail    uint8 = 14
	cmdShallowSave uint8 = 15

	requireLogin      uint16 = 1
	requireEncryption uint16 = 2
	supportsRSA       uint32 = 1
	handshakeSeconds         = 30000
	localIPv4         uint32 = 0x0100007F // 127.0.0.1 in the transport's IPv4 representation
)

type state uint8

const (
	encryptionNotSet state = iota
	notLoggedIn
	loggedIn
)

type session struct {
	s *Server
	c *server.Conn

	// Session state is owned by the connection reader.
	start    int64 // Session start is Unix seconds.
	state    state
	tries    int
	admitted bool
}

// OnConnect does nothing. The first message carries the handshake.
func (*session) OnConnect(*server.Conn) {}

// OnRecvFirstMessage admits or rejects the connection from the first frame.
func (p *session) OnRecvFirstMessage(c *server.Conn, _ *netmsg.NetworkMessage) {
	cfg := p.s.d.Config.Load()
	switch {
	case p.s.gameShuttingDown():
		c.Close()
		return
	case cfg.String(config.AdminPassword) == "":
		p.reject("connection attempt on disabled protocol")
		return
	case cfg.Bool(config.AdminLocalhostOnly):
		if c.IP() != localIPv4 {
			p.s.logForbidden(c)
			p.reject("ip not allowed")
			return
		}
	case c.Manager().IsDisabled(c.IP(), protocolID):
		p.reject("ip not allowed")
		return
	}
	if !p.s.admit(p, cfg.Number(config.AdminConnectionsLimit)) {
		p.reject("cannot add new connection")
		return
	}
	p.admitted = true

	var policy uint16
	var options uint32
	if cfg.Bool(config.AdminRequireLogin) {
		policy |= requireLogin
	}
	if p.s.encryptionRequired {
		policy |= requireEncryption
		options |= supportsRSA
	}
	p.log("sending HELLO")
	out := netmsg.GetOutputMessage()
	out.PutU8(apMsgHello)
	out.PutU32(1)
	out.PutString("OTADMIN")
	out.PutU16(policy)
	out.PutU32(options)
	c.Send(out)
}

// OnClose drops an admitted session and logs the end of the connection.
func (p *session) OnClose(*server.Conn) {
	if p.admitted {
		p.s.remove(p)
	}
	p.log("end connection")
}

// ParsePacket runs one command after the session is admitted.
func (p *session) ParsePacket(c *server.Conn, msg *netmsg.NetworkMessage) {
	key, stopped := p.s.security()
	if stopped || p.s.gameShuttingDown() {
		c.Close()
		return
	}
	op := msg.GetU8()
	if msg.Overrun() {
		c.Close()
		return
	}
	cfg := p.s.d.Config.Load()
	if !p.advance(op, cfg.Bool(config.AdminRequireLogin), p.s.encryptionRequired) {
		return
	}
	switch op {
	case apMsgLogin:
		p.login(msg, cfg)
	case apMsgEncryption:
		p.enableEncryption(msg, key)
	case apMsgKeyExchange:
		p.keyExchange(msg, key)
	case apMsgCommand:
		if p.state == loggedIn {
			p.command(msg)
		} else {
			p.log("recvbyte == AP_MSG_COMMAND && m_state != LOGGED_IN !!!")
		}
	case apMsgPing:
		p.reply(apMsgPingOK)
	case apMsgKeepAlive:
	default:
		p.reason(apMsgError, "not known command byte")
		p.log("not known command byte")
	}
}

func (p *session) advance(op uint8, loginRequired, encryptionRequired bool) bool {
	switch p.state {
	case encryptionNotSet:
		// The original advances only one state per packet.
		if !encryptionRequired {
			p.state = notLoggedIn
			return true
		}
		if p.s.d.Now().Unix()-p.start > handshakeSeconds {
			p.reject("encryption timeout")
			return false
		}
		if op != apMsgEncryption && op != apMsgKeyExchange {
			p.failAndClose("encryption needed")
			return false
		}
	case notLoggedIn:
		if !loginRequired {
			p.state = loggedIn
			return true
		}
		switch {
		case p.s.d.Now().Unix()-p.start > handshakeSeconds:
			p.reject("login timeout")
			return false
		case p.tries > 3:
			p.failAndClose("too many login tries")
			return false
		case op != apMsgLogin:
			p.failAndClose("you are not logged in")
			return false
		}
	}
	return true
}

func (p *session) login(msg *netmsg.NetworkMessage, cfg *config.Config) {
	if p.state != notLoggedIn || !cfg.Bool(config.AdminRequireLogin) {
		p.reason(apMsgLoginFailed, "cannot login")
		return
	}
	password := msg.GetString()
	if msg.Overrun() {
		p.c.Close()
		return
	}
	configured := cfg.String(config.AdminPassword)
	want := tools.Encrypt(configured, enums.Encryption(cfg.Number(config.Encryption)), false)
	// Compare fixed-size digests even when the global encryption mode is plain.
	gotHash, wantHash := sha256.Sum256([]byte(password)), sha256.Sum256([]byte(want))
	if subtle.ConstantTimeCompare(gotHash[:], wantHash[:]) != 1 || configured == "" {
		p.tries++
		p.reason(apMsgLoginFailed, "wrong password")
		p.log("login failed")
		return
	}
	p.state = loggedIn
	p.reply(apMsgLoginOK)
	p.log("login ok")
}

type adminCommand struct {
	op     uint8
	text   string
	reload int8
}

func readCommand(msg *netmsg.NetworkMessage) adminCommand {
	cmd := adminCommand{op: msg.GetU8()}
	switch cmd.op {
	case cmdBroadcast, cmdKick, cmdSendMail:
		cmd.text = msg.GetString()
	case cmdReload:
		cmd.reload = msg.GetI8()
	}
	return cmd
}

func (p *session) command(msg *netmsg.NetworkMessage) {
	cmd := readCommand(msg)
	if msg.Overrun() {
		p.c.Close()
		return
	}
	p.runCommand(cmd)
}

func (p *session) runCommand(cmd adminCommand) {
	w := p.s.d.World
	switch cmd.op {
	case cmdBroadcast:
		p.accept("broadcasting", func() { w.AdminBroadcast(cmd.text) })
	case cmdCloseServer:
		p.accept("closing server", func() { w.SetGameStateNow(world.GAMESTATE_CLOSED) })
	case cmdPayHouses:
		p.post(func() {
			w.AdminPayHousesAsync(func(err error) {
				if err != nil {
					p.log("pay houses failed")
					if p.live() {
						p.reason(apMsgCommandFailed, "pay houses failed")
					}
					return
				}
				p.log("pay houses ok")
				if p.live() {
					p.reply(apMsgCommandOK)
				}
			})
		})
	case cmdOpenServer:
		p.post(func() {
			if !w.SetGameStateNow(world.GAMESTATE_NORMAL) {
				p.log("could not open server")
				p.reason(apMsgCommandFailed, "could not open server")
				return
			}
			p.log("opening server")
			p.reply(apMsgCommandOK)
		})
	case cmdShutdown:
		p.shutdownCommand()
	case cmdReload:
		p.afterIfLive(func() string {
			w.AdminReload(cmd.reload)
			p.log("reload ok")
			return ""
		})
	case cmdKick:
		p.afterIfLive(func() string {
			if !w.AdminKick(cmd.text) {
				return "player is not online"
			}
			p.log("kicking player")
			return ""
		})
	case cmdSave, cmdShallowSave:
		p.accept("saving server", func() { w.SaveServerNow(cmd.op == cmdShallowSave) })
	case cmdSendMail:
		p.afterIfLive(func() string {
			parsed, sent := w.AdminSendMail(cmd.text)
			switch {
			case !parsed:
				return "could not parse the box"
			case !sent:
				return "could not send the box"
			}
			p.log("sent mailbox")
			return ""
		})
	default:
		p.reason(apMsgCommandFailed, "not known server command")
		p.log("not known server command")
	}
}

func (p *session) accept(log string, task dispatch.Task) {
	if p.post(task) {
		p.reply(apMsgCommandOK)
		p.log(log)
	}
}

func (p *session) afterIfLive(task func() string) {
	p.post(func() {
		if !p.live() {
			return
		}
		if failure := task(); failure != "" {
			p.log(failure)
			p.reason(apMsgCommandFailed, failure)
		} else {
			p.reply(apMsgCommandOK)
		}
	})
}

func (p *session) shutdownCommand() {
	// The dispatcher can start before Post returns. Let the transport own the ACK
	// before the game stops its listeners and drains their writers.
	ack := make(chan struct{})
	if p.post(func() {
		<-ack
		p.s.d.World.SetGameStateNow(world.GAMESTATE_SHUTDOWN)
		p.s.Shutdown()
	}) {
		p.log("shutting down server")
		p.reply(apMsgCommandOK)
		close(ack)
	}
}

func (p *session) post(task dispatch.Task) bool {
	if p.s.d.Queue != nil && p.s.d.World != nil && p.s.d.Queue.Post(task) {
		return true
	}
	p.c.Close()
	return false
}

func (p *session) live() bool {
	_, stopped := p.s.security()
	return !stopped && !p.s.gameShuttingDown() && !p.c.Closing()
}

func (p *session) reply(op uint8) {
	out := netmsg.GetOutputMessage()
	out.PutU8(op)
	p.c.Send(out)
}

func (p *session) reason(op uint8, reason string) {
	out := netmsg.GetOutputMessage()
	out.PutU8(op)
	out.PutString(reason)
	p.c.Send(out)
}

func (p *session) log(message string) {
	p.s.log(p.c, "ProtocolAdmin", message)
}

func (p *session) reject(message string) {
	p.log(message)
	p.c.Close()
}

func (p *session) failAndClose(reason string) {
	p.reason(apMsgError, reason)
	p.reject(reason)
}
