// SPDX-License-Identifier: GPL-3.0-or-later

package world

import (
	"testing"

	"github.com/bitebait/otz/internal/items"
	"github.com/bitebait/otz/internal/otbm"
)

func TestHouseDoorLoadDescription(t *testing.T) {
	g, _ := newTestGame(t)
	doorID := find(t, g, "door", func(it *items.ItemType) bool { return it.IsDoor() })
	h := g.Houses.Get(1, true)
	h.SetStatic(HouseStatic{Name: "Harbor", Price: 0x80000000})
	h.AddDoor(pos(99, 100, 7), 9)
	const initial = "It belongs to house 'Harbor'. Nobody owns this house. It costs -2147483648 gold coins."
	var doors []*Item
	for i := uint8(0); i < 4; i++ {
		at := pos(100+uint16(i), 100, 7)
		if err := g.LoadTile(at, 0, h.ID(), []otbm.ItemData{{ID: doorID, Props: []byte{14, i + 1}}}); err != nil {
			t.Fatal(err)
		}
		door := g.Map.TileAt(at).Items()[0]
		if got := door.specialDescription(); got != initial {
			t.Errorf("load description: %q, expected %q", got, initial)
		}
		for _, prior := range doors {
			if got := prior.specialDescription(); got != "preserved description" {
				t.Errorf("load rerecorded previous door: %q", got)
			}
		}
		door.attrs.SetString("description", "preserved description")
		doors = append(doors, door)
	}
	h.SetStatic(HouseStatic{Name: "Nova", Price: 50})
	for _, door := range doors {
		if got := door.specialDescription(); got != "It belongs to house 'Nova'. Nobody owns this house. It costs 50 gold coins." {
			t.Errorf("description after change of the box: %q", got)
		}
	}
}
