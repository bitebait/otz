// SPDX-License-Identifier: GPL-3.0-or-later

package items

import "testing"

func TestResolveItemCreation(t *testing.T) {
	c := newCatalog(Options{})
	s := c.state()
	for _, id := range []uint16{2201, 2202, 2206, 2210, 2212, 2215, 2216, 2640, 6301} {
		s.set(&ItemType{ID: id}, uint32(id))
	}
	s.set(&ItemType{ID: 6132, Group: GroupContainer, Type: TypeContainer}, 6132)
	s.set(&ItemType{ID: 6300, Group: GroupDeprecated}, 6300)

	for _, tc := range []struct {
		id   uint16
		want ItemCreation
	}{
		{2201, ItemCreation{ID: 2201}},
		{2202, ItemCreation{ID: 2165, LegacyRemap: true}},
		{2206, ItemCreation{ID: 2169, LegacyRemap: true}},
		{2210, ItemCreation{ID: 2207, LegacyRemap: true}},
		{2212, ItemCreation{ID: 2209, LegacyRemap: true}},
		{2215, ItemCreation{ID: 2213, LegacyRemap: true}},
		{2216, ItemCreation{ID: 2214, LegacyRemap: true}},
		{2640, ItemCreation{ID: 6132, LegacyRemap: true}},
		{6132, ItemCreation{ID: 6132, Container: true}},
		{6301, ItemCreation{ID: 6300, LegacyRemap: true}},
	} {
		if got, ok := c.ResolveItemCreation(tc.id); !ok || got != tc.want {
			t.Errorf("source %d: creation = %+v, ok=%t, want %+v", tc.id, got, ok, tc.want)
		}
		if got, ok := c.CreateID(tc.id); !ok || got != tc.want.ID {
			t.Errorf("CreateID(%d) = %d, %t, want %d", tc.id, got, ok, tc.want.ID)
		}
	}
	for _, id := range []uint16{0, 2207, 6300} {
		if got, ok := c.ResolveItemCreation(id); ok || got != (ItemCreation{}) {
			t.Errorf("accepted invalid source %d: %+v", id, got)
		}
	}
	if _, ok := (&Catalog{}).ResolveItemCreation(2640); ok {
		t.Error("Empty catalog accepted a missing source ID")
	}

	for _, tc := range []struct {
		group     Group
		typ       Type
		container bool
	}{
		{GroupContainer, TypeDoor, true},
		{GroupNone, TypeDepot, true},
		{GroupNone, TypeDoor, false},
	} {
		s.set(&ItemType{ID: 2640, Group: tc.group, Type: tc.typ}, 2640)
		want := ItemCreation{ID: 2640, Container: tc.container}
		if got, ok := c.ResolveItemCreation(2640); !ok || got != want {
			t.Errorf("source group %d and type %d: creation = %+v, ok=%t, want %+v", tc.group, tc.typ, got, ok, want)
		}
	}
}
