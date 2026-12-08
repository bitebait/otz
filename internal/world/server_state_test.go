// SPDX-License-Identifier: GPL-3.0-or-later

package world

import (
	"slices"
	"testing"
	"time"

	"github.com/bitebait/otz/internal/enums"
	"github.com/bitebait/otz/internal/items"
)

func TestMapRefreshPreservesItemsMovedByCallbacks(t *testing.T) {
	s := newScenario(t, "")
	s.must(func() {
		g := s.g
		topID := find(t, g, "item no topo do tile", func(it *items.ItemType) bool {
			return it.AlwaysOnTop && !it.IsGroundTile() && it.Group == items.GroupNone && it.Type == items.TypeNone
		})
		tile := g.Map.TileAt(pos(110, 105, 7))
		destination := g.Map.TileAt(pos(111, 105, 7))
		top := mustItem(t, g, topID, 1)
		tile.InternalAddItem(top)
		for range 3 {
			tile.InternalAddItem(mustItem(t, g, s.ids.plain, 1))
		}
		down := slices.Clone(tile.DownItems())
		if len(down) != 3 || !slices.Contains(tile.TopItems(), top) {
			t.Error("fixture must have three bottom items and one separate at the top")
			return
		}
		original := mustItem(t, g, s.ids.stack, 27)
		g.addRefreshTile(tile, &RefreshBlock{List: []*Item{original}})
		for i := range 250 {
			next := g.Map.TileAt(pos(90+uint16(i/20), 95+uint16(i%20), 7))
			g.addRefreshTile(next, &RefreshBlock{List: []*Item{original}})
		}
		s.scripts.onItemMove = func(_ *Creature, it *Item, at *Tile, added bool) uint32 {
			if !added && it == down[2] && at == tile {
				if rv, _ := g.internalMoveItem(nil, cyl{t: tile}, cyl{t: destination}, down[1], indexWhereever, 1, 0); rv != enums.RET_NOERROR {
					t.Errorf("callback failed to move the other instance: %v", rv)
				}
			}
			return 1
		}
		g.RefreshMap()
		if !down[0].IsRemoved() || !down[2].IsRemoved() || down[1].tile != destination || top.tile != tile {
			t.Error("refresh lost the top item, removed the moved item in callback or retained trash")
		}
		for _, refreshed := range g.refreshOrder {
			got := refreshed.DownItems()
			if len(got) != 1 || got[0] == original || got[0].ID != original.ID || got[0].ItemCount() != 27 {
				t.Errorf("Tile %v without restored copy", refreshed.pos)
				break
			}
		}
	})
}

func TestWaitingListPriorityExpiryAndRetry(t *testing.T) {
	s := newScenario(t, "maxPlayers = 1\nfreePremium = false\npremiumPlayerSkipWaitList = false\n")
	s.store.add("Alice", s.record(10, pos(105, 105, 7)))
	s.login("Alice", 100)
	s.must(func() {
		g := s.g
		now := clockAt(g, 0)
		regular := g.newPlayer("Bob", nil)
		premium := g.newPlayer("Cid", nil)
		premium.premiumDays = 5
		if slot, retry := g.waitForLogin(regular, 2); slot != 1 || retry != 5 {
			t.Fatalf("comum: slot=%d retry=%d", slot, retry)
		}
		*now = 1
		if slot, _ := g.waitForLogin(premium, 3); slot != 1 || g.waitingList[1].name != "bob" {
			t.Fatalf("Premium: queue=%v", g.waitingList)
		}
		*now = 19_999
		if g.waitingList[1].deadline != 20_000 {
			t.Fatalf("Common deadline: %v", g.waitingList)
		}
		*now = 20_000
		g.removeCreature(&s.pl("Alice").Creature, false)
		if slot, _ := g.waitForLogin(premium, 3); slot != 0 || len(g.waitingList) != 0 {
			t.Fatalf("Admission and expiration: slot=%d queue=%v", slot, g.waitingList)
		}
		for slot, want := range map[uint32]uint8{4: 5, 5: 10, 9: 10, 10: 20, 19: 20, 20: 60, 49: 60, 50: 120} {
			if got := waitRetry(slot); got != want {
				t.Errorf("slot=%d retry=%d, expected=%d", slot, got, want)
			}
		}
	})
}

func TestHighscoresLoadAndFormat(t *testing.T) {
	s := newScenario(t, "")
	s.must(func() {
		g := s.g
		store := &highscoreStore{fakeStore: s.store}
		g.SetPersistence(store)
		clockAt(g, 0)
		g.reloadHighscores()
		if len(store.calls) != 9 || store.calls[0] != 0 || store.calls[8] != 8 {
			t.Errorf("skills consultadas: %v", store.calls)
		}
		line, ok := g.HighscoreString(7)
		date := time.Unix(0, 0).Local().Format(time.ANSIC)
		if !ok || line != "Highscore for magic level\n\nRank Level - Player Name\n1.  73  -  Bia\n\nLast updated on:\n"+date+"\n" {
			t.Errorf("ranking: %q", line)
		}
		if _, ok := g.HighscoreString(9); ok {
			t.Error("skill 9 was accepted")
		}
	})
}
