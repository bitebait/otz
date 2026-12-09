// SPDX-License-Identifier: GPL-3.0-or-later

//go:build stress

package world

import (
	"testing"
	"time"

	"github.com/bitebait/otz/internal/dispatch"
)

func TestDecayMassBucket(t *testing.T) {
	g, _ := newTestGame(t)
	const itemCount = 200_000
	tiles := make([]*Tile, 0, itemCount)
	for i := range itemCount {
		at := pos(uint16(100+i%500), uint16(100+i/500), 7)
		tile := newTile(at, true, nil)
		g.SetTile(at.X, at.Y, at.Z, tile)
		water := mustItem(t, g, uint16(4614+i%6), 1)
		tile.InternalAddItem(water)
		water.SetDuration(decayBuckets * decayInterval)
		g.StartDecay(water)
		tiles = append(tiles, tile)
	}
	g.lastBucket = 1
	g.cleanup()
	if len(g.decayItems[1]) != itemCount {
		t.Fatalf("seeded %d of %d items in the decay bucket", len(g.decayItems[1]), itemCount)
	}
	g.lastBucket = 0

	var queue *dispatch.Queue
	var frames int
	queue = dispatch.New(dispatch.Options{
		SlowTickThreshold: 50 * time.Millisecond,
		AfterTask: func() {
			frames++
			if !g.decayPending {
				queue.Shutdown()
			}
		},
	})
	g.Attach(queue)
	if !queue.Post(g.checkDecay) {
		t.Fatal("queue refused decay")
	}
	started := time.Now()
	queue.Run()
	elapsed := time.Since(started)
	for i, tile := range tiles {
		water := tile.Ground()
		if want := uint16(4608 + i%6); water == nil || water.ID != want || (water.ext != nil && water.ext.decayRefs != 0) {
			t.Fatalf("tile %d failed to transform to %d", i, want)
		}
	}
	metrics := queue.TickMetrics()
	t.Logf("transformed %d items in %d frames (%v), slow ticks: %d", len(tiles), frames, elapsed, metrics.SlowTicksTotal)
	if metrics.SlowTicksTotal != 0 || metrics.RecoveredPanics != 0 {
		t.Errorf("unexpected dispatch metrics: %+v", metrics)
	}
}
