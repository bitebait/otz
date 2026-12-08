// SPDX-License-Identifier: GPL-3.0-or-later

package world

import (
	"fmt"
	"testing"
	"time"

	"github.com/bitebait/otz/internal/datapack"
	"github.com/bitebait/otz/internal/enums"
)

func TestRestoreCreatureLight(t *testing.T) {
	for _, tc := range []struct {
		name         string
		level, color int32
		expire       bool
		equipTorch   bool
	}{
		{name: "monstro_expiracao", level: 3, color: 215, expire: true},
		{name: "monstro_remocao", level: 3, color: 215},
		{name: "monstro_sem_luz"},
		{name: "jogador_equipado", equipTorch: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, clients := combatScenario(t, "", cfx{"Alice", pos(110, 105, 7), 4})
			s.must(func() {
				g := s.g
				now := clockAt(g, 10000)
				observer := clients["Alice"]
				wantInternal := enums.LightInfo{Level: uint32(tc.level), Color: uint32(tc.color)}
				wantLight := wantInternal
				var c *Creature
				if tc.equipTorch {
					p := s.pl("Alice")
					torch := mustItem(t, g, 2051, 1)
					if rv, _ := g.AddPlayerItem(p, torch, false, SLOT_RIGHT); rv != enums.RET_NOERROR {
						t.Errorf("gear torch: %v", rv)
						return
					}
					typ := torch.Type()
					wantLight = enums.LightInfo{Level: uint32(typ.LightLevel), Color: uint32(typ.LightColor)}
					if wantLight.Level == 0 || p.InventoryItem(SLOT_RIGHT) != torch {
						t.Error("light torch absent in the right hand")
						return
					}
					c = &p.Creature
				} else {
					c = g.newMonster(&datapack.MonsterType{
						Name: "Rat", Health: 20, HealthMax: 20, LightLevel: tc.level, LightColor: tc.color,
					})
					if !g.placeNewMonster(c, pos(111, 105, 7), false, false, false) {
						t.Error("monster didn't get on the map")
						return
					}
				}
				if got := c.CreatureLight(); got != wantLight {
					t.Errorf("initial light %+v, expected %+v", got, wantLight)
				}

				const duration = 1000 // CONDITION_LIGHT deadline in milliseconds.
				spec := ConditionSpec{
					Type: conditionLight, ID: enums.CONDITIONID_COMBAT, Ticks: duration, LightLevel: 20, LightColor: 206,
				}
				event := func(l enums.LightInfo) string {
					return fmt.Sprintf("light:%s:%d:%d", c.Name(), l.Level, l.Color)
				}
				mark := len(observer.events())
				if !g.ApplyCondition(c.ID(), spec) || c.getCondition(spec.Type, spec.ID, 0) == nil {
					t.Error("LIGHT was not applied")
					return
				}
				wantEvents(t, "apply", only(since(observer, mark), "light:"), []string{event(enums.LightInfo{Level: 20, Color: 206})})

				mark = len(observer.events())
				var wantEventsAfter []string
				if tc.expire {
					*now += duration + 1
					c.tickConditions(duration + 1)
					wantEventsAfter = append(wantEventsAfter, event(enums.LightInfo{Level: 19, Color: 206}))
				} else if !g.RemoveCondition(c.ID(), spec.Type, 0) {
					t.Error("LIGHT has not been removed")
				}
				if c.getCondition(spec.Type, spec.ID, 0) != nil {
					t.Error("LIGHT is still active")
				}
				if got := c.internalLight; got != wantInternal {
					t.Errorf("restored internal light %+v, expected %+v", got, wantInternal)
				}
				if got := c.CreatureLight(); got != wantLight {
					t.Errorf("restored effective light %+v, expected %+v", got, wantLight)
				}
				wantEventsAfter = append(wantEventsAfter, event(wantLight))
				wantEvents(t, "publish the light at the end", only(since(observer, mark), "light:"), wantEventsAfter)
			})
		})
	}
}

type outfitChangeHooks struct {
	*recScripts
	onOutfit func(actor *Creature, next enums.Outfit) bool
}

func (s outfitChangeHooks) OnOutfit(actor *Creature, next enums.Outfit) bool {
	return s.onOutfit(actor, next)
}

func TestOutfitChangesDispatchWorldHooks(t *testing.T) {
	s, clients, _ := apiScenario(t, "", "Alice", "Bob")
	s.do(func() {
		g, alice := s.g, s.pl("Alice")
		actor := &alice.Creature
		old := actor.CurrentOutfit()
		next := enums.Outfit{LookType: 131}
		allow := false
		var calls int
		g.Scripts = outfitChangeHooks{s.scripts, func(c *Creature, requested enums.Outfit) bool {
			calls++
			expected := next
			if calls == 2 {
				expected = old
			}
			if c != actor || c.CurrentOutfit() != old || requested != expected {
				t.Errorf("OnOutfit #%d received actor=%p, current=%v, request=%v", calls, c, c.CurrentOutfit(), requested)
			}
			return allow
		}}

		bob := clients["Bob"]
		mark := len(bob.events())
		g.ChangeOutfit(actor, next)
		mustEq(t, "orders after veto", calls, 1)
		mustEq(t, "appearance after veto", actor.CurrentOutfit(), old)
		mustEq(t, "standard appearance after visual veto", actor.DefaultOutfit(), next)
		wantEvents(t, "OnOutfit veto", only(since(bob, mark), "outfit:"), nil)

		allow = true
		g.ChangeOutfit(actor, old)
		mustEq(t, "callbacks after identical outfit change", calls, 2)
		wantEvents(t, "unchanged outfit", only(since(bob, mark), "outfit:"), nil)

		g.ChangeOutfit(actor, next)
		mustEq(t, "dispatches after exit allowed", calls, 3)
		mustEq(t, "appearance after allowing", actor.CurrentOutfit(), next)
		wantEvents(t, "change allowed", only(since(bob, mark), "outfit:"), []string{"outfit:Alice:131"})

		mark = len(bob.events())
		g.internalCreatureChangeOutfit(actor, next, true)
		mustEq(t, "dispatches after forced change", calls, 3)
		wantEvents(t, "forced change with identical outfit", only(since(bob, mark), "outfit:"), []string{"outfit:Alice:131"})
	})
}

func TestCreatureMaxima(t *testing.T) {
	c := Creature{health: 71, mana: 17}
	for _, tc := range []struct {
		bits uint32
		want int32
	}{
		{2_147_483_647, 2_147_483_647},
		{2_147_483_648, -2_147_483_648},
		{4_294_967_295, -1},
	} {
		c.SetMaxHealth(tc.bits)
		c.SetMaxMana(tc.bits)
		if c.MaxHealth() != tc.want || c.MaxMana() != tc.want || c.Health() != 71 || c.Mana() != 17 {
			t.Errorf("%#x: maximum %d/%d, current %d/%d; expected %d/%d and 71/17",
				tc.bits, c.MaxHealth(), c.MaxMana(), c.Health(), c.Mana(), tc.want, tc.want)
		}
	}
}

func TestCreatureSightUnsignedBounds(t *testing.T) {
	for _, tc := range []struct {
		name     string
		ox, oy   uint16
		oz       uint16
		tx, ty   uint16
		tz       uint16
		npc, see bool
	}{
		{"X baixo", 5, 100, 7, 6, 100, 7, false, false},
		{"Y baixo", 100, 5, 7, 100, 6, 7, false, false},
		{"limite inferior", 11, 100, 7, 0, 100, 7, false, true},
		{"limite superior", 11, 100, 7, 22, 111, 7, false, true},
		{"beyond sight range", 11, 100, 7, 23, 111, 7, false, false},
		{"surface to underground", 50, 100, 7, 49, 99, 8, false, false},
		{"subsolo na borda projetada", 13, 100, 8, 0, 87, 10, false, true},
		{"underground with projected X below range", 12, 100, 8, 10, 100, 10, false, false},
		{"underground outside projected range", 13, 100, 8, 0, 86, 10, false, false},
		{"underground three floors apart", 50, 100, 8, 47, 97, 11, false, false},
		{"NPC X baixo", 7, 100, 7, 8, 100, 7, true, false},
		{"NPC Y baixo", 100, 5, 7, 100, 6, 7, true, false},
		{"NPC limite X/Y", 8, 6, 7, 0, 0, 7, true, true},
		{"NPC outro piso", 100, 100, 8, 100, 100, 9, true, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c := Creature{tile: &Tile{pos: pos(tc.ox, tc.oy, tc.oz)}}
			target := pos(tc.tx, tc.ty, tc.tz)
			var got bool
			if tc.npc {
				got = npcCanSee(&NPC{Creature: c}, target)
			} else {
				got = (&monster{c: &c}).sees(target)
			}
			if got != tc.see {
				t.Errorf("%v view for %v = %v, expected %v", c.Position(), target, got, tc.see)
			}
		})
	}
}

func TestTorchLightFollowsInventory(t *testing.T) {
	e := stateScenario(t, "", time.Unix(0, 0))
	viewer := &recClient{name: "viewer"}
	e.s.do(func() {
		g := e.s.g
		alice := g.PlayerByName("Alice")
		bob := g.PlayerByName("Bob")
		bob.cast.viewers = append(bob.cast.viewers, &castViewer{client: viewer, owner: bob})
		defer func() { bob.cast.viewers = nil }()
		torch := mustItem(t, g, 2050, 1)
		if rv, _ := g.AddPlayerItem(alice, torch, false, SLOT_RIGHT); rv != enums.RET_NOERROR {
			t.Errorf("torch placement: %v", rv)
			return
		}
		torch = g.TransformItem(torch, 2051, -1)
		if torch == nil {
			t.Error("transformation to torch lit failed")
			return
		}
		light := alice.CreatureLight()
		if light.Level == 0 || light.Level != uint32(torch.Type().LightLevel) || light.Color != uint32(torch.Type().LightColor) {
			t.Errorf("torch light on: %+v", light)
		}
		packet := fmt.Sprintf("light:Alice:%d:%d", light.Level, light.Color)
		for _, client := range []*recClient{e.cl["Alice"], e.cl["Bob"], viewer} {
			if !client.has(packet) {
				t.Errorf("lightless torch for %s", client.name)
			}
		}
		if rv := g.RemoveItem(torch, -1); rv != enums.RET_NOERROR {
			t.Errorf("torch removal: %v", rv)
		}
		for _, client := range []*recClient{e.cl["Alice"], e.cl["Bob"], viewer} {
			if !client.has("light:Alice:0:0") {
				t.Errorf("removal without erasing light for %s", client.name)
			}
		}
	})
}

func TestSummonWalkthroughUsesMaster(t *testing.T) {
	s, _ := moveScenario(t)
	s.must(func() {
		alice, bob := s.pl("Alice"), s.pl("Bob")
		alice.group = &datapack.Group{CustomFlags: 1 << enums.PlayerCustomFlag_CanWalkthrough}
		bob.group = &datapack.Group{CustomFlags: 1 << enums.PlayerCustomFlag_IsWalkable}
		pet := &Creature{master: &alice.Creature}
		otherPet := &Creature{master: &bob.Creature}
		neutral, solid := &Creature{}, &Creature{}
		if !pet.CanWalkthrough(solid) {
			t.Error("invocation must go through what your master goes through")
		}
		if !neutral.CanWalkthrough(otherPet) {
			t.Error("creature must cross the invocation when it crosses her master")
		}
		if neutral.CanWalkthrough(solid) || !pet.CanWalkthrough(pet) || !alice.CanWalkthrough(otherPet) {
			t.Error("solid target controls, identity or player observer diverged")
		}
	})
}
