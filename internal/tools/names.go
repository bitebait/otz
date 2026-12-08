// SPDX-License-Identifier: GPL-3.0-or-later

package tools

import (
	"github.com/bitebait/otz/internal/enums"
	"github.com/bitebait/otz/internal/position"
)

func equalFold(a, b string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := 0; i < len(a); i++ {
		x, y := a[i], b[i]
		if x >= 'A' && x <= 'Z' {
			x += 'a' - 'A'
		}
		if y >= 'A' && y <= 'Z' {
			y += 'a' - 'A'
		}
		if x != y {
			return false
		}
	}
	return true
}

// GetMagicEffect resolves a configured visual effect name to its protocol value.
func GetMagicEffect(s string) enums.MagicEffect {
	for _, e := range magicEffectNames {
		if equalFold(s, e.name) {
			return e.v
		}
	}
	return enums.MAGIC_EFFECT_UNKNOWN
}

// GetShootType resolves a configured projectile effect name to its protocol value.
func GetShootType(s string) enums.ShootEffect {
	for _, e := range shootTypeNames {
		if equalFold(s, e.name) {
			return e.v
		}
	}
	return enums.SHOOT_EFFECT_UNKNOWN
}

// GetCombatType resolves a combat damage name to its numeric flag.
func GetCombatType(s string) enums.CombatType {
	for _, e := range combatTypeNames {
		if equalFold(s, e.name) {
			return e.v
		}
	}
	return enums.COMBAT_NONE
}

// GetAmmoType resolves the configured ammunition category of an item or weapon.
func GetAmmoType(s string) enums.Ammo {
	for _, e := range ammoTypeNames {
		if equalFold(s, e.name) {
			return e.v
		}
	}
	return enums.AMMO_NONE
}

// GetAmmoAction resolves the behavior to apply after ammunition is used.
func GetAmmoAction(s string) enums.AmmoAction {
	for _, e := range ammoActionNames {
		if equalFold(s, e.name) {
			return e.v
		}
	}
	return enums.AMMOACTION_NONE
}

// GetFluidType resolves a liquid name to its item subtype.
func GetFluidType(s string) enums.FluidTypes {
	for _, e := range fluidTypeNames {
		if equalFold(s, e.name) {
			return e.v
		}
	}
	return enums.FLUID_NONE
}

// GetSkillID resolves a configured skill name or abbreviation.
func GetSkillID(s string) enums.Skills {
	for _, e := range skillIdNames {
		if equalFold(s, e.name) {
			return e.v
		}
	}
	return enums.SKILL_FIST
}

// GetCombatName returns the display name for a combat damage flag.
func GetCombatName(c enums.CombatType) string {
	switch c {
	case enums.COMBAT_PHYSICALDAMAGE:
		return "physical"
	case enums.COMBAT_ENERGYDAMAGE:
		return "energy"
	case enums.COMBAT_EARTHDAMAGE:
		return "earth"
	case enums.COMBAT_FIREDAMAGE:
		return "fire"
	case enums.COMBAT_UNDEFINEDDAMAGE:
		return "undefined"
	case enums.COMBAT_LIFEDRAIN:
		return "life drain"
	case enums.COMBAT_MANADRAIN:
		return "mana drain"
	case enums.COMBAT_HEALING:
		return "healing"
	case enums.COMBAT_DROWNDAMAGE:
		return "drown"
	case enums.COMBAT_ICEDAMAGE:
		return "ice"
	case enums.COMBAT_HOLYDAMAGE:
		return "holy"
	case enums.COMBAT_DEATHDAMAGE:
		return "death"
	}
	return "unknown"
}

// GetSkulls resolves the configured player skull marker.
func GetSkulls(s string) enums.Skulls {
	switch ToLower(s) {
	case "black", "5":
		return enums.SKULL_BLACK
	case "red", "4":
		return enums.SKULL_RED
	case "white", "3":
		return enums.SKULL_WHITE
	case "green", "2":
		return enums.SKULL_GREEN
	case "yellow", "1":
		return enums.SKULL_YELLOW
	}
	return enums.SKULL_NONE
}

// GetShields resolves the configured party shield marker.
func GetShields(s string) enums.PartyShields {
	switch ToLower(s) {
	case "whitenoshareoff", "10":
		return enums.SHIELD_YELLOW_NOSHAREDEXP
	case "blueshareoff", "9":
		return enums.SHIELD_BLUE_NOSHAREDEXP
	case "yellowshareblink", "8":
		return enums.SHIELD_YELLOW_NOSHAREDEXP_BLINK
	case "blueshareblink", "7":
		return enums.SHIELD_BLUE_NOSHAREDEXP_BLINK
	case "yellowshareon", "6":
		return enums.SHIELD_YELLOW_SHAREDEXP
	case "blueshareon", "5":
		return enums.SHIELD_BLUE_SHAREDEXP
	case "yellow", "4":
		return enums.SHIELD_YELLOW
	case "blue", "3":
		return enums.SHIELD_BLUE
	case "whiteyellow", "2":
		return enums.SHIELD_WHITEYELLOW
	case "whiteblue", "1":
		return enums.SHIELD_WHITEBLUE
	}
	return enums.SHIELD_NONE
}

// GetEmblems resolves the configured guild emblem marker.
func GetEmblems(s string) enums.GuildEmblems {
	switch ToLower(s) {
	case "blue", "3":
		return enums.EMBLEM_BLUE
	case "red", "2":
		return enums.EMBLEM_RED
	case "green", "1":
		return enums.EMBLEM_GREEN
	}
	return enums.EMBLEM_NONE
}

// GetDirection accepts compass names, abbreviations, and numeric direction aliases.
func GetDirection(s string) position.Direction {
	switch s {
	case "north", "n", "0":
		return position.NORTH
	case "east", "e", "1":
		return position.EAST
	case "south", "s", "2":
		return position.SOUTH
	case "west", "w", "3":
		return position.WEST
	case "southwest", "south west", "south-west", "sw", "4":
		return position.SOUTHWEST
	case "southeast", "south east", "south-east", "se", "5":
		return position.SOUTHEAST
	case "northwest", "north west", "north-west", "nw", "6":
		return position.NORTHWEST
	case "northeast", "north east", "north-east", "ne", "7":
		return position.NORTHEAST
	}
	return position.SOUTH
}
