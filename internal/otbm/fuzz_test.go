// SPDX-License-Identifier: GPL-3.0-or-later

package otbm

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"github.com/bitebait/otz/internal/otb"
)

func nestedItemMap(depth int) (*tb, int) {
	var deepestOffset int
	m := miniMap(2, 3, 20, nil, func(w *tb) {
		area(w, 10, 10, 7, func(w *tb) {
			tileNode(w, NodeTile, 0, 0, nil, func(w *tb) {
				for range depth {
					deepestOffset = 4 + len(w.b)
					w.open(NodeItem, u16(103)...)
				}
				for range depth {
					w.end()
				}
			})
		})
	})
	return m, deepestOffset
}

func TestItemNestingLimit(t *testing.T) {
	catalog := miniCatalog(t)
	accepted, _ := nestedItemMap(maxItemDepth)
	sink := &rec{inspectItems: func(items []ItemData) {
		depth := 0
		for len(items) == 1 {
			depth++
			items = items[0].Children
		}
		if depth != maxItemDepth || len(items) != 0 {
			t.Fatalf("expected one chain of %d items, got depth %d", maxItemDepth, depth)
		}
	}}
	if _, err := Load(writeMap(t, accepted), catalog, sink); err != nil || len(sink.tiles) != 1 {
		t.Fatalf("expected one tile at the nesting limit, got %v, %v", sink.tiles, err)
	}

	rejected, offset := nestedItemMap(maxItemDepth + 1)
	path := writeMap(t, rejected)
	sink = &rec{}
	_, err := Load(path, catalog, sink)
	var format *MapError
	want := fmt.Sprintf("Item nesting exceeds %d levels.", maxItemDepth)
	if !errors.As(err, &format) || format.Path != path || format.Offset != offset || format.Msg != want || len(sink.tiles) != 0 {
		t.Fatalf("expected %q at offset %d before emitting the tile, got %v, %v", want, offset, err, sink.tiles)
	}
}

func FuzzOTBMLoad(f *testing.F) {
	catalog := miniCatalog(f)
	m, _ := nestedItemMap(2)
	seed := cat(make([]byte, 4), m.b)
	f.Add(seed)
	f.Add(seed[:10])
	f.Add(seed[:len(seed)-1])
	bad := miniMap(2, 3, 20, nil, func(w *tb) {
		area(w, 10, 10, 7, func(w *tb) {
			tileNode(w, NodeTile, 0, 0, []byte{AttrTileFlags, otb.EscapeChar}, nil)
		})
	})
	f.Add(cat(make([]byte, 4), bad.b))
	f.Fuzz(func(t *testing.T, data []byte) {
		if len(data) > 8<<10 {
			t.Skip()
		}
		path := filepath.Join(t.TempDir(), "fuzz.otbm")
		if err := os.WriteFile(path, data, 0o600); err != nil {
			t.Fatal(err)
		}
		if _, err := Load(path, catalog, discardMap{}); err != nil {
			var format *MapError
			if !errors.As(err, &format) || format.Path != path || format.Msg == "" {
				t.Fatalf("expected an OTBM diagnostic, got %v", err)
			}
		}
	})
}
