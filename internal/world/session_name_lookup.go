// SPDX-License-Identifier: GPL-3.0-or-later

package world

const (
	nameLookupCapacity     = 8
	nameLookupRefillMillis = 500
)

type nameLookupBucket struct {
	tokens int32 // Spent tokens awaiting refill, so the zero value starts full.
	last   int64
}

func (g *Game) takeNameLookup(p *Player) bool {
	b := &p.nameLookups
	now := g.now()
	if now < b.last {
		b.last = now
	}
	elapsed := now - b.last
	refill := min(elapsed/nameLookupRefillMillis, int64(b.tokens))
	b.tokens -= int32(refill)
	b.last += refill * nameLookupRefillMillis
	if b.tokens == nameLookupCapacity {
		return false
	}
	if b.tokens == 0 {
		b.last = now
	}
	b.tokens++
	return true
}
