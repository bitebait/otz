// SPDX-License-Identifier: GPL-3.0-or-later

package script

import (
	"testing"

	"github.com/bitebait/otz/internal/enums"
	"github.com/bitebait/otz/internal/position"
	"github.com/bitebait/otz/internal/world"
)

func TestMovementBindings(t *testing.T) {
	w := newTestWorld(t)
	queryC, queryItem, moves := 0, 0, 0
	w.host.tileQueryAdd = func(pos position.Position, it *world.Item, c Creature, flags uint32) enums.ReturnValue {
		if pos != testPos {
			t.Errorf("query position = %v", pos)
		}
		if it != nil && it.ID == 2677 && c == nil && flags == 0 {
			queryItem++
			return enums.RET_NOTENOUGHROOM
		}
		if it == nil && c == w.p && flags == 0x80000001 {
			queryC++
			return enums.RET_NOERROR
		}
		t.Errorf("query: item %v, creature %v, flags %x", it, c, flags)
		return enums.RET_NOTPOSSIBLE
	}
	w.host.moveCreature = func(c Creature, dir position.Direction, flags uint32) enums.ReturnValue {
		moves++
		if c != w.p || dir != position.NORTHEAST || flags != world.FLAG_NOLIMIT {
			t.Errorf("movement: creature %v, direction %v, flags %x", c, dir, flags)
		}
		return enums.RET_NOTENOUGHROOM
	}
	w.mustCast(t, `
		local here = {x=100, y=100, z=7}
		assert(doTileQueryAdd(cid, here, 0x80000001) == RETURNVALUE_NOERROR)
		assert(doTileQueryAdd(doCreateItemEx(2677), here) == RETURNVALUE_NOTENOUGHROOM)
		assert(doTileQueryAdd(0, here, 0, false) == RETURNVALUE_NOTPOSSIBLE)
		assert(doTileQueryAdd(cid, {x=1,y=1,z=7}, 0, false) == RETURNVALUE_NOTPOSSIBLE)
		assert(doMoveCreature(cid, 7) == RETURNVALUE_NOTENOUGHROOM)
		assert(doMoveCreature(cid, 8) == false and doMoveCreature(cid, -1) == false)
		assert(doCreatureSetNoMove(cid, true) and getCreatureNoMove(cid))
		assert(doCreatureSetNoMove(cid, 0) and not getCreatureNoMove(cid))
		assert(doCreatureSetLookDirection(cid, 3) and getCreatureLookDirection(cid) == 3)
		assert(doCreatureSetLookDirection(cid, 4) == false and getCreatureLookDirection(cid) == 3)
	`)
	if queryC != 1 || queryItem != 1 || moves != 1 {
		t.Fatalf("query and movement calls = %d, %d, %d", queryC, queryItem, moves)
	}
}
