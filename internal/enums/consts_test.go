// SPDX-License-Identifier: GPL-3.0-or-later

package enums

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

func TestConstBoundaryValues(t *testing.T) {
	dir := srcDir(t)
	constants := map[string]int64{}
	for _, enum := range parseEnums(t, dir) {
		if enum.Source == "const.h" {
			for _, entry := range enum.Entries {
				constants[entry.Name] = entry.Value
			}
		}
	}
	t.Run("enum-values", func(t *testing.T) {
		for _, tc := range []struct {
			name string
			got  int64
		}{
			{"MAGIC_EFFECT_LAST", int64(MAGIC_EFFECT_LAST)},
			{"MAGIC_EFFECT_NONE", int64(MAGIC_EFFECT_NONE)},
			{"MAGIC_EFFECT_UNKNOWN", int64(MAGIC_EFFECT_UNKNOWN)},
			{"SHOOT_EFFECT_LAST", int64(SHOOT_EFFECT_LAST)},
			{"SHOOT_EFFECT_WEAPONTYPE", int64(SHOOT_EFFECT_WEAPONTYPE)},
			{"SHOOT_EFFECT_NONE", int64(SHOOT_EFFECT_NONE)},
			{"SPEAK_CLASS_FIRST", int64(SPEAK_CLASS_FIRST)},
			{"SPEAK_CLASS_LAST", int64(SPEAK_CLASS_LAST)},
			{"MSG_CLASS_FIRST", int64(MSG_CLASS_FIRST)},
			{"MSG_CLASS_LAST", int64(MSG_CLASS_LAST)},
			{"ICON_NONE", int64(ICON_NONE)},
			{"ICON_PZ", int64(ICON_PZ)},
			{"ICON_PROTECTIONZONE", int64(ICON_PROTECTIONZONE)},
			{"WEAPON_NONE", int64(WEAPON_NONE)},
			{"WEAPON_AMMO", int64(WEAPON_AMMO)},
			{"WIELDINFO_LEVEL", int64(WIELDINFO_LEVEL)},
			{"WIELDINFO_MAGLV", int64(WIELDINFO_MAGLV)},
			{"WIELDINFO_VOCREQ", int64(WIELDINFO_VOCREQ)},
			{"WIELDINFO_PREMIUM", int64(WIELDINFO_PREMIUM)},
			{"SHIELD_NONE", int64(SHIELD_NONE)},
			{"SHIELD_LAST", int64(SHIELD_LAST)},
		} {
			if want, ok := constants[tc.name]; !ok {
				t.Errorf("%s missing from const.h", tc.name)
			} else if tc.got != want {
				t.Errorf("%s=%d, const.h has %d", tc.name, tc.got, want)
			}
		}
	})

	src, err := os.ReadFile(filepath.Join(dir, "const.h"))
	if err != nil {
		t.Fatal(err)
	}
	readMap := func(t *testing.T, name string) []uint8 {
		t.Helper()
		match := regexp.MustCompile(`(?s)\bconst uint8_t ` + name + `\[\]\s*=\s*\{([^}]+)\}`).FindSubmatch(src)
		if match == nil {
			t.Fatalf("%s missing from const.h", name)
		}
		var values []uint8
		for _, raw := range strings.Split(string(match[1]), ",") {
			symbol := strings.TrimSpace(raw)
			value, ok := constants[symbol]
			if !ok || value < 0 || value > 255 {
				t.Fatalf("%s: invalid fluid constant %q", name, symbol)
			}
			values = append(values, uint8(value))
		}
		return values
	}
	t.Run("server-to-client", func(t *testing.T) {
		want := readMap(t, "fluidMap")
		if len(want) != 8 {
			t.Fatalf("const.h fluidMap has %d entries, want 8", len(want))
		}
		for input := uint32(0); input <= 255; input++ {
			if got := ClientFluid(input); got != want[input%8] {
				t.Errorf("ClientFluid(%d)=%d, want %d", input, got, want[input%8])
			}
		}
	})
	t.Run("client-to-server", func(t *testing.T) {
		want := readMap(t, "reverseFluidMap")
		if ReverseFluidMapLen != len(want) {
			t.Errorf("ReverseFluidMapLen=%d, const.h has %d entries", ReverseFluidMapLen, len(want))
		}
		for input, expected := range want {
			if got, ok := ServerFluid(input); !ok || got != expected {
				t.Errorf("ServerFluid(%d)=(%d,%t), want (%d,true)", input, got, ok, expected)
			}
		}
		for _, input := range []int{-1, len(want), 255} {
			if got, ok := ServerFluid(input); ok || got != 0 {
				t.Errorf("ServerFluid(%d)=(%d,%t), want (0,false)", input, got, ok)
			}
		}
	})
}
