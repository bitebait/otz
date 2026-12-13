// SPDX-License-Identifier: GPL-3.0-or-later

package world

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/bitebait/otz/internal/enums"
	"github.com/bitebait/otz/internal/items"
	"github.com/bitebait/otz/internal/otb"
)

func loadItemXMLFixture(t *testing.T, xml string) *items.Catalog {
	t.Helper()
	path := filepath.Join(t.TempDir(), "items.xml")
	if err := os.WriteFile(path, []byte("<items>"+xml+"</items>"), 0o600); err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join("..", "..", "data", "items")
	catalog, _, err := items.Load(filepath.Join(dir, "items.otb"), path, items.Options{
		SkipItemsVersion:  true,
		RandomizationPath: filepath.Join(dir, "randomization.xml"),
	})
	if err != nil {
		t.Fatal(err)
	}
	return catalog
}

func TestWrittenItemTypeDefaults(t *testing.T) {
	catalog := loadItemXMLFixture(t, `<item id="2597" name="letter">
		<attribute key="text" value="A printed letter."/>
		<attribute key="date" value="-2147483648"/>
	</item><item id="2598" name="letter">
		<attribute key="date" value="-1"/>
	</item>`)
	g := NewGame(catalog, nil)
	letter := mustItem(t, g, 2597, 1)
	dateOnly := mustItem(t, g, 2598, 1)
	plain := mustItem(t, g, 351, 1)
	if plain.Text() != "" || plain.Date() != 0 || dateOnly.Text() != "" || dateOnly.Date() != 4294967295 {
		t.Fatal("item types without text must have an empty text and retain their own dates")
	}
	if letter.Text() != "A printed letter." || letter.Date() != 2147483648 || letter.attrs.Len() != 0 {
		t.Fatal("reading type defaults changed the item or lost the unsigned timestamp")
	}
	letter.attrs.SetBool("text", true)
	letter.attrs.SetString("date", "invalid")
	letter.attrs.SetString("writer", "Alice")
	for _, tc := range []struct {
		distance int32
		want     string
	}{
		{4, ".\nAlice wrote on " + legacyDate(time.Unix(2147483648, 0).In(time.Local)) + ": A printed letter."},
		{5, ".\nYou are too far away to read it"},
	} {
		var description itemDescriptionText
		readableText(&description, letter, tc.distance)
		if got := description.String(); got != tc.want {
			t.Errorf("distance %d: read %q, want %q", tc.distance, got, tc.want)
		}
	}
	letter.attrs.SetString("text", "Replacement")
	if letter.Text() != "Replacement" || letter.Date() != 2147483648 {
		t.Fatal("an instance text should retain the independent type date")
	}
	letter.attrs.SetString("text", "")
	letter.attrs.SetInt("date", 0)
	var saved otb.PropWriteStream
	letter.SerializeAttr(&saved)
	reloaded := mustItem(t, g, 2597, 1)
	if !reloaded.UnserializeAttr(otb.NewPropStream(saved.Bytes())) || reloaded.Text() != "" || reloaded.Date() != 0 {
		t.Fatal("explicit blank text and date did not survive a reload")
	}
	reloaded.attrs.SetInt("date", -1)
	if reloaded.Date() != -1 {
		t.Fatal("instance date lost its sign")
	}
}

func TestReplaceTimeTokens(t *testing.T) {
	for _, tc := range []struct {
		name, text, want string
		now              time.Time
	}{
		{
			name: "time and independent tokens",
			text: "|TIME| / |DATE| / |DAY| |MONTH| |YEAR| |HOUR| |MINUTES| |SECONDS| |WEEKDAY| |YEARDAY|",
			want: "09:04:07 / 05 Mar 2026, 09:04:07 / 5 3 2026 9 4 7 4 63",
			now:  time.Date(2026, time.March, 5, 9, 4, 7, 0, time.Local),
		},
		{
			name: "midnight",
			text: "|TIME| / |HOUR| |MINUTES| |SECONDS|",
			want: "00:00:00 / 0 0 0",
			now:  time.Date(2026, time.March, 5, 0, 0, 0, 0, time.FixedZone("UTC+3", 3*60*60)),
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			reads := 0
			got := replaceTimeTokens(tc.text, func() time.Time {
				reads++
				return tc.now
			})
			if got != tc.want || reads != 1 {
				t.Errorf("description = %q, want %q with one clock read, got %d", got, tc.want, reads)
			}
		})
	}
}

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

// legacyDate spells the authorship date from its fields, so the expectation stays
// independent of the production formatter. Fields are never zero padded.
func legacyDate(t time.Time) string {
	return fmt.Sprintf("%d/%d/%d %d:%d:%d", t.Day(), int(t.Month()), t.Year(), t.Hour(), t.Minute(), t.Second())
}
