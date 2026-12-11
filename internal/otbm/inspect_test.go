// SPDX-License-Identifier: GPL-3.0-or-later

package otbm

import (
	"errors"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/bitebait/otz/internal/otb"
)

func TestInspectMapWithoutCatalog(t *testing.T) {
	attrs := cat([]byte{AttrDescription}, str("town"), []byte{AttrExtSpawnFile}, str("spawns.xml"), []byte{AttrExtHouseFile}, str("houses.xml"))
	m := miniMap(2, 3, 15, attrs, func(w *tb) {
		area(w, 10, 10, 7, func(w *tb) {
			tileNode(w, NodeTile, 0, 0, nil, func(w *tb) { itemN(w, 9999, nil, nil) })
		})
	})
	path := writeMap(t, m)
	hdr, err := Inspect(path, nil)
	if err != nil || hdr.Version != 2 || hdr.ItemsMajor != 3 || hdr.ItemsMinor != 15 ||
		!reflect.DeepEqual(hdr.Description, []string{"town"}) ||
		hdr.SpawnFile != filepath.Join(filepath.Dir(path), "spawns.xml") ||
		hdr.HouseFile != filepath.Join(filepath.Dir(path), "houses.xml") {
		t.Fatalf("header with no catalog: %+v, %v", hdr, err)
	}
	checked, err := Inspect(path, miniCatalog(t))
	var mapErr *MapError
	if !errors.As(err, &mapErr) || mapErr.Path != path || mapErr.Offset < 0 || !strings.Contains(mapErr.Msg, "Failed to create item") {
		t.Fatalf("catalog validation: %+v, %v", checked, err)
	}
	if !reflect.DeepEqual(checked, hdr) {
		t.Errorf("map header changed after item failure: %+v, want %+v", checked, hdr)
	}
}

func TestInspectMapReportsStructureWithoutCatalog(t *testing.T) {
	noAreas := func(*tb) {}
	for _, tc := range []struct {
		name, wantMessage string
		mapData           *tb
		binaryError       bool
	}{
		{"incomplete tree", "Could not open the file", &tb{b: []byte{otb.NodeStart, 0}}, true},
		{"unknown version", "Unknown OTBM version", miniMap(4, 3, 15, nil, noAreas), false},
		{"truncated attribute", "Invalid housefile tag", miniMap(2, 3, 15, []byte{AttrExtHouseFile, 2, 0, 'h'}, noAreas), false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			path := writeMap(t, tc.mapData)
			_, err := Inspect(path, nil)
			var mapErr *MapError
			var binaryErr *otb.Error
			if !errors.As(err, &mapErr) || mapErr.Path != path || !strings.Contains(mapErr.Msg, tc.wantMessage) ||
				errors.As(err, &binaryErr) != tc.binaryError {
				t.Fatalf("structural error: %v", err)
			}
		})
	}
}

func TestInspectMapMatchesLoad(t *testing.T) {
	m := miniMap(2, 3, 15, nil, func(w *tb) {
		area(w, 10, 10, 7, func(w *tb) {
			tileNode(w, NodeHouseTile, 0, 0, u32(7), func(w *tb) { itemN(w, 102, nil, nil) })
		})
	})
	path := writeMap(t, m)
	catalog := miniCatalog(t)
	want, err := Load(path, catalog, &rec{})
	if err != nil || len(want.Warnings) != 1 {
		t.Fatalf("Load: %+v, %v", want, err)
	}
	got, err := Inspect(path, catalog)
	if err != nil || !reflect.DeepEqual(got, want) {
		t.Errorf("Inspect: %+v, %v, want %+v", got, err, want)
	}
}
