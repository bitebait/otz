// SPDX-License-Identifier: GPL-3.0-or-later

package boot

import (
	"fmt"
	"os"
	"time"

	"github.com/bitebait/otz/internal/config"
	"github.com/bitebait/otz/internal/datapack"
	"github.com/bitebait/otz/internal/otbm"
	"github.com/bitebait/otz/internal/position"
	"github.com/bitebait/otz/internal/tools"
	"github.com/bitebait/otz/internal/world"
)

func (s *Server) wireGame() {
	g := s.Game
	g.Config, g.Status = s.Config, s.Status
	g.ConfigHolder, g.Reloader = s.ConfigHolder, reloader{s}
	g.ShutdownHook = s.shutdown // posted by world.Game shutdown
	g.NPCLoader = s.loadNPC
	g.AfterNPCStartup = s.initState
	g.AfterRaidStartup = s.initQuests
	g.NPCSpellLevel = s.npcSpellLevel
	g.Vocations, g.Groups, g.Outfits = s.Vocations, s.Groups, s.Outfits
}

func (s *Server) initializeWorld() error {
	cfg := s.Config
	var initErr error
	if s.scriptDeps != nil {
		s.scriptDeps.StoreOnlineRecord = s.Game.StoreOnlineRecord
		s.scriptDeps.LogOnlineRecord = s.Game.LogOnlineRecord
		s.Game.SetOnlineRecordLogger(s.out.line)
	}
	s.Queue.Initialize(func() {
		stage := time.Now()
		s.Game.Attach(s.Queue)
		if initErr = s.loadMap(); initErr != nil {
			return
		}
		stage = s.bootStage("Map", stage)
		if initErr = s.checkWorldType(); initErr != nil {
			return
		}
		s.out.line(">> Initializing game state and binding services...")
		s.Game.SetGameStateNow(world.GAMESTATE_INIT)
		stage = s.bootStage("World", stage)
		if initErr = s.bindServices(); initErr != nil {
			return
		}
		s.bootStage("Network", stage)
		s.out.line(">> Everything smells good, server is starting up...")
		if cfg.Bool(config.StartClosed) {
			s.Game.SetGameStateNow(world.GAMESTATE_CLOSED)
		} else {
			s.Game.SetGameStateNow(world.GAMESTATE_NORMAL)
		}
	})
	return initErr
}

func (s *Server) monsterOptions() datapack.MonsterOptions {
	opt := datapack.MonsterOptions{
		ReadXML:     s.datapackXML(),
		SpellExists: s.spellExists(s.ConfigHolder.Load().String(config.DataDirectory)),
	}
	if s.Scripts != nil && s.Scripts.Spells != nil {
		opt.LoadSpellScript = s.Scripts.Spells.LoadMonsterSpellScript
	}
	return opt
}

func (s *Server) loadMonsters() error {
	data := s.Config.String(config.DataDirectory)
	s.out.line(">> Loading monsters")
	opt := s.monsterOptions()
	opt.Prior = s.modMonsters
	m, warns, err := datapack.LoadMonstersWith(data+"monster/monsters.xml", s.Items, opt)
	s.printWarnings(warns)
	s.monstersLoaded = true
	if err != nil {
		s.out.line("Unable to load monsters! Continue? (y/N)")
		if !s.confirm() {
			return s.startupError("Unable to load monsters!")
		}
		m = s.modMonsters
	}
	s.Monsters, s.Game.Monsters = m, m
	s.syncMonsterSpellScripts()
	return nil
}

func (s *Server) loadMap() error {
	cfg := s.Config
	s.out.line(">> Loading map and spawns...")
	g := s.Game

	name := cfg.String(config.MapName)
	file := "world/" + name
	if _, err := os.Stat(file); err != nil {
		file = cfg.String(config.DataDirectory) + "world/" + name
	}

	start := time.Now()
	var prepared *otbm.PreparedMap
	if s.prepared != nil {
		prepared = s.prepared.mapFile(file)
	}
	var hdr otbm.Header
	var err error
	if prepared == nil {
		hdr, err = g.LoadMapOTBM(file)
	} else {
		hdr, err = g.LoadPreparedMapOTBM(file, prepared)
	}
	if err != nil {
		s.out.lines(hdr.Warnings...)
		s.out.line("> FATAL: OTBM Loader - " + err.Error())
		return s.startupError("")
	}
	g.SetMapHeader(hdr)
	s.Status.SetMapDimensions(hdr.Width, hdr.Height)
	s.out.line(fmt.Sprintf("> Map size: %dx%d.", hdr.Width, hdr.Height))
	s.out.line("> Map descriptions: ")
	for _, d := range hdr.Description {
		s.out.line("\"" + d + "\"")
	}
	s.out.lines(hdr.Warnings...)
	s.out.line(fmt.Sprintf("> Map loading time: %s seconds.", seconds(time.Since(start))))

	start = time.Now()
	if s.opts.beforeLoadSpawns != nil {
		s.opts.beforeLoadSpawns(s, &hdr)
	}
	s.loadSpawns(hdr)
	s.loadHouses(hdr)
	s.out.line(fmt.Sprintf("> Data parsing time: %s seconds.", seconds(time.Since(start))))

	start = time.Now()
	g.UpdateHouses()
	s.out.line(fmt.Sprintf("> Houses synchronization time: %s seconds.", seconds(time.Since(start))))

	start = time.Now()
	if err := g.LoadHouseStateAtBoot(); err != nil {
		return err
	}
	if err := g.LoadHouseItemsAtBoot(); err != nil {
		return err
	}
	if err := g.UpdateAuctionsAtBoot(time.Now().Unix()); err != nil {
		return err
	}
	if err := g.WaitForWorldPersistence(); err != nil {
		return err
	}
	s.out.line(fmt.Sprintf("> Content unserialization time: %s seconds.", seconds(time.Since(start))))
	return nil
}

func (s *Server) loadSpawns(hdr otbm.Header) {
	cfg := s.Config
	file := hdr.SpawnFile
	if file == "" {
		file = otbm.DefaultSpawnFile(cfg.String(config.MapName))
	}
	sp, warns, err := s.datapackXML().LoadSpawnsWith(file, datapack.SpawnOptions{Prior: s.modSpawns})
	s.printWarnings(warns)
	if err != nil {
		s.out.line("> WARNING: Could not load spawn data.")
		return
	}
	s.Game.SetSpawns(sp)
	s.Spawns = make([]position.Position, 0, len(sp.List))
	for _, spawn := range sp.List {
		s.Spawns = append(s.Spawns, spawn.Center)
		for _, n := range spawn.Npcs {
			t, err := s.Game.NPCLoader(n.Name, "")
			if err == nil && t != nil && s.Game.PrepareNPC(t, n.Pos, n.Radius, n.Direction) {
				s.Npcs = append(s.Npcs, t.Key())
			}
		}
	}
}

func (s *Server) loadNPC(name, liveName string) (*datapack.NpcType, error) {
	opt := datapack.NpcOptions{
		ReadXML:  s.datapackXML(),
		DataDir:  s.ConfigHolder.Load().String(config.DataDirectory),
		ModsDir:  "mods/",
		LiveName: liveName,
		InstantSpellExists: func(name string) bool {
			_, ok := s.npcSpellLevel(name)
			return ok
		},
	}
	def, warns, err := datapack.LoadNpcByName(name, opt)
	s.printWarnings(warns)
	return def, err
}

func (s *Server) npcSpellLevel(name string) (int32, bool) {
	spell := s.Scripts.Spells.GetInstantSpellByName(name)
	if spell == nil {
		return 0, false
	}
	return spell.Level(), true
}

func (s *Server) loadHouses(hdr otbm.Header) {
	file := hdr.HouseFile
	if file == "" {
		file = otbm.DefaultHouseFile(s.Config.String(config.MapName))
	}
	nodes, warns, err := s.datapackXML().LoadHouseNodes(file)
	ok := s.applyHouseDefs(nodes)
	if ok {
		s.printWarnings(warns)
	}
	if !ok || err != nil {
		s.out.line("> WARNING: Could not load house data.")
	}
}

// applyHouseDefs applies XML house definitions onto map houses.
func (s *Server) applyHouseDefs(nodes []datapack.HouseNode) bool {
	g, cfg := s.Game, s.Config
	pricing := datapack.HousePricing{
		PricePerSquare: cfg.Number(config.HousePrice),
		RentAsPrice:    cfg.Bool(config.HouseRentasprice),
		PriceAsRent:    cfg.Bool(config.HousePriceasrent),
	}
	s.Houses = &datapack.Houses{}
	byID := make(map[uint32]*datapack.HouseDef)
	for _, node := range nodes {
		h := g.Houses.Get(node.ID, false)
		if h == nil {
			s.out.printf("[Error - Houses::loadFromXml] Unknown house with id: %d\n", int32(node.ID))
			return false
		}
		name := h.Name()
		def := byID[node.ID]
		if def == nil {
			def = &datapack.HouseDef{ID: node.ID, SyncFlags: node.SyncFlags}
			byID[node.ID] = def
			s.Houses.List = append(s.Houses.List, def)
			if name == "" {
				name = datapack.HouseDefaultName
			}
		}
		if node.Entry.X == 0 || node.Entry.Y == 0 {
			s.out.printf("[Warning - Houses::loadFromXml] House entry not set for: %s (%d)\n", name, int32(node.ID))
		}

		def.Entry, def.Rent = node.Entry, node.Rent
		def.SyncFlags &= node.SyncFlags
		if node.HasName {
			def.Name, def.HasName = node.Name, true
			name = node.Name
		}
		if node.HasTown {
			def.TownID, def.HasTown = node.TownID, true
		}
		if node.HasSize {
			def.Size, def.HasSize = node.Size, true
		}
		if node.HasGuild {
			def.Guild, def.HasGuild = node.Guild, true
		}
		price, rent := def.PriceAndRent(uint32(len(h.Tiles())), pricing)
		h.SetStatic(world.HouseStatic{
			Name: name, Entry: def.Entry, Rent: rent, Price: price, TownID: def.TownID,
			Size: def.Size, Guild: def.Guild, SyncFlags: def.SyncFlags,
		})
	}
	return true
}

func (s *Server) checkWorldType() error {
	s.out.printf(">> Checking world type... ")
	wt := s.Config.String(config.WorldType)
	switch tools.AsLowerCaseString(wt) {
	case "open", "2", "openpvp":
		s.Game.SetWorldType(world.WORLDTYPE_OPEN)
		s.out.line("Open PvP")
	case "optional", "1", "optionalpvp":
		s.Game.SetWorldType(world.WORLDTYPE_OPTIONAL)
		s.out.line("Optional PvP")
	case "hardcore", "3", "hardcorepvp":
		s.Game.SetWorldType(world.WORLDTYPE_HARDCORE)
		s.out.line("Hardcore PvP")
	default:
		s.out.line("")
		return s.startupError("Unknown world type: " + wt)
	}
	return nil
}

func (s *Server) initState() {
	data := s.Config.String(config.DataDirectory)
	if s.modRaids != nil {
		s.Game.SetRaids(s.modRaids)
	}
	s.Game.SetRaidsIndexLoaded(false)
	rs, warns, err := datapack.LoadRaidsWith(data+"raids/raids.xml", s.raidOptions(s.modRaids))
	s.printWarnings(warns)
	if err != nil {
		rs = s.modRaids
	}
	s.Raids = rs
	s.Game.SetRaids(rs)
	s.Game.SetRaidsIndexLoaded(err == nil)
}

func (s *Server) initQuests() {
	data := s.Config.String(config.DataDirectory)
	qs, warns, err := s.datapackXML().LoadQuestsWithMods(data+"XML/quests.xml", s.Quests)
	s.printWarnings(warns)
	if err == nil {
		s.Quests = qs
		s.Game.Quests = qs
	}
}
