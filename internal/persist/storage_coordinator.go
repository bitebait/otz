// SPDX-License-Identifier: GPL-3.0-or-later

package persist

import (
	"context"
	"sync"
)

type storageOwner struct {
	player bool
	id     int64
}

type storagePresence struct {
	owners   map[int64]struct{}
	complete bool
}

type storageGuard struct {
	ready chan struct{}
	users int
}

type storageCoordinator struct {
	mu              sync.RWMutex
	players, worlds storagePresence
	guards          map[storageOwner]storageGuard
	epoch           uint64
}

func (c *storageCoordinator) presence(owner storageOwner) *storagePresence {
	if owner.player {
		return &c.players
	}
	return &c.worlds
}

func (c *storageCoordinator) absence(owner storageOwner) (bool, uint64) {
	if c == nil {
		return false, 0
	}
	c.mu.RLock()
	defer c.mu.RUnlock()
	p := c.presence(owner)
	_, possible := p.owners[owner.id]
	return p.complete && !possible, c.epoch
}

func (c *storageCoordinator) lock(ctx context.Context, owners []storageOwner) error {
	if c == nil {
		return ctx.Err()
	}
	for i, owner := range owners {
		c.mu.Lock()
		g, held := c.guards[owner]
		if held && g.ready == nil {
			g.ready = make(chan struct{}, 1)
		}
		g.users++
		c.guards[owner] = g
		c.mu.Unlock()
		acquired := !held
		if held {
			select {
			case <-g.ready:
				acquired = true
			case <-ctx.Done():
			}
		}
		if err := ctx.Err(); err != nil {
			c.release(owner, acquired)
			c.unlock(owners[:i])
			return err
		}
	}
	return nil
}

func (c *storageCoordinator) unlock(owners []storageOwner) {
	if c != nil {
		for i := len(owners) - 1; i >= 0; i-- {
			c.release(owners[i], true)
		}
	}
}

func (c *storageCoordinator) release(owner storageOwner, acquired bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	g := c.guards[owner]
	g.users--
	if g.users == 0 {
		delete(c.guards, owner)
	} else {
		c.guards[owner] = g
		if acquired {
			g.ready <- struct{}{}
		}
	}
}

type storageChange struct {
	owner    storageOwner
	hasText  bool
	wasEmpty bool
}

type storageChanges []storageChange

func (changes *storageChanges) start(c *storageCoordinator, owner storageOwner, hasText bool) {
	if c == nil {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	p := c.presence(owner)
	_, possible := p.owners[owner.id]
	wasEmpty := p.complete && !possible
	if wasEmpty && hasText {
		p.owners[owner.id] = struct{}{}
		c.epoch++
	}
	*changes = append(*changes, storageChange{owner, hasText, wasEmpty})
}

func (changes storageChanges) finish(c *storageCoordinator, outcome WorldSaveOutcome) {
	if len(changes) == 0 {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	for _, change := range changes {
		p := c.presence(change.owner)
		switch outcome {
		case WorldSaveCommitted:
			if change.hasText {
				p.owners[change.owner.id] = struct{}{}
			} else {
				delete(p.owners, change.owner.id)
			}
		case WorldSaveRolledBack:
			if change.wasEmpty {
				delete(p.owners, change.owner.id)
			}
		case WorldSaveIndeterminate:
			p.owners[change.owner.id] = struct{}{}
		}
	}
}
