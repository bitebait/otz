// SPDX-License-Identifier: GPL-3.0-or-later

package datapack

import (
	"fmt"
	"testing"

	"github.com/bitebait/otz/internal/enums"
)

func FuzzOutfitsXML(f *testing.F) {
	f.Add(uint16(128), uint16(3), int16(10), true)
	f.Add(uint16(0), uint16(0), int16(-5), false)
	f.Fuzz(func(t *testing.T, look, addons uint16, percent int16, override bool) {
		source := fmt.Sprintf(`<outfits><outfit id="4" name="Base">
<list gender="0" looktype="%d" addons="%d"><absorb percentFire="%d"/></list>
<list gender="1" looktype="129"/></outfit></outfits>`, look, addons, percent)
		old, warnings, err := fuzzChannelsXMLLoader(source).LoadOutfits("outfits.xml")
		if err != nil || len(warnings) != 0 {
			t.Fatalf("unexpected outfit errors: %v, %v", warnings, err)
		}
		female, ok := old.ByIDAndSex(4, 0)
		male, maleOK := old.ByIDAndSex(4, 1)
		if !ok || !maleOK || female.LookType != uint32(look) || female.Addons != addons ||
			female.Absorb(enums.COMBAT_FIREDAMAGE) != percent || male.LookType != 129 || len(old.ForSex(0)) != 1 {
			t.Fatalf("wrong outfit indices: %+v, %+v", female, male)
		}
		mod := fmt.Sprintf(`<outfit id="4" name="Changed" override="%t"><list gender="0" looktype="133"/></outfit>`, override)
		next, _ := old.WithModOutfit(fuzzDatapackNode(t, mod))
		changed, _ := next.ByIDAndSex(4, 0)
		unchanged, _ := next.ByIDAndSex(4, 1)
		if (changed.LookType == 133 && changed.Name == "Changed") != override || unchanged != male || female.Name != "Base" {
			t.Fatal("mod outfit override changed the wrong snapshot or sex")
		}
	})
}
