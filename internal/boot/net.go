// SPDX-License-Identifier: GPL-3.0-or-later

// Network service registration for login, game, old-game, status, manager, and admin protocols.

package boot

import (
	"net"
	"net/netip"
	"os"
	"strconv"
	"strings"
	"sync/atomic"
	"time"

	"github.com/bitebait/otz/internal/config"
	"github.com/bitebait/otz/internal/datapack"
	"github.com/bitebait/otz/internal/enums"
	"github.com/bitebait/otz/internal/netmsg"
	"github.com/bitebait/otz/internal/persist"
	"github.com/bitebait/otz/internal/protoadmin"
	"github.com/bitebait/otz/internal/protogame"
	"github.com/bitebait/otz/internal/protologin"
	"github.com/bitebait/otz/internal/protomanager"
	"github.com/bitebait/otz/internal/protostatus"
	"github.com/bitebait/otz/internal/server"
	"github.com/bitebait/otz/internal/tools"
	"github.com/bitebait/otz/internal/world"
)

type managerSink interface {
	Output(message string)
	Shutdown()
}

var _ managerSink = (*protomanager.Server)(nil)

const localhostConst = 2130706433

type adminWorld struct{ *world.Game }

// SaveServerNow executes an immediate save requested through the admin service.
func (w adminWorld) SaveServerNow(shallow bool) { w.SaveServer(shallow) }

func encodeIP(a netip.Addr) uint32 {
	b := a.As4()
	return uint32(b[0]) | uint32(b[1])<<8 | uint32(b[2])<<16 | uint32(b[3])<<24
}

// resolveHost parses IPv4 literals or falls back to DNS lookup.
func resolveIP(s string) (netip.Addr, bool) {
	if a, err := netip.ParseAddr(s); err == nil && a.Is4() && s != "255.255.255.255" {
		return a, true
	}
	return lookupV4(s)
}

func lookupV4(host string) (netip.Addr, bool) {
	ips, err := net.LookupIP(host)
	if err != nil {
		return netip.Addr{}, false
	}
	for _, ip := range ips {
		if v4 := ip.To4(); v4 != nil {
			a, _ := netip.AddrFromSlice(v4)
			return a, true
		}
	}
	return netip.Addr{}, false
}

func (s *Server) ipList() ([]netip.Addr, error) {
	cfg := s.Config
	loop := netip.AddrFrom4([4]byte{127, 0, 0, 1})
	var list []netip.Addr
	global := netip.IPv4Unspecified()
	var ips []ServerIP
	push := func(e ServerIP) { ips = append([]ServerIP{e}, ips...) }

	if ip := cfg.String(config.Ip); len(ip) > 0 {
		s.out.printf("> Global IP address: ")
		a, ok := resolveIP(ip)
		if !ok {
			s.out.line("...")
			return nil, s.startupError("Cannot resolve " + ip + "!")
		}
		global = a
		push(ServerIP{IP: encodeIP(a)})
		list = append(list, a)
		s.out.line(a.String())
	}

	list = append(list, loop)
	if !cfg.Bool(config.BindOnlyGlobalAddress) {
		lookupName, lookupAddrs := s.opts.hostname, s.opts.hostAddrs
		if lookupName == nil {
			lookupName = os.Hostname
		}
		if lookupAddrs == nil {
			lookupAddrs = lookupHostAddrs
		}
		if host, err := lookupName(); err == nil {
			var shown []string
			for _, a := range lookupAddrs(host) {
				if a == global {
					continue
				}
				list = append(list, a)
				push(ServerIP{IP: encodeIP(a), Mask: 0x0000FFFF})
				shown = append(shown, a.String())
			}
			if len(shown) > 0 {
				s.out.line("> Local IP address(es): " + strings.Join(shown, ", "))
			}
		}
		push(ServerIP{IP: localhostConst, Mask: 0xFFFFFFFF})
		if global != loop {
			list = append(list, loop)
		}
	} else if len(list) < 2 {
		return nil, s.startupError("Unable to bind any IP address! You may want to disable \"bindOnlyGlobalAddress\" setting in config.lua")
	}
	s.ServerIPs = ips
	return list, nil
}

func (s *Server) loadConfiguredRSA() error {
	var parts [5]string
	for i, name := range [...]string{"rsaPrime1", "rsaPrime2", "rsaPublic", "rsaModulus", "rsaPrivate"} {
		switch value := s.Config.Raw(name).(type) {
		case nil:
		case string:
			parts[i] = strings.TrimSpace(value)
		case float64:
			parts[i] = strconv.FormatFloat(value, 'f', -1, 64)
		default:
			return s.startupError("Invalid RSA parameter: " + name)
		}
	}
	if parts == [5]string{} {
		return nil
	}
	key, err := netmsg.NewConfiguredRSA(parts[0], parts[1], parts[2], parts[3], parts[4])
	if err != nil {
		return s.startupError("Unable to load RSA key! " + err.Error())
	}
	s.RSA = key
	return nil
}

func (s *Server) bindServices() error {
	if err := s.loadConfiguredRSA(); err != nil {
		return err
	}
	cfg := s.Config
	list, err := s.ipList()
	if err != nil {
		return err
	}
	shield := cfg.NetworkShield()
	opts := server.Options{
		Log:                   s.Logger,
		BindOnlyGlobalAddress: cfg.Bool(config.BindOnlyGlobalAddress),
		DeferAccept:           true,
		Limits:                loginLimits(cfg),
		MaxConns:              int(shield.MaxConnections),
		FirstPacketTimeout:    time.Duration(shield.FirstPacketTimeoutMs) * time.Millisecond,
		ReadTimeout:           time.Duration(shield.ReadTimeoutMs) * time.Millisecond,
		WriteTimeout:          time.Duration(shield.WriteTimeoutMs) * time.Millisecond,
		MaxPacketsPerSecond:   shield.MaxPacketsPerSecond,
		MaxConnectionsPerIP:   shield.MaxConnectionsPerIP,
		ObserveWriteQueue:     cfg.Observability().MetricsListen.IsValid(),
		LimitsFunc: func() server.Limits {
			if s.ConfigHolder != nil {
				return loginLimits(s.ConfigHolder.Load())
			}
			return loginLimits(cfg)
		},
	}
	if shield.ProxyProtocol {
		opts.ProxyTrustedCIDRs = shield.ProxyTrustedCIDRs
	}
	if s.opts.ForceLoopback {
		s.out.line("> Force loopback: binding only 127.0.0.1")
		loop := netip.AddrFrom4([4]byte{127, 0, 0, 1})
		list = []netip.Addr{loop}
		// Character list encodes IPv4 as little-endian uint32.
		s.ServerIPs = []ServerIP{{IP: encodeIP(loop), Mask: 0xFFFFFFFF}}
		opts.BindOnlyGlobalAddress = false
		opts.Listen = func(a netip.AddrPort) (net.Listener, error) {
			return net.Listen("tcp4", netip.AddrPortFrom(loop, a.Port()).String())
		}
	}
	if s.opts.listen != nil {
		opts.Listen = s.opts.listen // test hook; real socket stays on loopback
	}
	sm := server.NewManager(opts)
	s.Services = sm
	s.metricsServices.Store(sm)

	oldDeps := protologin.OldDeps{Status: s.Status, RSA: s.RSA, Log: s.Logger}
	game := protogame.New(protogame.Deps{
		Queue: s.Queue, Cmds: s.Game, Game: s.Game, Status: s.Status, Store: s.Store,
		Config: s.ConfigHolder, RSA: s.RSA,
		Outfits: func(p *world.Player) []protogame.OutfitEntry {
			var out []protogame.OutfitEntry
			for _, o := range p.WearableOutfits() {
				out = append(out, protogame.OutfitEntry{LookType: o.LookType, Name: o.Name, Addons: o.Addons})
			}
			return out
		},
	})
	s.endGameFrame = game.EndFrame

	add := func(svc server.Service, port int32) { _ = sm.Add(svc, uint16(port), list) }
	addClient := func(svc server.Service, port int32) {
		svc.ProxyProtocol = true
		add(svc, port)
	}
	add(protostatus.New(protostatus.Deps{Config: s.ConfigHolder, Status: s.Status, Log: s.Logger}).Service(), cfg.Number(config.StatusPort))

	s.bindManager(sm, add, game.EndFrame)
	s.bindAdmin(sm, add)
	s.bindLogin(addClient, oldDeps)
	addClient(game.Service(), cfg.Number(config.GamePort))
	addClient(protologin.NewOldGameService(oldDeps), cfg.Number(config.LoginPort))
	if err := s.enableAdmissionControl(sm); err != nil {
		return err
	}

	ports := make([]string, 0, 8)
	for _, p := range sm.Ports() {
		ports = append(ports, strconv.Itoa(int(p)))
	}
	s.out.line("> Bound ports: " + strings.Join(ports, ", "))
	return nil
}

func (s *Server) bindManager(sm *server.Manager, add func(server.Service, int32), endGameFrame func()) {
	cfg := s.Config
	mgr := protomanager.New(protomanager.Deps{
		Queue: s.Queue, World: s.Game, Status: s.Status, Config: s.ConfigHolder,
		ExecuteLua: s.Scripts.ExecManagerLua,
	})
	s.manager = mgr
	s.endGameFrame = func() {
		endGameFrame()
		mgr.EndFrame()
	}
	s.Game.SetPresenceObserver(mgr)
	s.Game.SetChatObserver(mgr)
	s.Logger.SetOutputHook(s.managerOutput)
	mp := uint16(cfg.Number(config.ManagerPort))
	if mp == 0 {
		s.out.line("> Manager protocol disabled (managerPort = 0).")
	} else if managerPortShared(cfg, mp) {
		add(mgr.Service(), int32(mp))
	} else {
		_ = sm.AddLoopback(mgr.Service(), mp)
	}
}

func (s *Server) bindAdmin(sm *server.Manager, add func(server.Service, int32)) {
	cfg := s.Config
	if ap := uint16(cfg.Number(config.AdminPort)); ap != 0 {
		s.admin = protoadmin.New(protoadmin.Deps{
			Queue: s.Queue, World: adminWorld{s.Game}, Status: s.Status, Config: s.ConfigHolder, Log: s.Logger,
		})
		svc := s.admin.Service()
		svc.LoopbackOnly = true
		if sharesStatusOrLoginPort(cfg, ap) {
			add(svc, int32(ap))
		} else {
			_ = sm.AddLoopback(svc, ap)
		}
	}
}

func (s *Server) bindLogin(addClient func(server.Service, int32), oldDeps protologin.OldDeps) {
	cfg := s.Config
	if s.opts.LoginServer || !cfg.Bool(config.LoginOnlyLoginserver) {
		var masks []protologin.IPMask
		for _, e := range s.ServerIPs {
			masks = append(masks, protologin.IPMask{IP: e.IP, Mask: e.Mask})
		}
		deps := protologin.Deps{
			Store: s.Store, Status: s.Status, Config: s.ConfigHolder, RSA: s.RSA, Log: s.Logger, ServerIPs: masks,
			Queue: s.Queue, CastListForPassword: s.Game.CastListForPassword, LoginMOTD: s.Game.LoginMOTD,
		}
		if s.opts.LoginServer {
			deps.WorldCatalog = &protologin.WorldCatalog{
				Servers: s.gameServers,
				LoadCharacters: func(accountID uint32) []persist.WorldCharacter {
					return persist.LoadWorldCharacters(s.persistence, accountID)
				},
			}
		}
		addClient(protologin.NewService(deps), cfg.Number(config.LoginPort))
		addClient(protologin.NewOldLoginService(oldDeps), cfg.Number(config.LoginPort))
	}
}

func managerPortShared(cfg *config.Config, port uint16) bool {
	return sharesStatusOrLoginPort(cfg, port) || uint16(cfg.Number(config.GamePort)) == port
}

func sharesStatusOrLoginPort(cfg *config.Config, port uint16) bool {
	return uint16(cfg.Number(config.StatusPort)) == port || uint16(cfg.Number(config.LoginPort)) == port
}

func (s *Server) managerOutput(line string) {
	mgr := s.manager
	if mgr == nil {
		return
	}
	if s.Queue.OnQueue() && !s.outputBusy {
		s.outputBusy = true
		defer func() { s.outputBusy = false }()
		mgr.Output(line)
		return
	}
	s.Queue.Post(func() { mgr.Output(line) })
}

// spellCatalog collects instant, rune, and conjure names from spells.xml.
func (s *Server) spellExists(data string) func(string) bool {
	if q, ok := any(s.Scripts.Spells).(interface{ SpellExists(string) bool }); ok {
		return q.SpellExists
	}
	names := map[string]bool{}
	if doc, err := s.datapackXML().Read(data + "spells/spells.xml"); err == nil && doc.Root != nil {
		for _, n := range doc.Root.Children {
			if n.Is("instant") || n.Is("rune") || n.Is("conjure") {
				if name, ok := n.Prop("name"); ok {
					names[tools.AsLowerCaseString(name)] = true
				}
			}
		}
	}
	return func(name string) bool { return names[tools.AsLowerCaseString(name)] }
}

func loginLimits(cfg *config.Config) server.Limits {
	return server.Limits{
		LoginTries:             int(cfg.Number(config.LoginTries)),
		RetryTimeout:           msToWholeSecs(cfg.Number(config.RetryTimeout)),
		LoginTimeout:           msToWholeSecs(cfg.Number(config.LoginTimeout)),
		LoginBlockSameProtocol: cfg.NetworkShieldOptIn().LoginBlockSameProtocol,
	}
}

func msToWholeSecs(ms int32) time.Duration { return time.Duration(ms/1000) * time.Second }

func lookupHostAddrs(host string) []netip.Addr {
	ips, err := net.LookupIP(host)
	if err != nil {
		return nil
	}
	var out []netip.Addr
	for _, ip := range ips {
		if v4 := ip.To4(); v4 != nil {
			a, _ := netip.AddrFromSlice(v4)
			out = append(out, a)
		}
	}
	return out
}

// groupFlags adapts datapack.Groups to persist.GroupFlags.
type groupFlags struct {
	g atomic.Pointer[datapack.Groups]
}

func (a *groupFlags) group(id int32) *datapack.Group {
	groups := a.g.Load()
	if groups == nil {
		return nil
	}
	return groups.Get(uint32(id)) // i32 group_id to u32 lookup
}

// HasFlag checks a standard permission flag in the indicated player group.
func (a *groupFlags) HasFlag(id int32, f enums.PlayerFlags) bool {
	g := a.group(id)
	return g != nil && g.HasFlag(uint64(f))
}

// HasCustomFlag checks an extension permission flag in the indicated player group.
func (a *groupFlags) HasCustomFlag(id int32, f enums.PlayerCustomFlags) bool {
	g := a.group(id)
	return g != nil && g.HasCustomFlag(uint64(f))
}
