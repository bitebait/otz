// SPDX-License-Identifier: GPL-3.0-or-later

package config

import (
	"github.com/yuin/gopher-lua"

	"github.com/bitebait/otz/internal/tools"
)

// Append extension keys so the r3777 indexes stay stable.
const (
	RSAModulus = lastStringConfig + iota
	RSAPrime1
	RSAPrime2
	RSAPrivate
	RSAPublic
	HouseDataStorage
	BcryptLegacyType
	stringConfigCount
)

const (
	TradeLimit = lastNumberConfig + iota
	NewPlayerSpawnPosX
	NewPlayerSpawnPosY
	NewPlayerSpawnPosZ
	PlayerQueryDeepness
	RateSpawnMin
	RateSpawnMax
	FragsFirstLimit
	FragsSecondLimit
	FragsThirdLimit
	DefaultDepotSize
	DefaultDepotSizePremium
	TimeBetweenCustomActions
	RookLevelToGetRooked
	RookLevelToLeaveRook
	RookTownId
	numberConfigCount
)

const (
	GenerateAccountSalt = lastBoolConfig + iota
	UnifiedSpells
	SavePlayerData
	ShowManaChange
	ShowManaChangeForMonsters
	UseCapacity
	DisableLuaErrors
	AllowBlockSpawn
	HouseProtection
	HouseSkipInitialRent
	MonsterSpawnWalkback
	UseRookSystem
	BcryptUpgradeOnLogin
	boolConfigCount
)

var multiRevSpecs = []spec{
	{kind: kString, key: int(BcryptLegacyType), name: "bcryptLegacyType", once: true},
	{kind: kBool, key: int(BcryptUpgradeOnLogin), name: "bcryptUpgradeOnLogin"},
	{kind: kString, key: int(RSAModulus), name: "rsaModulus", once: true},
	{kind: kString, key: int(RSAPrime1), name: "rsaPrime1", once: true},
	{kind: kString, key: int(RSAPrime2), name: "rsaPrime2", once: true},
	{kind: kString, key: int(RSAPrivate), name: "rsaPrivate", once: true},
	{kind: kString, key: int(RSAPublic), name: "rsaPublic", once: true},
	{kind: kNumber, key: int(TradeLimit), name: "tradeLimit", defNum: 100},
	{kind: kNumber, key: int(NewPlayerSpawnPosX), name: "newPlayerSpawnPosX"},
	{kind: kNumber, key: int(NewPlayerSpawnPosY), name: "newPlayerSpawnPosY"},
	{kind: kNumber, key: int(NewPlayerSpawnPosZ), name: "newPlayerSpawnPosZ"},
	{kind: kNumber, key: int(PlayerQueryDeepness), name: "playerQueryDeepness"},
	{kind: kBool, key: int(GenerateAccountSalt), name: "generateAccountSalt"},
	{kind: kBool, key: int(UnifiedSpells), name: "unifiedSpells"},
	{kind: kBool, key: int(SavePlayerData), name: "savePlayerData", defBool: true},
	{kind: kBool, key: int(ShowManaChange), name: "showManaChange"},
	{kind: kBool, key: int(ShowManaChangeForMonsters), name: "showManaChangeForMonsters"},
	{kind: kBool, key: int(UseCapacity), name: "useCapacity", defBool: true},
	{kind: kBool, key: int(DisableLuaErrors), name: "disableLuaErrors"},
	{kind: kBool, key: int(AllowBlockSpawn), name: "allowBlockSpawn"},
	{kind: kBool, key: int(HouseProtection), name: "houseProtection"},
	{kind: kBool, key: int(HouseSkipInitialRent), name: "houseSkipInitialRent"},
	{kind: kBool, key: int(MonsterSpawnWalkback), name: "monsterSpawnWalkback"},
	{kind: kBool, key: int(UseRookSystem), name: "useRookSystem"},
	{kind: kNumber, key: int(RateSpawnMin), name: "rateSpawnMin", refNumber: RateSpawn, hasRef: true},
	{kind: kNumber, key: int(RateSpawnMax), name: "rateSpawnMax", refNumber: RateSpawn, hasRef: true},
	// Death windows use seconds and 24-hour days.
	{kind: kNumber, key: int(FragsFirstLimit), name: "fragsFirstLimit", defNum: 86400},
	{kind: kNumber, key: int(FragsSecondLimit), name: "fragsSecondLimit", defNum: 7 * 86400},
	{kind: kNumber, key: int(FragsThirdLimit), name: "fragsThirdLimit", defNum: 30 * 86400},
	{kind: kNumber, key: int(DefaultDepotSize), name: "defaultDepotSize", defNum: 500},
	{kind: kNumber, key: int(DefaultDepotSizePremium), name: "defaultDepotSizePremium", defNum: 1000},
	{kind: kNumber, key: int(TimeBetweenCustomActions), name: "timeBetweenCustomActions"}, // ms
	{kind: kNumber, key: int(RookLevelToGetRooked), name: "rookLevelToGetRooked"},
	{kind: kNumber, key: int(RookLevelToLeaveRook), name: "rookLevelToLeaveRook"},
	{kind: kNumber, key: int(RookTownId), name: "rookTownId"},
}

var configAliases = map[string][]string{
	"newPlayerDefaultTownId":       {"newPlayerTownId"},
	"showHealingDamage":            {"showHealthChange", "showHealthChangeForPlayers"},
	"showHealingDamageForMonsters": {"showHealthChangeForMonsters"},
	"healthHealingColor":           {"healthChangeColor"},
	"manaHealingColor":             {"manaChangeColor"},
	"showManaChange":               {"showManaChangeForPlayers"},
	"ipBanishmentLength":           {"ipBanLength"}, // seconds
	"rateSpawn":                    {"rateSpawnMin", "rateSpawnMax"},
	"dailyFragsToRedSkull":         {"fragsToRedSkull"},
	"weeklyFragsToRedSkull":        {"fragsSecondToRedSkull"},
	"monthlyFragsToRedSkull":       {"fragsThirdToRedSkull"},
	"dailyFragsToBlackSkull":       {"fragsToBlackSkull"},
	"weeklyFragsToBlackSkull":      {"fragsSecondToBlackSkull"},
	"monthlyFragsToBlackSkull":     {"fragsThirdToBlackSkull"},
	"dailyFragsToBanishment":       {"fragsToBanishment"},
	"weeklyFragsToBanishment":      {"fragsSecondToBanishment"},
	"monthlyFragsToBanishment":     {"fragsThirdToBanishment"},
	"fragsFirstLimit":              {"fragsLimit"},
}

func (g *globalReader) configName(name string) string {
	aliases := configAliases[name]
	if len(aliases) == 0 || g.get(name) != lua.LNil {
		return name
	}
	for _, alias := range aliases {
		if g.get(alias) != lua.LNil {
			return alias
		}
	}
	return name
}

func (c *Config) resolveHouseStorage(g *globalReader) {
	if g.get("useHouseDataStorage") == lua.LNil {
		mode := tools.AsLowerCaseString(g.str("houseDataStorage", ""))
		switch mode {
		case "binary", "binary-tilebased", "relational":
			c.boo[HouseStorage] = mode != "relational"
			c.str[HouseDataStorage] = mode
			return
		}
	}
	if c.boo[HouseStorage] {
		c.str[HouseDataStorage] = "binary"
	} else {
		c.str[HouseDataStorage] = "relational"
	}
}
