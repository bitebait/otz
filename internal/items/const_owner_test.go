// SPDX-License-Identifier: GPL-3.0-or-later

package items

import (
	"testing"

	"github.com/bitebait/otz/internal/enums"
	"github.com/bitebait/otz/internal/position"
)

func TestItemType_DefaultSlotAndDirection(t *testing.T) {

	if enums.ConditionNone != 0 {
		t.Fatalf("CONDITION_NONE = %d, want 0", enums.ConditionNone)
	}

	slots := [...]enums.Slot{
		enums.SLOT_WHEREEVER, enums.SLOT_HEAD, enums.SLOT_NECKLACE, enums.SLOT_BACKPACK,
		enums.SLOT_ARMOR, enums.SLOT_RIGHT, enums.SLOT_LEFT, enums.SLOT_LEGS, enums.SLOT_FEET,
		enums.SLOT_RING, enums.SLOT_AMMO, enums.SLOT_DEPOT, enums.SLOT_HAND,
	}
	for index, got := range slots {
		if got != enums.Slot(index) {
			t.Errorf("slots_t at index %d: %d", index, got)
		}
	}
	if enums.SLOT_FIRST != enums.SLOT_HEAD || enums.SLOT_LAST != enums.SLOT_DEPOT ||
		enums.SLOT_TWO_HAND != enums.SLOT_HAND {
		t.Fatal("slots_t aliases differ from creature.h")
	}

	directions := [...]position.Direction{
		position.NORTH, position.EAST, position.SOUTH, position.WEST,
		position.SOUTHWEST, position.SOUTHEAST, position.NORTHWEST, position.NORTHEAST,
	}
	for index, got := range directions {
		if got != position.Direction(index) {
			t.Errorf("Direction at index %d: %d", index, got)
		}
	}

	item := newItemType()
	if item.WieldPosition != uint16(enums.SLOT_HAND) || item.BedPartnerDir != position.NORTH {
		t.Fatalf("ItemType defaults: slot %d, direction %d", item.WieldPosition, item.BedPartnerDir)
	}
}
