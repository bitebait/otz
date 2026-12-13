// SPDX-License-Identifier: GPL-3.0-or-later

package config

import (
	"slices"
	"strings"
)

// KeyDiagnostic identifies a configuration key with a validation issue and any suggested correction.
type KeyDiagnostic struct {
	Key, Kind, Suggestion string
}

// Validate reports unrecognized configuration globals without mutating the snapshot.
func Validate(cfg *Config) []KeyDiagnostic {
	if cfg == nil {
		return nil
	}
	known := map[string]bool{
		"autoLootEnabled":         true,
		"autoLootMoneyIds":        true,
		"autoLootMaxItems":        true,
		"autoLootMaxItemsPremium": true,
		"autoLootStorageKey":      true,

		"accountManagerMaxAccountsPerIP": true,
		"accountManagerWindowSeconds":    true,
		"antiAdvertising":                true,
		"antiAdvertisingList":            true,
		"antiAdvertisingNormalize":       true,
		"antiAdvertisingShadowMute":      true,
		"antiPushDelay":                  true,
		"castChatIntervalMs":             true,
		"castExpBonusPercent":            true,
		"castMaxViewers":                 true,
		"castStableModeration":           true,
		"deletePlayersWithMonsterName":   true,
		"enforceOutfitColorMax":          true,
		"firstPacketTimeoutMs":           true,
		"forbiddenNames":                 true,
		"inviteExhaustMs":                true,
		"loginBlockSameProtocol":         true,
		"maxAbsorbPercent":               true,
		"maxConnections":                 true,
		"maxConnectionsPerIP":            true,
		"maxPacketsPerSecond":            true,
		"modifyDamageInK":                true,
		"monsterWalkFields":              true,
		"monstersCanWalkInFields":        true,
		"proxyProtocol":                  true,
		"proxyTrustedCIDRs":              true,
		"readTimeoutMs":                  true,
		"reservedNamePatterns":           true,
		"useMaxAbsorbAll":                true,
		"writeTimeoutMs":                 true,

		"houseDataStorage":     true,
		slowScriptThresholdKey: true,
		slowTickThresholdKey:   true,
		metricsListenKey:       true,
		enablePprofKey:         true,
		clientEncodingKey:      true,
		// The r3777 datapack reads these globals through getConfigValue.
		"advancedFragList":                    true,
		"deathLostPercent":                    true,
		"displayGamemastersWithOnlineCommand": true,
		"idleKickTime":                        true,
		"idleWarningTime":                     true,
		"loginMessage":                        true,
		"maxDeathRecords":                     true,
		"reportsExpirationAfterReads":         true,
	}
	for _, list := range [][]spec{specs, multiRevSpecs} {
		for _, entry := range list {
			known[entry.name] = true
		}
	}
	legacy := make(map[string]string)
	for canonical, aliases := range configAliases {
		for _, alias := range aliases {
			legacy[alias] = canonical
		}
	}

	var findings []KeyDiagnostic
	for key := range cfg.globals {
		if known[key] || key == "_VERSION" || key == "_GOPHER_LUA_VERSION" {
			continue
		}
		if canonical, ok := legacy[key]; ok {
			findings = append(findings, KeyDiagnostic{key, "legacy", canonical})
		} else {
			findings = append(findings, KeyDiagnostic{key, "unknown", closestConfigKey(key, known)})
		}
	}
	slices.SortFunc(findings, func(a, b KeyDiagnostic) int {
		return strings.Compare(a.Key, b.Key)
	})
	return findings
}

func closestConfigKey(key string, known map[string]bool) string {
	input := []rune(strings.ToLower(key))
	limit := 2
	if len(input) <= 4 {
		limit = 1
	}
	bestDistance := limit + 1
	best := ""
	for name := range known {
		if len(input) > len(name)+limit || len(name) > len(input)+limit {
			continue
		}
		distance := configKeyDistance(input, []rune(strings.ToLower(name)))
		switch {
		case distance < bestDistance:
			best, bestDistance = name, distance
		case distance == bestDistance:
			best = ""
		}
	}
	return best
}

func configKeyDistance(a, b []rune) int {
	row := make([]int, len(b)+1)
	for j := range row {
		row[j] = j
	}
	for i, x := range a {
		prev := row[0]
		row[0] = i + 1
		for j, y := range b {
			change := 0
			if x != y {
				change = 1
			}
			next := min(row[j]+1, row[j+1]+1, prev+change)
			prev, row[j+1] = row[j+1], next
		}
	}
	return row[len(b)]
}
