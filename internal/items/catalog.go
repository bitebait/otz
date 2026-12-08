// SPDX-License-Identifier: GPL-3.0-or-later

// Readers load an immutable catalog snapshot without taking a lock.

package items

import (
	"maps"
	"path/filepath"
	"slices"
	"sync"
	"sync/atomic"

	"github.com/bitebait/otz/internal/tools"
)

const itemsInitial = 13000

// Options controls version checks and tile randomization when loading the catalog.
type Options struct {
	SkipItemsVersion  bool
	RandomizeTiles    bool
	RandomizationPath string
}

// Warning describes a catalog load issue that did not prevent loading.
type Warning struct{ Msg string }

// String returns the diagnostic message.
func (w Warning) String() string { return w.Msg }

// Version identifies the revision recorded in the OTB header.
type Version struct {
	Major uint32
	Minor uint32
	Build uint32
}

// RandomizationBlock defines the replacement ID range and chance for one tile.
type RandomizationBlock struct {
	FromRange, ToRange, Chance int32
}

type catalogState struct {
	types []*ItemType
	gap   *ItemType
	money map[int32]int32

	byClient map[int32]uint16
	byName   map[string]uint16
	count    int
}

// Catalog indexes item definitions by server ID, client ID, and name.
type Catalog struct {
	cur   atomic.Pointer[catalogState]
	empty *ItemType
	// Unknown IDs share this scratch type during XML and mod loading.

	scratch *ItemType
	modMu   sync.Mutex

	randomization       map[int16]RandomizationBlock
	randomizationChance uint8
	version             Version
	randomizeTiles      bool
}

func newCatalog(opt Options) *Catalog {
	c := &Catalog{
		empty:               newItemType(),
		scratch:             newItemType(),
		randomization:       map[int16]RandomizationBlock{},
		randomizationChance: 50,
		randomizeTiles:      opt.RandomizeTiles,
	}
	c.cur.Store(&catalogState{types: make([]*ItemType, itemsInitial), money: map[int32]int32{}})
	return c
}

// A zero-value catalog has no storage for registered types or lookup maps.

var emptyState catalogState

func (c *Catalog) state() *catalogState {
	if s := c.cur.Load(); s != nil {
		return s
	}
	return &emptyState
}

func (s *catalogState) set(t *ItemType, pos uint32) {
	if pos >= uint32(len(s.types)) {
		n := make([]*ItemType, pos+5000)
		copy(n, s.types)
		s.types = n
	}
	s.types[pos] = t
}

// Clone creates a writable catalog from a stable source snapshot.
func (c *Catalog) Clone() *Catalog {
	s := c.state()
	dst := &Catalog{
		empty: cloneItemType(c.empty), scratch: cloneItemType(c.scratch),
		version: c.version, randomizeTiles: c.randomizeTiles,
		randomization: maps.Clone(c.randomization), randomizationChance: c.randomizationChance,
	}
	state := &catalogState{
		types: make([]*ItemType, len(s.types)), gap: cloneItemType(s.gap),
		money: maps.Clone(s.money), byClient: maps.Clone(s.byClient),
		byName: maps.Clone(s.byName), count: s.count,
	}
	for i, it := range s.types {
		if it == s.gap {
			state.types[i] = state.gap
		} else {
			state.types[i] = cloneItemType(it)
		}
	}
	dst.cur.Store(state)
	return dst
}

func cloneItemType(it *ItemType) *ItemType {
	if it == nil {
		return nil
	}
	clone := *it
	if it.Condition != nil {
		condition := *it.Condition
		condition.Damages = slices.Clone(condition.Damages)
		clone.Condition = &condition
	}
	return &clone
}

// Get returns the item for a server ID or the empty definition if it is unknown.
func (c *Catalog) Get(id int32) *ItemType {
	types := c.state().types
	if id >= 0 && int(id) < len(types) {
		if t := types[id]; t != nil {
			return t
		}
	}
	return c.empty
}

// Element returns the indexed slot, or nil if the server ID is out of bounds.
func (c *Catalog) Element(id uint32) *ItemType {
	if types := c.state().types; id < uint32(len(types)) {
		return types[id]
	}
	return nil
}

// Size returns the number of slots in the server ID index.
func (c *Catalog) Size() int { return len(c.state().types) }

// Count returns the number of registered item definitions.
func (c *Catalog) Count() int { return c.state().count }

// Version returns the revision read from the OTB header.
func (c *Catalog) Version() Version { return c.version }

// ByClientID returns the item for a client ID or the empty definition if it is unknown.
func (c *Catalog) ByClientID(clientID int32) *ItemType {
	s := c.state()
	if id, ok := s.byClient[clientID]; ok {
		return s.types[id]
	}
	return c.empty
}

// IDByName returns the server ID for a case-insensitive name, or -1 if it is unknown.
func (c *Catalog) IDByName(name string) int32 {
	id, _ := c.state().idByName(name)
	return id
}

func (s *catalogState) idByName(name string) (int32, bool) {
	if name == "" {
		return -1, false
	}
	if id, ok := s.byName[tools.ToLower(name)]; ok {
		return int32(id), true
	}
	return -1, false
}

// ByName looks up the definition by name without regard to case.
func (c *Catalog) ByName(name string) (*ItemType, bool) {
	s := c.state()
	id, ok := s.idByName(name)
	if !ok {
		return c.empty, false
	}
	return s.types[id], true
}

// MoneyMap returns a copy of the catalog's currency index.
func (c *Catalog) MoneyMap() map[int32]int32 {
	money := c.state().money
	m := make(map[int32]int32, len(money))
	for k, v := range money {
		m[k] = v
	}
	return m
}

// RandomizationChance returns the configured default chance of replacing a tile.
func (c *Catalog) RandomizationChance() uint8 { return c.randomizationChance }

// Randomization returns the replacement rule for the given tile ID.
func (c *Catalog) Randomization(id int16) RandomizationBlock { return c.randomization[id] }

// Randomized selects a replacement ID if randomization is enabled and the chance check passes.
func (c *Catalog) Randomized(id uint16) uint16 {
	if !c.randomizeTiles {
		return id
	}
	r := c.randomization[int16(id)]
	if r.Chance > 0 && tools.RandomRange(0, 100, tools.DistroUniform) <= r.Chance {
		id = uint16(tools.RandomRange(r.FromRange, r.ToRange, tools.DistroUniform))
	}
	return id
}

// ForEach visits registered definitions in server ID order.
func (c *Catalog) ForEach(f func(*ItemType)) {
	s := c.state()
	for _, t := range s.types {
		if t != nil && t != s.gap {
			f(t)
		}
	}
}

func (s *catalogState) index() {
	s.byClient = map[int32]uint16{}
	s.byName = map[string]uint16{}
	s.count = 0
	for _, t := range s.types {
		if t != nil && t != s.gap {
			s.count++
		}
	}
	for i := 100; i < len(s.types) && s.types[i] != nil; i++ {
		t := s.types[i]
		if _, ok := s.byClient[int32(t.ClientID)]; !ok {
			s.byClient[int32(t.ClientID)] = uint16(i)
		}
		if t.Name != "" {
			key := tools.ToLower(t.Name)
			if _, ok := s.byName[key]; !ok {
				s.byName[key] = uint16(i)
			}
		}
	}
}

func defaultRandomizationPath(xmlPath string) string {
	return filepath.Join(filepath.Dir(xmlPath), "randomization.xml")
}

// CreateID resolves the server ID to use when creating an item.
func (c *Catalog) CreateID(id uint16) (uint16, bool) {
	item, ok := c.ResolveItemCreation(id)
	return item.ID, ok
}

// ItemCreation describes the resolved ID, container status, and whether the ID was remapped.
type ItemCreation struct {
	ID          uint16
	Container   bool
	LegacyRemap bool
}

// ResolveItemCreation applies legacy ID mappings and checks that the resulting item can be created.
func (c *Catalog) ResolveItemCreation(id uint16) (ItemCreation, bool) {
	it := c.Get(int32(id))
	if it == nil || it.Group == GroupDeprecated || it.ID == 0 {
		return ItemCreation{}, false
	}
	switch {
	case it.IsDepot(), it.IsContainer():
		return ItemCreation{ID: id, Container: true}, true
	case it.IsTeleport(), it.IsMagicField(), it.IsDoor(), it.IsTrashHolder(), it.IsMailbox(), it.IsBed():
		return ItemCreation{ID: id}, true
	}
	final := id
	switch {
	case it.ID >= 2210 && it.ID <= 2212:
		final = id - 3
	case it.ID == 2215 || it.ID == 2216:
		final = id - 2
	case it.ID >= 2202 && it.ID <= 2206:
		final = id - 37
	case it.ID == 2640:
		final = 6132
	case it.ID == 6301:
		final = 6300
	}
	return ItemCreation{ID: final, LegacyRemap: final != id}, true
}
