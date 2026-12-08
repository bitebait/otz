// SPDX-License-Identifier: GPL-3.0-or-later

//go:build tfsassert

package world

import (
	"strings"
	"testing"

	"github.com/bitebait/otz/internal/dispatch"
	"github.com/bitebait/otz/internal/otbm"
)

func TestAssertOnQueuePanicsOutsideQueue(t *testing.T) {
	g, _ := newTestGame(t)
	id := pick(t, g)
	// Single-threaded loading can run before a queue is attached.
	if err := g.LoadTile(pos(1, 1, 7), 0, 0, []otbm.ItemData{{ID: id.ground}}); err != nil {
		t.Fatal(err)
	}
	g.Attach(dispatch.New(dispatch.Options{})) // Leave the queue unstarted.
	defer func() {
		r := recover()
		s, _ := r.(string)
		if !strings.Contains(s, "called outside the game queue") {
			t.Errorf("recover = %v", r)
		}
	}()
	g.LoadTile(pos(2, 1, 7), 0, 0, nil)
	t.Error("should panic outside the queue")
}

// Game methods exposed to scripts require the game queue.
func TestAssertOnQueueScriptMethods(t *testing.T) {
	calls := map[string]func(g *Game, it *Item){
		"StartDecay":    func(g *Game, it *Item) { g.StartDecay(it) },
		"TransformItem": func(g *Game, it *Item) { g.TransformItem(it, it.ID, -1) },
		"RemoveItem":    func(g *Game, it *Item) { g.RemoveItem(it, -1) },
		"DoDecayItem":   func(g *Game, it *Item) { g.DoDecayItem(it) },
	}
	for name, call := range calls {
		g, _ := newTestGame(t)
		id := pick(t, g)
		it := mustItem(t, g, id.plain, 0)
		g.Attach(dispatch.New(dispatch.Options{}))
		func() {
			defer func() {
				s, _ := recover().(string)
				if !strings.Contains(s, "called outside the game queue") {
					t.Errorf("%s: no panic outside the queue", name)
				}
			}()
			call(g, it)
		}()
	}
}

func TestAssertOnQueueMapLoad(t *testing.T) {
	g, _ := newTestGame(t)
	g.Attach(dispatch.New(dispatch.Options{}))
	defer func() {
		s, _ := recover().(string)
		if !strings.Contains(s, "LoadMapOTBM called outside the game queue") {
			t.Errorf("no panic indicating a load outside the queue: %q", s)
		}
	}()
	_, _ = g.LoadMapOTBM("unused.otbm")
}
