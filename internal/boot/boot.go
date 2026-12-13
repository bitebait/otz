// SPDX-License-Identifier: GPL-3.0-or-later

// Server bootstrap in original TFS 0.4 order on a single goroutine before Run starts the queue.

package boot

import (
	"bufio"
	"io"
	"log/slog"
	"net"
	"net/netip"
	"os"
	"sync"
	"sync/atomic"
	"time"

	"github.com/bitebait/otz/internal/config"
	"github.com/bitebait/otz/internal/datapack"
	"github.com/bitebait/otz/internal/db"
	"github.com/bitebait/otz/internal/dispatch"
	"github.com/bitebait/otz/internal/items"
	"github.com/bitebait/otz/internal/netmsg"
	"github.com/bitebait/otz/internal/otbm"
	"github.com/bitebait/otz/internal/position"
	"github.com/bitebait/otz/internal/protoadmin"
	"github.com/bitebait/otz/internal/protologin"
	"github.com/bitebait/otz/internal/script"
	"github.com/bitebait/otz/internal/server"
	"github.com/bitebait/otz/internal/textlog"
	"github.com/bitebait/otz/internal/world"
)

// Options configures boot paths, console output, and listener restrictions.
type Options struct {
	Overrides     config.Overrides
	Root          string
	Stdin         io.Reader
	Stdout        io.Writer
	ForceLoopback bool
	LoginServer   bool

	// AdmissionControlSocket is the absolute path of the opt-in Unix control socket. Empty leaves it off.
	AdmissionControlSocket string

	// beforeLoadSpawns lets boot tests observe startup and substitute the spawn XML.
	beforeLoadSpawns func(*Server, *otbm.Header)
	listen           func(netip.AddrPort) (net.Listener, error)
	hostname         func() (string, error)
	hostAddrs        func(string) []netip.Addr
	preparedDatapack *bootDatapack
}

type bootDatapack struct {
	newCatalog func(otb, xml string, opt items.Options) (*items.Catalog, []items.Warning)
	mapFile    func(path string) *otbm.PreparedMap
	xml        datapack.XMLLoader
}

// ServerIP pairs an IPv4 address with the mask used to select it for clients.
type ServerIP struct{ IP, Mask uint32 }

// Server owns the game queue, services, datapack, and persistence for one boot.
type Server struct {
	Config       *config.Config
	ConfigHolder *config.Holder
	Logger       *textlog.Logger
	DB           db.Handle
	persistence  db.Source
	Store        protologin.LoginStore
	RSA          *netmsg.RSA

	Items                  *items.Catalog
	Groups                 *datapack.Groups
	groupFlags             groupFlags
	Vocations              *datapack.Vocations
	Outfits                *datapack.Outfits
	Channels               *datapack.Channels
	Scripts                *script.ScriptManager
	scriptDeps             *script.Deps
	manager                managerSink
	admin                  *protoadmin.Server
	modMonsters            *datapack.Monsters
	modRaids               *datapack.Raids
	modSpawns              *datapack.Spawns
	monstersLoaded         bool
	monsterSpellGeneration uint64
	outputBusy             bool
	gameServers            *datapack.GameServers
	Stages                 *datapack.Stages
	Monsters               *datapack.Monsters  // nil when load failed and operator continued
	Spawns                 []position.Position // group centers observed at startup
	Npcs                   []string            // keys of NPCs prepared at startup
	Houses                 *datapack.Houses
	Raids                  *datapack.Raids
	Quests                 *datapack.Quests

	Game   *world.Game
	Queue  *dispatch.Queue
	Status *world.StatusBoard

	Services  *server.Manager
	ServerIPs []ServerIP
	metrics   *metricsServer

	// Metrics handlers consume only the published sources.
	metricsQueue   atomic.Pointer[dispatch.Queue]
	metricsScripts atomic.Pointer[script.ScriptManager]
	metricsGame    atomic.Pointer[world.Game]
	// metricsServices is published once the connection manager exists.
	metricsServices atomic.Pointer[server.Manager]

	endGameFrame func()

	opts        Options
	prepared    *bootDatapack
	out         *console
	slog        *slog.Logger
	stdin       *bufio.Reader
	runfile     string
	bootStarted time.Time

	sqliteAutoInitialized bool

	shuttingDown bool
	shutdownErr  error
	lifecycleMu  sync.Mutex
	queueDone    chan struct{} // published by Run, closed after queue drains
	closing      bool
	closeOnce    sync.Once
}

// Boot loads configuration and datapack state, then binds services for Run.
func Boot(opts Options) (*Server, error) {
	stdout := opts.Stdout
	if stdout == nil {
		stdout = os.Stdout
	}
	s := &Server{opts: opts, stdin: newStdin(opts.Stdin), bootStarted: time.Now()}
	s.out = newConsole(textlog.New(textlog.Options{Console: stdout}))
	s.slog = newLogger(s.out)
	s.Status = world.NewStatusBoard()
	if err := s.boot(stdout); err != nil {
		s.Close()
		return nil, err
	}
	return s, nil
}

func (s *Server) boot(stdout io.Writer) error {
	if err := s.prepareStartup(stdout); err != nil {
		return err
	}
	stage := s.bootStage("Config", s.bootStarted)
	cfg := s.Config
	if cfg.String(config.SqlType) == "sqlite" && s.opts.preparedDatapack != nil {
		s.prepared = s.opts.preparedDatapack
		s.scriptDeps.ReadXML = s.prepared.xml
		defer func() {
			s.scriptDeps.ReadXML = nil
			s.prepared = nil
		}()
	}
	if err := s.startResources(); err != nil {
		return err
	}
	dbOptions, err := s.openDatabase()
	if err != nil {
		return err
	}
	stage = s.bootStage("Database", stage)
	if err := s.loadItems(); err != nil {
		return err
	}
	stage = s.bootStage("Items", stage)
	s.Game.Items = s.Items

	xml := cfg.String(config.DataDirectory) + "XML/"
	if err := s.loadGroups(xml); err != nil {
		return err
	}
	if err := s.initStore(dbOptions); err != nil {
		return s.startupError(err.Error())
	}
	if err := s.loadCatalogs(xml); err != nil {
		return err
	}
	s.wireGame()
	s.Game.InitChat(s.Channels)
	if err := s.loadScripts(stdout); err != nil {
		return err
	}
	if err := s.Game.ValidateAutoLootConfig(); err != nil {
		return s.startupError(err.Error())
	}
	if err := s.loadGameServersAndStages(xml); err != nil {
		return err
	}
	if err := s.loadMonsters(); err != nil {
		return err
	}
	s.bootStage("Scripts", stage)
	return s.initializeWorld()
}

func (s *Server) bootStage(name string, start time.Time) time.Time {
	now := time.Now()
	s.out.printf("  %-8s %s\n", name, now.Sub(start).Round(time.Microsecond))
	return now
}
