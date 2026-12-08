// SPDX-License-Identifier: GPL-3.0-or-later

package config

import "sync/atomic"

// Holder atomically publishes immutable config snapshots. Reload readers should load it on each use.
type Holder struct{ p atomic.Pointer[Config] }

// NewHolder initializes an atomic publication point and requires a non-nil snapshot.
func NewHolder(c *Config) *Holder {
	if c == nil {
		panic("config: NewHolder(nil)")
	}
	h := &Holder{}
	h.p.Store(c)
	return h
}

// Load reads the current configuration snapshot atomically.
func (h *Holder) Load() *Config { return h.p.Load() }

// Store publishes a non-nil snapshot atomically and ignores nil.
func (h *Holder) Store(c *Config) {
	if c != nil {
		h.p.Store(c)
	}
}
