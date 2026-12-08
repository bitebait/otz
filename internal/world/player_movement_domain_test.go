// SPDX-License-Identifier: GPL-3.0-or-later

package world

import (
	"strconv"
	"testing"
	"time"

	"github.com/bitebait/otz/internal/datapack"
	"github.com/bitebait/otz/internal/enums"
	"github.com/bitebait/otz/internal/persist"
	"github.com/bitebait/otz/internal/position"
)

type tileItemSpy struct {
	*recScripts
	calls []string
}

func (s *tileItemSpy) OnTileItemAdded(_ *Tile, it *Item) {
	s.calls = append(s.calls, "add:"+strconv.Itoa(int(it.ActionID())))
}
func (s *tileItemSpy) OnTileItemRemoved(_ *Tile, it *Item) {
	s.calls = append(s.calls, "remove:"+strconv.Itoa(int(it.ActionID())))
}

type ipBanSpyStore struct {
	*spyStore
	ipBans []uint32
}

// Preload reads the basic fields and leaves the last IP unread.
func (s *ipBanSpyStore) LoadPlayer(name string, preLoad bool) (persist.PlayerRecord, bool) {
	rec, ok := s.spyStore.LoadPlayer(name, preLoad)
	if preLoad {
		rec.LastIP = 0
	}
	return rec, ok
}

func (s *ipBanSpyStore) AddNotation(uint32, uint32, string, uint32, uint32, string) bool { return true }
func (s *ipBanSpyStore) GetNotationsCount(uint32, uint32) uint32                         { return 0 }
func (s *ipBanSpyStore) AddIPBanishment(ip uint32, _ int64, _ uint32, _ string, _, _ uint32, _ string) bool {
	s.ipBans = append(s.ipBans, ip)
	return true
}

func monsterOf(t *testing.T, g *Game, p position.Position) *Creature {
	t.Helper()
	m := g.newMonster(&datapack.MonsterType{Health: 200, HealthMax: 200, IsAttackable: true})
	if !g.placeNewMonster(m, p, false, false, false) {
		t.Fatalf("placement in %v", p)
	}
	return m
}

func biterAt(t *testing.T, g *Game, p position.Position) *monster {
	t.Helper()
	typ := &datapack.MonsterType{Name: "Biter", Health: 100, HealthMax: 100, BaseSpeed: 200, IsHostile: true, IsAttackable: true,
		TargetDistance: 1, Attacks: []datapack.MonsterSpell{{IsCombatSpell: true, CombatType: enums.COMBAT_PHYSICALDAMAGE, IsMelee: true,
			Interval: 2000, Chance: 100, Range: 1, MinCombatValue: -10, MaxCombatValue: -10}}}
	m := g.newMonster(typ)
	if !g.placeNewMonster(m, p, false, false, false) {
		t.Fatalf("Monster placement in %v", p)
	}
	return m.monster
}

func countEvents(ev []string, want string) int {
	n := 0
	for _, e := range ev {
		if e == want {
			n++
		}
	}
	return n
}

func farTarget(t *testing.T, g *Game) *Creature { return monsterOf(t, g, pos(116, 108, 7)) }

func TestAutoWalkAcrossFloorChange(t *testing.T) {
	s := newScenario(t, "")
	s.store.add("Alice", s.record(1, position.New(110, 105, 7)))
	ca := s.login("Alice", 10)
	var id uint32
	s.do(func() {
		p := s.g.PlayerByName("Alice")
		id = p.ID()
		p.baseSpeed = 1500
		st := s.g.Map.TileAt(position.New(113, 105, 7))
		st.SetFlag(TILESTATE_FLOORCHANGE | TILESTATE_FLOORCHANGE_NORTH)
	})
	s.do(func() { s.g.PlayerAutoWalk(id, []position.Direction{position.EAST, position.EAST, position.EAST}) })
	s.waitFor("Alice chegar ao andar de cima", 5*time.Second, func() bool { return s.pos("Alice") == position.New(113, 104, 6) })
	if !ca.has("move:Alice:112,105,7#1>113,105,7#1 tp=false") || !ca.has("move:Alice:113,105,7#1>113,104,6#1 tp=true") {
		t.Errorf("events: %v", ca.events())
	}

	s.do(func() { s.g.Map.TileAt(position.New(113, 103, 6)).ground = nil })
	n := ca.count("cancelwalk")
	s.do(func() { s.g.PlayerMove(id, position.NORTH) })
	s.waitFor("o cancelamento do passo", 3*time.Second, func() bool { return ca.count("cancelwalk") > n })
	if !ca.has("cancel:Sorry, not possible.") {
		t.Errorf("without the message: %v", ca.events())
	}
	mustEq(t, "position after the block", s.pos("Alice"), position.New(113, 104, 6))
}
