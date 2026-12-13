// SPDX-License-Identifier: GPL-3.0-or-later

package world

import (
	"path/filepath"

	"github.com/bitebait/otz/internal/datapack"
)

// monsterXMLHold keeps the documents selected for one full reload.
// The spell pass applies those documents again and does not open them a second time.
type monsterXMLHold struct {
	prepared datapack.XMLLoader
	err      error
	path     string
	root     any
	pinned   bool
	read     datapack.XMLLoader
	ready    bool
}

func (g *Game) reloadEverything() bool {
	owned := g.monsterXML == nil
	if owned {
		g.monsterXML = &monsterXMLHold{}
	}
	defer func() {
		if owned {
			g.monsterXML = nil
		}
	}()
	return reloadAllParts(g.reloadPart)
}

func (g *Game) reloadSpells(reloadMonsters func() bool) bool {
	if !g.reloadResult("spells", g.reloadScripts(RELOAD_SPELLS)) {
		return false
	}
	if !reloadMonsters() {
		g.fail("[Error - Game::reloadInfo] Failed to reload monsters when reloading spells.")
		return false
	}
	return true
}

func (g *Game) reloadMonsterPass() bool {
	if g.monsterXML == nil {
		return g.reloadMonsterCatalog()
	}
	hold := g.monsterXML
	if !hold.ready {
		hold.ready = true
		hold.read = g.monsterReadForHold(hold)
	}
	if hold.read == nil {
		return g.reloadMonsterCatalog()
	}
	return g.applyMonsterXML(hold.read)
}

func (g *Game) monsterReadForHold(hold *monsterXMLHold) datapack.XMLLoader {
	xml, ok := g.Reloader.(MonsterXMLReloader)
	if !ok {
		return nil
	}
	if hold.pinned && hold.err == nil && hold.prepared != nil && g.monsterOriginMatches(hold) {
		return hold.prepared
	}
	_, read := xml.MonsterReloadXML()
	return datapack.CacheXMLLoader(read)
}

func (g *Game) monsterOriginMatches(hold *monsterXMLHold) bool {
	ident, ok := g.Reloader.(MonsterXMLIdentity)
	if !ok {
		return false
	}
	path, root := ident.MonsterXMLRoot()
	return filepath.Clean(path) == hold.path && root == hold.root
}

// dropMonsterPrep invalidates a monster XML read that has not been applied yet.
func (g *Game) dropMonsterPrep() {
	if g.saves.monsterPrepCancel != nil {
		g.saves.monsterPrepCancel()
		g.saves.monsterPrepCancel = nil
	}
	g.saves.monsterPrepGen++
}

func (g *Game) applyMonsterXML(read datapack.XMLLoader) bool {
	xml, ok := g.Reloader.(MonsterXMLReloader)
	if !ok {
		return g.reloadMonsterCatalog()
	}
	catalog, loaded := xml.MonstersWithXML(read)
	if catalog != nil {
		g.SetMonsterCatalog(catalog)
	}
	return loaded
}
