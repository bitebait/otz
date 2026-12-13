// Package protoadmin implements the optional r3777 OTADMIN service (0xFE).
package protoadmin

import (
	"strings"
	"sync"
	"time"

	"github.com/bitebait/otz/internal/config"
	"github.com/bitebait/otz/internal/dispatch"
	"github.com/bitebait/otz/internal/netmsg"
	"github.com/bitebait/otz/internal/server"
	"github.com/bitebait/otz/internal/textlog"
	"github.com/bitebait/otz/internal/world"
)

const protocolID = 0xFE

// AdminWorld holds the operations called on the game dispatcher.
type AdminWorld interface {
	AdminBroadcast(text string)
	SetGameStateNow(state world.GameState) bool
	SaveServerNow(shallow bool)
	AdminPayHousesAsync(done func(error))
	AdminReload(kind int8)
	AdminKick(name string) bool
	AdminSendMail(xml string) (parsed, sent bool)
}

// Deps wires the admin protocol to the dispatcher, the world, and config.
type Deps struct {
	// Post queues a task asynchronously, as dispatch.Queue does.
	Queue  interface{ Post(dispatch.Task) bool }
	World  AdminWorld
	Status world.Status
	Config *config.Holder
	Log    *textlog.Logger
	Now    func() time.Time
}

// Server tracks admin sessions admitted on this process.
type Server struct {
	d                  Deps
	encryptionRequired bool

	mu       sync.Mutex
	sessions map[*session]struct{}
	key      *netmsg.RSA
	stopped  bool
}

// New fills a missing clock and starts with no sessions.
func New(d Deps) *Server {
	if d.Now == nil {
		d.Now = time.Now
	}
	s := &Server{d: d, sessions: make(map[*session]struct{})}
	cfg := d.Config.Load()
	if strings.EqualFold(cfg.String(config.AdminEncryption), "rsa1024xtea") {
		s.key, s.encryptionRequired = loadRSA(cfg.String(config.AdminEncryptionData))
		if s.key == nil {
			d.Log.Printf("[Warning - Admin::Admin] Unable to set RSA1024XTEA key!\n")
		}
	}
	return s
}

// Service is the admin protocol registration, including the loopback rejection log.
func (s *Server) Service() server.Service {
	return server.Service{
		ID: protocolID, Name: "admin protocol", OnLoopbackRejected: s.logForbidden,
		New: func(c *server.Conn) server.Protocol {
			return &session{s: s, c: c, start: s.d.Now().Unix()}
		},
	}
}

func (s *Server) logForbidden(c *server.Conn) {
	s.log(c, "Admin::allow", "forbidden connection attempt")
}

func (s *Server) log(c *server.Conn, fn, message string) {
	if s.d.Config.Load().Bool(config.AdminLogs) {
		c.Log().Log(fn, textlog.LogTypeEvent, message, "ADMIN "+server.IPString(c.IP()))
	}
}

func (s *Server) admit(p *session, limit int32) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.stopped || len(s.sessions) >= int(limit) {
		return false
	}
	s.sessions[p] = struct{}{}
	return true
}

func (s *Server) remove(p *session) {
	s.mu.Lock()
	delete(s.sessions, p)
	s.mu.Unlock()
}

func (s *Server) security() (*netmsg.RSA, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.key, s.stopped
}

func (s *Server) gameShuttingDown() bool {
	return s.d.Status != nil && s.d.Status.State() == world.GAMESTATE_SHUTDOWN
}

// Shutdown rejects new sessions, drops the RSA key and drains pending writes on live sessions.
func (s *Server) Shutdown() {
	s.mu.Lock()
	s.stopped = true
	s.key = nil
	sessions := s.sessions
	s.sessions = nil
	s.mu.Unlock()

	for p := range sessions {
		p.c.Close()
	}
}
