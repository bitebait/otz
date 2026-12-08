// SPDX-License-Identifier: GPL-3.0-or-later

package world

import (
	"strings"
	"testing"

	"github.com/bitebait/otz/internal/enums"
	"github.com/bitebait/otz/internal/position"
)

func slicesContains(list []string, want string) bool {
	for _, s := range list {
		if s == want {
			return true
		}
	}
	return false
}

func TestCreatureGettersDispatchToPlayer(t *testing.T) {
	g, _ := newTestGame(t)
	gm := barePlayer(g, "GM", 1, 1<<uint(enums.PlayerFlag_CannotBeSeen), 0)
	gm.group.GhostAccess = 3
	pl := barePlayer(g, "Ana", 2, 0, 0)
	pl.group.GhostAccess = 1
	if pl.CanSeeCreature(&gm.Creature) || !gm.CanSeeCreature(&pl.Creature) || !pl.CanSeeCreature(&pl.Creature) {
		t.Error("CanSeeCreature of ghost")
	}
	gm.group.GhostAccess = 1
	if !pl.CanSeeCreature(&gm.Creature) {
		t.Error("ghostAccess equals sees")
	}

	pl.healthMax, pl.manaMax = 0, -5
	if pl.MaxHealth() != 1 || pl.MaxMana() != 0 || pl.Creature.MaxHealth() != 1 {
		t.Errorf("MaxHealth=%d MaxMana=%d", pl.MaxHealth(), pl.MaxMana())
	}
	pl.baseSpeed, pl.varSpeed = 2000, 0
	if pl.StepSpeed() != SPEED_MAX {
		t.Errorf("StepSpeed = %d", pl.StepSpeed())
	}
	pl.baseSpeed, pl.varSpeed = 5, 0
	if pl.StepSpeed() != SPEED_MIN || pl.Speed() != 5 {
		t.Errorf("StepSpeed = %d, Speed = %d", pl.StepSpeed(), pl.Speed())
	}
	other := &Creature{g: g, baseSpeed: 5}
	if other.StepSpeed() != 5 || other.Player() != nil {
		t.Error("creature who is not a player does not limit speed")
	}

	pl.internalLight = enums.LightInfo{Level: 3, Color: 1}
	pl.itemsLight = enums.LightInfo{Level: 7, Color: 2}
	if l := pl.CreatureLight(); l.Level != 7 {
		t.Errorf("light = %+v", l)
	}
	pl.internalLight.Level = 9
	if l := pl.CreatureLight(); l.Level != 9 || l.Color != 1 {
		t.Errorf("light = %+v", l)
	}

	pl.skull, gm.skull = enums.SKULL_RED, enums.SKULL_WHITE
	g.SetWorldType(WORLDTYPE_OPTIONAL)
	if pl.SkullType(&gm.Creature) != enums.SKULL_NONE {
		t.Error("optional world: no skull")
	}
	g.SetWorldType(WORLDTYPE_OPEN)
	if pl.SkullType(&gm.Creature) != enums.SKULL_WHITE || pl.PartyShield(&gm.Creature) != enums.SHIELD_NONE ||
		pl.GuildEmblem(&gm.Creature) != enums.EMBLEM_NONE {
		t.Error("open world: the skull of the other")
	}
	gm.group.CustomFlags = 1 << uint(enums.PlayerCustomFlag_NotGainSkull)
	if gm.Skull() != enums.SKULL_NONE {
		t.Error("NotGainSkull zeros the skull")
	}
}

func TestViewCanSeeWindow(t *testing.T) {
	my := position.New(100, 100, 7)
	cases := []struct {
		pos  position.Position
		want bool
	}{
		{position.New(92, 94, 7), true},   // Northwest corner.
		{position.New(109, 107, 7), true}, // Southeast corner.
		{position.New(91, 100, 7), false},
		{position.New(110, 100, 7), false},
		{position.New(100, 93, 7), false},
		{position.New(100, 108, 7), false},
		{position.New(100, 100, 8), false}, // The surface cannot see underground.
		{position.New(102, 102, 5), true},  // Two-floor offset.
		{position.New(94, 96, 5), true},
		{position.New(93, 96, 5), false},
	}
	for _, c := range cases {
		if got := viewCanSee(my, c.pos); got != c.want {
			t.Errorf("viewCanSee(%v) = %v", c.pos, got)
		}
	}
	if !viewCanSee(position.New(100, 100, 10), position.New(100, 100, 12)) || viewCanSee(position.New(100, 100, 10), position.New(100, 100, 13)) {
		t.Error("subsoil")
	}
}

func TestGameLookups(t *testing.T) {
	g, _ := newTestGame(t)
	pl := barePlayer(g, "Ana Maria", 0x10000002, 0, 0)
	pl.tile = newTile(position.New(5, 5, 7), true, nil)
	g.creatures[pl.id] = &pl.Creature
	g.playerOrder = append(g.playerOrder, pl)
	if g.CreatureByID(pl.id) != &pl.Creature || g.PlayerByID(pl.id) != pl || g.PlayerByName("ANA maria") != pl || g.PlayerByName("x") != nil ||
		g.PlayerByID(7) != nil || g.CreatureByID(7) != nil {
		t.Error("searches")
	}
	if l := g.WorldLight(); l.Level != 250 || l.Color != 0xD7 {
		t.Errorf("WorldLight = %+v", l)
	}
	list := g.OnlinePlayers()
	list[0] = nil
	if g.OnlinePlayers()[0] != pl {
		t.Error("OnlinePlayers returns copy")
	}
	tile := newTile(position.New(1, 1, 7), true, nil)
	if len(tile.Creatures()) != 0 {
		t.Error("new tile without creatures")
	}
}

func TestSeeOthersEnterWalkTurnAndLeave(t *testing.T) {
	s := newScenario(t, "")
	s.store.add("Alice", s.record(1, position.New(110, 105, 7)))
	s.store.add("Bob", s.record(2, position.New(113, 105, 7)))
	ca := s.login("Alice", 10)
	cb := s.login("Bob", 20)

	if !ca.has("add:Bob@113,105,7#1") || !cb.has("add(own):Bob@113,105,7#1") {
		t.Fatalf("Alice saw: %v | Bob: %v", ca.events(), cb.events())
	}
	var bobID uint32
	s.do(func() { bobID = s.g.PlayerByName("Bob").ID() })

	s.do(func() { s.g.PlayerMove(bobID, position.EAST) })
	mustEq(t, "Bob after the step", s.pos("Bob"), position.New(114, 105, 7))
	if !ca.has("move:Bob:113,105,7#1>114,105,7#1 tp=false") || !cb.has("move:Bob:113,105,7#1>114,105,7#1 tp=false") {
		t.Errorf("movement: Alice %v ? Bob %v", ca.events(), cb.events())
	}
	var dir position.Direction
	s.do(func() { dir = s.g.PlayerByName("Bob").Direction() })
	mustEq(t, "direction", dir, position.EAST)

	n := cb.count("turn:Bob")
	s.do(func() { s.g.PlayerTurn(bobID, position.EAST) })
	mustEq(t, "turn like it doesn't warn", cb.count("turn:Bob"), n)
	s.do(func() { s.g.PlayerTurn(bobID, position.NORTH) })
	if !ca.has("turn:Bob#1") || !cb.has("turn:Bob#1") {
		t.Errorf("Alice %v", ca.events())
	}

	s.do(func() { s.g.PlayerLogout(bobID) })
	if s.player("Bob") != nil {
		t.Fatal("Bob's still online")
	}
	if !ca.has("remove:Bob@114,105,7#1") || !cb.has("disconnect") || !ca.has("effect:2@114,105,7") {
		t.Errorf("logout: Alice %v | Bob %v", ca.events(), cb.events())
	}
	saved := s.store.get(2)
	mustEq(t, "saved position", saved.LoginPos, position.New(114, 105, 7))
	if saved.LastLogout == 0 || s.store.online[2] {
		t.Errorf("record saved: %+v online=%v", saved, s.store.online[2])
	}
	if s.g.Status.PlayersOnline() != 1 || s.g.Status.IsOnline("bob") {
		t.Error("status after logout")
	}

	cb2 := s.login("Bob", 20)
	if !cb2.has("add(own):Bob@114,105,7#1") || !ca.has("add:Bob@114,105,7#1") {
		t.Errorf("relogin: Bob %v", cb2.events())
	}
}

func TestLookAt(t *testing.T) {
	s := newScenario(t, "")
	s.store.add("Alice", s.record(1, position.New(110, 105, 7)))
	rec := s.record(2, position.New(112, 105, 7))
	rec.Sex = 0
	rec.Vocation = 1
	rec.Description = ", a test"
	s.store.add("Bea", rec)
	ca := s.login("Alice", 10)
	s.login("Bea", 20)
	var id uint32
	s.do(func() {
		id = s.g.PlayerByName("Alice").ID()
		it := mustItem(t, s.g, s.ids.plain, 0)
		s.g.Map.TileAt(position.New(110, 106, 7)).InternalAddItem(it)
	})

	s.do(func() { s.g.PlayerLookAt(id, position.New(112, 105, 7), 0, 1) })
	if !ca.has("text:0x19:You see Bea, a test (Level 20). She is a sorcerer.") {
		t.Errorf("player look: %v", ca.events())
	}
	s.do(func() { s.g.PlayerLookAt(id, position.New(110, 105, 7), 0, 1) })
	if !ca.has("text:0x19:You see yourself. You are a knight.") {
		t.Errorf("look itself: %v", ca.events())
	}
	s.do(func() { s.g.PlayerLookAt(id, position.New(110, 106, 7), 0, 1) })
	typ := s.g.Items.Get(int32(s.ids.plain))
	want := "You see " + itemNameDescription(typ, nil, -1, true)
	found := false
	for _, e := range ca.events() {
		if strings.HasPrefix(e, "text:0x19:"+want) {
			found = true
		}
	}
	if !found {
		t.Errorf("item look (expected %q): %v", want, ca.events())
	}
	s.do(func() { s.g.PlayerLookAt(id, position.New(110, 125, 7), 0, 1) })
	s.do(func() { s.g.PlayerLookAt(id, position.New(10, 10, 7), 0, 1) })
	mustEq(t, "cancellations", ca.count("cancel:Sorry, not possible."), 2)
}
