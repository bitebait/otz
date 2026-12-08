// SPDX-License-Identifier: GPL-3.0-or-later

package tools

import (
	"fmt"
	"slices"
	"testing"

	"github.com/bitebait/otz/internal/enums"
	"github.com/bitebait/otz/internal/position"
)

func FuzzLegacyValueTokens(f *testing.F) {
	f.Add("YeS", uint8(3), uint8(5))
	f.Add("FiRe", uint8(0), uint8(0))
	f.Add("0", uint8(5), uint8(3))
	f.Add("unknown", uint8(1), uint8(2))
	f.Fuzz(func(t *testing.T, token string, start, end uint8) {
		if len(token) > 128 {
			t.Skip()
		}
		lower := ToLower(token)
		if BooleanString(token) != (lower == "yes" || lower == "true" || Atoi(lower) > 0) ||
			GetCombatType(token) != GetCombatType(lower) {
			t.Fatalf("inconsistent token parsing for %q", token)
		}
		if GetMagicEffect("unknown_effect") != enums.MAGIC_EFFECT_UNKNOWN ||
			GetCombatType("FiRe") != enums.COMBAT_FIREDAMAGE ||
			GetCombatType("unknown_combat") != enums.COMBAT_NONE ||
			GetDirection("0") != position.NORTH || GetDirection("unknown_direction") != position.SOUTH {
			t.Fatal("known enum aliases or unknown sentinels changed")
		}
		lo, hi := int32(start%32), int32(end%32)
		input := fmt.Sprintf("%d;%d-%d;%d", lo, lo, hi, hi)
		want := []int32{lo, lo}
		for i := lo + 1; i <= hi; i++ {
			want = append(want, i)
		}
		want = append(want, hi)
		if got := ParseIntegerVec(input); !slices.Equal(got, want) {
			t.Fatalf("ParseIntegerVec(%q) = %v, want %v", input, got, want)
		}
	})
}
