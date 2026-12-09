// SPDX-License-Identifier: GPL-3.0-or-later

package world

import (
	"fmt"
	"slices"
	"time"

	"github.com/bitebait/otz/internal/enums"
)

const (
	decayInterval     = 1000 // Milliseconds per bucket.
	decayBuckets      = 16
	decayBatchSize    = 4096
	decayShrinkMinCap = 1024
)

// Snapshot children because decay can transform or remove them during traversal.
func (g *Game) startItemTreeDecay(it *Item) {
	if it.IsContainer() {
		for _, child := range slices.Clone(it.Contents()) {
			g.startItemTreeDecay(child)
		}
		return
	}
	g.startDecay(it)
}

// StartDecay schedules the item for decay or expires it immediately if its duration has elapsed.
func (g *Game) StartDecay(item *Item) {
	g.assertOnQueue("StartDecay")
	g.startDecay(item)
}

func (g *Game) startDecay(item *Item) {
	if g.staging() {
		g.deferFx(func() { g.startDecay(item) })
		return
	}
	if item == nil || !item.CanDecay() || item.Decaying() == DECAYING_TRUE {
		return
	}
	if g.rentReserved() {
		if from, ok := itemCyl(item); ok &&
			(!g.waitRentMove(from, cyl{}, item, nil) || !item.CanDecay() || item.Decaying() == DECAYING_TRUE) {
			return
		}
	}
	if item.Duration() > 0 {
		item.SetDecaying(DECAYING_TRUE)
		item.ensureExt().decayRefs++
		g.toDecayItems = append(g.toDecayItems, item)
		return
	}
	g.internalDecayItem(item)
}

func (g *Game) internalDecayItem(item *Item) {
	if item.isVirtual() {
		item.SetDecaying(DECAYING_FALSE)
		return
	}
	t := item.Type()
	if t.DecayTo != 0 {
		g.startDecay(g.transformItem(item, uint16(t.DecayTo), -1))
		return
	}
	if rv := g.internalRemoveItem(item, -1); rv != enums.RET_NOERROR {
		g.warn(fmt.Sprintf("decay: could not remove item %d: return value %d", item.ID, rv))
	}
}

// Each visit subtracts one rotation until the remaining milliseconds select a final bucket.
func (g *Game) checkDecay() {
	if g.decayPending {
		g.addEvent(schedulerMinTicks, g.checkDecay)
		return
	}
	g.addEvent(decayInterval*time.Millisecond, g.checkDecay)
	bucket := (g.lastBucket + 1) % decayBuckets
	list := g.decayItems[bucket]
	g.decayItems[bucket] = nil
	g.continueDecay(bucket, list[:0], list)
}

func (g *Game) continueDecay(bucket int, keep, remaining []*Item) {
	g.decayPending = false
	for {
		n := min(len(remaining), decayBatchSize)
		keep = g.decayBatch(bucket, keep, remaining[:n])
		remaining = remaining[n:]
		g.lastBucket = bucket
		if len(remaining) == 0 {
			break
		}
		g.cleanup()
		resume := func() { g.continueDecay(bucket, keep, remaining) }
		// Yield to queued work before processing more items from the same bucket.
		switch {
		case g.sched != nil:
			g.decayPending = g.sched.Post(resume)
		case g.queue != nil:
			g.decayPending = g.queue.Post(resume)
		}
		if g.decayPending {
			return
		}
	}
	if len(keep) == 0 {
		keep = nil
	}
	g.decayItems[bucket] = append(keep, g.decayItems[bucket]...)
	g.cleanup()
	if items := g.decayItems[bucket]; cap(items) >= decayShrinkMinCap && len(items) <= cap(items)/4 {
		g.decayItems[bucket] = slices.Clone(items)
	}
}

func (g *Game) decayBatch(bucket int, keep, list []*Item) []*Item {
	for i, item := range list {
		list[i] = nil
		if r := g.saves.rentRound; r != nil && r.commit != nil {
			if d, ok := itemCyl(item); ok && g.rentIncludesCylinder(r.commit, d) {
				next := (bucket + 1) % decayBuckets
				g.decayItems[next] = append(g.decayItems[next], item)
				continue
			}
		}
		dur := item.Duration()
		dur -= min(dur, decayInterval*decayBuckets)
		item.SetDuration(dur)
		switch {
		case !item.CanDecay():
			item.SetDecaying(DECAYING_FALSE)
		case dur >= decayInterval*decayBuckets:
			keep = append(keep, item)
			continue
		default:
			if dur > 0 {
				nb := (bucket + int((dur+decayInterval/2)/1000)) % decayBuckets
				if nb != bucket {
					g.decayItems[nb] = append(g.decayItems[nb], item)
					continue
				}
			}
			g.internalDecayItem(item)
		}
		item.ext.decayRefs--
		g.deferContainerRelease(item)
	}
	return keep
}

func (g *Game) deferContainerRelease(item *Item) {
	if item.canReleaseContents() {
		g.removedContainers = append(g.removedContainers, item)
	}
}

func (g *Game) cleanup() {
	for _, item := range g.removedContainers {
		item.releaseContents()
	}
	clear(g.removedContainers)
	g.removedContainers = g.removedContainers[:0]

	for _, item := range g.toDecayItems {
		if dur := item.Duration(); dur >= decayInterval*decayBuckets {
			g.decayItems[g.lastBucket] = append(g.decayItems[g.lastBucket], item)
		} else {
			// Match the C++ size_t bucket arithmetic for negative durations.
			b := uint(g.lastBucket+1+int(dur/1000)) % decayBuckets
			g.decayItems[b] = append(g.decayItems[b], item)
		}
	}
	clear(g.toDecayItems)
	g.toDecayItems = g.toDecayItems[:0]
}

// DoDecayItem starts decay for a script item using its remaining duration.
func (g *Game) DoDecayItem(it *Item) { g.StartDecay(it) }
