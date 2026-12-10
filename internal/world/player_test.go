// SPDX-License-Identifier: GPL-3.0-or-later

package world

import (
	"fmt"
	"testing"
	"time"

	"github.com/bitebait/otz/internal/datapack"
	"github.com/bitebait/otz/internal/enums"
)

func TestMutedConditionAndYell(t *testing.T) {
	s, cl := combatScenario(t, "", cfx{"Alice", pos(110, 105, 7), 4})
	s.must(func() {
		g := s.g
		now := clockAt(g, 10000)
		alice := s.pl("Alice")
		alice.level = 2
		alice.addCondition(ConditionSpec{Type: conditionMuted, ID: enums.CONDITIONID_DEFAULT, Ticks: 5000})
		mark := len(cl["Alice"].events())
		g.PlayerSay(alice.id, 0, enums.SPEAK_SAY, "", "oi")
		wantEvents(t, "muted", only(since(cl["Alice"], mark), "text:", "say:"), []string{"text:0x1a:You are still muted for 5 seconds."})
		*now += 6000
		alice.tickConditions(500)
		if alice.HasCondition(conditionMuted, 0) {
			t.Error("MUTED should have ended")
		}
		mark = len(cl["Alice"].events())
		g.PlayerSay(alice.id, 0, enums.SPEAK_YELL, "", "oi")
		wantEvents(t, "yell", only(since(cl["Alice"], mark), "icons", "say:"), []string{"icons:0", fmt.Sprintf("say:Alice:%d:OI@110,105,7", enums.SPEAK_YELL)})
		mark = len(cl["Alice"].events())
		g.PlayerSay(alice.id, 0, enums.SPEAK_YELL, "", "oi")
		wantEvents(t, "second yell", only(since(cl["Alice"], mark), "cancel:", "say:"), []string{"cancel:You are exhausted."})
		alice.level = 1
		alice.conditions = nil
		mark = len(cl["Alice"].events())
		g.PlayerSay(alice.id, 0, enums.SPEAK_YELL, "", "oi")
		wantEvents(t, "level 1", only(since(cl["Alice"], mark), "text:", "say:", "icons"), []string{"text:0x1a:You may not yell as long as you are on level 1."})
		alice.group.Flags |= 1 << enums.PlayerFlag_CannotBeMuted
		mark = len(cl["Alice"].events())
		g.PlayerSay(alice.id, 0, enums.SPEAK_YELL, "", "oi")
		g.PlayerSay(alice.id, 0, enums.SPEAK_YELL, "", "oi")
		wantEvents(t, "flag", only(since(cl["Alice"], mark), "say:", "icons"), []string{
			fmt.Sprintf("say:Alice:%d:OI@110,105,7", enums.SPEAK_YELL), fmt.Sprintf("say:Alice:%d:OI@110,105,7", enums.SPEAK_YELL)})
		alice.addCondition(ConditionSpec{Type: conditionMuted, ID: enums.CONDITIONID_DEFAULT, Ticks: 30000, SubID: 1})
		mark = len(cl["Alice"].events())
		g.PlayerSay(alice.id, 0, enums.SPEAK_YELL, "", "oi")
		wantEvents(t, "flag with mute 1", only(since(cl["Alice"], mark), "cancel:", "say:"), []string{"cancel:You are exhausted."})
	})
}

func TestIsMutedPrivateAndGuildChannelsEscape(t *testing.T) {
	s, cl := chatScenario(t, "", cfx{"Alice", pos(110, 105, 7), 1})
	s.must(func() {
		g, alice := s.g, s.pl("Alice")
		alice.level = 10
		g.PlayerCreatePrivateChannel(alice.id)
		alice.addCondition(ConditionSpec{Type: conditionMuted, ID: enums.CONDITIONID_DEFAULT, Ticks: 30000})
		check := func(ch uint16, t enums.SpeakClasses, want bool) {
			if _, mute := alice.isMuted(ch, t); mute != want {
				s.t.Errorf("isMuted (%d, %d)=%v, expected %v", ch, t, mute, want)
			}
		}
		check(100, enums.SPEAK_CHANNEL_Y, false)
		check(0, enums.SPEAK_CHANNEL_Y, false)
		check(5, enums.SPEAK_CHANNEL_Y, true)
		check(100, enums.SPEAK_CHANNEL_O, true)
		check(0, enums.SPEAK_PRIVATE_PN, false)
		am := mark(cl["Alice"])
		g.PlayerSay(alice.id, 5, enums.SPEAK_CHANNEL_Y, "", "x")
		wantEvents(t, "muted", chatEv(cl["Alice"], am, "text:"), []string{"text:0x1a:You are still muted for 30 seconds."})
		g.PlayerSay(alice.id, 100, enums.SPEAK_CHANNEL_Y, "", "privado")
		if !cl["Alice"].has("tochan:100:15:Alice:privado:0") {
			t.Fatal("the private escapes the silence")
		}
	})
}

func giveBackpackWithItems(t *testing.T, g *Game, p *Player, items ...*Item) *Item {
	t.Helper()
	bag := mustItem(t, g, bagID, 1)
	if rv, _ := g.AddPlayerItem(p, bag, false, SLOT_BACKPACK); rv != enums.RET_NOERROR {
		t.Fatalf("backpack: %v", rv)
	}
	for _, it := range items {
		bag.internalAddThing(it)
	}
	return bag
}

func recordedTextMessage(class enums.MessageClasses, text string) string {
	return fmt.Sprintf("text:%#x:%s", int32(class), text)
}

func TestSkullAndDisappearPackets(t *testing.T) {
	s, clients := combatScenario(t, "useFragHandler = true\n", cfx{"Alice", pos(110, 105, 7), 4}, cfx{"Bob", pos(111, 105, 7), 4})
	s.must(func() {
		g := s.g
		clockAt(g, 100_000)
		p, b := s.pl("Alice"), s.pl("Bob")
		client := clients["Alice"]
		mark := len(client.events())
		p.setSkullEnd(g.nowSeconds()+10, false, enums.SKULL_RED)
		p.setSkullEnd(g.nowSeconds()+20, false, enums.SKULL_BLACK)
		wantEvents(t, "skull", only(since(client, mark), "skull:Alice"), []string{"skull:Alice:4", "skull:Alice:5"})
		p.attacked = &b.Creature
		mark = len(client.events())
		g.removePlacedCreature(&b.Creature)
		got := only(since(client, mark), "canceltarget", "remove:Bob")
		if len(got) != 2 || got[0] != "canceltarget" {
			t.Fatalf("disappearance: %v", got)
		}
	})
}

func TestBlackSkullClearsWithoutCancel(t *testing.T) {
	s, clients := combatScenario(t, "useFragHandler = true\nuseBlackSkull = true\ndailyFragsToRedSkull = 1\ndailyFragsToBlackSkull = 1\n", cfx{"Alice", pos(110, 105, 7), 4}, cfx{"Bob", pos(111, 105, 7), 4})
	s.must(func() {
		g := s.g
		clockAt(g, 1_000_000_000)
		p, b := s.pl("Alice"), s.pl("Bob")
		s.store.unjustified = map[uint32][]int64{p.guid: {g.nowSeconds() - 1}}
		p.attacked, p.followed = &b.Creature, &b.Creature
		client := clients["Alice"]
		mark := len(client.events())
		p.addUnjustifiedKill(b, true)
		if p.skull != enums.SKULL_BLACK || p.attacked != nil || p.followed != nil {
			t.Fatal("BLACK kept the aim or was not applied")
		}
		wantEvents(t, "0xA3", only(since(client, mark), "canceltarget"), nil)
	})
}

func TestBlackSkullDestroysSummons(t *testing.T) {
	const cfg = "useFragHandler = true\nuseBlackSkull = true\ndailyFragsToRedSkull = 1\ndailyFragsToBlackSkull = 1\n"
	s, clients := combatScenario(t, cfg, cfx{"Alice", pos(110, 105, 7), 4}, cfx{"Bob", pos(111, 105, 7), 4})
	s.must(func() {
		g, p, victim := s.g, s.pl("Alice"), s.pl("Bob")
		pet := g.newMonster(&datapack.MonsterType{Name: "Rat", Health: 30, HealthMax: 30, IsAttackable: true})
		if !g.placeNewMonster(pet, pos(112, 105, 7), false, false, false) {
			t.Error("Failed to create summon")
			return
		}
		pet.setMaster(&p.Creature)
		if !p.addUnjustifiedKill(victim, true) || p.skull != enums.SKULL_RED || pet.health != 30 || pet.master != &p.Creature {
			t.Error("Red skull must preserve summon")
			return
		}
		p.attacked, p.followed = &victim.Creature, &victim.Creature
		pet.monster.attacked = &victim.Creature
		s.store.unjustified = map[uint32][]int64{p.guid: {g.nowSeconds() - 1}}
		client := clients["Alice"]
		mark := len(client.events())
		p.addUnjustifiedKill(victim, true)
		if p.skull != enums.SKULL_BLACK || p.attacked != nil || p.followed != nil {
			t.Error("Black skull left target or follow")
		}
		if pet.health != 0 || pet.master != nil || pet.monster.attacked != nil || len(p.Summons()) != 0 {
			t.Errorf("Black skull left summon: life=%d, master=%t, target=%t, summons=%d",
				pet.health, pet.master != nil, pet.monster.attacked != nil, len(p.Summons()))
		}
		wantEvents(t, "0xA3", only(since(client, mark), "canceltarget"), nil)
	})
}

func TestPongTimeoutWaitsForPvE(t *testing.T) {
	e := stateScenario(t, "", time.Unix(60, 0))
	e.s.must(func() {
		g, p := e.s.g, e.s.pl("Alice")
		p.lastPong = g.now() - 60000
		p.addInFightTicksFor(false, 1000)
		g.PlayerLogout(p.id)
		if !e.cl["Alice"].has("cancel:You may not logout during or immediately after a fight!") || p.IsRemoved() {
			t.Error("normal logout in combat should be refused")
		}
		g.ClientDetached(p.id, e.cl["Alice"])
		g.creatureThink(&p.Creature, 500)
		e.vs.advance(1000)
		g.creatureThink(&p.Creature, 500)
		if p.IsRemoved() || p.pzLocked {
			t.Error("PvE must keep the player without session until the end of the fight, even without pzLock")
			return
		}
		e.vs.advance(1)
		g.creatureThink(&p.Creature, 500)
		if !p.IsRemoved() {
			t.Error("player without session should leave on think after INFIGHT")
		}
		bob := e.s.pl("Bob")
		g.PlayerLogout(bob.id)
		if !bob.IsRemoved() {
			t.Error("Normal logout out of combat should keep working.")
		}
	})
}

func TestThinkReadsTileBeforePongTimeout(t *testing.T) {
	e := stateScenario(t, "", time.Unix(600, 0))
	e.s.do(func() {
		g := e.s.g
		p := g.PlayerByName("Alice")
		at := p.Position()
		p.RegisterEvent("Idle")
		p.lastPong = g.now() - 60000
		called := false
		g.Scripts = creatureThinkProbe{GameScripts: g.Scripts, think: func(c *Creature) {
			called = true
			if c.IsRemoved() || c.Position() != at || c.Tile() == nil || g.Map.TileAt(c.Position()) != c.Tile() {
				t.Error("Idle event received a creature without valid tile")
			}
		}}
		g.creatureThink(&p.Creature, eventCreatureThinkInterval)
		if !called || !p.IsRemoved() || g.PlayerByName("Alice") != nil {
			t.Errorf("think=%v, removed=%v", called, p.IsRemoved())
		}
	})
}

func TestStopAttackAtExitOnPing(t *testing.T) {
	for _, tc := range []struct {
		name, cfg       string
		connected, stop bool
	}{
		{name: "no client with the flag", cfg: "stopAttackingAtExit = true", stop: true},
		{name: "no client without the flag"},
		{name: "connected client with the flag", cfg: "stopAttackingAtExit = true", connected: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, clients := combatScenario(t, tc.cfg, cfx{"Alice", pos(110, 105, 7), 1}, cfx{"Bob", pos(111, 105, 7), 1})
			s.must(func() {
				g, p := s.g, s.pl("Alice")
				target := &s.pl("Bob").Creature
				now := clockAt(g, 10000)
				p.lastPing, p.lastPong = *now, *now
				if !tc.connected {
					p.client = nil
				}
				client := clients["Alice"]
				m := mark(client)
				want := target
				if tc.stop {
					want = nil
				}
				for _, nextPing := range []int64{15000, 20000} {
					p.attacked, p.followed = target, target
					*now = nextPing - 1
					p.onThink(1000)
					if p.attacked != target || p.followed != target || p.lastPing != nextPing-5000 {
						t.Fatalf("target and ping should wait 5 s (%d ms border)", nextPing)
					}
					*now = nextPing
					p.onThink(1000)
					if p.lastPing != nextPing {
						t.Errorf("Last ping=%d, expected %d", p.lastPing, nextPing)
					}
					if p.attacked != want || p.followed != want {
						t.Errorf("in %d ms: attacked=%t, followed=%t", nextPing, p.attacked != nil, p.followed != nil)
					}
				}
				var pings []string
				if tc.connected {
					pings = []string{"ping", "ping"}
				}
				wantEvents(t, tc.name, chatEv(client, m, "ping", "canceltarget"), pings)
			})
		})
	}
}
