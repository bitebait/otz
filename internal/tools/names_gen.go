// SPDX-License-Identifier: GPL-3.0-or-later

// Code generated from the TFS 0.4 name tables. Do not edit by hand.

package tools

import "github.com/bitebait/otz/internal/enums"

var magicEffectNames = []struct {
	name string
	v    enums.MagicEffect
}{
	{"redspark", enums.MAGIC_EFFECT_DRAW_BLOOD},
	{"bluebubble", enums.MAGIC_EFFECT_LOSE_ENERGY},
	{"poff", enums.MAGIC_EFFECT_POFF},
	{"yellowspark", enums.MAGIC_EFFECT_BLOCKHIT},
	{"explosionarea", enums.MAGIC_EFFECT_EXPLOSION_AREA},
	{"explosion", enums.MAGIC_EFFECT_EXPLOSION_DAMAGE},
	{"firearea", enums.MAGIC_EFFECT_FIRE_AREA},
	{"yellowbubble", enums.MAGIC_EFFECT_YELLOW_RINGS},
	{"greenbubble", enums.MAGIC_EFFECT_POISON_RINGS},
	{"blackspark", enums.MAGIC_EFFECT_HIT_AREA},
	{"teleport", enums.MAGIC_EFFECT_TELEPORT},
	{"energy", enums.MAGIC_EFFECT_ENERGY_DAMAGE},
	{"blueshimmer", enums.MAGIC_EFFECT_WRAPS_BLUE},
	{"redshimmer", enums.MAGIC_EFFECT_WRAPS_RED},
	{"greenshimmer", enums.MAGIC_EFFECT_WRAPS_GREEN},
	{"fire", enums.MAGIC_EFFECT_HITBY_FIRE},
	{"greenspark", enums.MAGIC_EFFECT_POISON},
	{"mortarea", enums.MAGIC_EFFECT_MORT_AREA},
	{"greennote", enums.MAGIC_EFFECT_SOUND_GREEN},
	{"rednote", enums.MAGIC_EFFECT_SOUND_RED},
	{"poison", enums.MAGIC_EFFECT_POISON_AREA},
	{"yellownote", enums.MAGIC_EFFECT_SOUND_YELLOW},
	{"purplenote", enums.MAGIC_EFFECT_SOUND_PURPLE},
	{"bluenote", enums.MAGIC_EFFECT_SOUND_BLUE},
	{"whitenote", enums.MAGIC_EFFECT_SOUND_WHITE},
	{"bubbles", enums.MAGIC_EFFECT_BUBBLES},
	{"dice", enums.MAGIC_EFFECT_CRAPS},
	{"giftwraps", enums.MAGIC_EFFECT_GIFT_WRAPS},
	{"yellowfirework", enums.MAGIC_EFFECT_FIREWORK_YELLOW},
	{"redfirework", enums.MAGIC_EFFECT_FIREWORK_RED},
	{"bluefirework", enums.MAGIC_EFFECT_FIREWORK_BLUE},
	{"stun", enums.MAGIC_EFFECT_STUN},
	{"sleep", enums.MAGIC_EFFECT_SLEEP},
	{"watercreature", enums.MAGIC_EFFECT_WATERCREATURE},
	{"groundshaker", enums.MAGIC_EFFECT_GROUNDSHAKER},
	{"hearts", enums.MAGIC_EFFECT_HEARTS},
	{"fireattack", enums.MAGIC_EFFECT_FIREATTACK},
	{"energyarea", enums.MAGIC_EFFECT_ENERGY_AREA},
	{"smallclouds", enums.MAGIC_EFFECT_SMALLCLOUDS},
	{"holydamage", enums.MAGIC_EFFECT_HOLYDAMAGE},
	{"bigclouds", enums.MAGIC_EFFECT_BIGCLOUDS},
	{"icearea", enums.MAGIC_EFFECT_ICEAREA},
	{"icetornado", enums.MAGIC_EFFECT_ICETORNADO},
	{"iceattack", enums.MAGIC_EFFECT_ICEATTACK},
	{"stones", enums.MAGIC_EFFECT_STONES},
	{"smallplants", enums.MAGIC_EFFECT_SMALLPLANTS},
	{"carniphila", enums.MAGIC_EFFECT_CARNIPHILA},
	{"purpleenergy", enums.MAGIC_EFFECT_PURPLEENERGY},
	{"yellowenergy", enums.MAGIC_EFFECT_YELLOWENERGY},
	{"holyarea", enums.MAGIC_EFFECT_HOLYAREA},
	{"bigplants", enums.MAGIC_EFFECT_BIGPLANTS},
	{"cake", enums.MAGIC_EFFECT_CAKE},
	{"giantice", enums.MAGIC_EFFECT_GIANTICE},
	{"watersplash", enums.MAGIC_EFFECT_WATERSPLASH},
	{"plantattack", enums.MAGIC_EFFECT_PLANTATTACK},
	{"tutorialarrow", enums.MAGIC_EFFECT_TUTORIALARROW},
	{"tutorialsquare", enums.MAGIC_EFFECT_TUTORIALSQUARE},
	{"mirrorhorizontal", enums.MAGIC_EFFECT_MIRRORHORIZONTAL},
	{"mirrorvertical", enums.MAGIC_EFFECT_MIRRORVERTICAL},
	{"skullhorizontal", enums.MAGIC_EFFECT_SKULLHORIZONTAL},
	{"skullvertical", enums.MAGIC_EFFECT_SKULLVERTICAL},
	{"assassin", enums.MAGIC_EFFECT_ASSASSIN},
	{"stepshorizontal", enums.MAGIC_EFFECT_STEPSHORIZONTAL},
	{"bloodysteps", enums.MAGIC_EFFECT_BLOODYSTEPS},
	{"stepsvertical", enums.MAGIC_EFFECT_STEPSVERTICAL},
	{"yalaharighost", enums.MAGIC_EFFECT_YALAHARIGHOST},
	{"bats", enums.MAGIC_EFFECT_BATS},
	{"smoke", enums.MAGIC_EFFECT_SMOKE},
	{"insects", enums.MAGIC_EFFECT_INSECTS},
	{"dragonhead", enums.MAGIC_EFFECT_DRAGONHEAD},
}

var shootTypeNames = []struct {
	name string
	v    enums.ShootEffect
}{
	{"spear", enums.SHOOT_EFFECT_SPEAR},
	{"bolt", enums.SHOOT_EFFECT_BOLT},
	{"arrow", enums.SHOOT_EFFECT_ARROW},
	{"fire", enums.SHOOT_EFFECT_FIRE},
	{"energy", enums.SHOOT_EFFECT_ENERGY},
	{"poisonarrow", enums.SHOOT_EFFECT_POISONARROW},
	{"burstarrow", enums.SHOOT_EFFECT_BURSTARROW},
	{"throwingstar", enums.SHOOT_EFFECT_THROWINGSTAR},
	{"throwingknife", enums.SHOOT_EFFECT_THROWINGKNIFE},
	{"smallstone", enums.SHOOT_EFFECT_SMALLSTONE},
	{"death", enums.SHOOT_EFFECT_DEATH},
	{"largerock", enums.SHOOT_EFFECT_LARGEROCK},
	{"snowball", enums.SHOOT_EFFECT_SNOWBALL},
	{"powerbolt", enums.SHOOT_EFFECT_POWERBOLT},
	{"poison", enums.SHOOT_EFFECT_POISONFIELD},
	{"infernalbolt", enums.SHOOT_EFFECT_INFERNALBOLT},
	{"huntingspear", enums.SHOOT_EFFECT_HUNTINGSPEAR},
	{"enchantedspear", enums.SHOOT_EFFECT_ENCHANTEDSPEAR},
	{"redstar", enums.SHOOT_EFFECT_REDSTAR},
	{"greenstar", enums.SHOOT_EFFECT_GREENSTAR},
	{"royalspear", enums.SHOOT_EFFECT_ROYALSPEAR},
	{"sniperarrow", enums.SHOOT_EFFECT_SNIPERARROW},
	{"onyxarrow", enums.SHOOT_EFFECT_ONYXARROW},
	{"piercingbolt", enums.SHOOT_EFFECT_PIERCINGBOLT},
	{"whirlwindsword", enums.SHOOT_EFFECT_WHIRLWINDSWORD},
	{"whirlwindaxe", enums.SHOOT_EFFECT_WHIRLWINDAXE},
	{"whirlwindclub", enums.SHOOT_EFFECT_WHIRLWINDCLUB},
	{"etherealspear", enums.SHOOT_EFFECT_ETHEREALSPEAR},
	{"ice", enums.SHOOT_EFFECT_ICE},
	{"earth", enums.SHOOT_EFFECT_EARTH},
	{"holy", enums.SHOOT_EFFECT_HOLY},
	{"suddendeath", enums.SHOOT_EFFECT_SUDDENDEATH},
	{"flasharrow", enums.SHOOT_EFFECT_FLASHARROW},
	{"flammingarrow", enums.SHOOT_EFFECT_FLAMMINGARROW},
	{"flamingarrow", enums.SHOOT_EFFECT_FLAMMINGARROW},
	{"shiverarrow", enums.SHOOT_EFFECT_SHIVERARROW},
	{"energyball", enums.SHOOT_EFFECT_ENERGYBALL},
	{"smallice", enums.SHOOT_EFFECT_SMALLICE},
	{"smallholy", enums.SHOOT_EFFECT_SMALLHOLY},
	{"smallearth", enums.SHOOT_EFFECT_SMALLEARTH},
	{"eartharrow", enums.SHOOT_EFFECT_EARTHARROW},
	{"explosion", enums.SHOOT_EFFECT_EXPLOSION},
	{"cake", enums.SHOOT_EFFECT_CAKE},
}

var combatTypeNames = []struct {
	name string
	v    enums.CombatType
}{
	{"physical", enums.COMBAT_PHYSICALDAMAGE},
	{"energy", enums.COMBAT_ENERGYDAMAGE},
	{"earth", enums.COMBAT_EARTHDAMAGE},
	{"fire", enums.COMBAT_FIREDAMAGE},
	{"undefined", enums.COMBAT_UNDEFINEDDAMAGE},
	{"lifedrain", enums.COMBAT_LIFEDRAIN},
	{"life drain", enums.COMBAT_LIFEDRAIN},
	{"manadrain", enums.COMBAT_MANADRAIN},
	{"mana drain", enums.COMBAT_MANADRAIN},
	{"healing", enums.COMBAT_HEALING},
	{"drown", enums.COMBAT_DROWNDAMAGE},
	{"ice", enums.COMBAT_ICEDAMAGE},
	{"holy", enums.COMBAT_HOLYDAMAGE},
	{"death", enums.COMBAT_DEATHDAMAGE},
}

var ammoTypeNames = []struct {
	name string
	v    enums.Ammo
}{
	{"spear", enums.AMMO_SPEAR},
	{"arrow", enums.AMMO_ARROW},
	{"poisonarrow", enums.AMMO_ARROW},
	{"burstarrow", enums.AMMO_ARROW},
	{"bolt", enums.AMMO_BOLT},
	{"powerbolt", enums.AMMO_BOLT},
	{"smallstone", enums.AMMO_STONE},
	{"largerock", enums.AMMO_STONE},
	{"throwingstar", enums.AMMO_THROWINGSTAR},
	{"throwingknife", enums.AMMO_THROWINGKNIFE},
	{"snowball", enums.AMMO_SNOWBALL},
	{"huntingspear", enums.AMMO_SPEAR},
	{"royalspear", enums.AMMO_SPEAR},
	{"enchantedspear", enums.AMMO_SPEAR},
	{"sniperarrow", enums.AMMO_ARROW},
	{"onyxarrow", enums.AMMO_ARROW},
	{"piercingbolt", enums.AMMO_BOLT},
	{"infernalbolt", enums.AMMO_BOLT},
	{"flasharrow", enums.AMMO_ARROW},
	{"flammingarrow", enums.AMMO_ARROW},
	{"flamingarrow", enums.AMMO_ARROW},
	{"shiverarrow", enums.AMMO_ARROW},
	{"eartharrow", enums.AMMO_ARROW},
	{"etherealspear", enums.AMMO_SPEAR},
}

var ammoActionNames = []struct {
	name string
	v    enums.AmmoAction
}{
	{"move", enums.AMMOACTION_MOVE},
	{"moveback", enums.AMMOACTION_MOVEBACK},
	{"move back", enums.AMMOACTION_MOVEBACK},
	{"removecharge", enums.AMMOACTION_REMOVECHARGE},
	{"remove charge", enums.AMMOACTION_REMOVECHARGE},
	{"removecount", enums.AMMOACTION_REMOVECOUNT},
	{"remove count", enums.AMMOACTION_REMOVECOUNT},
}

var fluidTypeNames = []struct {
	name string
	v    enums.FluidTypes
}{
	{"none", enums.FLUID_NONE},
	{"water", enums.FLUID_WATER},
	{"blood", enums.FLUID_BLOOD},
	{"beer", enums.FLUID_BEER},
	{"slime", enums.FLUID_SLIME},
	{"lemonade", enums.FLUID_LEMONADE},
	{"milk", enums.FLUID_MILK},
	{"mana", enums.FLUID_MANA},
	{"life", enums.FLUID_LIFE},
	{"oil", enums.FLUID_OIL},
	{"urine", enums.FLUID_URINE},
	{"coconutmilk", enums.FLUID_COCONUTMILK},
	{"coconut milk", enums.FLUID_COCONUTMILK},
	{"wine", enums.FLUID_WINE},
	{"mud", enums.FLUID_MUD},
	{"fruitjuice", enums.FLUID_FRUITJUICE},
	{"fruit juice", enums.FLUID_FRUITJUICE},
	{"lava", enums.FLUID_LAVA},
	{"rum", enums.FLUID_RUM},
	{"swamp", enums.FLUID_SWAMP},
	{"tea", enums.FLUID_TEA},
	{"mead", enums.FLUID_MEAD},
}

var skillIdNames = []struct {
	name string
	v    enums.Skills
}{
	{"fist", enums.SKILL_FIST},
	{"club", enums.SKILL_CLUB},
	{"sword", enums.SKILL_SWORD},
	{"axe", enums.SKILL_AXE},
	{"distance", enums.SKILL_DIST},
	{"dist", enums.SKILL_DIST},
	{"shielding", enums.SKILL_SHIELD},
	{"shield", enums.SKILL_SHIELD},
	{"fishing", enums.SKILL_FISH},
	{"fish", enums.SKILL_FISH},
	{"level", enums.SKILL__LEVEL},
	{"magiclevel", enums.SKILL__MAGLEVEL},
	{"magic level", enums.SKILL__MAGLEVEL},
}
