// SPDX-License-Identifier: GPL-3.0-or-later

package otbm

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/bitebait/otz/internal/items"
	"github.com/bitebait/otz/internal/position"
)

type tb struct{ b []byte }

func esc(p []byte) []byte {
	var o []byte
	for _, c := range p {
		if c == 0xFD || c == 0xFE || c == 0xFF {
			o = append(o, 0xFD)
		}
		o = append(o, c)
	}
	return o
}

func (w *tb) open(typ byte, props ...byte) *tb {
	w.b = append(w.b, 0xFE, typ)
	w.b = append(w.b, esc(props)...)
	return w
}
func (w *tb) end() *tb { w.b = append(w.b, 0xFF); return w }

func u16(v uint16) []byte { return []byte{byte(v), byte(v >> 8)} }
func u32(v uint32) []byte { return []byte{byte(v), byte(v >> 8), byte(v >> 16), byte(v >> 24)} }
func cat(parts ...[]byte) []byte {
	var o []byte
	for _, p := range parts {
		o = append(o, p...)
	}
	return o
}

func rootHeader(version uint32, major, minor uint32) []byte {
	return cat(u32(version), u16(100), u16(200), u32(major), u32(minor))
}

func miniCatalog(t testing.TB) *items.Catalog {
	t.Helper()
	dir := t.TempDir()
	node := func(group byte, id uint16, flags uint32) []byte {
		p := cat(u32(flags), []byte{0x10, 2, 0}, u16(id), []byte{0x11, 2, 0}, u16(id))
		return cat([]byte{0xFE, group}, esc(p), []byte{0xFF})
	}
	root := cat(u32(0), []byte{0x01, 140, 0}, u32(3), u32(20), u32(1), make([]byte, 128))
	var b []byte
	b = append(b, 0, 0, 0, 0, 0xFE, 0)
	b = append(b, esc(root)...)
	b = append(b, node(1, 100, 0)...)
	b = append(b, node(0, 101, 1<<0)...)
	b = append(b, node(0, 102, 1<<6)...)
	b = append(b, node(2, 103, 1<<6|1<<5)...)
	b = append(b, node(1, 104, 0)...)
	b = append(b, node(14, 105, 0)...)
	b = append(b, node(0, 2640, 0)...)
	b = append(b, node(2, 6132, 0)...)
	b = append(b, 0xFF)
	otbP := filepath.Join(dir, "items.otb")
	if err := os.WriteFile(otbP, b, 0o600); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"items.xml", "randomization.xml"} {
		data, err := os.ReadFile(filepath.Join("testdata", name))
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, name), data, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	xmlP := filepath.Join(dir, "items.xml")
	c, _, err := items.Load(otbP, xmlP, items.Options{})
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func writeMap(t *testing.T, root *tb) string {
	t.Helper()
	b := append([]byte{0, 0, 0, 0}, root.b...)
	p := filepath.Join(t.TempDir(), "mini.otbm")
	if err := os.WriteFile(p, b, 0o600); err != nil {
		t.Fatal(err)
	}
	return p
}

func str(s string) []byte { return cat(u16(uint16(len(s))), []byte(s)) }

type rec struct {
	tiles        []string
	houseTiles   int
	err          error
	inspectItems func([]ItemData)
}

func (r *rec) Tile(pos position.Position, flags uint32, isHouse bool, houseID uint32, its []ItemData) error {
	if r.inspectItems != nil {
		r.inspectItems(its)
	}
	var ids []string
	for _, it := range its {
		s := fmt.Sprint(it.ID)
		if len(it.Children) > 0 {
			s += fmt.Sprint(len(it.Children))
		}
		if len(it.Props) > 0 {
			s += fmt.Sprintf("p%x", it.Props)
		}
		ids = append(ids, s)
	}
	house := "-"
	if isHouse {
		r.houseTiles++
		house = fmt.Sprint(houseID)
	}
	r.tiles = append(r.tiles, fmt.Sprintf("%d/%d/%d f%d h%s [%s]", pos.X, pos.Y, pos.Z, flags, house, strings.Join(ids, " ")))
	return r.err
}
func (r *rec) Town(id uint32, name string, p position.Position) error { return nil }
func (r *rec) Waypoint(name string, p position.Position) error        { return nil }

type validatingRec struct {
	rec
	checked []string
	accept  func(*ItemData) bool
}

func (r *validatingRec) ValidateItem(item *ItemData) bool {
	r.checked = append(r.checked, itemText(*item, 0, &digestSink{}))
	return r.accept(item)
}

func miniMap(version, major, minor uint32, mapAttrs []byte, areas func(m *tb)) *tb {
	w := &tb{}
	w.open(0, rootHeader(version, major, minor)...)
	w.open(NodeMapData, mapAttrs...)
	areas(w)
	w.end().end()
	return w
}

func area(w *tb, x, y uint16, z byte, tiles func(w *tb)) {
	w.open(NodeTileArea, cat(u16(x), u16(y), []byte{z})...)
	tiles(w)
	w.end()
}

func tileNode(w *tb, typ byte, dx, dy byte, props []byte, kids func(w *tb)) {
	w.open(typ, cat([]byte{dx, dy}, props)...)
	if kids != nil {
		kids(w)
	}
	w.end()
}

func itemN(w *tb, id uint16, attrs []byte, kids func(w *tb)) {
	w.open(NodeItem, cat(u16(id), attrs)...)
	if kids != nil {
		kids(w)
	}
	w.end()
}
