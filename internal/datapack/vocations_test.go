// SPDX-License-Identifier: GPL-3.0-or-later

package datapack

import (
	"fmt"
	"strings"
	"testing"

	"github.com/bitebait/otz/internal/enums"
)

func FuzzVocationsXML(f *testing.F) {
	f.Add(uint16(5), uint8(2), false)
	f.Add(uint16(0), uint8(0), true)
	f.Fuzz(func(t *testing.T, base uint16, multiplier uint8, duplicate bool) {
		name, optional := "Mage", ""
		if duplicate {
			name, optional = "Sage", `<vocation id="1" name="Earlier"/>`
		}
		source := fmt.Sprintf(`<vocations>%s<vocation id="1" name="%s"><skill fistBase="%d"/>
<formula meleeDamage="%d"/></vocation><vocation id="2" name="Promoted" fromvoc="1"/><vocation/><vocation id="3"/></vocations>`, optional, name, base, multiplier)
		old, warnings, err := fuzzChannelsXMLLoader(source).LoadVocations("vocations.xml")
		if err != nil || len(warnings) != 1 || old.Len() != 3 {
			t.Fatalf("wrong vocations or warnings: %v, %v", err, warnings)
		}
		mage, ok := old.Lookup(1)
		if !ok || mage.Name != name || mage.SkillBase[enums.SKILL_FIST] != uint32(base) ||
			mage.FormulaMultipliers[MultiplierMelee] != float32(multiplier) || old.IDByName(strings.ToUpper(name)) != 1 ||
			old.PromotedVocation(1) != 2 || old.Get(3).Name != "" {
			t.Fatalf("wrong vocation defaults, skills, formula, or promotion: %+v", mage)
		}
		next, _ := old.WithModVocation(fuzzDatapackNode(t, `<vocation id="1" name="Modded"/>`))
		if old.Get(1) != mage || mage.Name != name || next.Get(1).Name != "Modded" || next.PromotedVocation(1) != 2 {
			t.Fatal("mod vocation did not preserve the previous catalog and promotion")
		}
	})
}
