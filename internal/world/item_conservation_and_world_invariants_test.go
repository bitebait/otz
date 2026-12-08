// SPDX-License-Identifier: GPL-3.0-or-later

package world

import (
	"testing"

	"github.com/bitebait/otz/internal/enums"
	"github.com/bitebait/otz/internal/items"
	"github.com/bitebait/otz/internal/persist"
	"github.com/bitebait/otz/internal/position"
)

func TestAutoWalkGamemasterTeleportsThroughMovableBlocker(t *testing.T) {
	s, _ := combatScenario(t, "", cfx{"Alice", pos(110, 105, 7), 4})
	s.must(func() {
		g, p := s.g, s.pl("Alice")
		dst := pos(113, 105, 7)
		id := find(t, g, "movable solid item", func(it *items.ItemType) bool {
			return it.BlockSolid && it.Moveable && !it.IsGroundTile() && !it.IsMagicField()
		})
		placeItem(t, g, dst, id)
		tile := g.Map.TileAt(dst)
		if tile.queryAddCreature(&p.Creature, 0) != enums.RET_NOTPOSSIBLE ||
			tile.queryAddCreature(&p.Creature, FLAG_IGNOREBLOCKITEM) != enums.RET_NOERROR {
			t.Fatal("fixture must require bypassing a movable blocker")
		}
		p.addCondition(ConditionSpec{Type: conditionGamemaster, ID: enums.CONDITIONID_DEFAULT, Ticks: -1, SubID: gamemasterTeleport})
		g.PlayerAutoWalk(p.id, []position.Direction{position.EAST, position.EAST, position.EAST})
		if p.Position() != dst || p.direction != position.EAST || len(p.walkDirs) != 0 {
			t.Fatalf("autowalk ended at %v facing %v with %d queued steps; want %v facing east with no steps", p.Position(), p.direction, len(p.walkDirs), dst)
		}
	})
}

func (f *fakeStore) SavePlayers(first, second *persist.PlayerRecord) bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	if !first.Saving || !second.Saving || first.GUID == second.GUID {
		return false
	}
	if f.failSaves > 0 {
		f.failSaves--
		return false
	}
	f.saves += 2
	f.players[first.GUID], f.players[second.GUID] = *first, *second
	return true
}
