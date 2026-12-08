// SPDX-License-Identifier: GPL-3.0-or-later

package enums

import "testing"

func TestSoftwareIdentityDefaults(t *testing.T) {
	if SoftwareName != "OTZ" || Version() != "dev" || SoftwareProtocol != "8.6" {
		t.Fatalf("engine identity is %s %s protocol %s", SoftwareName, Version(), SoftwareProtocol)
	}
}

func TestVersionOmitsTagPrefix(t *testing.T) {
	previous := SoftwareVersion
	t.Cleanup(func() { SoftwareVersion = previous })
	for _, version := range []string{"0.1.0", "v0.1.0"} {
		t.Run(version, func(t *testing.T) {
			SoftwareVersion = version
			if got := Version(); got != "0.1.0" {
				t.Errorf("Version() = %q, want 0.1.0", got)
			}
		})
	}
}

// These values are shared by Lua scripts, the 8.60 client, and the database.
func TestKnownValues(t *testing.T) {
	cases := []struct {
		name      string
		got, want int64
	}{
		{"RET_DONTSHOWMESSAGE", int64(RET_DONTSHOWMESSAGE), 0},
		{"RET_NOERROR", int64(RET_NOERROR), 1},
		{"RET_NOTPOSSIBLE", int64(RET_NOTPOSSIBLE), 2},
		{"RET_YOUHAVETOWAIT", int64(RET_YOUHAVETOWAIT), 65},
		{"MAGIC_EFFECT_DRAGONHEAD", int64(MAGIC_EFFECT_DRAGONHEAD), 0x45},
		{"MAGIC_EFFECT_LAST", int64(MAGIC_EFFECT_LAST), 0x45},
		{"MAGIC_EFFECT_NONE", int64(MAGIC_EFFECT_NONE), 0xFF},
		{"SHOOT_EFFECT_CAKE", int64(SHOOT_EFFECT_CAKE), 0x29},
		{"SHOOT_EFFECT_WEAPONTYPE", int64(SHOOT_EFFECT_WEAPONTYPE), 0xFE},
		{"SPEAK_MONSTER_YELL", int64(SPEAK_MONSTER_YELL), 0x14},
		{"MSG_STATUS_CONSOLE_BLUE", int64(MSG_STATUS_CONSOLE_BLUE), 0x1B},
		{"MSG_CLASS_FIRST", int64(MSG_CLASS_FIRST), 0x12},
		{"FLUID_MEAD", int64(FLUID_MEAD), 43},
		{"FLUID_LAVA", int64(FLUID_LAVA), 26},
		{"COLOR_UNKNOWN", int64(COLOR_UNKNOWN), 256},
		{"COMBAT_LAST", int64(COMBAT_LAST), 1 << 11},
		{"COMBAT_DEATHDAMAGE", int64(COMBAT_DEATHDAMAGE), 1 << 11},
		{"CONDITIONID_DEFAULT", int64(CONDITIONID_DEFAULT), -1},
		{"CONDITIONID_OUTFIT", int64(CONDITIONID_OUTFIT), 11},
		{"CONDITIONPARAM_SUBID", int64(CONDITIONPARAM_SUBID), 45},
		{"SKILL__LAST", int64(SKILL__LAST), 8},
		{"SKILL_LAST", int64(SKILL_LAST), 6},
		{"ITEM_HOUSE_TRANSFER", int64(ITEM_HOUSE_TRANSFER), 1968},
		{"SHIELD_LAST", int64(SHIELD_LAST), 10},
		{"PlayerFlag_HideHealth", int64(PlayerFlag_HideHealth), 47},
		{"PlayerFlag_LastFlag", int64(PlayerFlag_LastFlag), 48},
		{"PlayerCustomFlag_CanWalkthrough", int64(PlayerCustomFlag_CanWalkthrough), 25},
		{"CHANNEL_PRIVATE", int64(CHANNEL_PRIVATE), 0xFFFF},
		{"ICON_PROTECTIONZONE", int64(ICON_PROTECTIONZONE), 1 << 14},
		{"WIELDINFO_PREMIUM", int64(WIELDINFO_PREMIUM), 8},
		{"PSTRG_OUTFITSID_RANGE_START", PSTRG_OUTFITSID_RANGE_START, 10001500},
	}
	for _, c := range cases {
		if c.got != c.want {
			t.Errorf("%s = %d, want %d", c.name, c.got, c.want)
		}
	}
}

func TestKeyRangeAndMaps(t *testing.T) {
	if !IsInKeyRange(10001000, PSTRG_OUTFITS_RANGE_START, PSTRG_OUTFITS_RANGE_SIZE) ||
		!IsInKeyRange(10001499, PSTRG_OUTFITS_RANGE_START, PSTRG_OUTFITS_RANGE_SIZE) {
		t.Error("Both endpoints of the outfit key range should be accepted")
	}
	if IsInKeyRange(10001500, PSTRG_OUTFITS_RANGE_START, PSTRG_OUTFITS_RANGE_SIZE) ||
		IsInKeyRange(999, PSTRG_OUTFITS_RANGE_START, PSTRG_OUTFITS_RANGE_SIZE) {
		t.Error("Outfit range check failed")
	}
	if len(reverseFluidMap) != ReverseFluidMapLen || len(fluidMap) != 8 {
		t.Fatalf("fluidMap lengths: %d, %d", len(reverseFluidMap), len(fluidMap))
	}
	if v, ok := ServerFluid(8); !ok || v != uint8(FLUID_LEMONADE) {
		t.Error("reverseFluidMap[8]")
	}
	if _, ok := ServerFluid(10); ok {
		t.Error("index 10 is outside the table")
	}
	if _, ok := ServerFluid(-1); ok {
		t.Error("negative index")
	}
	if ClientFluid(2) != uint8(CLIENTFLUID_RED) || ClientFluid(10) != ClientFluid(2) {
		t.Error("fluidMap[fluid % 8]")
	}
}

func TestOutfitEquality(t *testing.T) {
	a := Outfit{LookType: 128, LookHead: 1, LookAddons: 3}
	b := a
	if a != b {
		t.Error("Equal outfits")
	}
	b.LookFeet = 9
	if a == b {
		t.Error("Different outfits")
	}
	if s := NewShopInfo(2160); s.SubType != 1 || s.BuyPrice != -1 || s.SellPrice != -1 {
		t.Errorf("ShopInfo defaults: %+v", s)
	}
}
