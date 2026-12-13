// SPDX-License-Identifier: GPL-3.0-or-later

package boot

import (
	"github.com/bitebait/otz/internal/config"
	"github.com/bitebait/otz/internal/datapack"
	"github.com/bitebait/otz/internal/script"
	"github.com/bitebait/otz/internal/tools"
	"github.com/bitebait/otz/internal/world"
)

// Mod hooks and reload handlers for items, monsters, spawns, and raids.

func (s *Server) raidOptions(prior *datapack.Raids) datapack.RaidOptions {
	opt := datapack.RaidOptions{Items: s.Items, Prior: prior, ReadXML: s.datapackXML()}
	if s.Scripts != nil {
		opt.ConfigureScript = s.Scripts.ConfigureRaidScript
	}
	return opt
}

func (s *Server) installModHandlers() {
	h := &s.Scripts.Handlers
	h.Monster = s.modMonster
	h.Raid = s.modRaid
	h.Spawn = s.modSpawn
	h.Item = s.modItem
	h.Quest = func(p *tools.XMLNode, loaded bool) {
		quests, warnings := s.Quests.WithModQuest(p, loaded)
		s.Quests, s.Game.Quests = quests, quests
		s.printWarnings(warnings)
	}
	h.Outfit = func(p *tools.XMLNode) {
		outfits, warnings := s.Outfits.WithModOutfit(p)
		s.Outfits, s.Game.Outfits = outfits, outfits
		s.printWarnings(warnings)
	}
	h.Vocation = func(p *tools.XMLNode) {
		vocations, warnings := s.Vocations.WithModVocation(p)
		s.Vocations, s.Game.Vocations = vocations, vocations
		s.printWarnings(warnings)
	}
	h.Group = func(p *tools.XMLNode) {
		groups, warnings := s.Groups.WithModGroup(p)
		s.Groups, s.Game.Groups = groups, groups
		s.groupFlags.g.Store(groups)
		s.printWarnings(warnings)
	}
	h.Channel = func(p *tools.XMLNode) {
		channels, update, warnings := s.Channels.WithModChannel(p, s.Vocations)
		s.Channels = channels
		if update != nil {
			s.Game.InitChat(update)
		}
		s.printWarnings(warnings)
	}
}

func (s *Server) modItem(p *tools.XMLNode, id int32) {
	for _, w := range s.Items.ParseModItem(p, uint32(id)) {
		s.out.line(w.Msg)
	}
}

func (s *Server) modMonster(file, name string) {
	if s.monstersLoaded {
		m, warns, _ := s.Monsters.LoadMonster(file, name, s.Items, s.monsterOptions())
		s.printWarnings(warns)
		s.publishMonsterCatalog(m)
		return
	}
	m, warns, _ := s.modMonsters.LoadMonster(file, name, s.Items, s.monsterOptions())
	s.printWarnings(warns)
	s.modMonsters = m
}

type scriptHooks struct {
	*script.Hooks
	server *Server
}

// ReloadSystem reloads the script or data subsystem selected by kind.
func (h *scriptHooks) ReloadSystem(kind world.ReloadKind) bool {
	loaded := h.Hooks.ReloadSystem(kind)
	if kind == world.RELOAD_SPELLS && !loaded {
		h.server.syncMonsterSpellScripts()
	}
	return loaded
}

func (s *Server) publishMonsterCatalog(catalog *datapack.Monsters) {
	s.Game.SetMonsterCatalog(catalog)
	s.Monsters = catalog
	s.syncMonsterSpellScripts()
}

func (s *Server) syncMonsterSpellScripts() {
	if s.Scripts == nil || s.Scripts.Spells == nil {
		return
	}
	spells := s.Scripts.Spells
	s.printWarnings(spells.SyncMonsterSpellScripts(s.Game.Monsters))
	s.monsterSpellGeneration = spells.Interface().StateGeneration()
}

func (s *Server) modRaid(p *tools.XMLNode, modsLoaded bool) {
	data := s.ConfigHolder.Load().String(config.DataDirectory)
	raid, warns := datapack.ParseRaidNode(p, s.scriptDeps.ModsDir, data, s.raidOptions(nil))
	s.printWarnings(warns)
	if raid == nil {
		return
	}
	if modsLoaded {
		s.Raids, _ = s.Raids.WithRaid(raid, true)
		s.Game.SetRaids(s.Raids)
		return
	}
	s.modRaids, _ = s.modRaids.WithRaid(raid, false)
}

func (s *Server) modSpawn(p *tools.XMLNode, modsLoaded bool) {
	sp, warns := datapack.ParseSpawnNode(p, "")
	s.printWarnings(warns)
	if sp == nil {
		return
	}
	if modsLoaded {
		next, _ := s.Game.Spawns.WithSpawn(sp, true)
		s.Game.SetSpawns(next)
		return
	}
	s.modSpawns, _ = s.modSpawns.WithSpawn(sp, false)
}

// Monsters reloads the monster catalog and reports whether it can replace the live catalog.
func (r reloader) Monsters() (*datapack.Monsters, bool) {
	s := r.s
	data := s.ConfigHolder.Load().String(config.DataDirectory)
	m, warns, err := s.Game.Monsters.Reload(data+"monster/monsters.xml", s.Items, s.monsterOptions())
	s.printWarnings(warns)
	if err != nil {
		if s.Scripts != nil && s.Scripts.Spells != nil &&
			s.Scripts.Spells.Interface().StateGeneration() != s.monsterSpellGeneration {
			s.syncMonsterSpellScripts()
		}
		return nil, false
	}
	s.publishMonsterCatalog(m)
	return m, true
}

// Raids reloads the raid catalog and reports whether it can replace the live catalog.
func (r reloader) Raids() (*datapack.Raids, bool) {
	s := r.s
	s.Raids = nil
	data := s.ConfigHolder.Load().String(config.DataDirectory)
	rs, warns, err := datapack.LoadRaidsWith(data+"raids/raids.xml", s.raidOptions(nil))
	s.printWarnings(warns)
	if err != nil {
		return nil, false
	}
	s.Raids = rs
	return rs, true
}

// MonsterReloadXML returns the data directory and the XML reader for one reload.
func (r reloader) MonsterReloadXML() (string, datapack.XMLLoader) {
	data := r.s.ConfigHolder.Load().String(config.DataDirectory)
	return data, r.s.datapackXML()
}

// MonsterXMLRoot returns the data directory and the prepared datapack that supplies its reader.
// A nil datapack means later reads come from disk.
func (r reloader) MonsterXMLRoot() (string, any) {
	data := r.s.ConfigHolder.Load().String(config.DataDirectory)
	return data, r.s.prepared
}

// MonstersWithXML reloads monsters through read and publishes a complete catalog.
// The live catalog is the previous generation. A failed index leaves that catalog in place.
func (r reloader) MonstersWithXML(read datapack.XMLLoader) (*datapack.Monsters, bool) {
	s := r.s
	data := s.ConfigHolder.Load().String(config.DataDirectory)
	opt := s.monsterOptions()
	opt.ReadXML = read
	m, warns, err := s.Game.Monsters.Reload(data+"monster/monsters.xml", s.Items, opt)
	s.printWarnings(warns)
	if err != nil {
		if s.Scripts != nil && s.Scripts.Spells != nil &&
			s.Scripts.Spells.Interface().StateGeneration() != s.monsterSpellGeneration {
			s.syncMonsterSpellScripts()
		}
		return nil, false
	}
	s.publishMonsterCatalog(m)
	return m, true
}
