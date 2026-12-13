// SPDX-License-Identifier: GPL-3.0-or-later

package protogame

import (
	"math/rand/v2"
	"time"

	"github.com/bitebait/otz/internal/config"
	"github.com/bitebait/otz/internal/dispatch"
	"github.com/bitebait/otz/internal/enums"
	"github.com/bitebait/otz/internal/netmsg"
	"github.com/bitebait/otz/internal/persist"
	"github.com/bitebait/otz/internal/server"
	"github.com/bitebait/otz/internal/world"
)

// ProtocolID is the first-byte identifier of the game service.
const ProtocolID = 0x0A

const sessionTaskLimit = 32

const (
	ClientVersionMin    = 860
	ClientVersionMax    = 860
	ClientVersionString = "Only clients with protocol 8.6 allowed!"
)

// Poster queues tasks on the game dispatcher.
type Poster interface {
	Post(t dispatch.Task) bool
}

// LoginStore is the account lookup the game connection performs before the player enters the world.
type LoginStore interface {
	IsIPBanished(ip, mask uint32) bool
	GetAccountID(name string) (id uint32, ok bool)
	GetPassword(accountID uint32, character string) (password string, ok bool)
	GetBanData(b persist.BanRecord) (persist.BanRecord, bool)
	HasFlag(accountID uint32, flag enums.PlayerFlags) bool
	GetNameByGUID(guid uint32, multiworld bool) (name string, ok bool)
}

// GameCommands are the operations the protocol invokes on the game queue.
type GameCommands interface {
	world.SessionCommands
	world.MovementCommands
	world.CombatCommands
	world.ItemCommands
	world.ChatCommands
	world.NameCommands
	world.ReportCommands
	world.PlayerCustomCommands
	world.CommerceCommands
	world.PartyCommands
	world.CastCommands
}

// Deps wires the game protocol to the dispatcher, the world, and persistence.
type Deps struct {
	Queue  Poster
	Cmds   GameCommands
	Game   *world.Game    // Dispatcher-owned reads for Send*.
	Status world.Status   // Game state read by the connection reader.
	Store  LoginStore     // Persistence reads on the connection reader.
	Config *config.Holder // Read the current config at each use.
	RSA    *netmsg.RSA
	Now    func() time.Time
	// Challenge RNG. Defaults to math/rand/v2.
	Rand func(lo, hi int) int
	// Outfits returns choices already filtered for this player.
	Outfits func(p *world.Player) []OutfitEntry
}

// Server owns game sessions and flushes their output on the dispatcher.
type Server struct {
	d Deps

	// Only the game dispatcher owns pending sessions.
	dirty []*Session
}

// EndFrame transfers buffered output to each writer.
func (s *Server) EndFrame() {
	for _, ss := range s.dirty {
		ss.queued = false
		ss.flush()
	}
	clear(s.dirty)
	s.dirty = s.dirty[:0]
}

// Commit speech statements only after the writer accepts the entire frame.
func (s *Session) flush() {
	if s.conn.Flush() {
		for _, st := range s.statements {
			s.d.Cmds.RecordStatement(s, st.id, st.emission)
		}
	}
	clear(s.statements)
	s.statements = s.statements[:0]
}

// New fills a missing clock and the challenge generator.
func New(d Deps) *Server {
	if d.Now == nil {
		d.Now = time.Now
	}
	if d.Rand == nil {
		d.Rand = func(lo, hi int) int { return lo + rand.IntN(hi-lo+1) }
	}
	return &Server{d: d}
}

// The game protocol is single-socket and uses a checksum.
func (s *Server) Service() server.Service {
	return server.Service{
		ID: ProtocolID, SingleSocket: true, Checksum: true, Name: "game protocol",
		New: func(c *server.Conn) server.Protocol {
			session := s.newSession(c)
			if session == nil {
				return nil
			}
			return session
		},
	}
}

func (s *Server) newSession(c *server.Conn) *Session {
	session := &Session{srv: s, d: &s.d, conn: c, inflight: make(chan struct{}, sessionTaskLimit)}
	id := c.AdmissionTicketID()
	if id == 0 {
		return session
	}
	if !s.queueAdmissionBind(id, session) {
		return nil
	}
	return session
}

// queueAdmissionBind posts the client attachment. The task keeps the copied id and the session.
// It does not read the socket. A rejected post drops the session.
func (s *Server) queueAdmissionBind(id uint64, session *Session) bool {
	game := s.d.Game
	queue := s.d.Queue
	if game == nil || queue == nil || id == 0 {
		return false
	}
	return queue.Post(func() {
		// A finished ticket rejects the bind. The session still exists and login stays closed.
		_ = game.BindAdmissionClient(id, session)
	})
}
