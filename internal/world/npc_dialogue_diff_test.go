// SPDX-License-Identifier: GPL-3.0-or-later

//go:build tfsdiff

package world

import (
	"math/rand/v2"
	"os"
	"os/exec"
	"testing"

	"github.com/bitebait/otz/internal/position"
)

func TestNPCWalkStepDiffRNG(t *testing.T) {
	// The shared RNG reads its environment once per process.
	const child = "TFS_NPC_WALK_DIFF_TEST"
	if os.Getenv(child) != "1" {
		cmd := exec.Command(os.Args[0], "-test.run=^TestNPCWalkStepDiffRNG$")
		cmd.Env = append(os.Environ(), child+"=1", "TFS_DIFF_RNG=seq:1")
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("NPC walk sequence: %v\n%s", err, out)
		}
		return
	}

	center := position.New(100, 100, 7)
	g := &Game{Map: newMap(), rnd: rand.New(rand.NewPCG(37, 77))}
	n := &NPC{
		Creature:  Creature{tile: newTile(center, false, nil), masterPos: center, masterRadius: 1},
		idle:      true,
		walkTicks: 1,
	}
	for _, dir := range []position.Direction{position.NORTH, position.SOUTH, position.EAST, position.WEST} {
		pos := nextPosition(dir, center)
		tile := newTile(pos, false, nil)
		tile.ground = &Item{}
		g.setTile(pos.X, pos.Y, pos.Z, tile)
	}

	for step, want := range []position.Direction{position.SOUTH, position.EAST} {
		if got, ok := g.npcWalkStep(n); !ok || got != want {
			t.Errorf("step %d = (%v, %t), want (%v, true)", step, got, ok, want)
		}
	}
	if g.rnd.Uint64() != rand.New(rand.NewPCG(37, 77)).Uint64() {
		t.Error("NPC walk advanced the native RNG in sequence mode")
	}
}
