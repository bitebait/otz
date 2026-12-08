// SPDX-License-Identifier: GPL-3.0-or-later

package items

import "testing"

func TestItemCatalog_FillsUnmappedIDs(t *testing.T) {
	dir := t.TempDir()
	otb := writeFile(t, dir, "items.otb", otbFile(3, 20, [][3]uint16{{0, 100, 1}, {0, 103, 4}, {0, 105, 6}}))
	xml := writeItemXMLWithDefaults(t, dir, `<items>
		<item id="900" name="unknown"/>
		<item id="101" name="gap"/>
		<item id="105" name="registered"/>
	</items>`)

	c, warnings, err := Load(otb, xml, Options{})
	if err != nil {
		t.Fatal(err)
	}
	if len(warnings) != 0 {
		t.Fatalf("naming an unknown ID should produce no warnings on the first write to the gap: %v", warnings)
	}
	gap := c.Get(101)
	if gap.ID != 104 || gap.Name != "gap" {
		t.Fatalf("gap after XML load: ID=%d, name=%q", gap.ID, gap.Name)
	}
	for _, id := range []uint32{101, 102, 104} {
		if c.Element(id) != gap || c.Get(int32(id)) != gap {
			t.Fatalf("ID %d lost the shared gap entry", id)
		}
	}
	if c.scratch.Name != "unknown" || c.Get(900) != c.empty || c.Element(900) != nil || c.IDByName("unknown") != -1 {
		t.Fatal("The temporary type for an unknown ID should stay outside the catalog")
	}
	if c.IDByName("gap") != 101 || c.IDByName("registered") != 105 || c.Count() != 3 || c.ByClientID(100) != gap {
		t.Fatalf("catalog indexes: gap=%d, registered=%d, count=%d", c.IDByName("gap"), c.IDByName("registered"), c.Count())
	}

	mod, id := modItemNode(t, `<item id="102" name="mod gap" override="yes">
		<attribute key="maletransformto" value="104"/>
	</item>`)
	old := c.state()
	if warnings := c.ParseModItem(mod, id); len(warnings) != 0 {
		t.Fatalf("gap mod: %v", warnings)
	}
	next := c.state()
	updated := c.Get(102)
	if next == old || updated == gap || updated.Name != "mod gap" || updated.ID != 104 || updated.TransformToFree != 104 {
		t.Fatalf("mod did not publish a new shared gap: %+v", updated)
	}
	for _, id := range []uint32{101, 102, 104} {
		if old.types[id] != gap || c.Element(id) != updated {
			t.Fatalf("publishing the mod split the alias at ID %d", id)
		}
	}
	if gap.Name != "gap" || gap.TransformToFree != 0 || c.IDByName("gap") != -1 || c.IDByName("mod gap") != 101 ||
		c.ByClientID(100) != updated || next.types[105] != old.types[105] || c.scratch.Name != "unknown" {
		t.Fatal("The mod should preserve the previous state and both the real and temporary types while updating the indexes")
	}
	if warnings := c.ParseModItem(mod, id); len(warnings) != 0 || c.state() != next {
		t.Fatalf("reapplying the same mod should retain the published state: %v", warnings)
	}
}

func TestItemCatalog_OriginalOTBHasNoGaps(t *testing.T) {
	c, _ := loadReal(t)
	for id := uint32(100); id <= 12660; id++ {
		if it := c.Element(id); it == nil || uint32(it.ID) != id {
			t.Fatalf("item %d missing from the original OTB sequence", id)
		}
	}
}
