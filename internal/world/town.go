// SPDX-License-Identifier: GPL-3.0-or-later

package world

import (
	"sort"
	"strings"

	"github.com/bitebait/otz/internal/position"
	"github.com/bitebait/otz/internal/tools"
)

// Town represents a map settlement and its temple position.
type Town struct {
	id   uint32
	name string
	pos  position.Position
}

// ID returns the town's identifier.
func (t *Town) ID() uint32 { return t.id }

// Name returns the town's display name.
func (t *Town) Name() string { return t.name }

// Position returns the town's temple position.
func (t *Town) Position() position.Position { return t.pos }

// SetName changes the town's display name.
func (t *Town) SetName(n string) { t.name = n }

// SetPosition changes the town's temple position.
func (t *Town) SetPosition(p position.Position) { t.pos = p }

// Towns indexes map settlements by identifier.
type Towns struct {
	m map[uint32]*Town
}

func newTowns() *Towns { return &Towns{m: make(map[uint32]*Town)} }

// Add adds the town to the index.
func (ts *Towns) Add(id uint32, t *Town) bool {
	if _, ok := ts.m[id]; ok {
		return false
	}
	ts.m[id] = t
	return true
}

// NewTown constructs a town with the supplied identifier, name, and temple position.
func NewTown(id uint32) *Town { return &Town{id: id} }

// ByID looks up a town by identifier.
func (ts *Towns) ByID(id uint32) *Town { return ts.m[id] }

// ByName looks up a town by name.
func (ts *Towns) ByName(name string) *Town {
	name, _, _ = strings.Cut(name, "\x00")
	want := tools.ToLower(name)
	for _, id := range ts.IDs() {
		t := ts.m[id]
		prefix, _, _ := strings.Cut(t.name, "\x00")
		if tools.ToLower(prefix) == want {
			return t
		}
	}
	return nil
}

// IDs returns IDs in ascending order.
func (ts *Towns) IDs() []uint32 {
	ids := make([]uint32, 0, len(ts.m))
	for id := range ts.m {
		ids = append(ids, id)
	}
	sort.Slice(ids, func(i, j int) bool { return ids[i] < ids[j] })
	return ids
}

// Len returns the number of indexed towns.
func (ts *Towns) Len() int { return len(ts.m) }

// Each visits the indexed towns.
func (ts *Towns) Each(f func(*Town)) {
	for _, id := range ts.IDs() {
		f(ts.m[id])
	}
}
