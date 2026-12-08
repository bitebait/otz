// SPDX-License-Identifier: GPL-3.0-or-later

package config

import "testing"

func TestMultiRevConfig(t *testing.T) {
	path := writeCfgDisk(t, `
		generateAccountSalt = "yes"
		tradeLimit = "125.5"
		unifiedSpells = true
		savePlayerData = false
		newPlayerSpawnPosX, newPlayerSpawnPosY, newPlayerSpawnPosZ = 160, 54, 7
		newPlayerTownId = 8
		playerQueryDeepness = 4
		rsaModulus, rsaPrime1, rsaPrime2, rsaPrivate, rsaPublic = "12345678901234567890", "17", "19", "5", "65537"
		showHealthChange, showHealthChangeForMonsters = true, true
		healthChangeColor, manaChangeColor = 11, 12
		showManaChange, showManaChangeForMonsters = true, true
		ipBanLength = 2 * 24 * 60 * 60
		rateSpawnMin, rateSpawnMax = 3, 7
		houseDataStorage = "binary-tilebased"
		fragsToRedSkull, fragsSecondToRedSkull, fragsThirdToRedSkull = 2, 4, 8
		fragsToBlackSkull, fragsSecondToBlackSkull, fragsThirdToBlackSkull = 3, 5, 9
		fragsToBanishment, fragsSecondToBanishment, fragsThirdToBanishment = 4, 6, 10
		fragsFirstLimit, fragsSecondLimit, fragsThirdLimit = 100, 700, 3000
		defaultDepotSize, defaultDepotSizePremium = 600, 1200
		useCapacity, disableLuaErrors, allowBlockSpawn = false, true, true
		houseProtection, houseSkipInitialRent = true, true
		timeBetweenCustomActions, monsterSpawnWalkback = 450, true
		useRookSystem, rookLevelToGetRooked, rookLevelToLeaveRook, rookTownId = true, 5, 9, 2
	`)
	c, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	for key, want := range map[StringKey]string{
		RSAModulus: "12345678901234567890", RSAPrime1: "17", RSAPrime2: "19",
		RSAPrivate: "5", RSAPublic: "65537", HouseDataStorage: "binary-tilebased",
	} {
		if got := c.String(key); got != want {
			t.Errorf("String(%d) = %q, want %q", key, got, want)
		}
	}
	for key, want := range map[NumberKey]int32{
		TradeLimit: 125, NewPlayerSpawnPosX: 160, NewPlayerSpawnPosY: 54, NewPlayerSpawnPosZ: 7,
		DefaultTownId: 8, PlayerQueryDeepness: 4, IpbanishmentLength: 2 * 24 * 60 * 60,
		RateSpawn: 3, RateSpawnMin: 3, RateSpawnMax: 7, HealthHealingColor: 11, ManaHealingColor: 12,
		RedDailyLimit: 2, RedWeeklyLimit: 4, RedMonthlyLimit: 8,
		BlackDailyLimit: 3, BlackWeeklyLimit: 5, BlackMonthlyLimit: 9,
		BanDailyLimit: 4, BanWeeklyLimit: 6, BanMonthlyLimit: 10,
		FragsFirstLimit: 100, FragsSecondLimit: 700, FragsThirdLimit: 3000,
		DefaultDepotSize: 600, DefaultDepotSizePremium: 1200, TimeBetweenCustomActions: 450,
		RookLevelToGetRooked: 5, RookLevelToLeaveRook: 9, RookTownId: 2,
	} {
		if got := c.Number(key); got != want {
			t.Errorf("Number(%d) = %d, want %d", key, got, want)
		}
	}
	for key, want := range map[BoolKey]bool{
		GenerateAccountSalt: true, UnifiedSpells: true, SavePlayerData: false, HouseStorage: true,
		ShowHealingDamage: true, ShowHealingDamageMonster: true, ShowManaChange: true, ShowManaChangeForMonsters: true,
		UseCapacity: false, DisableLuaErrors: true, AllowBlockSpawn: true, HouseProtection: true,
		HouseSkipInitialRent: true, MonsterSpawnWalkback: true, UseRookSystem: true,
	} {
		if got := c.Bool(key); got != want {
			t.Errorf("Bool(%d) = %t, want %t", key, got, want)
		}
	}
	if c.Raw("rateSpawn") != nil || c.Raw("rateSpawnMin") != float64(3) {
		t.Error("Aliases should preserve the original Lua globals")
	}

	writeFile(t, path, `
		showHealingDamage, showHealthChange = false, true
		ipBanishmentLength, ipBanLength = 0, 100
		rateSpawn, rateSpawnMin, rateSpawnMax = 4, 8, 10
		useHouseDataStorage, houseDataStorage = false, "binary-tilebased"
		newPlayerDefaultTownId, newPlayerTownId = 0, 4
		rsaModulus = "9876543210"
	`)
	fresh, err := c.Reload()
	if err != nil {
		t.Fatal(err)
	}
	if fresh.Bool(ShowHealingDamage) || fresh.Number(IpbanishmentLength) != 0 || fresh.Number(DefaultTownId) != 0 ||
		fresh.Number(RateSpawn) != 4 || fresh.Bool(HouseStorage) || fresh.String(HouseDataStorage) != "relational" {
		t.Error("r3777 keys should take precedence even for false and zero")
	}
	if fresh.String(RSAModulus) != c.String(RSAModulus) || fresh.Bool(GenerateAccountSalt) || !fresh.Bool(SavePlayerData) ||
		!fresh.Bool(UseCapacity) || fresh.Number(TradeLimit) != 100 || fresh.Number(BlackDailyLimit) != 3 {
		t.Error("Reload should preserve RSA and restore defaults for removed reloadable keys")
	}
}

func TestMultiRevConfigLegacyDefaults(t *testing.T) {
	c, err := Load(writeCfgDisk(t, `rateSpawn = 4`))
	if err != nil {
		t.Fatal(err)
	}
	if c.Number(RateSpawn) != 4 || c.Number(RateSpawnMin) != 4 || c.Number(RateSpawnMax) != 4 ||
		c.Bool(ShowHealingDamage) || c.Bool(ShowManaChange) || c.Number(IpbanishmentLength) != 86400 ||
		!c.Bool(HouseStorage) || c.String(HouseDataStorage) != "binary" ||
		c.Number(DefaultDepotSize) != 500 || c.Number(DefaultDepotSizePremium) != 1000 {
		t.Error("r3777 defaults changed")
	}
	first := c.Number(FragsFirstLimit)
	second := c.Number(FragsSecondLimit)
	third := c.Number(FragsThirdLimit)
	if first != 86400 || second != 7*86400 || third != 30*86400 {
		t.Errorf("default frag windows in seconds = %d/%d/%d, want %d/%d/%d",
			first, second, third, 86400, 7*86400, 30*86400)
	}

	c, err = Load(writeCfgDisk(t, `rateSpawnMax = 9; houseDataStorage = "RELATIONAL"; fragsLimit = 300`))
	if err != nil {
		t.Fatal(err)
	}
	if c.Number(RateSpawn) != 9 || c.Number(RateSpawnMin) != 9 || c.Number(RateSpawnMax) != 9 ||
		c.Bool(HouseStorage) || c.String(HouseDataStorage) != "relational" || c.Number(FragsFirstLimit) != 300 {
		t.Error("Fell back to a single spawn limit, frag window, or relational storage")
	}
}
