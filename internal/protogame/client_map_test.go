// SPDX-License-Identifier: GPL-3.0-or-later

package protogame

import (
	"crypto/sha256"
	"fmt"
	"slices"
	"testing"

	"github.com/bitebait/otz/internal/datapack"
	"github.com/bitebait/otz/internal/netmsg"
	"github.com/bitebait/otz/internal/otbm"
	"github.com/bitebait/otz/internal/position"
	"github.com/bitebait/otz/internal/world"
)

func newRatMapGame(tb testing.TB) (*world.Game, uint16) {
	tb.Helper()
	cat := realCatalog(tb)
	ground, _, _ := pickTypes(tb, cat)
	g := world.NewGame(cat, nil)
	var ok bool
	g.Monsters, _, ok = g.Monsters.LoadMonster("../../reference/3777/data/monster/Rats/rat.xml", "Rat", cat, datapack.MonsterOptions{})
	if !ok {
		tb.Fatal("load Rat")
	}
	return g, ground.ID
}

func newMapDescriptionSession(tb testing.TB) (*Session, position.Position) {
	tb.Helper()
	g, ground := newRatMapGame(tb)
	pos := position.New(100, 200, 7)
	for x := uint16(92); x < 110; x++ {
		for y := uint16(194); y < 208; y++ {
			at := position.New(x, y, pos.Z)
			if err := g.LoadTile(at, 0, 0, []otbm.ItemData{{ID: ground}}); err != nil {
				tb.Fatal(err)
			}
			if (x+y)%10 == 0 {
				if _, result := g.CreateMonster("Rat", at, false, true); result != world.MonsterPlaced {
					tb.Fatalf("place Rat at %v: %v", at, result)
				}
			}
		}
	}
	return &Session{d: &Deps{Game: g}, player: &world.Player{}}, pos
}

func BenchmarkMap_Description64(b *testing.B) {
	s, pos := newMapDescriptionSession(b)
	m := netmsg.GetOutputMessage()
	defer m.Release()
	s.putAddMapDescription(m, pos, pos) // Warm the session's known-creature list.
	if len(s.known) == 0 {
		b.Fatal("no creatures encoded")
	}
	for b.Loop() {
		m.Free()
		s.putAddMapDescription(m, pos, pos)
	}
}

func TestMap_Description64Wire(t *testing.T) {
	s, pos := newMapDescriptionSession(t)
	m := netmsg.GetOutputMessage()
	defer m.Release()
	for _, tc := range []struct {
		name string
		want string
	}{
		{"cold", "fa23edfc37a007c2b1131afedb9f45782310092faf7fa691ccb16efb08a0849b"},
		{"known", "c912c9e4031e292fa773b4db66db7a78437c287d67b84fe19b3cea1488a08c33"},
	} {
		m.Free()
		s.putAddMapDescription(m, pos, pos)
		if got := fmt.Sprintf("%x", sha256.Sum256(m.Payload())); got != tc.want {
			t.Errorf("%s map payload SHA-256: %s, want %s", tc.name, got, tc.want)
		}
	}
}

type mapWireEntry struct {
	index int
	items int
}

func putExpectedMapContents(m *netmsg.OutputMessage, size int, entries []mapWireEntry) {
	putGap := func(tiles int) {
		for range tiles / 256 {
			m.PutU16(0xFFFF)
		}
		if tail := tiles % 256; tail > 0 {
			m.PutU8(uint8(tail - 1))
			m.PutU8(0xFF)
		}
	}
	previous := 0
	for _, entry := range entries {
		putGap(entry.index - previous)
		for range entry.items {
			m.PutU16(100)
		}
		previous = entry.index
	}
	putGap(size - previous)
}

func TestMapWireAcrossChunkBoundaries(t *testing.T) {
	for _, tc := range []struct {
		name string
		edge uint16
	}{
		{"adjacent chunks", 32},
		{"coordinate wrap", 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			g := world.NewGame(shopCatalog(t), nil)
			s := &Session{d: &Deps{Game: g}}
			x, y := tc.edge, tc.edge
			at := position.New(x, y, 7)
			var items [9]otbm.ItemData
			for i := range items {
				items[i].ID = 100
			}
			for i, pos := range []position.Position{
				{X: x - 1, Y: y - 1, Z: 7}, {X: x - 1, Y: y, Z: 7},
				{X: x, Y: y - 1, Z: 7}, at,
				{X: x - 1, Y: y - 6, Z: 7}, {X: x, Y: y - 6, Z: 7},
				{X: x - 8, Y: y - 1, Z: 7}, {X: x - 8, Y: y, Z: 7},
				{X: x, Y: y, Z: 5},
			} {
				if err := g.LoadTile(pos, 0, 0, items[:i+1]); err != nil {
					t.Fatal(err)
				}
			}
			description := []mapWireEntry{
				{5, 7}, {6, 8}, {98, 5}, {103, 1}, {104, 2}, {112, 6}, {117, 3}, {118, 4},
			}
			// Floor 6 is filled in the viewport shifted one tile from floor 7.
			for i := range 18 * 14 {
				pos := position.New(x-7+uint16(i/14), y-5+uint16(i%14), 6)
				if err := g.LoadTile(pos, 0, 0, items[:1]); err != nil {
					t.Fatal(err)
				}
				description = append(description, mapWireEntry{index: 18*14 + i, items: 1})
			}
			description = append(description, mapWireEntry{592, 9})

			got, want := netmsg.GetOutputMessage(), netmsg.GetOutputMessage()
			defer got.Release()
			defer want.Release()
			check := func(packet string) {
				t.Helper()
				if !slices.Equal(got.Payload(), want.Payload()) {
					t.Errorf("%s frame = %x, want %x", packet, got.Payload(), want.Payload())
				}
				got.Free()
				want.Free()
			}

			s.putAddMapDescription(got, at, at)
			want.PutU8(0x64)
			want.PutPosition(at)
			putExpectedMapContents(want, 8*18*14, description)
			check("map description")

			old := position.New(x+1, y+1, 7)
			s.putSelfMove(got, at, at, old, 1, false)
			want.PutU8(0x6D)
			want.PutPosition(old)
			want.PutU8(1)
			want.PutPosition(at)
			want.PutU8(0x65)
			north := []mapWireEntry{{6, 5}, {7, 6}}
			for i := range 17 {
				north = append(north, mapWireEntry{index: 18 + i, items: 1})
			}
			putExpectedMapContents(want, 8*18, north)
			want.PutU8(0x68)
			west := []mapWireEntry{{5, 7}, {6, 8}}
			for i := range 14 {
				west = append(west, mapWireEntry{index: 14 + i, items: 1})
			}
			putExpectedMapContents(want, 8*14, west)
			check("northwest move")

			down := position.New(x, y, 8)
			s.putSelfMove(got, down, down, at, 1, false)
			want.PutU8(0x6C)
			want.PutPosition(at)
			want.PutU8(1)
			want.PutU8(0xBF)
			putExpectedMapContents(want, 3*18*14, nil)
			want.PutU8(0x66)
			putExpectedMapContents(want, 5*14, nil)
			want.PutU8(0x67)
			putExpectedMapContents(want, 5*18, nil)
			check("floor change")
		})
	}
}

func BenchmarkPutMapDescription(b *testing.B) {
	s, pos := newMapDescriptionSession(b)
	m := netmsg.GetOutputMessage()
	defer m.Release()
	x, y, z := int32(pos.X)-8, int32(pos.Y)-6, int32(pos.Z)
	s.putMapDescription(m, x, y, z, 18, 14)
	b.ReportAllocs()
	for b.Loop() {
		m.Free()
		s.putMapDescription(m, x, y, z, 18, 14)
	}
}

func TestMap_KnownCreatureEvictionOrder(t *testing.T) {
	g, ground := newRatMapGame(t)
	at := position.New(1, 1, 0)
	if err := g.LoadTile(at, 0, 0, []otbm.ItemData{{ID: ground}}); err != nil {
		t.Fatal(err)
	}
	visible := make([]uint32, knownCreatureLimit)
	for i := range visible {
		id, result := g.CreateMonster("Rat", at, false, true)
		if result != world.MonsterPlaced {
			t.Fatalf("place Rat %d: %v", i, result)
		}
		visible[i] = id
	}
	newID := uint32(1)
	s := &Session{d: &Deps{Game: g}, player: &world.Player{}, known: slices.Clone(visible)}
	if known, removed := s.checkKnown(newID); known || removed != visible[len(visible)-1] || !slices.Equal(s.known, visible) {
		t.Fatalf("all visible: known=%v removed=%d, order changed=%v", known, removed, !slices.Equal(s.known, visible))
	}

	hidden := uint32(2)
	s.known[2] = hidden
	want := append(slices.Clone(visible[3:]), newID, visible[0], visible[1])
	if known, removed := s.checkKnown(newID); known || removed != hidden || !slices.Equal(s.known, want) {
		t.Fatalf("partly visible: known=%v removed=%d, wrong order=%v", known, removed, !slices.Equal(s.known, want))
	}
}
