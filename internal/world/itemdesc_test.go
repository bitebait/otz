// SPDX-License-Identifier: GPL-3.0-or-later

package world

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/bitebait/otz/internal/enums"
	"github.com/bitebait/otz/internal/items"
)

func TestEnchantedBowDamageSign(t *testing.T) {
	for _, tc := range []struct {
		name, attackLine, damage string
		extraAttack, hitChance   int32
	}{
		{"attack keeps sign", ", Atk +10", "+7 physical + +3", 0, -1},
		{"extra attack clears sign", ", Atk +10 +2", "7 +2 physical + 3", 2, -1},
		{"hit chance clears sign", ", Atk +10, Hit% +0", "7 physical + 3", 0, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			bow := items.ItemType{
				Name: "bow", WeaponType: enums.WEAPON_DIST, AmmoType: enums.AMMO_ARROW,
				ShootRange: 6, Attack: 10, ExtraAttack: tc.extraAttack, HitChance: tc.hitChance, DecayTo: 1,
			}
			bow.Abilities.ElementType = enums.COMBAT_FIREDAMAGE
			bow.Abilities.ElementDamage = 3
			want := "bow (Range:6" + tc.attackLine + ").\nIt is temporarily enchanted with fire (" + tc.damage + " fire damage)."
			if got := (&Game{}).itemDescription(&bow, 1, nil, 1, true); got != want {
				t.Errorf("description = %q, want %q", got, want)
			}
		})
	}
}

func TestCombatDescription(t *testing.T) {
	requireReference(t)
	xml := filepath.Join(t.TempDir(), "items.xml")
	if err := os.WriteFile(xml, []byte(`<items><item id="2198" name="test amulet">
		<attribute key="showattributes" value="1"/>
		<attribute key="absorbPercentAll" value="5"/>
		<attribute key="absorbPercentPhysical" value="-8"/>
		<attribute key="absorbPercentEnergy" value="-5"/>
		<attribute key="reflectChanceAll" value="10"/>
		<attribute key="reflectChancePhysical" value="5"/>
		<attribute key="reflectPercentAll" value="50"/>
	</item></items>`), 0600); err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(dataRoot, "items")
	catalog, _, err := items.Load(filepath.Join(dir, "items.otb"), xml, items.Options{
		RandomizationPath: filepath.Join(dir, "randomization.xml"),
	})
	if err != nil {
		t.Fatal(err)
	}
	g := NewGame(catalog, nil)
	got := g.itemDescription(catalog.Get(2198), 0, nil, 1, false)
	if !strings.Contains(got, "protection physical -3%, earth +5%") ||
		!strings.Contains(got, "reflect: 15% for mediumphysical, 10% for mediumenergy") ||
		strings.Contains(got, "unknown") || strings.Contains(got, "energy +0%") {
		t.Fatalf("mixed description: %.500s", got)
	}
}

func TestEmptyItemNameLookup(t *testing.T) {
	g, _ := newTestGame(t)
	coin := mustItem(t, g, 2148, 1)
	typ := coin.Type()
	if got := itemNameDescription(typ, coin, -1, true); got != "a gold coin" {
		t.Errorf("type name = %q, expected %q", got, "a gold coin")
	}
	coin.Attributes().SetString("name", "")
	if got := itemNameDescription(typ, coin, -1, true); got != "a " {
		t.Errorf("empty name with article = %q, expected %q", got, "a ")
	}
	if got := itemNameDescription(typ, coin, -1, false); got != "" {
		t.Errorf("empty name without article = %q, expected empty text", got)
	}
	coin.SetItemCount(2)
	coin.Attributes().SetString("pluralname", "moedas")
	if got := itemNameDescription(typ, coin, -1, true); got != "2 moedas" {
		t.Errorf("empty name stack = %q, expected %q", got, "2 moedas")
	}
	if got := itemNameDescription(&items.ItemType{ID: 100}, nil, -1, true); got != "an item of type 100, please report it to gamemaster" {
		t.Errorf("unnamed type = %q", got)
	}
}
