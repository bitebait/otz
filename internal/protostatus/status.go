// SPDX-License-Identifier: GPL-3.0-or-later

package protostatus

import (
	"math"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/bitebait/otz/internal/config"
	"github.com/bitebait/otz/internal/enums"
	"github.com/bitebait/otz/internal/netmsg"
	"github.com/bitebait/otz/internal/server"
	"github.com/bitebait/otz/internal/textlog"
	"github.com/bitebait/otz/internal/tools"
	"github.com/bitebait/otz/internal/world"
)

var (
	SoftwareName     = enums.SoftwareName
	SoftwareProtocol = enums.SoftwareProtocol
)

const (
	RequestBasicServerInfo    = 0x01
	RequestServerOwnerInfo    = 0x02
	RequestMiscServerInfo     = 0x04
	RequestPlayersInfo        = 0x08
	RequestServerMapInfo      = 0x10
	RequestExtPlayersInfo     = 0x20
	RequestPlayerStatusInfo   = 0x40
	RequestServerSoftwareInfo = 0x80
)

// Board starts its uptime clock at the first Touch, in milliseconds.
type Board interface {
	world.Status
	Touch(now time.Time)
	Uptime(now time.Time) uint32
}

// Deps supplies config, the status board, and the clock.
type Deps struct {
	Config *config.Holder // Read the current config at each use.
	Status Board
	Log    *textlog.Logger
	Now    func() time.Time // OTSYS_TIME clock. Defaults to time.Now.
}

// Server answers status queries and rate-limits them by IP.
type Server struct {
	d Deps

	mu        sync.Mutex
	last      map[uint32]int64 // Last request by IP, in milliseconds.
	lastPurge int64
}

const (
	purgeEvery   = 60 * 1000
	maxStatusIPs = 1 << 16
	// A config reload can apply a longer int32 millisecond timeout to past requests.
	maxStatusAge = math.MaxInt32
)

// New fills a missing clock.
func New(d Deps) *Server {
	if d.Now == nil {
		d.Now = time.Now
	}
	return &Server{d: d, last: map[uint32]int64{}}
}

// NewService registers the status protocol.
func NewService(d Deps) server.Service { return New(d).Service() }

// Service is the status protocol registration.
func (s *Server) Service() server.Service {
	return server.Service{
		ID: 0xFF, SingleSocket: false, Checksum: false, Name: "status protocol",
		New: func(c *server.Conn) server.Protocol { return &protocol{s: s} },
	}
}

// OTSYS_TIME truncates timestamps toward zero, even before the Unix epoch.
func (s *Server) nowMS() int64 { return world.StatusMillis(s.d.Now()) }

func (s *Server) allow(ip uint32) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	now := s.nowMS()
	// statusTimeout is added as int32 milliseconds to an int64 clock.
	timeout := int64(s.d.Config.Load().Number(config.StatusqueryTimeout))
	if t, ok := s.last[ip]; ok && now < t+timeout {
		return false
	}
	if now-s.lastPurge >= purgeEvery {
		s.lastPurge = now
		for k, t := range s.last {
			if now >= t+maxStatusAge {
				delete(s.last, k)
			}
		}
	}
	if _, ok := s.last[ip]; !ok && len(s.last) >= maxStatusIPs {
		for oldIP := range s.last {
			delete(s.last, oldIP)
			break
		}
	}
	s.last[ip] = now
	return true
}

// Uptime divides milliseconds by 1000 and truncates to u32.
func (s *Server) uptime() uint32 { return s.d.Status.Uptime(s.d.Now()) }

type protocol struct{ s *Server }

// OnConnect does nothing. The status reply is the first message.
func (p *protocol) OnConnect(c *server.Conn) {}

// ParsePacket does nothing. Status does not read further frames.
func (p *protocol) ParsePacket(c *server.Conn, msg *netmsg.NetworkMessage) {}

// OnClose does nothing. Status keeps no connection state.
func (p *protocol) OnClose(c *server.Conn) {}

// OnRecvFirstMessage answers one status request, or closes when the IP is still inside the query interval.
func (p *protocol) OnRecvFirstMessage(c *server.Conn, msg *netmsg.NetworkMessage) {
	s := p.s
	if !s.allow(c.IP()) {
		c.Close()
		return
	}

	switch msg.GetU8() {
	case 0xFF:
		p.sendXML(c, msg)
	case 0x01:
		p.sendBinary(c, msg)
	}
	c.Close()
}

func (p *protocol) sendXML(c *server.Conn, msg *netmsg.NetworkMessage) {
	if msg.GetStringN(4) != "info" {
		return
	}
	s := p.s
	out := netmsg.GetOutputMessage()
	s.d.Status.Touch(s.d.Now()) // Start the uptime clock only after an output buffer exists.
	sendPlayers := msg.Remaining() > 0 && msg.GetU8() == 0x01
	out.PutStringRaw(s.StatusString(sendPlayers))
	c.SetRaw(true) // Unframed XML response.
	c.Send(out)
}

func (p *protocol) sendBinary(c *server.Conn, msg *netmsg.NetworkMessage) {
	s := p.s
	requested := uint32(msg.GetU16())
	out := netmsg.GetOutputMessage()
	s.d.Status.Touch(s.d.Now()) // Start the uptime clock only after an output buffer exists.
	s.GetInfo(requested, out, msg)
	c.Send(out)
}

func (s *Server) cfgStr(k config.StringKey) string { return s.d.Config.Load().String(k) }
func (s *Server) cfgNum(k config.NumberKey) int32  { return s.d.Config.Load().Number(k) }

// StatusString builds the XML info document. sendPlayers includes the online list.
func (s *Server) StatusString(sendPlayers bool) string {
	st := s.d.Status
	root := &xmlElem{name: "tsqp"}
	root.attr("version", "1.0")

	info := &xmlElem{name: "serverinfo"}
	info.attr("uptime", strconv.FormatUint(uint64(s.uptime()), 10)).
		attr("ip", s.cfgStr(config.Ip)).
		attr("servername", s.cfgStr(config.ServerName)).
		attr("port", strconv.Itoa(int(s.cfgNum(config.LoginPort)))).
		attr("location", s.cfgStr(config.Location)).
		attr("url", s.cfgStr(config.Url)).
		attr("server", SoftwareName).
		attr("version", enums.Version()).
		attr("client", SoftwareProtocol)
	root.children = append(root.children, info)

	owner := &xmlElem{name: "owner"}
	owner.attr("name", s.cfgStr(config.OwnerName)).attr("email", s.cfgStr(config.OwnerEmail))
	root.children = append(root.children, owner)

	// The target ABI prints u32 counts as signed with %d.
	players := &xmlElem{name: "players"}
	players.attr("online", strconv.FormatInt(int64(int32(st.PlayersOnline())), 10)).
		attr("max", strconv.Itoa(int(s.cfgNum(config.MaxPlayers)))).
		attr("peak", strconv.FormatInt(int64(int32(st.PlayersRecord())), 10))
	root.children = append(root.children, players)

	root.children = append(root.children,
		(&xmlElem{name: "monsters"}).attr("total", strconv.FormatInt(int64(int32(st.MonstersOnline())), 10)),
		(&xmlElem{name: "npcs"}).attr("total", strconv.FormatInt(int64(int32(st.NpcsOnline())), 10)))

	w, h := st.MapDimensions()
	root.children = append(root.children,
		(&xmlElem{name: "map"}).
			attr("name", s.cfgStr(config.MapName)).
			attr("author", s.cfgStr(config.MapAuthor)).
			attr("width", strconv.FormatUint(uint64(w), 10)).
			attr("height", strconv.FormatUint(uint64(h), 10)))

	// xmlNewTextChild creates a text node even for an empty string.
	root.children = append(root.children, &xmlElem{name: "motd", text: xmlCString(s.cfgStr(config.Motd)), hasText: true})

	doc := xmlDocString(root)
	if !sendPlayers {
		if len(doc) > netmsg.MaxStringSize {
			return fitStatusDocument(root)
		}
		return doc
	}
	if len(doc) > netmsg.MaxStringSize {
		// Oversized metadata would otherwise discard the entire requested player list.
		root.children = []*xmlElem{players}
		doc = xmlDocString(root)
	}
	// A populated element replaces `/>` with `>` and adds a closing tag.
	budget := netmsg.MaxStringSize - len(doc) - (len("</players>") - 1)
	now := s.nowMS()
	var text, escaped strings.Builder
	for _, pl := range st.Players() {
		if pl.IsGhostAt(now) {
			continue
		}
		entry := xmlCString(pl.Name) + "," + strconv.FormatUint(uint64(pl.Vocation), 10) + "," + strconv.FormatUint(uint64(pl.Level), 10)
		if text.Len() > 0 {
			entry = ";" + entry
		}
		escapeXML(&escaped, entry, false)
		if escaped.Len() > budget {
			break
		}
		text.WriteString(entry)
	}
	if text.Len() == 0 {
		return doc
	}
	players.text, players.hasText = text.String(), true
	return xmlDocString(root)
}

// GetInfo writes requested blocks in r3777 order. Block 0x22 consumes the player name.
func (s *Server) GetInfo(requested uint32, out *netmsg.OutputMessage, msg *netmsg.NetworkMessage) {
	st := s.d.Status
	// Use one timestamp for ghost checks in both player blocks.
	now := s.nowMS()
	if requested&RequestBasicServerInfo != 0 {
		out.PutU8(0x10)
		out.PutString(s.cfgStr(config.ServerName))
		out.PutString(s.cfgStr(config.Ip))
		out.PutString(strconv.Itoa(int(s.cfgNum(config.LoginPort))))
	}
	if requested&RequestServerOwnerInfo != 0 {
		out.PutU8(0x11)
		out.PutString(s.cfgStr(config.OwnerName))
		out.PutString(s.cfgStr(config.OwnerEmail))
	}
	if requested&RequestMiscServerInfo != 0 {
		out.PutU8(0x12)
		out.PutString(s.cfgStr(config.Motd))
		out.PutString(s.cfgStr(config.Location))
		out.PutString(s.cfgStr(config.Url))
		up := s.uptime() // r3777 uptime is u32, so the high word is zero.
		out.PutU32(0)
		out.PutU32(up)
	}
	if requested&RequestPlayersInfo != 0 {
		out.PutU8(0x20)
		out.PutU32(st.PlayersOnline())
		out.PutU32(uint32(s.cfgNum(config.MaxPlayers)))
		out.PutU32(st.PlayersRecord())
	}
	if requested&RequestServerMapInfo != 0 {
		out.PutU8(0x30)
		out.PutString(s.cfgStr(config.MapName))
		out.PutString(s.cfgStr(config.MapAuthor))
		w, h := st.MapDimensions()
		out.PutU16(uint16(w))
		out.PutU16(uint16(h))
	}
	if requested&RequestExtPlayersInfo != 0 && !s.putPlayerList(out, now) {
		return
	}
	if requested&RequestPlayerStatusInfo != 0 {
		s.putPlayerStatus(out, msg, now)
	}
	if requested&RequestServerSoftwareInfo != 0 {
		out.PutU8(0x23)
		out.PutString(SoftwareName)
		out.PutString(enums.Version())
		out.PutString(SoftwareProtocol)
	}
}

// putPlayerList writes block 0x21. False means the block was requested and did not finish,
// so a later opcode would hide the missing list.
func (s *Server) putPlayerList(out *netmsg.OutputMessage, now int64) bool {
	if !out.HasSpace(1) {
		return false
	}
	out.PutU8(0x21) // Write the player-list opcode before the count.
	const countSize = 4
	if !out.HasSpace(countSize) {
		return false
	}
	list := slices.DeleteFunc(s.d.Status.Players(), func(pl world.PlayerInfo) bool {
		return pl.IsGhostAt(now)
	})
	fit := netmsg.FittingPrefix(out, list, len(list), countSize, func(pl world.PlayerInfo) (int, bool) {
		return netmsg.StringFieldsSize(4, pl.Name)
	})
	out.PutU32(uint32(len(fit)))
	for _, pl := range fit {
		out.PutString(pl.Name)
		out.PutU32(pl.Level)
	}
	return true
}

// fitStatusDocument shortens text and attributes from the end until PutStringRaw can send the document.
func fitStatusDocument(root *xmlElem) string {
	fields := xmlFields(root)
	for i := len(fields) - 1; i >= 0 && len(xmlDocString(root)) > netmsg.MaxStringSize; i-- {
		shrinkXMLField(root, fields[i])
	}
	doc := xmlDocString(root)
	if len(doc) <= netmsg.MaxStringSize {
		return doc
	}
	return "<?xml version=\"1.0\"?>\n<tsqp/>\n"
}

type xmlField struct {
	elem *xmlElem
	attr int // -1 is the element text.
}

func xmlFields(root *xmlElem) []xmlField {
	var out []xmlField
	var walk func(*xmlElem)
	walk = func(e *xmlElem) {
		for i := range e.attrs {
			out = append(out, xmlField{e, i})
		}
		if e.hasText {
			out = append(out, xmlField{e, -1})
		}
		for _, c := range e.children {
			walk(c)
		}
	}
	walk(root)
	return out
}

func (f xmlField) get() string {
	if f.attr < 0 {
		return f.elem.text
	}
	return f.elem.attrs[f.attr].value
}

func (f xmlField) set(v string) {
	if f.attr < 0 {
		f.elem.text = v
		return
	}
	f.elem.attrs[f.attr].value = v
}

func shrinkXMLField(root *xmlElem, f xmlField) {
	full := f.get()
	best := ""
	lo, hi := 0, len(full)
	for lo <= hi {
		mid := (lo + hi) / 2
		cand := prefixBytes(full, mid)
		f.set(cand)
		if len(xmlDocString(root)) <= netmsg.MaxStringSize {
			best = cand
			lo = mid + 1
		} else {
			hi = mid - 1
		}
	}
	f.set(best)
}

func prefixBytes(s string, n int) string {
	if n >= len(s) {
		return s
	}
	if n <= 0 {
		return ""
	}
	for n > 0 && !utf8.RuneStart(s[n]) {
		n--
	}
	return s[:n]
}

func (s *Server) putPlayerStatus(out *netmsg.OutputMessage, msg *netmsg.NetworkMessage, now int64) {
	out.PutU8(0x22)
	name := msg.GetString()
	if found, ghost := playerByNameWildcard(s.d.Status.Players(), name, now); found && !ghost { // RET_NOERROR && !isGhost
		out.PutU8(0x01)
	} else {
		out.PutU8(0x00)
	}
}

// playerByNameWildcard needs a unique match and reports its ghost state separately.
func playerByNameWildcard(players []world.PlayerInfo, s string, nowMS int64) (found, ghost bool) {
	if s == "" {
		return false, false
	}
	last := s[len(s)-1]
	if last != '~' && last != '*' {
		low := tools.AsLowerCaseString(s)
		for _, p := range players {
			if tools.AsLowerCaseString(p.Name) == low {
				return true, p.IsGhostAt(nowMS)
			}
		}
		return false, false
	}
	prefix := tools.AsLowerCaseString(s[:len(s)-1])
	var hit *world.PlayerInfo
	for i := range players {
		if strings.HasPrefix(tools.AsLowerCaseString(players[i].Name), prefix) {
			if hit != nil {
				return false, false // A second wildcard match is ambiguous.
			}
			hit = &players[i]
		}
	}
	if hit == nil {
		return false, false
	}
	return true, hit.IsGhostAt(nowMS)
}
