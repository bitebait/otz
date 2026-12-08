// SPDX-License-Identifier: GPL-3.0-or-later

package items

import "testing"

func TestCatalog_ZeroValueReads(t *testing.T) {
	c := &Catalog{}
	for _, id := range []int32{-1, 0, 1, 99, 100, 1981, 20000, 1 << 30} {
		if c.Get(id) != nil {
			t.Errorf("Get(%d) = %v, want nil (zero-value c.empty)", id, c.Get(id))
		}
	}
	for _, id := range []uint32{0, 1, 100, 1981, 1 << 31} {
		if c.Element(id) != nil {
			t.Errorf("Element(%d) != nil", id)
		}
	}
	if c.Size() != 0 || c.Count() != 0 {
		t.Errorf("Size %d Count %d", c.Size(), c.Count())
	}
	if c.ByClientID(100) != nil || c.ByClientID(0) != nil {
		t.Error("ByClientID should be empty")
	}
	for _, n := range []string{"", "unknown", "Gold Coin"} {
		if got := c.IDByName(n); got != -1 {
			t.Errorf("IDByName(%q) = %d, want -1", n, got)
		}
		if it, ok := c.ByName(n); it != nil || ok {
			t.Errorf("ByName(%q) = %v %v", n, it, ok)
		}
	}
	if m := c.MoneyMap(); m == nil || len(m) != 0 {
		t.Errorf("MoneyMap = %v, want a non-nil empty map", m)
	}
	n := 0
	c.ForEach(func(*ItemType) { n++ })
	if n != 0 {
		t.Errorf("ForEach called the callback %d times", n)
	}
	if c.Version() != (Version{}) || c.RandomizationChance() != 0 || c.Randomization(5) != (RandomizationBlock{}) || c.Randomized(1234) != 1234 {
		t.Error("Unexpected Load fields in the zero value")
	}
}

func TestParseModItemOnEmptyCatalog(t *testing.T) {
	c := &Catalog{}
	n, id := modItemNode(t, `<item id="1981" name="x" override="yes"/>`)
	if ws := c.ParseModItem(n, id); len(ws) != 0 || c.Count() != 0 || c.IDByName("x") != -1 {
		t.Errorf("warnings %v count %d", ws, c.Count())
	}
	n, id = modItemNode(t, `<item id="1982" override="yes"><attribute key="worth" value="77"/></item>`)
	if ws := c.ParseModItem(n, id); len(ws) != 0 || c.MoneyMap()[77] != 1982 {
		t.Errorf("warnings %v, money %v", ws, c.MoneyMap())
	}
}

func BenchmarkCatalogGet(b *testing.B) {
	c := &Catalog{}
	c.cur.Store(&catalogState{types: make([]*ItemType, 13000)})
	c.cur.Load().types[1981] = newItemType()
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		if c.Get(1981) == nil {
			b.Fatal("nil")
		}
	}
}

func TestQAEmptyCatalogParsesLowIDMod(t *testing.T) {
	c := &Catalog{}
	n, id := modItemNode(t, `<item id="20001" name="probe custom fluid" override="yes"/>`)
	if ws := c.ParseModItem(n, id); len(ws) != 0 {
		t.Fatalf("warnings %v", ws)
	}
	it := c.Get(1)
	if it == nil || it.ID != 1 || it.Name != "probe custom fluid" || c.Element(1) != it || c.Count() != 1 {
		t.Fatalf("type 1 = %+v, count %d", it, c.Count())
	}
	if c.Size() != 1+5000 {
		t.Errorf("Size = %d", c.Size())
	}

	if c.IDByName("probe custom fluid") != -1 {
		t.Errorf("IDByName = %d", c.IDByName("probe custom fluid"))
	}

	state := c.cur.Load()
	if ws := c.ParseModItem(n, id); len(ws) != 0 || c.cur.Load() != state || c.Get(1) != it {
		t.Errorf("reapplying republished the state: %v", ws)
	}
}

func TestParseModItemLowIDBoundsOnEmptyCatalog(t *testing.T) {
	for _, tc := range []struct {
		id        string
		published bool
		typeID    int32
	}{
		{"20099", true, 99},
		{"20100", false, 0},
		{"20000", false, 0},
		{"1", false, 0},
	} {
		c := &Catalog{}
		n, id := modItemNode(t, `<item id="`+tc.id+`" name="x" override="yes"/>`)
		if ws := c.ParseModItem(n, id); len(ws) != 0 {
			t.Errorf("ID %s: warnings %v", tc.id, ws)
		}
		if got := c.Count() == 1; got != tc.published {
			t.Errorf("ID %s: published %v, want %v", tc.id, got, tc.published)
		}
		if tc.published && (c.Get(tc.typeID) == nil || c.Get(tc.typeID).Name != "x") {
			t.Errorf("ID %s: type %d = %v", tc.id, tc.typeID, c.Get(tc.typeID))
		}
	}

	c := &Catalog{}
	n, id := modItemNode(t, `<item id="20005" override="yes"/>`)
	if ws := c.ParseModItem(n, id); len(ws) != 0 || c.Element(5) == nil || c.Element(5).ID != 5 || c.Count() != 1 {
		t.Errorf("empty node at zero: warnings %v, type %v, count %d", ws, c.Element(5), c.Count())
	}

	real, _ := loadReal(t)
	old := real.Element(1)
	n, id = modItemNode(t, `<item id="20001" name="probe" override="yes"/>`)
	real.ParseModItem(n, id)
	if old != nil && (real.Element(1) == old || real.Element(1).Name != "probe") {
		t.Error("Type 1 in the loaded catalog was not replaced")
	}
}
