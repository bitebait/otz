// SPDX-License-Identifier: GPL-3.0-or-later

package enums

// Condition identifiers and the bits that suppress them.
const (
	ConditionNone         int32 = 0
	ConditionPoison       int32 = 1 << 0
	ConditionFire         int32 = 1 << 1
	ConditionEnergy       int32 = 1 << 2
	ConditionPhysical     int32 = 1 << 3
	ConditionHaste        int32 = 1 << 4
	ConditionParalyze     int32 = 1 << 5
	ConditionOutfit       int32 = 1 << 6
	ConditionInvisible    int32 = 1 << 7
	ConditionLight        int32 = 1 << 8
	ConditionManaShield   int32 = 1 << 9
	ConditionInFight      int32 = 1 << 10
	ConditionDrunk        int32 = 1 << 11
	ConditionExhaust      int32 = 1 << 12
	ConditionRegeneration int32 = 1 << 13
	ConditionSoul         int32 = 1 << 14
	ConditionDrown        int32 = 1 << 15
	ConditionMuted        int32 = 1 << 16
	ConditionAttributes   int32 = 1 << 17
	ConditionFreezing     int32 = 1 << 18
	ConditionDazzled      int32 = 1 << 19
	ConditionCursed       int32 = 1 << 20
	ConditionPacified     int32 = 1 << 21
	ConditionGamemaster   int32 = 1 << 22
	ConditionHunting      int32 = 1 << 23
)

// Equipment and container slot identifiers.
type Slot int32

const (
	SLOT_WHEREEVER Slot = 0
	SLOT_FIRST     Slot = 1
	SLOT_HEAD      Slot = SLOT_FIRST
	SLOT_NECKLACE  Slot = 2
	SLOT_BACKPACK  Slot = 3
	SLOT_ARMOR     Slot = 4
	SLOT_RIGHT     Slot = 5
	SLOT_LEFT      Slot = 6
	SLOT_LEGS      Slot = 7
	SLOT_FEET      Slot = 8
	SLOT_RING      Slot = 9
	SLOT_AMMO      Slot = 10
	SLOT_DEPOT     Slot = 11
	SLOT_LAST      Slot = SLOT_DEPOT
	SLOT_HAND      Slot = 12
	SLOT_TWO_HAND  Slot = SLOT_HAND
)
