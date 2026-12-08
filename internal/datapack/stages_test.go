// SPDX-License-Identifier: GPL-3.0-or-later

package datapack

import (
	"fmt"
	"testing"
)

func FuzzStagesXML(f *testing.F) {
	f.Add(uint8(2), uint8(5), uint8(3), true, true)
	f.Add(uint8(0), uint8(0), uint8(0), true, false)
	f.Add(uint8(0), uint8(0), uint8(0), false, false)
	f.Fuzz(func(t *testing.T, start, width, multiplier uint8, enabled, matchingWorld bool) {
		low, high := int32(start%32)+1, int32(start%32)+1+int32(width%32)
		world := int32(4)
		if matchingWorld {
			world = 2
		}
		source := fmt.Sprintf(`<stages><world id="1-3" multiplier="2"><stage minLevel="%d" maxLevel="%d" multiplier="%d"/>
<stage minlevel="%d" multiplier="3"/></world></stages>`, low, high, multiplier, high+1)
		if !enabled {
			source = "<invalid"
		}
		got, warnings, err := fuzzChannelsXMLLoader(source).LoadStages("stages.xml", enabled, world)
		if err != nil || len(warnings) != 0 {
			t.Fatalf("stage load failed: %v, %v", err, warnings)
		}
		if !enabled || !matchingWorld {
			if len(got.Ranges()) != 0 || got.LastStageLevel() != 0 {
				t.Fatal("disabled or unrelated world yielded stages")
			}
			return
		}
		want := float32(multiplier) * 2
		if len(got.Ranges()) != 2 || got.Multiplier(low-1) != 0 || got.Multiplier(low) != want || got.Multiplier(high) != want ||
			got.LastStageLevel() != uint32(high+1) || got.ExperienceStage(uint32(high+30), 2) != 12 {
			t.Fatalf("wrong world stage ranges: %v", got.Ranges())
		}
	})
}
