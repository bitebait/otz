// SPDX-License-Identifier: GPL-3.0-or-later

package items

import (
	"testing"

	"github.com/bitebait/otz/internal/enums"
)

func TestMultiRevItemAttributes(t *testing.T) {
	dir := t.TempDir()
	writeFile(t, dir, "randomization.xml", []byte(`<randomization/>`))
	otbPath := writeFile(t, dir, "items.otb", otbFile(3, 20, [][3]uint16{{0, 100, 1}, {0, 101, 2}, {0, 102, 3}}))
	xmlPath := writeFile(t, dir, "items.xml", []byte(`<items>
		<item id="100">
			<attribute key="blocksolid" value="1"/>
			<attribute key="blockpath" value="yes"/>
			<attribute key="lightLevel" value="6"/>
			<attribute key="lightColor" value="215"/>
			<attribute key="clientId" value="65737"/>
			<attribute key="author" value="First"/>
			<attribute key="onEquipTo" value="101"/>
			<attribute key="onDeEquipTo" value="102"/>
			<attribute key="fieldAbsorbPercentEarth" value="15"/>
			<attribute key="fieldAbsorbPercentPoison" value="5"/>
			<attribute key="fieldAbsorbPercentEnergy" value="-10"/>
			<attribute key="fieldAbsorbPercentFire" value="25"/>
			<attribute key="absorbPercentFire" value="2"/>
		</item>
		<item id="101">
			<attribute key="blocking" value="true"/>
			<attribute key="blockpathfind" value="1"/>
			<attribute key="writer" value="Second"/>
		</item>
		<item id="102">
			<attribute key="blockpathfind" value="1"/>
			<attribute key="blockpathing" value="0"/>
		</item>
	</items>`))
	cat, warnings, err := Load(otbPath, xmlPath, Options{})
	if err != nil || len(warnings) != 0 {
		t.Fatalf("load failed: error=%v, warnings=%v", err, warnings)
	}
	it := cat.Get(100)
	if !it.BlockSolid || !it.BlockPathFind || it.LightLevel != 6 || it.LightColor != 215 ||
		it.ClientID != 201 || cat.ByClientID(201) != it || cat.ByClientID(1).ID != 0 ||
		it.Writer != "First" || it.TransformEquipTo != 101 || it.TransformDeEquipTo != 102 {
		t.Errorf("incorrect attributes: %+v", it)
	}
	if !cat.Get(101).BlockSolid || !cat.Get(101).BlockPathFind || cat.Get(101).Writer != "Second" || cat.Get(102).BlockPathFind {
		t.Error("Incorrect blocking or owner aliases")
	}
	for combat, want := range map[enums.CombatType]int16{
		enums.COMBAT_EARTHDAMAGE: 20, enums.COMBAT_ENERGYDAMAGE: -10, enums.COMBAT_FIREDAMAGE: 25,
		enums.COMBAT_ICEDAMAGE: 0, enums.COMBAT_NONE: 0,
	} {
		if got := it.Abilities.FieldAbsorb(combat); got != want {
			t.Errorf("FieldAbsorb(%v) = %d, want %d", combat, got, want)
		}
	}
	if it.Abilities.Absorb(enums.COMBAT_FIREDAMAGE) != 2 {
		t.Error("The field changed general fire absorption")
	}
}
