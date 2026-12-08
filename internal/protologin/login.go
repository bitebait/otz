// SPDX-License-Identifier: GPL-3.0-or-later

package protologin

import (
	"math"
	"net"
	"strconv"
	"time"

	"github.com/bitebait/otz/internal/config"
	"github.com/bitebait/otz/internal/dispatch"
	"github.com/bitebait/otz/internal/enums"
	"github.com/bitebait/otz/internal/netmsg"
	"github.com/bitebait/otz/internal/persist"
	"github.com/bitebait/otz/internal/server"
	"github.com/bitebait/otz/internal/textlog"
	"github.com/bitebait/otz/internal/tools"
	"github.com/bitebait/otz/internal/world"
)

const (
	ClientVersionMin    = 860
	ClientVersionMax    = 860
	ClientVersionString = "Only clients with protocol 8.6 allowed!"

	loginProtocolID = 0x01
	oldGameID       = 0x0A

	// Shown when every offered name was omitted for the Latin-1 client.
	characterListEncodingMessage = "This client cannot select these names. Update the client or use the compatible mode."
)

// IPMask uses the first IPv4 octet as the least significant byte of each field.
type IPMask struct{ IP, Mask uint32 }

// IPFromString parses an IPv4 address into the admission word. The first octet is the least significant byte.
func IPFromString(s string) (uint32, bool) {
	ip := net.ParseIP(s).To4()
	if ip == nil {
		return 0, false
	}
	return uint32(ip[0]) | uint32(ip[1])<<8 | uint32(ip[2])<<16 | uint32(ip[3])<<24, true
}

// LoginStore is the account and ban lookup used while answering a login.
type LoginStore interface {
	IsIPBanished(ip, mask uint32) bool
	GetAccountID(name string) (id uint32, ok bool)
	GetPassword(accountID uint32, character string) (password string, ok bool)
	LoadAccount(id uint32, preLoad bool) persist.Account
	GetBanData(b persist.BanRecord) (persist.BanRecord, bool)
	HasFlag(accountID uint32, flag enums.PlayerFlags) bool
	GetNameByGUID(guid uint32, multiworld bool) (name string, ok bool)
	RemovePremium(a persist.Account)
}

// Deps wires login to persistence, config, and the dispatcher.
type Deps struct {
	Queue               interface{ Post(dispatch.Task) bool }
	CastListForPassword func(password string) []world.CastInfo
	LoginMOTD           func() (int32, string) // Resolve the revision and message together on the dispatcher.
	Store               LoginStore
	Status              world.Status
	Config              *config.Holder // Load the current config at each login.
	RSA                 *netmsg.RSA
	Log                 *textlog.Logger
	Now                 func() time.Time // Ban timestamps use time(NULL). Defaults to time.Now.
	ServerIPs           []IPMask         // Ordered server IPs. The first is the fallback.
	WorldCatalog        *WorldCatalog    // Nil uses the local world list.
}

func (d *Deps) now() time.Time {
	if d.Now != nil {
		return d.Now()
	}
	return time.Now()
}

// Register the checksum login service before the old login service on a shared port.
func NewService(d Deps) server.Service {
	return server.Service{
		ID: loginProtocolID, SingleSocket: false, Checksum: true, Name: "login protocol",
		New: func(c *server.Conn) server.Protocol {
			c.EnableChecksum() // ProtocolLogin(): enableChecksum()
			return &loginProto{d: d}
		},
	}
}

type loginProto struct{ d Deps }

// OnConnect does nothing. Login is a single first message.
func (p *loginProto) OnConnect(c *server.Conn) {}

// ParsePacket does nothing. Login does not read further frames.
func (p *loginProto) ParsePacket(c *server.Conn, m *netmsg.NetworkMessage) {}

// OnClose does nothing. Login keeps no connection state.
func (p *loginProto) OnClose(c *server.Conn) {}

// OnRecvFirstMessage decodes the login frame and answers on this connection.
func (p *loginProto) OnRecvFirstMessage(c *server.Conn, msg *netmsg.NetworkMessage) {
	p.parseFirstPacket(c, msg)
}

func ipSuffix(c *server.Conn) string {
	if c.IP() == 0 {
		return ""
	}
	return " (IP: " + server.IPString(c.IP()) + ")"
}

func disconnectClient(c *server.Conn, code uint8, text string) {
	writeDisconnect(c, code, text, false)
}

func writeDisconnect(c *server.Conn, code uint8, text string, latin1 bool) {
	out := netmsg.GetOutputMessage()
	out.SetClientLatin1(latin1)
	out.PutU8(code)
	out.PutText(text)
	c.Send(out)
	c.Close()
}

func (p *loginProto) refuse(c *server.Conn, cfg *config.Config, text string) {
	writeDisconnect(c, 0x0A, text, cfg.ClientEncoding() == config.ClientEncodingLatin1)
}

func (p *loginProto) parseFirstPacket(c *server.Conn, msg *netmsg.NetworkMessage) {
	d := &p.d
	cfg := d.Config.Load() // Use one config snapshot throughout the login reply.
	st := d.Status
	if st.State() == world.GAMESTATE_SHUTDOWN {
		c.Close()
		return
	}

	clientIP := c.IP()
	packet, ok := p.readLoginPacket(c, msg)
	if !ok {
		return
	}
	version := packet.version
	castAccount := false
	if packet.name == "" {
		if cfg.Bool(config.EnableCast) {
			castAccount = true
		} else {
			if !cfg.Bool(config.AccountManager) {
				p.refuse(c, cfg, "Invalid account name.")
				return
			}
			packet.name, packet.password = "1", "1"
		}
	}

	if version < ClientVersionMin || version > ClientVersionMax {
		p.refuse(c, cfg, ClientVersionString)
		return
	}
	if st.State() < world.GAMESTATE_NORMAL {
		p.refuse(c, cfg, "Server is just starting up, please wait.")
		return
	}
	if st.State() == world.GAMESTATE_MAINTAIN {
		p.refuse(c, cfg, "Server is under maintenance, please re-connect in a while.")
		return
	}
	mgr := c.Manager()
	if mgr.IsDisabled(clientIP, loginProtocolID) {
		p.refuse(c, cfg, "Too many connections attempts from your IP address, please try again later.")
		return
	}
	if d.Store.IsIPBanished(clientIP, persist.MaskAll) {
		p.refuse(c, cfg, "Your IP is banished!")
		return
	}

	id, account, ok := p.authenticate(c, cfg, packet, castAccount)
	if !ok {
		return
	}

	d.Store.RemovePremium(account)
	hasCharacters := len(account.Characters) != 0
	var catalogCharacters []catalogCharacter
	if d.WorldCatalog != nil && !castAccount {
		hasCharacters = false
		if account.Number != 0 {
			catalogCharacters, hasCharacters = d.WorldCatalog.characters(id, version, d.Log)
		}
	}
	if !cfg.Bool(config.AccountManager) && !hasCharacters && !castAccount {
		p.refuse(c, cfg, "This account does not contain any character yet.\nCreate a new character on the "+
			cfg.String(config.ServerName)+" website at "+cfg.String(config.Url)+".")
		return
	}
	if castAccount && (d.Queue == nil || d.CastListForPassword == nil) {
		p.refuse(c, cfg, "Currently there are no casts available.")
		return
	}
	p.queueList(c, cfg, packet.password, castAccount, id, account, catalogCharacters)
}

type loginCredentials struct {
	version        uint16
	name, password string
}

func (p *loginProto) readLoginPacket(c *server.Conn, msg *netmsg.NetworkMessage) (loginCredentials, bool) {
	msg.Skip(2)
	version := msg.GetU16()
	msg.Skip(12) // dat, spr and pic signatures.
	if err := msg.RSADecrypt(p.d.RSA); err != nil {
		p.d.Log.Printf("[Warning - Protocol::RSA_decrypt] %s%s\n", err.Error(), ipSuffix(c))
		c.Close()
		return loginCredentials{}, false
	}

	var key [4]uint32
	for i := range key {
		key[i] = msg.GetU32()
	}
	c.EnableXTEA(key)

	name, password := msg.GetString(), msg.GetString()
	if msg.Overrun() {
		c.Close()
		return loginCredentials{}, false
	}
	return loginCredentials{version: version, name: name, password: password}, true
}

func (p *loginProto) authenticate(c *server.Conn, cfg *config.Config, packet loginCredentials, castAccount bool) (uint32, persist.Account, bool) {
	d, mgr, clientIP := &p.d, c.Manager(), c.IP()
	id, found := d.Store.GetAccountID(packet.name)
	if !found {
		id = 1 // getAccountId leaves the default ID 1 on failure.
		if !castAccount {
			mgr.AddAttempt(clientIP, loginProtocolID, false)
			p.refuse(c, cfg, "Invalid account name.")
			return 0, persist.Account{}, false
		}
	}

	account := d.Store.LoadAccount(id, d.WorldCatalog != nil)
	if !castAccount && !persist.CheckAccountPassword(d.Store, account, packet.password, cfg) {
		mgr.AddAttempt(clientIP, loginProtocolID, false)
		p.refuse(c, cfg, "Invalid password.")
		return 0, persist.Account{}, false
	}

	if ban, banned := d.Store.GetBanData(persist.BanRecord{Value: account.Number, Type: persist.BanAccount}); banned &&
		!d.Store.HasFlag(account.Number, enums.PlayerFlag_CannotBeBanned) {
		admin := "Automatic "
		if ban.AdminID == 0 {
			if ban.Expires < 0 {
				admin += "deletion"
			} else {
				admin += "banishment"
			}
		} else if n, ok := d.Store.GetNameByGUID(ban.AdminID, true); ok {
			admin = n
		}
		p.refuse(c, cfg, banText(ban, admin, d.now()))
		return 0, persist.Account{}, false
	}

	return id, account, true
}

func (p *loginProto) queueList(c *server.Conn, cfg *config.Config, password string, castAccount bool,
	id uint32, account persist.Account, catalogCharacters []catalogCharacter) {
	d := &p.d
	sendList := func() {
		if c.Closing() {
			return
		}
		var casts []world.CastInfo
		if castAccount {
			casts = d.CastListForPassword(password)
			if len(casts) == 0 {
				p.refuse(c, cfg, "Currently there are no casts available.")
				return
			}
		}
		var motdID int32
		var motdText string
		if d.LoginMOTD != nil {
			if c.Closing() {
				return
			}
			motdID, motdText = d.LoginMOTD()
		} else {
			motdID, motdText = int32(d.Status.MotdID()), cfg.String(config.Motd)
		}
		p.writeList(c, cfg, id, account, casts, catalogCharacters, motdID, motdText)
	}
	if d.Queue == nil {
		if d.LoginMOTD != nil {
			c.Close()
		} else {
			sendList()
		}
		return
	}
	if !d.Queue.Post(sendList) {
		c.Close()
	}
}

func (p *loginProto) writeList(c *server.Conn, cfg *config.Config, id uint32, account persist.Account,
	casts []world.CastInfo, catalogCharacters []catalogCharacter, motdID int32, motdText string) {
	clientIP := c.IP()
	c.Manager().AddAttempt(clientIP, loginProtocolID, true)
	entries := p.listEntries(clientIP, cfg, id, account, casts, catalogCharacters)
	if cfg.ClientEncoding() == config.ClientEncodingLatin1 {
		var emptied bool
		entries, emptied = projectLoginEntries(entries)
		if emptied {
			p.refuse(c, cfg, characterListEncodingMessage)
			return
		}
	}
	out := netmsg.GetOutputMessage()
	out.SetClientLatin1(cfg.ClientEncoding() == config.ClientEncodingLatin1)
	out.PutU8(0x14)
	motd := out.EncodeText(strconv.Itoa(int(motdID)) + "\n" + motdText)
	out.PutString(motd[:min(len(motd), netmsg.MaxStringSize)])
	// Reserve the opcode, u8 count and u16 premium days before selecting entries.
	entries = netmsg.FittingPrefix(out, entries, math.MaxUint8, 4, func(e loginListEntry) (int, bool) {
		return netmsg.StringFieldsSize(6, e.name, out.EncodeText(e.label))
	})
	out.PutU8(0x64)
	out.PutU8(uint8(len(entries)))
	for _, entry := range entries {
		out.PutString(entry.name)
		out.PutString(out.EncodeText(entry.label))
		out.PutU32(entry.ip)
		out.PutU16(entry.port)
	}
	premiumDays := min(account.PremiumDays, math.MaxUint16)
	if cfg.Bool(config.FreePremium) {
		premiumDays = math.MaxUint16 // The client displays free premium.
	}
	out.PutU16(uint16(premiumDays))
	c.Send(out)
	c.Close()
}

func (p *loginProto) listEntries(clientIP uint32, cfg *config.Config, id uint32, account persist.Account,
	casts []world.CastInfo, catalogCharacters []catalogCharacter) []loginListEntry {
	ip := p.serverIP(clientIP, cfg)
	port := uint16(cfg.Number(config.GamePort))
	serverName := cfg.String(config.ServerName)
	var entries []loginListEntry
	if len(casts) != 0 {
		for _, cast := range casts[:min(len(casts), math.MaxUint8)] {
			prefix := ""
			if cast.PasswordProtected {
				prefix = "* "
			}
			suffix := " viewer"
			if cast.Viewers > 1 {
				suffix = " viewers"
			}
			label := prefix + strconv.Itoa(int(cast.Viewers)) + suffix
			entries = append(entries, loginListEntry{name: cast.Name, label: label, ip: ip, port: port})
		}
	} else {
		if cfg.Bool(config.AccountManager) && id != 1 {
			entries = append(entries, loginListEntry{name: "Account Manager", label: serverName, ip: ip, port: port})
		}
		limit := math.MaxUint8 - len(entries)
		if p.d.WorldCatalog != nil {
			// Count only characters compatible with the client version.
			for _, ch := range catalogCharacters[:min(len(catalogCharacters), limit)] {
				entries = append(entries, ch.loginEntry())
			}
		} else {
			for _, name := range account.Characters[:min(len(account.Characters), limit)] {
				label := serverName
				if cfg.Bool(config.OnOrOffCharlist) {
					label = "Offline"
					if p.d.Status.IsOnline(name) {
						label = "Online"
					}
				}
				entries = append(entries, loginListEntry{name: name, label: label, ip: ip, port: port})
			}
		}
	}
	return entries
}

// projectLoginEntries replaces each name with its Latin-1 selector.
// A list that had rows and keeps none asks the client to use another mode.
func projectLoginEntries(entries []loginListEntry) ([]loginListEntry, bool) {
	names := make([]string, len(entries))
	for i, entry := range entries {
		names[i] = entry.name
	}
	selected := tools.Latin1Selectable(names, netmsg.MaxStringSize)
	if len(entries) > 0 && len(selected) == 0 {
		return nil, true
	}
	out := make([]loginListEntry, len(selected))
	for i, row := range selected {
		entry := entries[row.Index]
		entry.name = row.Wire
		out[i] = entry
	}
	return out, false
}

type loginListEntry struct {
	name, label string
	ip          uint32
	port        uint16
}

// Choose the first matching network or fall back to the first IP.
func (p *loginProto) serverIP(clientIP uint32, cfg *config.Config) uint32 {
	ips := p.d.ServerIPs
	if len(ips) == 0 {
		v, _ := IPFromString(cfg.String(config.Ip))
		return v
	}
	serverIP := ips[0].IP
	for _, it := range ips {
		if it.IP&it.Mask != clientIP&it.Mask {
			continue
		}
		serverIP = it.IP
		break
	}
	return serverIP
}
