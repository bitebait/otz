// SPDX-License-Identifier: GPL-3.0-or-later

package world

import (
	"testing"

	"github.com/bitebait/otz/internal/enums"
)

func TestConditionSlotMatchesOnlyThatSlot(t *testing.T) {
	c := &Creature{conditions: []*activeCondition{{
		ConditionSpec: ConditionSpec{Type: 8, ID: enums.CONDITIONID_DEFAULT, SubID: 3, Ticks: -1},
	}}}
	if !c.HasConditionSlot(8, 3, int32(enums.CONDITIONID_DEFAULT)) || c.HasConditionSlot(8, 3, int32(enums.CONDITIONID_COMBAT)) {
		t.Fatal("slot query did not follow the stored slot")
	}
	c.conditionSuppressions = 8
	if c.HasConditionSlot(8, 3, int32(enums.CONDITIONID_DEFAULT)) {
		t.Fatal("suppressed condition was reported")
	}
	// A finite condition is visible only until its deadline, same comparison as the slot-agnostic query.
	c.conditionSuppressions = 0
	c.g = &Game{Now: func() int64 { return 5000 }}
	c.conditions[0].Ticks = 1000
	c.conditions[0].end = 4999
	if c.HasConditionSlot(8, 3, int32(enums.CONDITIONID_DEFAULT)) {
		t.Fatal("expired condition was reported")
	}
	c.conditions[0].end = 5000
	if !c.HasConditionSlot(8, 3, int32(enums.CONDITIONID_DEFAULT)) {
		t.Fatal("condition at the deadline was dropped")
	}
}
