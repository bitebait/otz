// SPDX-License-Identifier: GPL-3.0-or-later

package items

import (
	"fmt"
	"testing"
)

func FuzzModItemXML(f *testing.F) {
	f.Add(uint8(0), uint16(23))
	f.Add(uint8(1), uint16(0))
	f.Add(uint8(2), uint16(8))
	f.Add(uint8(3), uint16(12))
	f.Fuzz(func(t *testing.T, mode uint8, value uint16) {
		dir := t.TempDir()
		otbPath := writeFile(t, dir, "items.otb", otbFile(3, 20, [][3]uint16{{0, 100, 5000}, {0, 101, 5001}}))
		xmlPath := writeItemXMLWithDefaults(t, dir, `<items>
<item id="100" name="bed"><attribute key="type" value="bed"/></item>
<item id="101" name="occupied bed"><attribute key="type" value="bed"/></item>
</items>`)
		catalog, _, err := Load(otbPath, xmlPath, Options{})
		if err != nil {
			t.Fatal(err)
		}
		main, dest := catalog.Get(100), catalog.Get(101)
		beforeMain, beforeDest := *main, *dest
		var fragment string
		switch mode % 4 {
		case 0:
			fragment = fmt.Sprintf(`<item id="100" name="bed-%d" override="yes"/>`, value)
		case 1:
			fragment = `<item id="100" override="yes"><attribute key="maleTransformTo" value="101"/></item>`
		case 2:
			fragment = fmt.Sprintf(`<item id="%d" name="unknown" override="yes"/>`, 1000+uint32(value)%500)
		case 3:
			fragment = fmt.Sprintf(`<item id="100" override="yes"><attribute key="unknown_%d" value="1"/></item>`, value)
		}
		node, id := modItemNode(t, fragment)
		catalog.ParseModItem(node, id)
		if main.Name != beforeMain.Name || main.TransformUseTo != beforeMain.TransformUseTo || dest.TransformToFree != beforeDest.TransformToFree {
			t.Fatal("mod changed previously published items")
		}
		switch mode % 4 {
		case 0:
			if catalog.Get(100).Name != fmt.Sprintf("bed-%d", value) {
				t.Fatalf("override name was ignored: %q", catalog.Get(100).Name)
			}
		case 1:
			if catalog.Get(101).TransformToFree != 100 {
				t.Fatal("reciprocal bed transform was not published")
			}
		case 2:
			if catalog.Element(id) != nil {
				t.Fatalf("unknown item ID %d entered the catalog", id)
			}
		case 3:
			if catalog.Get(100) != main {
				t.Fatal("unknown key changed the published item")
			}
		}
	})
}
