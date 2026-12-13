// SPDX-License-Identifier: GPL-3.0-or-later

package world

import (
	"context"
	"errors"
	"path/filepath"

	"github.com/bitebait/otz/internal/datapack"
)

var errMonsterXMLUnavailable = errors.New("monster XML source is not available")

// beginPreparedMonsterReload reads monster XML off the game queue.
// The queue keeps the current catalog until deliverPreparedMonsterReload applies one full reload.
func (g *Game) beginPreparedMonsterReload() {
	g.dropMonsterPrep()
	gen := g.saves.monsterPrepGen
	ctx, cancel := context.WithCancel(context.Background())
	g.saves.monsterPrepCancel = cancel

	var dataDir string
	var read datapack.XMLLoader
	var path string
	var root any
	pinned := false
	captured := false
	if xml, ok := g.Reloader.(MonsterXMLReloader); ok {
		captured = true
		dataDir, read = xml.MonsterReloadXML()
		if ident, ok := g.Reloader.(MonsterXMLIdentity); ok {
			raw, identRoot := ident.MonsterXMLRoot()
			path, root = filepath.Clean(raw), identRoot
			pinned = filepath.Clean(dataDir) == path
		}
	}
	queue := g.queue
	go func() {
		var prepared datapack.XMLLoader
		err := errMonsterXMLUnavailable
		if captured {
			prepared, err = datapack.PrepareMonsterReloadXML(ctx, dataDir+"monster/monsters.xml", read)
		}
		if queue == nil || !queue.PostCompletion(func() {
			g.deliverPreparedMonsterReload(gen, prepared, err, path, root, pinned)
		}) {
			cancel()
		}
	}()
}

func (g *Game) deliverPreparedMonsterReload(gen uint64, prepared datapack.XMLLoader, prepErr error, path string, root any, pinned bool) {
	if g.saves.monsterPrepGen != gen || g.curState() == GAMESTATE_SHUTDOWN {
		return
	}
	g.dropMonsterPrep()
	g.monsterXML = &monsterXMLHold{
		prepared: prepared,
		err:      prepErr,
		path:     path,
		root:     root,
		pinned:   pinned,
	}
	// A panicked reload must not keep the hold. The next reload would replay those documents.
	defer func() { g.monsterXML = nil }()
	g.reloadInfo(RELOAD_ALL, 0)
	g.monsterXML = nil
	if g.curState() == GAMESTATE_SHUTDOWN {
		return
	}
	g.saves.globalRent = false
	g.saves.globalRentFailed = false
	g.finishGlobalSaveAfterReload()
}
