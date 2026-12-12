// SPDX-License-Identifier: GPL-3.0-or-later

package otbm

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"hash"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/bitebait/otz/internal/items"
	"github.com/bitebait/otz/internal/otb"
	"github.com/bitebait/otz/internal/position"
)

const (
	refRoot  = "../../reference/3777"
	refData  = refRoot + "/data"
	mapPath  = refData + "/world/forgotten.otbm"
	itemsOTB = refData + "/items/items.otb"
	itemsXML = refData + "/items/items.xml"
)

func realCatalog(t testing.TB) *items.Catalog {
	t.Helper()
	if _, err := os.Stat(refRoot); os.IsNotExist(err) {
		t.Skip("reference/3777 is required for the original OTBM map")
	} else if err != nil {
		t.Fatal(err)
	}
	c, _, err := items.Load(itemsOTB, itemsXML, items.Options{SkipItemsVersion: true})
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func BenchmarkLoadRealMap(b *testing.B) {
	catalog := realCatalog(b)
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if _, err := Load(mapPath, catalog, discardMap{}); err != nil {
			b.Fatal(err)
		}
	}
}

type discardMap struct{}

func (discardMap) Tile(position.Position, uint32, bool, uint32, []ItemData) error { return nil }
func (discardMap) Town(uint32, string, position.Position) error                   { return nil }
func (discardMap) Waypoint(string, position.Position) error                       { return nil }

type digestSink struct {
	h                                       hash.Hash
	tiles, houseTiles, items, towns, waypts int
	houses                                  map[uint32]bool
	zs                                      map[uint16]int
	townList                                []string
	waypoints                               []string
	maxDepth                                int
}

func newDigestSink() *digestSink {
	return &digestSink{h: sha256.New(), houses: map[uint32]bool{}, zs: map[uint16]int{}}
}

func latin1(s string) string {
	var sb strings.Builder
	for i := 0; i < len(s); i++ {
		sb.WriteRune(rune(s[i]))
	}
	return sb.String()
}

func itemText(it ItemData, depth int, s *digestSink) string {
	if depth > s.maxDepth {
		s.maxDepth = depth
	}
	out := fmt.Sprintf("%d:%x", it.ID, it.Props)
	if len(it.Children) > 0 {
		parts := make([]string, len(it.Children))
		for i, c := range it.Children {
			parts[i] = itemText(c, depth+1, s)
		}
		out += "[" + strings.Join(parts, ";") + "]"
	}
	return out
}

func (s *digestSink) Tile(pos position.Position, flags uint32, isHouse bool, houseID uint32, its []ItemData) error {
	s.tiles++
	s.zs[pos.Z]++
	if isHouse {
		s.houseTiles++
		s.houses[houseID] = true
	}
	s.items += len(its)
	parts := make([]string, len(its))
	for i, it := range its {
		parts[i] = itemText(it, 0, s)
	}
	fmt.Fprintf(s.h, "%d,%d,%d,%d,%d|%s\n", pos.X, pos.Y, pos.Z, flags, houseID, strings.Join(parts, ","))
	return nil
}

func (s *digestSink) Town(id uint32, name string, temple position.Position) error {
	s.towns++
	s.townList = append(s.townList, fmt.Sprintf("%d %s %d,%d,%d", id, name, temple.X, temple.Y, temple.Z))
	fmt.Fprintf(s.h, "T%d,%s,%d,%d,%d\n", id, latin1(name), temple.X, temple.Y, temple.Z)
	return nil
}

func (s *digestSink) Waypoint(name string, pos position.Position) error {
	s.waypts++
	s.waypoints = append(s.waypoints, fmt.Sprintf("%s %d,%d,%d", name, pos.X, pos.Y, pos.Z))
	fmt.Fprintf(s.h, "W%s,%d,%d,%d\n", latin1(name), pos.X, pos.Y, pos.Z)
	return nil
}

func writeFacts(t *testing.T, c *items.Catalog, path string) {
	t.Helper()
	var sb strings.Builder
	b01 := func(b bool) int {
		if b {
			return 1
		}
		return 0
	}
	for id := 0; id < 65536; id++ {
		created, ok := c.ResolveItemCreation(uint16(id))
		if !ok {
			fmt.Fprintf(&sb, "%d 0 0 0 0 0\n", id)
			continue
		}
		it := c.Get(int32(created.ID))
		fmt.Fprintf(&sb, "%d 1 %d %d %d %d\n", id, created.ID, b01(it.IsGroundTile()), b01(it.Moveable), b01(created.Container))
	}
	if err := os.WriteFile(path, []byte(sb.String()), 0o600); err != nil {
		t.Fatal(err)
	}
}

const (
	wantTiles      = 392372
	wantHouseTiles = 3570
	wantHouses     = 110
	wantTowns      = 5
	wantWaypoints  = 1

	wantDigest = "809e2a3701554fd726eb2ad27f2f8c9f6e67975504560ea559902f267fff66e3"
)

func TestRealMap(t *testing.T) {
	cat := realCatalog(t)
	sink := newDigestSink()
	start := time.Now()
	hdr, err := Load(mapPath, cat, sink)
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("load of the map (%d tiles) with sink that generates SHA-256: %v", sink.tiles, time.Since(start))
	if hdr.Version != 2 || hdr.Width != 1000 || hdr.Height != 1000 || hdr.ItemsMajor != 3 || hdr.ItemsMinor != 15 {
		t.Errorf("header = %+v", hdr)
	}
	if len(hdr.Description) != 2 || hdr.Description[0] != "Saved with Remere's Map Editor 1.1.8" || hdr.Description[1] != "The Forgotten Server" {
		t.Errorf("description = %q", hdr.Description)
	}
	if hdr.SpawnFile != refData+"/world/forgotten-spawn.xml" || hdr.HouseFile != refData+"/world/forgotten-house.xml" {
		t.Errorf("files = %q %q", hdr.SpawnFile, hdr.HouseFile)
	}
	if sink.tiles != wantTiles || sink.houseTiles != wantHouseTiles || len(sink.houses) != wantHouses ||
		sink.towns != wantTowns || sink.waypts != wantWaypoints {
		t.Errorf("tiles=%d house=%d houses=%d towns=%d waypoints=%d", sink.tiles, sink.houseTiles, len(sink.houses), sink.towns, sink.waypts)
	}
	wantTownList := []string{"1 Trekolt 95,117,7", "2 Rhyves 159,387,6", "3 Varak 242,429,12", "4 Jorvik 496,172,7", "5 Saund 240,566,7"}
	if strings.Join(sink.townList, "|") != strings.Join(wantTownList, "|") {
		t.Errorf("cidades = %v", sink.townList)
	}
	if len(sink.waypoints) != 1 || sink.waypoints[0] != "Hello 1000,1000,7" {
		t.Errorf("waypoints = %v", sink.waypoints)
	}
	t.Logf("tiles=%d items=%d prof=%d warnings=%d z=%v", sink.tiles, sink.items, sink.maxDepth, len(hdr.Warnings), sink.zs)

	got := hex.EncodeToString(sink.h.Sum(nil))
	if python := python3Path(t.Context()); python != "" {
		facts := filepath.Join(t.TempDir(), "fatos.txt")
		writeFacts(t, cat, facts)
		out, err := exec.CommandContext(t.Context(), python, "-I", "testdata/oracle.py", mapPath, facts).Output()
		if err != nil {
			t.Fatalf("oracle: %v", err)
		}
		digest, summary := mapOracleOutput(string(out))
		if digest != got {
			t.Errorf("Go digest %q differs from Python digest %q\n%s", got, digest, summary)
		}
		t.Logf("oracle: %s", summary)
		if digest != wantDigest {
			t.Logf("oracle digest = %s, expected %s", digest, wantDigest)
		}
	}
	if got != wantDigest {
		t.Errorf("digest = %s, expected %s", got, wantDigest)
	}
}

func python3Path(ctx context.Context) string {
	return resolvePython3(func(name string) (string, []byte, error) {
		cmd := exec.CommandContext(ctx, name, "-I", "-c", "import sys; print(sys.version_info[0])")
		out, err := cmd.Output()
		return cmd.Path, out, err
	})
}

func resolvePython3(probe func(string) (string, []byte, error)) string {
	for _, name := range []string{"python3", "python"} {
		path, version, err := probe(name)
		if err == nil && strings.TrimSpace(string(version)) == "3" {
			return path
		}
	}
	return ""
}

func TestResolvePython3(t *testing.T) {
	for _, tc := range []struct {
		name, first, fallback, want string
	}{
		{"missing executables", "missing", "missing", ""},
		{"store launcher fails", "stub", "missing", ""},
		{"python 2 is rejected", "missing", "2", ""},
		{"silent launcher is rejected", "", "missing", ""},
		{"python3 is preferred", "3", "3", "bin/python3"},
		{"python alias is accepted", "missing", "3", "bin/python"},
		{"fallback after store launcher", "stub", "3", "bin/python"},
		{"fallback after python 2", "2", "3", "bin/python"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := resolvePython3(func(name string) (string, []byte, error) {
				version := tc.first
				if name == "python" {
					version = tc.fallback
				}
				switch version {
				case "missing":
					return "", nil, exec.ErrNotFound
				case "stub":
					return "bin/" + name, nil, errors.New("launcher failed")
				}
				return "bin/" + name, []byte(version + "\r\n"), nil
			})
			if got != tc.want {
				t.Fatalf("resolved interpreter = %q, want %q", got, tc.want)
			}
		})
	}
}

func mapOracleOutput(output string) (digest, summary string) {
	digest, summary, _ = strings.Cut(output, "\n")
	return strings.TrimSpace(digest), strings.TrimSpace(summary)
}

func TestMapOracleOutputAcrossLineEndings(t *testing.T) {
	for _, tc := range []struct{ name, separator string }{{"LF", "\n"}, {"CRLF", "\r\n"}} {
		t.Run(tc.name, func(t *testing.T) {
			digest, summary := mapOracleOutput(wantDigest + tc.separator + "{'tiles': 1}" + tc.separator)
			if digest != wantDigest || summary != "{'tiles': 1}" {
				t.Fatalf("digest %q, summary %q", digest, summary)
			}
		})
	}
}

func TestExternalMapDimensions(t *testing.T) {
	path := os.Getenv("OTZ_EXTERNAL_MAP_PATH")
	if path == "" {
		t.Skip("set OTZ_EXTERNAL_MAP_PATH to test an external OTBM file")
	}
	otbPath := os.Getenv("OTZ_EXTERNAL_ITEMS_OTB")
	if otbPath == "" {
		t.Skip("set OTZ_EXTERNAL_ITEMS_OTB to the item catalog for the external map")
	}
	xmlPath := filepath.Join(filepath.Dir(otbPath), "items.xml")
	if _, err := os.Stat(xmlPath); os.IsNotExist(err) {
		dir := t.TempDir()
		xmlPath = filepath.Join(dir, "items.xml")
		if err := os.WriteFile(xmlPath, []byte(`<items/>`), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	randPath := filepath.Join(filepath.Dir(xmlPath), "randomization.xml")
	if _, err := os.Stat(randPath); os.IsNotExist(err) {
		randPath = filepath.Join(t.TempDir(), "randomization.xml")
		if err := os.WriteFile(randPath, []byte(`<randomization/>`), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	catalog, _, err := items.Load(otbPath, xmlPath, items.Options{
		SkipItemsVersion:  true,
		RandomizationPath: randPath,
	})
	if err != nil {
		t.Fatal(err)
	}
	hdr, err := Load(path, catalog, discardMap{})
	if err != nil {
		t.Fatal(err)
	}
	if hdr.Width == 0 || hdr.Height == 0 {
		t.Fatalf("invalid map dimensions: %d x %d", hdr.Width, hdr.Height)
	}
	t.Logf("map dimensions: %d x %d", hdr.Width, hdr.Height)
}

func TestSyntheticMapNesting(t *testing.T) {
	const width, height = 65535, 65535
	m := (&tb{}).open(0, cat(u32(2), u16(width), u16(height), u32(3), u32(20))...)
	m.open(NodeMapData)
	area(m, 65280, 65280, 7, func(w *tb) {
		tileNode(w, NodeTile, 4, 9, nil, func(w *tb) {
			itemN(w, 103, nil, func(w *tb) {
				itemN(w, 103, nil, func(w *tb) {
					itemN(w, 102, []byte{0x0F, 5}, nil)
				})
				itemN(w, 101, nil, nil)
			})
		})
	})
	m.end().end()

	sink := &rec{inspectItems: func(its []ItemData) {
		if len(its) != 1 {
			t.Fatalf("got %d tile items, want 1", len(its))
		}
		if got, want := itemText(its[0], 0, &digestSink{}), "103:[103:[102:0f05];101:]"; got != want {
			t.Errorf("item tree = %s, want %s", got, want)
		}
	}}
	hdr, err := Load(writeMap(t, m), miniCatalog(t), sink)
	if err != nil {
		t.Fatal(err)
	}
	if hdr.Width != width || hdr.Height != height {
		t.Errorf("map dimensions = %d x %d, want %d x %d", hdr.Width, hdr.Height, width, height)
	}
	if len(sink.tiles) != 1 || sink.tiles[0] != "65284/65289/7 f0 h- [1032]" {
		t.Errorf("unexpected tiles: %v", sink.tiles)
	}
}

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
	_ = os.WriteFile(otbP, b, 0o600)
	xmlP := filepath.Join(dir, "items.xml")
	_ = os.WriteFile(xmlP, []byte(`<items><item id="101" name="wall"/><item id="102" name="box"/></items>`), 0o600)
	_ = os.WriteFile(filepath.Join(dir, "randomization.xml"), []byte(`<randomization/>`), 0o600)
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

func TestTileOrderAndFilters(t *testing.T) {
	c := miniCatalog(t)
	attrItem := func(id uint16) []byte { return cat([]byte{AttrItem}, u16(id)) }
	flags := func(f uint32) []byte { return cat([]byte{AttrTileFlags}, u32(f)) }
	house := func(id uint32) []byte { return u32(id) }

	m := miniMap(2, 3, 15, nil, func(w *tb) {
		area(w, 100, 200, 7, func(w *tb) {

			tileNode(w, NodeTile, 0, 0, cat(attrItem(100), attrItem(101), attrItem(102)), nil)

			tileNode(w, NodeTile, 1, 0, cat(attrItem(104), attrItem(100)), nil)

			tileNode(w, NodeTile, 2, 0, cat(attrItem(101), attrItem(100)), nil)

			tileNode(w, NodeTile, 3, 0, flags(1|4|8|32|2), nil)

			tileNode(w, NodeTile, 4, 0, flags(4|16), nil)

			tileNode(w, NodeHouseTile, 5, 0, cat(house(7), flags(32), attrItem(102), attrItem(101), attrItem(100)), nil)

			tileNode(w, NodeTile, 6, 0, nil, func(w *tb) {
				itemN(w, 100, nil, nil)
				itemN(w, 103, []byte{0xFE, 0xFD, 0xFF}, func(w *tb) {
					itemN(w, 102, []byte{0x0F, 5}, nil)
					itemN(w, 101, nil, nil)
				})
				itemN(w, 101, nil, func(w *tb) { itemN(w, 102, nil, nil) })
			})
			tileNode(w, NodeHouseTile, 7, 0, cat(house(0), attrItem(100), attrItem(101), attrItem(102)), nil)
			tileNode(w, NodeHouseTile, 8, 0, cat(house(0xffffffff), attrItem(100), attrItem(101), attrItem(102)), nil)
		})
	})
	var r rec
	hdr, err := Load(writeMap(t, m), c, &r)
	if err != nil {
		t.Fatal(err)
	}
	want := []string{
		"100/200/7 f0 h- [100 101 102]",
		"101/200/7 f0 h- [100]",
		"102/200/7 f0 h- [101 100]",
		"103/200/7 f41 h- []",
		"104/200/7 f4 h- []",
		"105/200/7 f32 h7 [101 100]",
		"106/200/7 f0 h- [100 1032pfefdff 101]",
		"107/200/7 f0 h0 [100 101]",
		"108/200/7 f0 h4294967295 [100 101]",
	}
	if strings.Join(r.tiles, "\n") != strings.Join(want, "\n") {
		t.Errorf("tiles:\n%s\nexpected:\n%s", strings.Join(r.tiles, "\n"), strings.Join(want, "\n"))
	}
	if r.houseTiles != 3 {
		t.Errorf("tiles of house = %d, expected 3", r.houseTiles)
	}
	wantW := []string{
		"[x:105, y:200, z:7] House tile flagged as refreshing!",
		"[Warning - IOMap::loadMap] Movable item in house: 7, item type: 102, at position 105/200/7",
		"[Warning - IOMap::loadMap] Movable item in house: 0, item type: 102, at position 107/200/7",
		"[Warning - IOMap::loadMap] Movable item in house: 4294967295, item type: 102, at position 108/200/7",
	}

	if strings.Join(hdr.Warnings, "\n") != strings.Join(wantW, "\n") {
		t.Errorf("warnings:\n%s", strings.Join(hdr.Warnings, "\n"))
	}
}

func TestMapValidatesDiscardableItems(t *testing.T) {
	c := miniCatalog(t)
	attack := []byte{33, 5, 0, 0, 0}
	truncated := attack[:2]
	child := func(props []byte) func(*tb) {
		return func(w *tb) { itemN(w, 102, props, nil) }
	}
	for _, tc := range []struct {
		name      string
		id        uint16
		house     bool
		props     []byte
		kids      func(*tb)
		accept    bool
		validated string
	}{
		{"valid moveable item", 102, true, attack, nil, true, "102:2105000000"},
		{"truncated moveable item attribute", 102, true, truncated, nil, false, "102:2105"},
		{"valid moveable container", 103, true, attack, child(attack), true, "103:2105000000[102:2105000000]"},
		{"truncated child attribute", 103, true, nil, child(truncated), false, "103:[102:2105]"},
		{"invalid node inside container", 103, true, attack, func(w *tb) { w.open(NodeTile).end() }, false, ""},
		{"valid replacement ground tile", 100, false, attack, nil, true, "100:2105000000"},
		{"truncated replacement ground attribute", 100, false, truncated, nil, false, "100:2105"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			typ, props := byte(NodeTile), []byte(nil)
			if tc.house {
				typ, props = NodeHouseTile, u32(7)
			}
			var itemOffset int
			m := miniMap(2, 3, 15, nil, func(w *tb) {
				area(w, 10, 10, 7, func(w *tb) {
					tileNode(w, typ, 0, 0, props, func(w *tb) {
						itemOffset = 4 + len(w.b)
						itemN(w, tc.id, tc.props, tc.kids)
						if !tc.house {
							itemN(w, 104, nil, nil)
						}
						itemN(w, 101, nil, nil)
					})
				})
			})
			r := &validatingRec{accept: func(*ItemData) bool { return tc.accept }}
			hdr, err := Load(writeMap(t, m), c, r)
			if got := strings.Join(r.checked, "\n"); got != tc.validated {
				t.Errorf("validation received %q, expected %q", got, tc.validated)
			}
			if !tc.accept {
				var me *MapError
				want := fmt.Sprintf("[x:10, y:10, z:7] Failed to load item %d.", tc.id)
				if !errors.As(err, &me) || me.Msg != want || me.Offset != itemOffset {
					t.Errorf("error: %v, expected %q at byte %d", err, want, itemOffset)
				}
				if len(r.tiles) != 0 || len(hdr.Warnings) != 0 {
					t.Errorf("load published tile %v or warning %v after error", r.tiles, hdr.Warnings)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			wantTile := "10/10/7 f0 h- [104 101]"
			wantWarn := ""
			if tc.house {
				wantTile = "10/10/7 f0 h7 [101]"
				wantWarn = fmt.Sprintf("[Warning - IOMap::loadMap] Movable item in house: 7, item type: %d, pos 10/10/7", tc.id)
			}
			if got := strings.Join(r.tiles, "\n"); got != wantTile {
				t.Errorf("tile: %q, expected %q", got, wantTile)
			}
			if got := strings.Join(hdr.Warnings, "\n"); got != wantWarn {
				t.Errorf("warnings: %q, expected %q", got, wantWarn)
			}
		})
	}
}

func TestMapValidatesItemNodesInFileOrder(t *testing.T) {
	c := miniCatalog(t)
	validAttack := []byte{33, 1, 0, 0, 0}
	shortAttack := validAttack[:2]
	for _, tc := range []struct {
		name        string
		bagFirst    bool
		childAttack []byte
		checked     string
		warnings    string
	}{
		{"invalid wall before invalid bag", false, shortAttack, "101:2101", ""},
		{"invalid wall before valid bag", false, validAttack, "101:2101", ""},
		{"valid bag before invalid wall", true, validAttack, "103:[102:2101000000]\n101:2101",
			"[Warning - IOMap::loadMap] Movable item in house: 7, item type: 103, pos 10/10/7"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			bag := func(w *tb) {
				itemN(w, 103, nil, func(w *tb) { itemN(w, 102, tc.childAttack, nil) })
			}
			var wallOffset int
			m := miniMap(2, 3, 15, nil, func(w *tb) {
				area(w, 10, 10, 7, func(w *tb) {
					tileNode(w, NodeHouseTile, 0, 0, u32(7), func(w *tb) {
						if tc.bagFirst {
							bag(w)
						}
						wallOffset = 4 + len(w.b)
						itemN(w, 101, shortAttack, nil)
						if !tc.bagFirst {
							bag(w)
						}
					})
				})
			})
			r := &validatingRec{accept: func(item *ItemData) bool {
				return item.ID == 103 && len(item.Children[0].Props) == len(validAttack)
			}}
			hdr, err := Load(writeMap(t, m), c, r)
			var me *MapError
			const want = "[x:10, y:10, z:7] Failed to load item 101."
			if !errors.As(err, &me) || me.Msg != want || me.Offset != wallOffset {
				t.Errorf("error: %v, expected %q at byte %d", err, want, wallOffset)
			}
			if got := strings.Join(r.checked, "\n"); got != tc.checked {
				t.Errorf("validation received %q, expected %q", got, tc.checked)
			}
			if got := strings.Join(hdr.Warnings, "\n"); got != tc.warnings || len(r.tiles) != 0 {
				t.Errorf("warnings %q, expected %q, tiles %v", got, tc.warnings, r.tiles)
			}
		})
	}
}

func TestMapLegacyRemapKeepsPlainItem(t *testing.T) {
	c := miniCatalog(t)
	attack := []byte{33, 5, 0, 0, 0}
	wrongChild := func(w *tb) { w.open(NodeTile).end() }
	makeMap := func(props []byte, kids func(*tb)) *tb {
		return miniMap(2, 3, 15, nil, func(w *tb) {
			area(w, 10, 10, 7, func(w *tb) {
				tileNode(w, NodeTile, 0, 0, props, kids)
			})
		})
	}
	m := makeMap(cat([]byte{AttrItem}, u16(2640)), func(w *tb) {
		itemN(w, 2640, attack, wrongChild)
		itemN(w, 6132, nil, func(w *tb) { itemN(w, 102, nil, nil) })
		itemN(w, 103, nil, func(w *tb) { itemN(w, 2640, attack, wrongChild) })
	})
	r := &validatingRec{accept: func(*ItemData) bool { return true }}
	r.inspectItems = func(items []ItemData) {
		want := [...]bool{true, true, false, false}
		if len(items) != len(want) {
			t.Fatalf("tile contains %d items, expected %d", len(items), len(want))
		}
		for i, item := range items {
			if item.LegacyRemap != want[i] {
				t.Errorf("item %d (ID %d): LegacyRemap=%t, expected %t", i, item.ID, item.LegacyRemap, want[i])
			}
		}
		ordinary, remapped := items[2].Children, items[3].Children
		if len(ordinary) != 1 || ordinary[0].LegacyRemap || len(remapped) != 1 || !remapped[0].LegacyRemap {
			t.Errorf("marks on the children: direct=%+v, remapped=%+v", ordinary, remapped)
		}
	}
	if _, err := Load(writeMap(t, m), c, r); err != nil {
		t.Fatal(err)
	}
	const wantTile = "10/10/7 f0 h- [6132 6132p2105000000 61321 1031]"
	if got := strings.Join(r.tiles, "\n"); got != wantTile {
		t.Errorf("tile: %q, expected %q", got, wantTile)
	}
	const wantChecked = "6132:2105000000\n6132:[102:]\n103:[6132:2105000000]"
	if got := strings.Join(r.checked, "\n"); got != wantChecked {
		t.Errorf("validation: %q, expected %q", got, wantChecked)
	}

	m = makeMap(nil, func(w *tb) { itemN(w, 6132, nil, wrongChild) })
	r = &validatingRec{accept: func(*ItemData) bool { return true }}
	_, err := Load(writeMap(t, m), c, r)
	var me *MapError
	const wantError = "[x:10, y:10, z:7] Failed to load item 6132."
	if !errors.As(err, &me) || me.Msg != wantError || len(r.tiles) != 0 {
		t.Errorf("direct container: error=%v, tiles=%v, expected %q without a tile", err, r.tiles, wantError)
	}
}

func TestMapErrors(t *testing.T) {
	c := miniCatalog(t)
	okArea := func(tile func(w *tb)) func(w *tb) {
		return func(w *tb) { area(w, 10, 10, 7, tile) }
	}
	cases := []struct {
		name            string
		m               *tb
		want            string
		catalogRequired bool
	}{
		{"version 0", miniMap(0, 3, 15, nil, func(w *tb) {}), "This map needs to be upgraded", false},
		{"version 4", miniMap(4, 3, 15, nil, func(w *tb) {}), "Unknown OTBM version detected.", false},
		{"items major 2", miniMap(2, 2, 15, nil, func(w *tb) {}), "This map needs to be upgraded", false},
		{"items major 4", miniMap(2, 4, 15, nil, func(w *tb) {}), "an upgraded items.otb is required.", true},
		{"items minor 7", miniMap(2, 3, 7, nil, func(w *tb) {}), "This map needs an updated items.otb.", false},
		{"unknown header", miniMap(2, 3, 15, []byte{99}, func(w *tb) {}), "Unknown header node.", false},
		{"truncated description", miniMap(2, 3, 15, []byte{AttrDescription, 9, 0, 'a'}, func(w *tb) {}), "Invalid description tag.", false},
		{"unknown map node", miniMap(2, 3, 15, nil, func(w *tb) { w.open(NodeMonster).end() }), "Unknown map node.", false},
		{"waypoints in v1", miniMap(1, 3, 15, nil, func(w *tb) { w.open(NodeWaypoints).end() }), "Unknown map node.", false},
		{"truncated tile area", miniMap(2, 3, 15, nil, func(w *tb) { w.open(NodeTileArea).end() }), "Invalid map node.", false},
		{"truncated tile position", miniMap(2, 3, 15, nil, okArea(func(w *tb) { w.open(NodeTile, 0).end() })), "Could not read tile position.", false},
		{"truncated inline item", miniMap(2, 3, 15, nil, okArea(func(w *tb) {
			tileNode(w, NodeTile, 0, 0, []byte{AttrItem, 1}, nil)
		})), "[x:10, y:10, z:7] Failed to create item.", false},
		{"truncated item node", miniMap(2, 3, 15, nil, okArea(func(w *tb) {
			tileNode(w, NodeTile, 0, 0, nil, func(w *tb) { w.open(NodeItem, 1).end() })
		})), "[x:10, y:10, z:7] Failed to create item.", false},
		{"unknown tile", miniMap(2, 3, 15, nil, okArea(func(w *tb) { w.open(NodeItem).end() })), "Unknown tile node.", false},
		{"unknown tile attribute", miniMap(2, 3, 15, nil, okArea(func(w *tb) { tileNode(w, NodeTile, 0, 0, []byte{77}, nil) })), "[x:10, y:10, z:7] Unknown tile attribute.", false},
		{"truncated flags", miniMap(2, 3, 15, nil, okArea(func(w *tb) { tileNode(w, NodeTile, 1, 2, []byte{AttrTileFlags, 1}, nil) })), "[x:11, y:12, z:7] Failed to read tile flags.", false},
		{"obsolete inline item", miniMap(2, 3, 15, nil, okArea(func(w *tb) {
			tileNode(w, NodeTile, 0, 0, cat([]byte{AttrItem}, u16(105)), nil)
		})), "[x:10, y:10, z:7] Failed to create item.", true},
		{"unknown item", miniMap(2, 3, 15, nil, okArea(func(w *tb) {
			tileNode(w, NodeTile, 0, 0, nil, func(w *tb) { itemN(w, 9999, nil, nil) })
		})), "[x:10, y:10, z:7] Failed to create item.", true},
		{"invalid container child", miniMap(2, 3, 15, nil, okArea(func(w *tb) {
			tileNode(w, NodeTile, 0, 0, nil, func(w *tb) { itemN(w, 103, nil, func(w *tb) { w.open(NodeTile).end() }) })
		})), "[x:10, y:10, z:7] Failed to load item 103.", true},
		{"house without ID", miniMap(2, 3, 15, nil, okArea(func(w *tb) { tileNode(w, NodeHouseTile, 0, 0, []byte{1}, nil) })), "[x:10, y:10, z:7] Could not read house id.", false},
		{"truncated town", miniMap(2, 3, 15, nil, func(w *tb) { w.open(NodeTowns).open(NodeTown, u32(1)...).end().end() }), "Could not read town name.", false},
		{"truncated waypoint", miniMap(2, 3, 15, nil, func(w *tb) { w.open(NodeWaypoints).open(NodeWaypoint, str("x")...).end().end() }), "Could not read waypoint coordinates.", false},
	}
	for _, cs := range cases {
		t.Run(cs.name, func(t *testing.T) {
			path := writeMap(t, cs.m)
			_, err := Load(path, c, &rec{})
			var me *MapError
			if err == nil || !errors.As(err, &me) || !strings.Contains(me.Msg, cs.want) {
				t.Errorf("%s: %v (expected %q)", cs.name, err, cs.want)
			}
			var wantInspectErr error
			if !cs.catalogRequired {
				wantInspectErr = err
			}
			if _, err := Inspect(path, nil); !reflect.DeepEqual(err, wantInspectErr) {
				t.Errorf("Inspect without catalog: %v (expected %v)", err, wantInspectErr)
			}
		})
	}

	m := miniMap(2, 3, 15, nil, okArea(func(w *tb) { tileNode(w, NodeTile, 0, 0, nil, func(w *tb) { itemN(w, 102, nil, nil) }) }))
	_, err := Load(writeMap(t, m), c, &rec{err: &ItemError{ID: 102}})
	var me *MapError
	if !errors.As(err, &me) || me.Msg != "[x:10, y:10, z:7] Failed to load item 102." || me.Offset <= 0 {
		t.Errorf("ItemError: %v", err)
	}
	boom := errors.New("boom")
	_, err = Load(writeMap(t, m), c, &rec{err: boom})
	if !errors.Is(err, boom) {
		t.Errorf("error of the sink not preserved: %v", err)
	}

	_, err = Load(filepath.Join(t.TempDir(), "nao.otbm"), c, &rec{})
	if !errors.As(err, &me) || !strings.HasPrefix(me.Msg, "Could not open the file ") {
		t.Errorf("missing: %v", err)
	}
}

func TestMapItemsMinorDiagnostics(t *testing.T) {
	c := miniCatalog(t)
	const highMinor uint32 = 0x80000000
	const discardWarnings = "[Warning - IOMap::loadMap] Movable item in house: 7, item type: 102, pos 10/10/7\n" +
		"[Warning - IOMap::loadMap] Movable item in house: 7, item type: 103, pos 10/10/7"
	for _, tc := range []struct {
		name     string
		minor    uint32
		badItem  bool
		wantErr  string
		warnings string
	}{
		{"minor version newer than the catalog", highMinor, false, "", discardWarnings},
		{"minor version newer than the catalog with an invalid item", highMinor, true, "[x:10, y:10, z:7] Failed to load item 101.", discardWarnings},
		{"minor version below 8", 7, true, "This map needs an updated items.otb.", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m := miniMap(2, 3, tc.minor, nil, func(w *tb) {
				area(w, 10, 10, 7, func(w *tb) {
					tileNode(w, NodeHouseTile, 0, 0, u32(7), func(w *tb) {
						itemN(w, 102, nil, nil)
						itemN(w, 103, nil, nil)
						if tc.badItem {
							itemN(w, 101, []byte{33, 1}, nil)
						}
					})
				})
			})
			r := &validatingRec{accept: func(*ItemData) bool { return false }}
			h, err := Load(writeMap(t, m), c, r)
			var me *MapError
			if tc.wantErr == "" {
				if err != nil || len(r.tiles) != 1 {
					t.Errorf("success: error %v, tiles %v", err, r.tiles)
				}
			} else if !errors.As(err, &me) || me.Msg != tc.wantErr || len(r.tiles) != 0 {
				t.Errorf("error %v, expected %q, tiles %v", err, tc.wantErr, r.tiles)
			}
			if got := strings.Join(h.Warnings, "\n"); got != tc.warnings || h.ItemsMinor != tc.minor {
				t.Errorf("warnings %q, expected %q, minor %d, expected %d", got, tc.warnings, h.ItemsMinor, tc.minor)
			}
		})
	}
}

func TestDefaultFileNamesAndMapDir(t *testing.T) {
	if DefaultSpawnFile("forgotten.otbm") != "forgotten.otbm-spawn.xml" || DefaultHouseFile("x") != "x-house.xml" {
		t.Error("default names")
	}
	if mapDir("a/b/c.otbm") != "a/b/" || mapDir("c.otbm") != "" {
		t.Error("mapDir")
	}
	if path := filepath.Join("a", "b", "c.otbm"); mapDir(path) != filepath.Join("a", "b")+string(filepath.Separator) {
		t.Errorf("mapDir(%q) = %q", path, mapDir(path))
	}
}

func FuzzPreparedOTBM(f *testing.F) {
	catalog := miniCatalog(f)
	m, _ := nestedItemMap(2)
	seed := cat(make([]byte, 4), m.b)
	f.Add(seed)
	f.Add(seed[:len(seed)-1])
	m = miniMap(2, 3, 20, nil, func(w *tb) {
		area(w, 10, 10, 7, func(w *tb) {
			tileNode(w, NodeTile, 0, 0, nil, func(w *tb) {
				w.open(NodeItem, u16(103)...).end()
			})
		})
		town := cat(u32(1), str("town\xfd"), u16(10), u16(10), []byte{7})
		w.open(NodeTowns).open(NodeTown, town...).end().end()
	})
	f.Add(cat(make([]byte, 4), m.b))

	f.Fuzz(func(t *testing.T, data []byte) {
		if len(data) > 2048 {
			t.Skip()
		}
		path := filepath.Join(t.TempDir(), "map.otbm")
		if err := os.WriteFile(path, data, 0o600); err != nil {
			t.Fatal(err)
		}
		direct := newDigestSink()
		want, directErr := Load(path, catalog, direct)
		prepared, err := PrepareMap(path)
		if err != nil {
			var mapErr *MapError
			var otbErr *otb.Error
			if !errors.As(directErr, &mapErr) || !errors.As(err, &otbErr) || otbErr.Path != path || !reflect.DeepEqual(mapErr.Err, err) {
				t.Fatalf("PrepareMap and Load disagree on invalid input: %v, %v", err, directErr)
			}
			return
		}
		for range 2 {
			sink := newDigestSink()
			got, err := prepared.Load(path, catalog, sink)
			if !reflect.DeepEqual(got, want) || !reflect.DeepEqual(err, directErr) ||
				!bytes.Equal(sink.h.Sum(nil), direct.h.Sum(nil)) || sink.tiles != direct.tiles ||
				sink.items != direct.items || sink.towns != direct.towns || sink.waypts != direct.waypts {
				t.Fatalf("prepared map differs from direct load: %+v, %v vs %+v, %v", got, err, want, directErr)
			}
		}
	})
}
