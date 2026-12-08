// SPDX-License-Identifier: GPL-3.0-or-later

package world

import (
	"sort"

	"github.com/bitebait/otz/internal/position"
)

// Waypoint associates a name with a map position.
type Waypoint struct {
	Name string
	Pos  position.Position
}

// Waypoints indexes named map positions.
type Waypoints struct {
	m map[string]*Waypoint
}

// Add registers a named waypoint.
func (w *Waypoints) Add(wp *Waypoint) {
	if w.m == nil {
		w.m = make(map[string]*Waypoint)
	}
	w.m[wp.Name] = wp
}

// ByName looks up a waypoint by name.
func (w *Waypoints) ByName(name string) *Waypoint { return w.m[name] }

// Len returns the number of registered waypoints.
func (w *Waypoints) Len() int { return len(w.m) }

// Names returns waypoint names in byte order.
func (w *Waypoints) Names() []string {
	names := make([]string, 0, len(w.m))
	for n := range w.m {
		names = append(names, n)
	}
	sort.Strings(names)
	return names
}
