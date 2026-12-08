// SPDX-License-Identifier: GPL-3.0-or-later

package main

import (
	"slices"
	"testing"

	"github.com/bitebait/otz/internal/position"
	"github.com/bitebait/otz/internal/testclient"
)

func TestLookPositionsStayInsideTheWindow(t *testing.T) {
	origin := position.Position{X: 1000, Y: 1000, Z: 7}
	near := position.Position{X: 1002, Y: 998, Z: 7}
	far := position.Position{X: 1200, Y: 1000, Z: 7}
	otherFloor := position.Position{X: 1000, Y: 1000, Z: 6}
	v := &testclient.View{Pos: origin, Tiles: map[position.Position][]testclient.Thing{
		near: nil, far: nil, otherFloor: nil,
	}}
	got := lookPositions(v, 20)
	if len(got) != 20 {
		t.Fatalf("len %d", len(got))
	}
	for _, pos := range got {
		if pos != near {
			t.Fatalf("look %v, want the visible tile %v", pos, near)
		}
	}
	empty := &testclient.View{Pos: origin}
	fill := lookPositions(empty, 20)
	if len(fill) != 20 || !slices.Equal(fill, lookPositions(empty, 20)) {
		t.Fatalf("window targets %v", fill)
	}
	for _, pos := range fill {
		if !inClientWindow(origin, pos) {
			t.Fatalf("look %v outside the window of %v", pos, origin)
		}
	}
}
