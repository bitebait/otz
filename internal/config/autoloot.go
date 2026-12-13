// SPDX-License-Identifier: GPL-3.0-or-later

package config

import (
	"fmt"
	"math"
	"slices"
	"strconv"
	"strings"

	"github.com/bitebait/otz/internal/enums"
	"github.com/yuin/gopher-lua"
)

// AutoLootOptions holds loot collection rules, including account limits, currency IDs, and excluded items.
type AutoLootOptions struct {
	Enabled                 bool
	MoneyIDs                []uint16
	MaxItems                int
	MaxItemsPremium         int
	StorageKey              uint32
	UseMaxAbsorbAll         bool
	MaxAbsorbPercent        int32
	MonsterWalkFields       bool
	MonstersCanWalkInFields bool
	ForbiddenNames          []string
	RejectMonsterNames      bool
	ModifyDamageInK         bool
}

// AutoLoot returns loot settings with independent copies of the currency and exclusion lists.
func (c *Config) AutoLoot() AutoLootOptions {
	if c == nil {
		return AutoLootOptions{}
	}
	s := c.autoLoot
	s.MoneyIDs = slices.Clone(s.MoneyIDs)
	s.ForbiddenNames = slices.Clone(s.ForbiddenNames)
	return s
}

// AbsorbLimit returns the configured damage absorption cap and whether it applies.
func (c *Config) AbsorbLimit() (int32, bool) {
	if c == nil {
		return 0, false
	}
	return c.autoLoot.MaxAbsorbPercent, c.autoLoot.UseMaxAbsorbAll
}

// MonstersWalkFields reports whether monsters may cross damaging fields.
func (c *Config) MonstersWalkFields() bool { return c != nil && c.autoLoot.MonsterWalkFields }

// MonstersCanWalkInFields reports the field-walk key. Absent means false, which keeps the default field refusal.
func (c *Config) MonstersCanWalkInFields() bool {
	return c != nil && c.autoLoot.MonstersCanWalkInFields
}

// DamageInK reports whether damage text uses abbreviated thousands.
func (c *Config) DamageInK() bool { return c != nil && c.autoLoot.ModifyDamageInK }

// AutoLootEnabled reports whether automatic loot collection is active.
func (c *Config) AutoLootEnabled() bool { return c != nil && c.autoLoot.Enabled }

func readAutoLoot(g *globalReader) (AutoLootOptions, error) {
	s := AutoLootOptions{MaxItems: 10, MaxItemsPremium: 20, StorageKey: 9000000, MaxAbsorbPercent: 100}
	for _, option := range []struct {
		name string
		dest *bool
	}{
		{"autoLootEnabled", &s.Enabled},
		{"useMaxAbsorbAll", &s.UseMaxAbsorbAll},
		{"monsterWalkFields", &s.MonsterWalkFields},
		{"monstersCanWalkInFields", &s.MonstersCanWalkInFields},
		{"deletePlayersWithMonsterName", &s.RejectMonsterNames},
		{"modifyDamageInK", &s.ModifyDamageInK},
	} {
		if value := g.get(option.name); value != lua.LNil {
			v, ok := value.(lua.LBool)
			if !ok {
				return s, fmt.Errorf("%s: expected a Lua boolean", option.name)
			}
			*option.dest = bool(v)
		}
	}
	names, err := autoLootCSV(g, "forbiddenNames")
	if err != nil {
		return s, err
	}
	for _, name := range names {
		name = strings.ToLower(name)
		if !slices.Contains(s.ForbiddenNames, name) {
			s.ForbiddenNames = append(s.ForbiddenNames, name)
		}
	}
	if s.UseMaxAbsorbAll {
		maxAbsorb, err := strictGlobalInteger(g, "maxAbsorbPercent", 100, 0, 100)
		if err != nil {
			return s, err
		}
		s.MaxAbsorbPercent = int32(maxAbsorb)
	}
	if !s.Enabled {
		return s, nil
	}

	s.MaxItems, err = strictGlobalInteger(g, "autoLootMaxItems", 10, 0, 40)
	if err != nil {
		return s, err
	}
	s.MaxItemsPremium, err = strictGlobalInteger(g, "autoLootMaxItemsPremium", 20, s.MaxItems, 40)
	if err != nil {
		return s, err
	}
	key, err := strictGlobalInteger(g, "autoLootStorageKey", 9000000, 1, math.MaxInt32)
	if err != nil {
		return s, err
	}
	if key >= enums.PSTRG_RESERVED_RANGE_START && key < enums.PSTRG_RESERVED_RANGE_START+enums.PSTRG_RESERVED_RANGE_SIZE {
		return s, fmt.Errorf("autoLootStorageKey: %d is reserved by the engine", key)
	}
	s.StorageKey = uint32(key)
	ids, err := autoLootCSV(g, "autoLootMoneyIds")
	if err != nil {
		return s, err
	}
	for _, raw := range ids {
		id, err := strconv.ParseUint(raw, 10, 16)
		if err != nil || id == 0 {
			return s, fmt.Errorf("autoLootMoneyIds: invalid item ID %q", raw)
		}
		if !slices.Contains(s.MoneyIDs, uint16(id)) {
			s.MoneyIDs = append(s.MoneyIDs, uint16(id))
		}
	}
	return s, nil
}

func strictGlobalInteger(g *globalReader, name string, fallback, min, max int) (int, error) {
	value := g.get(name)
	if value == lua.LNil {
		value = lua.LNumber(fallback)
	}
	n, ok := value.(lua.LNumber)
	f := float64(n)
	if !ok || f < float64(min) || f > float64(max) || math.Trunc(f) != f {
		return 0, fmt.Errorf("%s: expected a Lua integer from %d to %d", name, min, max)
	}
	return int(n), nil
}

func autoLootCSV(g *globalReader, name string) ([]string, error) {
	value := g.get(name)
	if value == lua.LNil {
		return nil, nil
	}
	raw, ok := value.(lua.LString)
	if !ok {
		return nil, fmt.Errorf("%s: expected a Lua string", name)
	}
	var fields []string
	for _, field := range strings.Split(string(raw), ",") {
		if field = strings.TrimSpace(field); field != "" {
			fields = append(fields, field)
		}
	}
	return fields, nil
}
