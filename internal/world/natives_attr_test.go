// SPDX-License-Identifier: GPL-3.0-or-later

package world

import (
	"slices"
	"testing"

	"github.com/bitebait/otz/internal/enums"
	"github.com/bitebait/otz/internal/position"
)

func TestAttrUIDRange(t *testing.T) {
	g, _ := newTestGame(t)
	itemID := pick(t, g).plain
	for _, tc := range []struct {
		name, value string
		want        int32
	}{
		{"negative", "-1", 0},
		{"below minimum", "999", 0},
		{"minimum", "1000", 1000},
		{"within range", "2000", 2000},
		{"maximum", "65535", 65535},
		{"above maximum", "70000", 0},
		{"would wrap to a valid UID", "4294969296", 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			item := mustItem(t, g, itemID, 0)
			if !g.attrItemAction(item, "uid", newAttrTokens(tc.value)) {
				t.Fatal("UID action should be recognized")
			}
			if got := item.UniqueID(); got != tc.want {
				t.Errorf("UID = %d, want %d", got, tc.want)
			}
		})
	}
}

func TestAttrDestinationCoordinates(t *testing.T) {
	g, _ := newTestGame(t)
	itemID := pick(t, g).teleport
	initial, target := pos(15, 16, 7), pos(1327, 1309, 8)
	for _, tc := range []struct {
		name, args string
		want       position.Position
		ok         bool
	}{
		{"spaces", "1327 1309 8", target, true},
		{"compact commas", "1327,1309,8", target, true},
		{"commas and spaces", "1327, 1309, 8", target, true},
		{"map boundaries", "0 65535 15", pos(0, 65535, 15), true},
		{"missing floor", "1327 1309", initial, false},
		{"empty coordinate", "1327,,8", initial, false},
		{"nonnumeric floor", "1327 1309 ground", initial, false},
		{"negative coordinate", "1327 -1 8", initial, false},
		{"negative floor", "1327 1309 -1", initial, false},
		{"x above map boundary", "65536 1309 8", initial, false},
		{"y above map boundary", "1327 65536 8", initial, false},
		{"floor above map boundary", "1327 1309 16", initial, false},
		{"would wrap to a valid coordinate", "4294967297 1309 8", initial, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			portal := mustItem(t, g, itemID, 0)
			portal.ext.dest = initial
			ok := g.attrItemAction(portal, "destination", newAttrTokens(tc.args))
			if got := portal.Destination(); got != tc.want || ok != tc.ok {
				t.Errorf("destination = %v, accepted = %t, want %v, %t", got, ok, tc.want, tc.ok)
			}
		})
	}
}

func TestAttrDestinationRedirectsPlayer(t *testing.T) {
	g, _ := newTestGame(t)
	ids := pick(t, g)
	start, entry, exit := pos(108, 105, 7), pos(109, 105, 7), pos(1327, 1309, 8)
	for _, at := range []position.Position{start, entry, exit} {
		tile := newTile(at, true, nil)
		tile.InternalAddItem(mustItem(t, g, ids.ground, 0))
		g.SetTile(at.X, at.Y, at.Z, tile)
	}
	placeItem(t, g, entry, ids.teleport)
	player := g.newPlayer("Alice", nil)
	if !g.internalPlaceCreature(&player.Creature, start, false) {
		t.Fatal("could not place the player")
	}
	player.direction = position.EAST
	if !g.TalkFunction("thingProporties", &player.Creature, "/attr", "destination 1327 1309 8") {
		t.Fatal("the attr command was not handled")
	}
	if got := g.MoveCreature(&player.Creature, position.EAST, 0); got != enums.RET_NOERROR {
		t.Fatalf("stepping onto the portal returned %v", got)
	}
	if got := player.Position(); got != exit {
		t.Fatalf("player arrived at %v, want %v", got, exit)
	}
}

func TestAttrRatesIgnoreInvalidArguments(t *testing.T) {
	g := &Game{}
	player := &Player{}
	player.skillRates[3] = 2.5
	before := player.skillRates
	for _, tc := range []struct{ name, args string }{
		{"negative index", "-1 4"},
		{"out of range index", "50 4"},
		{"negative rate", "3 -1"},
		{"infinite rate", "3 inf"},
		{"NaN rate", "3 nan"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if !g.attrPlayerAction(player, "rates", newAttrTokens(tc.args)) {
				t.Fatal("rates action should be recognized")
			}
			if player.skillRates != before {
				t.Errorf("skill rates = %v, want %v", player.skillRates, before)
			}
		})
	}
}

func TestAttributeUID(t *testing.T) {
	s := newScenario(t, "")
	s.must(func() {
		g := s.g
		hooks := &loginUIDHooks{recScripts: s.scripts, items: make(map[int32]*Item)}
		g.Scripts = hooks
		first := placeItem(t, g, pos(110, 105, 7), s.ids.plain)
		second := placeItem(t, g, pos(111, 105, 7), s.ids.plain)
		first.SetUniqueID(5000)
		second.SetUniqueID(5001)

		g.attrItemAction(first, "set", newAttrTokens("uid 5001"))
		if first.UniqueID() != 5001 || hooks.items[5000] != nil || hooks.items[5001] != second {
			t.Error("Swap UID for the busy key should release the old key and preserve its other owner")
		}
		g.attrItemAction(first, "erase", newAttrTokens("uid"))
		if first.UniqueID() != 0 || hooks.items[5001] != second {
			t.Error("deleting a duplicate UID must preserve the registered owner")
		}
		g.attrItemAction(first, "set", newAttrTokens("uid 5000"))
		if hooks.items[5000] != first {
			t.Error("UID reused was not published")
		}
		g.attrItemAction(first, "set", newAttrTokens("uid texto"))
		if value, ok := first.attrs.String("uid"); !ok || value != "texto" || hooks.items[5000] != nil {
			t.Error("replace UID with text left the old key or lost attribute")
		}
		g.attrItemAction(first, "set", newAttrTokens("uid 5000"))
		g.attrItemAction(first, "remove", newAttrTokens("uid"))
		if ret := g.internalRemoveItem(first, -1); ret != enums.RET_NOERROR || hooks.items[5000] != nil {
			t.Errorf("Removed item is still accessible by the old UID: %v", ret)
		}
		second = placeItem(t, g, pos(112, 105, 7), s.ids.plain)
		second.SetUniqueID(5000)
		if hooks.items[5000] != second {
			t.Error("the next instance failed to register the released UID")
		}
	})
}

func TestAttrActionIDUpdatesMovementCache(t *testing.T) {
	s, _ := moveScenario(t)
	s.must(func() {
		g := s.g
		spy := &tileItemSpy{recScripts: s.scripts}
		g.Scripts = spy
		onTile := placeItem(t, g, pos(111, 105, 7), bootsID)
		loose := mustItem(t, g, bootsID, 1)
		for _, tc := range []struct {
			name   string
			it     *Item
			param  string
			before int32
			want   []string
			after  int32
		}{
			{"stores an aid on an item without one", onTile, "9", 0, []string{"add:9"}, 9},
			{"troca o aid: remove e adiciona", onTile, "12", 9, []string{"remove:9", "add:12"}, 12},
			{"clears the aid and only adds", onTile, "0", 12, []string{"add:0"}, 0},
			{"clearing without an aid does nothing", onTile, "0", 0, nil, 0},
			{"an item off a tile does not fire", loose, "7", 0, nil, 7},
		} {
			if onTile.ActionID() != tc.before && tc.it == onTile {
				t.Fatalf("%s: fixture with Aid %d, expected %d", tc.name, onTile.ActionID(), tc.before)
			}
			spy.calls = nil
			if !g.attrItemAction(tc.it, "aid", newAttrTokens(tc.param)) {
				t.Fatalf("%s: action refused", tc.name)
			}
			if !slices.Equal(spy.calls, tc.want) || tc.it.ActionID() != tc.after {
				t.Errorf("%s: %v and Aid %d calls, expected %v and %d", tc.name, spy.calls, tc.it.ActionID(), tc.want, tc.after)
			}
		}
	})
}
