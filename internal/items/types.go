// SPDX-License-Identifier: GPL-3.0-or-later

package items

import (
	"math/bits"

	"github.com/bitebait/otz/internal/enums"
	"github.com/bitebait/otz/internal/position"
)

const (
	SlotpWhereever uint32 = 0xFFFFFFFF
	SlotpHead      uint16 = 1 << 0
	SlotpNecklace  uint16 = 1 << 1
	SlotpBackpack  uint16 = 1 << 2
	SlotpArmor     uint16 = 1 << 3
	SlotpRight     uint16 = 1 << 4
	SlotpLeft      uint16 = 1 << 5
	SlotpLegs      uint16 = 1 << 6
	SlotpFeet      uint16 = 1 << 7
	SlotpRing      uint16 = 1 << 8
	SlotpAmmo      uint16 = 1 << 9
	SlotpDepot     uint16 = 1 << 10
	SlotpTwoHand   uint16 = 1 << 11
	SlotpHand             = SlotpLeft | SlotpRight
)

// Type classifies an item by the behavior it has in the game.
type Type uint8

const (
	TypeNone Type = iota
	TypeDepot
	TypeMailbox
	TypeTrashHolder
	TypeContainer
	TypeDoor
	TypeMagicField
	TypeTeleport
	TypeBed
	TypeKey
	TypeRune
	TypeLast
)

// Group classifies an item by the category stored in its OTB node.
type Group uint8

const (
	GroupNone Group = iota
	GroupGround
	GroupContainer
	GroupWeapon
	GroupAmmunition
	GroupArmor
	GroupCharges
	GroupTeleport
	GroupMagicField
	GroupWriteable
	GroupKey
	GroupSplash
	GroupFluid
	GroupDoor
	GroupDeprecated
	GroupLast
)

const (
	ChangeDown    = 0
	ChangeNorth   = 1
	ChangeEast    = 2
	ChangeSouth   = 3
	ChangeWest    = 4
	ChangeNorthEx = 5
	ChangeEastEx  = 6
	ChangeSouthEx = 7
	ChangeWestEx  = 8
	ChangeNone    = 9
	ChangeLast    = ChangeNone
)

const (
	SexFemale = 0
	SexMale   = 1
)

// ClientVersion860 is the OTB minor version for the 8.60 client.
const ClientVersion860 uint32 = 20

const (
	flagBlockSolid      uint32 = 1 << 0
	flagBlockProjectile uint32 = 1 << 1
	flagBlockPathfind   uint32 = 1 << 2
	flagHasHeight       uint32 = 1 << 3
	flagUseable         uint32 = 1 << 4
	flagPickupable      uint32 = 1 << 5
	flagMoveable        uint32 = 1 << 6
	flagStackable       uint32 = 1 << 7
	flagAlwaysOnTop     uint32 = 1 << 13
	flagReadable        uint32 = 1 << 14
	flagRotable         uint32 = 1 << 15
	flagHangable        uint32 = 1 << 16
	flagVertical        uint32 = 1 << 17
	flagHorizontal      uint32 = 1 << 18
	flagAllowDistRead   uint32 = 1 << 20
	flagLookThrough     uint32 = 1 << 23
)

const (
	attrServerID  = 0x10
	attrClientID  = 0x11
	attrSpeed     = 0x14
	attrLight2    = 0x2A
	attrTopOrder  = 0x2B
	rootAttrVers  = 0x01
	versionInfoSz = 140 // 3 uint32 fields and a 128-byte version string.
)

const numCombat = 13

func combatIndex(c enums.CombatType) int {
	if c == 0 {
		return 0
	}
	if c < 0 || c&(c-1) != 0 || c > enums.COMBAT_LAST {
		return -1
	}
	return bits.TrailingZeros32(uint32(c)) + 1
}

// Abilities holds combat modifiers and other bonuses granted by equipping an item.
type Abilities struct {
	ManaShield, Invisible, Regeneration, PreventLoss, PreventDrop bool

	ElementType   enums.CombatType
	ElementDamage int16

	absorb      [numCombat]int16
	fieldAbsorb [numCombat]int16
	increment   [enums.INCREMENT_LAST + 1]int16
	reflect     [enums.REFLECT_LAST + 1][numCombat]int16

	Skills        [enums.SKILL_LAST + 1]int32
	SkillsPercent [enums.SKILL_LAST + 1]int32
	Stats         [enums.STAT_LAST + 1]int32
	StatsPercent  [enums.STAT_LAST + 1]int32

	Speed, HealthGain, HealthTicks, ManaGain, ManaTicks, ConditionSuppressions int32
}

// Absorb returns the damage absorption percentage for the given combat type.
func (a *Abilities) Absorb(c enums.CombatType) int16 {
	if i := combatIndex(c); i >= 0 {
		return a.absorb[i]
	}
	return 0
}

// FieldAbsorb returns the absorption percentage for damage from a field.
func (a *Abilities) FieldAbsorb(c enums.CombatType) int16 {
	if i := combatIndex(c); i >= 0 {
		return a.fieldAbsorb[i]
	}
	return 0
}

// Reflect looks up the requested reflection modifier for the combat type.
func (a *Abilities) Reflect(kind enums.Reflect, c enums.CombatType) int16 {
	if i := combatIndex(c); i >= 0 && kind >= 0 && kind <= enums.REFLECT_LAST {
		return a.reflect[kind][i]
	}
	return 0
}

// Increment looks up the configured equipment bonus.
func (a *Abilities) Increment(i enums.Increment) int16 {
	if i >= 0 && i <= enums.INCREMENT_LAST {
		return a.increment[i]
	}
	return 0
}

// Interval is measured in milliseconds.
type DamageInterval struct {
	Interval int32
	Value    int32
}

// FieldCondition stores ordered damage intervals for a magic field.
type FieldCondition struct {
	Type        int32
	Damages     []DamageInterval
	Ticks       int32
	ForceUpdate bool
}

// ItemType is immutable once published in a catalog snapshot.
type ItemType struct {
	StopTime, ShowCount, Stackable, ShowDuration, ShowCharges, ShowAttributes, DualWield,
	AllowDistRead, CanReadText, CanWriteText, ForceSerialize, IsVertical, IsHorizontal, IsHangable,
	Useable, Moveable, Pickupable, Rotable, Replaceable, LookThrough, WalkStack, HasHeight, BlockSolid,
	BlockPickupable, BlockProjectile, BlockPathFind, AllowPickupable, AlwaysOnTop bool
	FloorChange [ChangeLast]bool

	MagicEffect   enums.MagicEffect
	FluidSource   enums.FluidTypes
	WeaponType    enums.WeaponType
	BedPartnerDir position.Direction
	AmmoAction    enums.AmmoAction
	CombatType    enums.CombatType
	CorpseType    enums.RaceType
	ShootType     enums.ShootEffect
	AmmoType      enums.Ammo

	TransformUseTo                                                                          [2]uint16
	TransformToFree, TransformEquipTo, TransformDeEquipTo                                   uint16
	ID, ClientID, MaxItems, SlotPosition, WieldPosition, Speed, MaxTextLen, WriteOnceItemID uint16

	Attack, ExtraAttack, Defense, ExtraDefense, Armor, BreakChance, HitChance, MaxHitChance,
	RuneLevel, RuneMagLevel, LightLevel, LightColor, DecayTo, RotateTo, AlwaysOnTopOrder int32
	ShootRange, Charges, DecayTime, AttackSpeed, WieldInfo, MinReqLevel, MinReqMagicLevel,
	Worth, LevelDoor, Date uint32

	Name, PluralName, Article, Description, RuneSpellName, VocationString, Text, Writer string

	Condition *FieldCondition
	Abilities Abilities
	Group     Group
	Type      Type
	Weight    float32
}

func newItemType() *ItemType {
	return &ItemType{
		Group:         GroupNone,
		Type:          TypeNone,
		Moveable:      true,
		WalkStack:     true,
		ClientID:      100,
		MaxItems:      8,
		ShowCount:     true,
		SlotPosition:  SlotpHand | SlotpAmmo,
		WieldPosition: uint16(enums.SLOT_HAND),
		WeaponType:    enums.WEAPON_NONE,
		AmmoType:      enums.AMMO_NONE,
		AmmoAction:    enums.AMMOACTION_NONE,
		MagicEffect:   enums.MAGIC_EFFECT_NONE,
		DecayTo:       -1,
		CorpseType:    enums.RACE_NONE,
		FluidSource:   enums.FLUID_NONE,
		HitChance:     -1,
		MaxHitChance:  -1,
		BreakChance:   -1,
		ShootRange:    1,
		CombatType:    enums.COMBAT_NONE,
		Replaceable:   true,
		BedPartnerDir: position.NORTH,
		Abilities:     Abilities{ElementType: enums.COMBAT_NONE},
	}
}

// IsGroundTile reports whether the item provides the ground layer of a map tile.
func (t *ItemType) IsGroundTile() bool { return t.Group == GroupGround }

// IsContainer reports whether the item belongs to the OTB container group.
func (t *ItemType) IsContainer() bool { return t.Group == GroupContainer }

// IsSplash reports whether the item represents a fluid spill.
func (t *ItemType) IsSplash() bool { return t.Group == GroupSplash }

// IsFluidContainer reports whether the item belongs to the group that holds fluids.
func (t *ItemType) IsFluidContainer() bool { return t.Group == GroupFluid }

// IsDoor reports whether the item uses door behavior.
func (t *ItemType) IsDoor() bool { return t.Type == TypeDoor }

// IsMagicField reports whether the item acts as a damaging or persistent field.
func (t *ItemType) IsMagicField() bool { return t.Type == TypeMagicField }

// IsTeleport reports whether the item can act as a teleporter.
func (t *ItemType) IsTeleport() bool { return t.Type == TypeTeleport }

// IsKey reports whether the item uses key behavior.
func (t *ItemType) IsKey() bool { return t.Type == TypeKey }

// IsDepot reports whether the item provides access to depot storage.
func (t *ItemType) IsDepot() bool { return t.Type == TypeDepot }

// IsMailbox reports whether the item accepts outgoing mail.
func (t *ItemType) IsMailbox() bool { return t.Type == TypeMailbox }

// IsTrashHolder reports whether the item destroys objects placed into it.
func (t *ItemType) IsTrashHolder() bool { return t.Type == TypeTrashHolder }

// IsRune reports whether the item is classified as a spell rune.
func (t *ItemType) IsRune() bool { return t.Type == TypeRune }

// IsBed reports whether a player can use the item as a bed.
func (t *ItemType) IsBed() bool { return t.Type == TypeBed }

// HasSubType reports whether the item stores a stack count, fluid type, or charge count.
func (t *ItemType) HasSubType() bool {
	return t.IsFluidContainer() || t.IsSplash() || t.Stackable || t.Charges != 0
}
