// SPDX-License-Identifier: GPL-3.0-or-later

package persist

import (
	"bytes"
	"strconv"
	"testing"

	"github.com/bitebait/otz/internal/db"
	"github.com/bitebait/otz/internal/db/dbtest"
)

func TestLoadItemTreeSaveRoundTrip(t *testing.T) {
	for _, depth := range []int{8, 9000} {
		t.Run(strconv.Itoa(depth), func(t *testing.T) {
			s, d := env(t)
			world(t, s, d)
			rec, ok := s.LoadPlayer("Heroi", false)
			if !ok {
				t.Fatal("load before save failed")
			}
			nested := func(slot int32, id uint16) []ItemRecord {
				var children []ItemRecord
				for level := depth; level >= 2; level-- {
					children = []ItemRecord{item(int32(100+level), 1988, 1, []byte{byte(level), 0}, children...)}
				}
				return []ItemRecord{item(slot, id, 1, nil, children...)}
			}
			rec.Inventory = nested(3, 1988)
			rec.Depots = nested(0, 2591)
			rec.Saving = true
			if !s.SavePlayer(&rec, false, false) {
				t.Fatal("save failed")
			}
			loaded, ok := s.LoadPlayer("Heroi", false)
			if !ok {
				t.Fatal("load after save failed")
			}
			for _, tc := range []struct {
				name      string
				got, want []ItemRecord
			}{
				{"inventory", loaded.Inventory, rec.Inventory},
				{"depot", loaded.Depots, rec.Depots},
			} {
				got, want := tc.got, tc.want
				for level := 1; level <= depth; level++ {
					if len(got) != 1 {
						t.Fatalf("%s level %d has %d items, want 1", tc.name, level, len(got))
					}
					if got[0].Slot != want[0].Slot || got[0].ID != want[0].ID || got[0].Count != want[0].Count || !bytes.Equal(got[0].Attrs, want[0].Attrs) {
						t.Fatalf("%s item changed at level %d", tc.name, level)
					}
					got, want = got[0].Items, want[0].Items
				}
				if len(got) != 0 {
					t.Fatalf("%s leaf has children", tc.name)
				}
			}
		})
	}
}

func TestLoadItemTreeIgnoresCyclesOutsideRoots(t *testing.T) {
	d := itemAttributeDB(t)
	mustExec(t, d, `INSERT INTO player_items (player_id, pid, sid, itemtype, count, attributes) VALUES
		(100, 3, 101, 1988, 1, x''), (100, 101, 102, 1988, 1, x''),
		(100, 103, 103, 1988, 1, x''), (100, 105, 104, 1988, 1, x''), (100, 104, 105, 1988, 1, x'')`)
	items, err := loadItems(d, "player_items", 100, func(pid int32) bool { return pid > 0 && pid < 11 })
	if err != nil {
		t.Fatal(err)
	}
	if len(items) != 1 || items[0].Slot != 3 || len(items[0].Items) != 1 || items[0].Items[0].Slot != 102 {
		t.Fatalf("unexpected item tree: %+v", items)
	}
}

var itemAttributeCases = []struct {
	name string
	data []byte
}{
	{"empty", []byte{}},
	{"truncated-text", []byte{6, 3, 0, 'x'}},
	{"unknown-attribute", []byte{0xff, 0, 0x80}},
}

func TestLoadItemAttributesEmptyAndMalformed(t *testing.T) {
	d := itemAttributeDB(t)
	for _, tc := range itemAttributeCases {
		t.Run(tc.name, func(t *testing.T) {
			checkLoadedItemAttributes(t, d, tc.data)
		})
	}
}

func FuzzLoadItemAttributes(f *testing.F) {
	d := itemAttributeDB(f)
	for _, tc := range itemAttributeCases {
		f.Add(tc.data)
	}
	f.Fuzz(func(t *testing.T, attrs []byte) {
		checkLoadedItemAttributes(t, d, attrs)
	})
}

func itemAttributeDB(t testing.TB) db.Source {
	t.Helper()
	d := dbtest.New(t)
	dbtest.AddAccount(t, d, dbtest.Account{ID: 10, Name: "AttrAccount"})
	dbtest.AddPlayer(t, d, dbtest.Player{ID: 100, Name: "AttrPlayer", AccountID: 10})
	return d
}

func checkLoadedItemAttributes(t *testing.T, d db.Source, attrs []byte) {
	t.Helper()
	tx, err := d.NewScope().Begin()
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if err := tx.Rollback(); err != nil {
			t.Error(err)
		}
	}()
	mustExec(t, tx, "INSERT INTO player_items (player_id, pid, sid, itemtype, count, attributes) VALUES (100, 3, 101, 1988, 1, ?)", blob(attrs))
	items, err := loadItems(tx, "player_items", 100, func(pid int32) bool { return pid > 0 && pid < 11 })
	if err != nil {
		t.Fatal(err)
	}
	if len(items) != 1 || items[0].Slot != 3 || items[0].ID != 1988 || !bytes.Equal(items[0].Attrs, attrs) {
		t.Fatalf("load changed item or attribute bytes (%d bytes supplied)", len(attrs))
	}
}
