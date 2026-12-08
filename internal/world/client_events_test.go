// SPDX-License-Identifier: GPL-3.0-or-later

package world

import (
	"testing"
)

func TestPlayerClientPacketsReachOnlyCurrentSession(t *testing.T) {
	s, clients := combatScenario(t, "", cfx{"Alice", pos(110, 105, 7), 4}, cfx{"Bob", pos(111, 105, 7), 4})
	s.must(func() {
		alice := s.pl("Alice")
		original := clients["Alice"]
		neighbor := clients["Bob"]
		viewer, replacement := &recClient{}, &recClient{}
		originalClient, originalViewers := alice.client, alice.cast.viewers
		defer func() { alice.client, alice.cast.viewers = originalClient, originalViewers }()
		alice.cast.viewers = []*castViewer{{client: viewer}}

		originalMark, neighborMark := len(original.events()), len(neighbor.events())
		send := func() {
			alice.SendTutorial(242)
			alice.SendMapMarker(pos(110, 105, 7), 131, "X")
			alice.SendExtendedOpcode(69, "Y")
		}
		want := []string{"tutorial:242", "map marker:110,105,7:131:X", "extended opcode:69:Y"}

		send()
		wantEvents(t, "initial session", since(original, originalMark), want)
		alice.client = nil
		send()
		alice.client = replacement
		send()

		wantEvents(t, "current session", replacement.events(), want)
		wantEvents(t, "previous meeting", since(original, originalMark), want)
		if got := since(neighbor, neighborMark); len(got) != 0 {
			t.Errorf("nearby player received %q", got)
		}
		wantEvents(t, "cast viewer", viewer.events(), nil)
	})
}
