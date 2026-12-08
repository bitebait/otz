// SPDX-License-Identifier: GPL-3.0-or-later

package world

import (
	"slices"
	"strconv"
	"testing"

	"github.com/bitebait/otz/internal/position"
)

func TestSparseSpectators(t *testing.T) {
	g := &Game{leaves: make(map[uint64][]*Creature)}
	place := func(at position.Position) *Creature {
		c := &Creature{tile: newTile(at, true, nil)}
		g.leafAdd(c, at)
		return c
	}
	last := place(pos(65535, 65535, 7))
	right := place(pos(50000, 8, 7))
	second := place(pos(9, 9, 7))
	first := place(pos(8, 8, 7))
	differentFloor := place(pos(8, 8, 6))
	left := place(pos(0, 9, 7))
	center := pos(32768, 32768, 7)
	for range 8 {
		got := g.Spectators(center, 32768, 32768, false)
		if want := []*Creature{left, second, first, right, last}; !slices.Equal(got, want) {
			t.Fatalf("order by sheet and by arrival changed: %v", got)
		}
	}
	// Four cells with at least four occupied leaves exercise the direct grid scan.
	list := []*Creature{differentFloor, second}
	g.getSpectators(&list, pos(7, 7, 7), true, false, 2, 2, 2, 2)
	if want := []*Creature{differentFloor, second, first}; !slices.Equal(list, want) {
		t.Error("a consulta curta mudou a filtragem ou anexou um espectador repetido")
	}
}

func TestMovementSpectatorsKeepOrder(t *testing.T) {
	g := worldBenchGame()
	from, to := pos(101, 100, 7), pos(100, 100, 7)
	var observers []*Creature
	for _, x := range []uint16{to.X - maxViewportX, 98, 101, from.X + maxViewportX} {
		at := pos(x, 100, 7)
		observer := &Creature{tile: newTile(at, false, nil)}
		g.leafAdd(observer, at)
		observers = append(observers, observer)
	}
	want := []*Creature{observers[1], observers[2], observers[3], observers[0]}
	got := g.borrowMovementSpectators(from, to)
	defer releaseSpectators(got)
	if !slices.Equal(*got, want) {
		t.Fatalf("movement spectators = %p, want %p in source then destination order", *got, want)
	}
}

func BenchmarkMovementSpectators(b *testing.B) {
	for _, count := range []int{4, 16, 32, 64} {
		b.Run(strconv.Itoa(count), func(b *testing.B) {
			g := worldBenchGame()
			from, to := pos(100, 100, 7), pos(101, 100, 7)
			for i := range count {
				at := pos(96+uint16(i%8), 96+uint16(i/8), 7)
				worldBenchTile(g, at)
				worldBenchMonster(b, g, at)
			}
			b.ReportAllocs()
			for b.Loop() {
				list := g.borrowMovementSpectators(from, to)
				got := len(*list)
				releaseSpectators(list)
				if got != count {
					b.Fatalf("got %d spectators, want %d", got, count)
				}
			}
		})
	}
}

func TestSpectatorSnapshots(t *testing.T) {
	g := worldBenchGame()
	center := position.New(100, 100, 7)
	tile := worldBenchTile(g, center)
	var want []*Creature
	for range 40 {
		c := &Creature{tile: tile}
		g.leafAdd(c, center)
		want = append(want, c)
	}
	outer := g.borrowSpectators(center)
	defer releaseSpectators(outer)
	owned := g.spectators(center)

	g.leafRemove(want[0], center)
	inner := g.borrowSpectators(center)
	if !slices.Equal(*inner, want[1:]) {
		t.Errorf("new snapshot has %d viewers, expected %d in original order", len(*inner), len(want)-1)
	}
	releaseSpectators(inner)
	if !slices.Equal(*outer, want) || !slices.Equal(owned, want) {
		t.Fatal("a nested change or search modified a previous snapshot")
	}
	g.getSpectators(outer, center, true, true, 0, 0, 0, 0)
	if !slices.Equal(*outer, want) {
		t.Fatal("the deduplication search changed the snapshot.")
	}
}
