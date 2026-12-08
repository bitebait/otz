// SPDX-License-Identifier: GPL-3.0-or-later

package boot

import (
	"encoding/binary"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/bitebait/otz/internal/enums"
	"github.com/bitebait/otz/internal/position"
	"github.com/bitebait/otz/internal/testclient"
	"github.com/bitebait/otz/internal/tools"
	"github.com/bitebait/otz/internal/world"
	lua "github.com/yuin/gopher-lua"
)

func TestAttackTargetEventCanVetoSelection860(t *testing.T) {
	const absentID uint32 = 0x1fffffff
	w := startObservedGame(t, observedGameConfig{
		config:          "worldType = \"open\"\nprotectionLevel = 1\n",
		place:           placeObservedGameCharacters(levelEightKnight, levelEightKnight, nil, nil),
		noAmbientSpawns: true,
	})
	client, bobClient := w.clients["Alice"], w.clients["Bob"]
	actorID, targetID := client.V.Self, bobClient.V.Self
	doc, err := tools.ParseXML("target_callbacks.xml", []byte(`<creaturescripts>
		<event type="target" name="TargetBuffer" event="buffer"><![CDATA[
			targetEventTrace = targetEventTrace .. string.format("buffer:%d:%d;", cid, target)
			_result = true
		]]></event>
		<event type="target" name="TargetFunction" event="script"><![CDATA[
			function onTarget(cid, target)
				targetEventTrace = targetEventTrace .. string.format("function:%d:%d;", cid, target)
				return allowTarget
			end
		]]></event>
		<event type="combat" name="CombatFunction" event="script"><![CDATA[
			function onCombat(cid, target)
				targetEventTrace = targetEventTrace .. "combat;"
				return true
			end
		]]></event>
	</creaturescripts>`))
	if err != nil {
		t.Fatal(err)
	}
	w.onQueue(func(g *world.Game) {
		alice, bob := g.PlayerByName("Alice"), g.PlayerByName("Bob")
		g.PlayerSetFightModes(actorID, world.FIGHTMODE_BALANCED, world.CHASEMODE_STANDSTILL, world.SECUREMODE_OFF)
		g.PlayerSetAttackedCreature(actorID, targetID)
		if alice.Target() != &bob.Creature || g.CreatureByID(absentID) != nil {
			t.Error("fixture requires Bob as initial target and a UID non-existent")
		}
		bob.Tile().SetFlag(world.TILESTATE_PROTECTIONZONE)
		for _, node := range doc.Root.Children {
			if node.Type == tools.ElementNode && !w.s.Scripts.CreatureEvents.ParseEventNode(node, "", false) {
				t.Error("failure to load the XML of events")
			}
		}
		for _, name := range []string{"TargetFunction", "TargetBuffer", "CombatFunction"} {
			if !alice.RegisterEvent(name) {
				t.Errorf("failure to bind %s to Alice", name)
			}
		}
	})
	if t.Failed() {
		t.FailNow()
	}
	// 0xAB delimits Alice's earlier queued tasks.
	barrier := func(t *testing.T) {
		t.Helper()
		if err := client.RequestChannels(); err != nil {
			t.Fatal(err)
		}
		if _, err := client.WaitOp(0xAB, 5*time.Second); err != nil {
			t.Fatal(err)
		}
	}
	barrier(t) // Drain login notices before measuring refusals.

	traceWithBoth := fmt.Sprintf("function:%d:%d;buffer:%d:%d;", actorID, targetID, actorID, targetID)
	for _, tc := range []struct {
		name  string
		id    uint32
		allow bool
		trace string
		msg   string
	}{
		{name: "veto before protection zone check", id: targetID, trace: traceWithBoth},
		{name: "own UID", id: actorID, msg: "You may not attack this player."},
		{name: "missing UID", id: absentID},
		{name: "no veto in protection zone", id: targetID, allow: true, trace: traceWithBoth, msg: "You may not attack a person in a protection zone."},
	} {
		t.Run(tc.name, func(t *testing.T) {
			w.onQueue(func(g *world.Game) {
				if !tc.allow && tc.id == targetID && g.PlayerByName("Alice").Target() == nil {
					t.Error("Prior target was already clear before 0xA1")
				}
				state := w.s.Scripts.CreatureEvents.Interface().State()
				state.SetGlobal("targetEventTrace", lua.LString(""))
				state.SetGlobal("allowTarget", lua.LBool(tc.allow))
			})
			mark := len(client.Hist)
			// The attack request carries the target ID and two reserved 32-bit values.
			var request [13]byte
			request[0] = 0xA1
			binary.LittleEndian.PutUint32(request[1:], tc.id)
			if err := client.Raw(request[:]...); err != nil {
				t.Fatal(err)
			}
			barrier(t)
			var replies []testclient.Event
			for _, event := range client.Hist[mark:] {
				if event.Op == 0xB4 || event.Op == 0xA3 {
					replies = append(replies, event)
				}
			}
			if tc.msg != "" && len(replies) > 0 && matchesGameText(enums.MSG_STATUS_SMALL, tc.msg)(replies[0]) {
				replies = replies[1:]
			} else if tc.msg != "" {
				t.Errorf("%q rejected text missing", tc.msg)
			}
			if len(replies) != 1 || replies[0].Op != 0xA3 || replies[0].ID != 0 {
				t.Errorf("expected only 0xA3 with ID 0 after the text, received %+v", replies)
			}
			w.onQueue(func(g *world.Game) {
				state := w.s.Scripts.CreatureEvents.Interface().State()
				if trace := state.GetGlobal("targetEventTrace").String(); trace != tc.trace {
					t.Errorf("Track Lua %q, expected %q", trace, tc.trace)
				}
				if target := g.PlayerByName("Alice").Target(); target != nil {
					t.Errorf("target still selected: %d", target.ID())
				}
			})
		})
	}
}

func TestAttackTargetEventDispatchesForPlayersAndMonsters(t *testing.T) {
	bobSetup := levelEightKnight
	bobSetup.hp = 300
	ratPos := position.Position{}
	w := startObservedGame(t, observedGameConfig{
		config:          "worldType = \"open\"\nprotectionLevel = 1\n",
		noAmbientSpawns: true,
		place: placeObservedGameCharacters(levelEightKnight, bobSetup, [][2]int32{{-2, 0}}, func(_ *Server, x, y, z int32) {
			ratPos = gameTestPosition(x-2, y, z)
		}),
	})
	actorID, targetID := w.clients["Alice"].V.Self, w.clients["Bob"].V.Self
	events := w.s.Scripts.CreatureEvents
	state := events.Interface().State()
	var actor, target *world.Player
	w.onQueue(func(g *world.Game) {
		actor, target = g.PlayerByID(actorID), g.PlayerByID(targetID)
		g.PlayerSetFightModes(actorID, world.FIGHTMODE_BALANCED, world.CHASEMODE_STANDSTILL, world.SECUREMODE_OFF)
	})

	register := func(t *testing.T, c *world.Creature, kind, callback, params, trace, allow string) {
		t.Helper()
		var names [2]string
		for i := range names {
			names[i] = fmt.Sprintf("WorldTarget_%s_%d", kind, i+1)
		}
		// XML is in reverse order; dispatch follows registration order on the creature.
		for i := len(names) - 1; i >= 0; i-- {
			result := "true"
			if i == 0 {
				result = allow
			}
			xml := fmt.Sprintf(`<event name="%s" type="%s" event="script"><![CDATA[
				function %s(%s)
					trace = trace .. "%d(" .. %s .. ");"
					return %s
				end
			]]></event>`, names[i], kind, callback, params, i+1, trace, result)
			doc, err := tools.ParseXML("world_target_callbacks.xml", []byte(xml))
			if err != nil || !events.ParseEventNode(doc.Root, "", false) {
				t.Errorf("load handler %s: %v", names[i], err)
				return
			}
		}
		for _, name := range names {
			if !c.RegisterEvent(name) {
				t.Errorf("bind handler %s", name)
			}
		}
		t.Cleanup(func() {
			w.onQueue(func(*world.Game) {
				for _, name := range names {
					c.UnregisterEvent(name)
				}
			})
		})
	}
	reset := func(allow bool) {
		state.SetGlobal("trace", lua.LString(""))
		state.SetGlobal("allowFirst", lua.LBool(allow))
		state.SetGlobal("allowShield", lua.LFalse)
	}
	pair := func(args string) string { return "1(" + args + ");2(" + args + ");" }
	wantTrace := func(t *testing.T, want string) {
		t.Helper()
		if got := state.GetGlobal("trace").String(); got != want {
			t.Errorf("trace = %q, expected %q", got, want)
		}
	}

	t.Run("Direction", func(t *testing.T) {
		w.onQueue(func(g *world.Game) {
			register(t, &actor.Creature, "direction", "onDirection", "cid, old, current",
				`string.format("%d,%d,%d", cid, old, current)`, "allowFirst")
			actor.SetDirection(position.NORTH)
			for _, tc := range []struct {
				dir, want position.Direction
				allow     bool
			}{{position.NORTH, position.NORTH, false}, {position.EAST, position.NORTH, false}, {position.EAST, position.EAST, true}} {
				reset(tc.allow)
				g.PlayerTurn(actorID, tc.dir)
				wantTrace(t, pair(fmt.Sprintf("%d,0,%d", actorID, tc.dir)))
				if actor.Direction() != tc.want {
					t.Errorf("direction = %v, expected %v", actor.Direction(), tc.want)
				}
			}
		})
	})

	t.Run("AreaCombat", func(t *testing.T) {
		w.onQueue(func(g *world.Game) {
			register(t, &actor.Creature, "areacombat", "onAreaCombat", "cid, ground, position, aggressive",
				`string.format("%d,%d,%d,%d,%d,%s", cid, ground.itemid, position.x, position.y, position.z, tostring(aggressive))`, "allowFirst")
			pos, tile := target.Position(), target.Tile()
			args := fmt.Sprintf("%d,%d,%d,%d,%d,false", actorID, tile.Ground().ID, pos.X, pos.Y, pos.Z)
			p := world.NewCombatParams()
			p.Aggressive, p.Type = false, enums.COMBAT_HEALING
			hp := target.Health()
			for _, tc := range []struct {
				caster         uint32
				allow, blocked bool
				trace          string
				gain           int32
			}{{actorID, false, false, pair(args), 0}, {actorID, true, true, "", 0}, {actorID, true, false, pair(args), 7}, {0, false, false, "", 7}} {
				reset(tc.allow)
				if tc.blocked {
					tile.SetFlag(world.TILESTATE_TELEPORT)
				}
				g.CombatAreaHealth(tc.caster, pos, nil, 7, 7, p)
				if tc.blocked {
					tile.ResetFlag(world.TILESTATE_TELEPORT)
				}
				wantTrace(t, tc.trace)
				hp += tc.gain
				if target.Health() != hp {
					t.Errorf("area life = %d, expected %d", target.Health(), hp)
				}
			}
		})
	})

	const shield = uint32(enums.ConditionManaShield)
	t.Run("Combat", func(t *testing.T) {
		w.onQueue(func(g *world.Game) {
			register(t, &actor.Creature, "combat", "onCombat", "cid, target",
				`string.format("%d,%d", cid, target)`, "allowFirst")
			p := world.NewCombatParams()
			p.Conditions = []world.ConditionSpec{{Type: shield, Ticks: 60_000}}
			args := pair(fmt.Sprintf("%d,%d", actorID, targetID))
			reset(false)
			g.CombatCondition(actorID, targetID, p)
			wantTrace(t, args)
			if target.HasCondition(shield, 0) {
				t.Error("veto of onCombat missing the condition")
			}
			reset(true)
			g.CombatCondition(actorID, targetID, p)
			wantTrace(t, args)
			if !target.HasCondition(shield, 0) {
				t.Error("onCombat allowed lost condition")
			}
			g.RemoveCondition(targetID, shield, 0)
		})
	})

	t.Run("StatsChange", func(t *testing.T) {
		w.onQueue(func(g *world.Game) {
			shieldParams := world.NewCombatParams()
			shieldParams.Aggressive = false
			shieldParams.Conditions = []world.ConditionSpec{{Type: shield, Ticks: 60_000}}
			g.CombatCondition(0, targetID, shieldParams)
			register(t, &target.Creature, "statschange", "onStatsChange", "cid, attacker, kind, combat, value",
				`string.format("%d,%d,%d,%d,%d", cid, attacker, kind, combat, value)`,
				"allowFirst or (allowShield and kind == 3)")
			hp := target.Health()
			fire := world.NewCombatParams()
			fire.Type = enums.COMBAT_FIREDAMAGE
			stat := func(attacker uint32, kind int, combat enums.CombatType, value int) string {
				return pair(fmt.Sprintf("%d,%d,%d,%d,%d", targetID, attacker, kind, combat, value))
			}
			setMana := func(want int32) { g.CreatureAddMana(&target.Creature, want-target.Mana(), false) }
			check := func(wantHP, wantMana int32, trace string) {
				wantTrace(t, trace)
				if target.Health() != wantHP || target.Mana() != wantMana {
					t.Errorf("life/mana = %d/%d, expected %d/%d", target.Health(), target.Mana(), wantHP, wantMana)
				}
			}

			setMana(20)
			reset(false)
			g.CreatureAddHealth(&target.Creature, 19, enums.MAGIC_EFFECT_UNKNOWN, enums.COLOR_UNKNOWN, false)
			check(hp, 20, stat(0, 0, enums.COMBAT_HEALING, 19))
			reset(true)
			g.CreatureAddHealth(&target.Creature, 19, enums.MAGIC_EFFECT_UNKNOWN, enums.COLOR_UNKNOWN, false)
			hp += 19
			check(hp, 20, stat(0, 0, enums.COMBAT_HEALING, 19))
			reset(false)
			g.CreatureAddMana(&target.Creature, 7, true)
			check(hp, 20, stat(0, 2, enums.COMBAT_HEALING, 7))
			reset(false)
			g.CreatureAddMana(&target.Creature, -41, true)
			check(hp, 20, stat(0, 3, enums.COMBAT_UNDEFINEDDAMAGE, -41))
			reset(true)
			g.CreatureAddMana(&target.Creature, -41, true)
			check(hp, 0, stat(0, 3, enums.COMBAT_UNDEFINEDDAMAGE, -41))
			setMana(20)

			// The shield receives half PvP damage. The first veto prevents both drains.
			reset(false)
			g.CombatHealth(actorID, targetID, -70, -70, fire)
			manaTrace := stat(actorID, 3, enums.COMBAT_FIREDAMAGE, 20)
			healthTrace := stat(actorID, 1, enums.COMBAT_FIREDAMAGE, 15)
			check(hp, 20, manaTrace)
			reset(false)
			state.SetGlobal("allowShield", lua.LTrue)
			g.CombatHealth(actorID, targetID, -70, -70, fire)
			check(hp, 0, manaTrace+healthTrace)
			setMana(20)
			reset(true)
			g.CombatHealth(actorID, targetID, -70, -70, fire)
			hp -= 15
			check(hp, 0, manaTrace+healthTrace)
			reset(false)
			g.CreatureAddHealth(&target.Creature, -500, enums.MAGIC_EFFECT_UNKNOWN, enums.COLOR_UNKNOWN, false)
			check(hp, 0, stat(0, 1, enums.COMBAT_UNDEFINEDDAMAGE, int(hp)))
		})
	})

	t.Run("Follow", func(t *testing.T) {
		w.onQueue(func(g *world.Game) {
			register(t, &actor.Creature, "follow", "onFollow", "cid, target",
				`string.format("%d,%d", cid, target)`, "allowFirst")
			args := pair(fmt.Sprintf("%d,%d", actorID, targetID))
			reset(false)
			g.PlayerFollow(actorID, targetID)
			wantTrace(t, args)
			reset(true)
			g.PlayerFollow(actorID, targetID)
			wantTrace(t, args)
			reset(false)
			g.PlayerFollow(actorID, 0)
			wantTrace(t, "")
		})
	})

	t.Run("Attack", func(t *testing.T) {
		checkAttack := func(c *world.Creature) {
			wantTrace(t, fmt.Sprintf("1(%d,%d);2(%d,0);", c.ID(), targetID, c.ID()))
			if c.Target() != nil {
				t.Errorf("target of %s persisted after veto", c.Name())
			}
		}
		w.onQueue(func(g *world.Game) {
			register(t, &actor.Creature, "attack", "onAttack", "cid, target",
				`string.format("%d,%d", cid, target)`, "allowFirst")
			reset(false)
			g.PlayerSetAttackedCreature(actorID, 0)
			wantTrace(t, "")
			g.PlayerSetAttackedCreature(actorID, targetID)
			if actor.Target() != &target.Creature {
				t.Error("fixture needs to arm the player's attack")
			}
		})
		w.onQueue(func(*world.Game) { checkAttack(&actor.Creature) })

		var rat *world.Creature
		w.onQueue(func(g *world.Game) {
			uid, result := g.CreateMonster("Rat", ratPos, false, false)
			if result != world.MonsterPlaced {
				t.Errorf("create rat: %v", result)
				return
			}
			rat = g.CreatureByID(uid)
			for _, name := range []string{"WorldTarget_attack_1", "WorldTarget_attack_2"} {
				if !rat.RegisterEvent(name) {
					t.Errorf("bind %s to rat", name)
				}
			}
			reset(false)
			if !g.MonsterSetTarget(rat, &target.Creature) || rat.Target() != &target.Creature {
				t.Error("fixture needs to arm the monster attack")
			}
		})
		if rat != nil {
			w.onQueue(func(*world.Game) { checkAttack(rat) })
		}
	})
}

func TestSpellbookDisplaysAvailableSpells860(t *testing.T) {
	const book, slot = 2175, int(world.SLOT_RIGHT)
	druid := gameTestCharacter{voc: 2, level: 8, mana: 103, items: [][3]int{{slot, book, 1}}}
	knight := gameTestCharacter{voc: 4, level: 8, mana: 103, items: druid.items}
	w := startObservedGame(t, observedGameConfig{noAmbientSpawns: true, place: placeObservedGameCharacters(druid, knight, nil, nil)})
	alice, bob := w.clients["Alice"], w.clients["Bob"]
	run := func(c *testclient.Game, stage, code string) {
		t.Helper()
		var ok bool
		w.onQueue(func(*world.Game) {
			ok = w.s.Scripts.Spells.Interface().LoadBuffer(fmt.Sprintf("local cid = %d\n", c.V.Self) + code)
		})
		if !ok {
			t.Fatalf("spellbook Lua at stage %q", stage)
		}
	}
	sprite := gameTestItemSprite(w.gameSessionFixture, book)
	show := func(name string, food, berserk bool) {
		t.Helper()
		c := w.clients[name]
		w.advance(2000)
		hist := w.sendAndObserveGameAction(c, func() error {
			return c.UseItem(testclient.InventoryPos(slot), sprite, 0, 0)
		}, func(e testclient.Event) bool { return e.Op == 0x96 && e.Item != nil && e.Item.ClientID == sprite })
		for _, event := range hist[name] {
			if event.Op != 0x96 || event.Item == nil || event.Item.ClientID != sprite {
				continue
			}
			if strings.Contains(event.Text, "  exevo pan - Food : 120\n") != food ||
				strings.Contains(event.Text, "  exori - Berserk : 115\n") != berserk ||
				!strings.Contains(event.Text, "  utevo lux - Light : 20\n") {
				t.Fatalf("spellbook 2175 for %s, Food=%t Berserk=%t:\n%s", name, food, berserk, event.Text)
			}
			return
		}
		t.Fatal("absent spellbook dialogue")
	}

	run(alice, "before teaching", `
		assert(getPlayerLearnedInstantSpell(cid, "fOoD") == false)
		assert(doPlayerLearnInstantSpell(cid, "No Such Spell") == false)
		assert(getPlayerLearnedInstantSpell(cid, "No Such Spell") == false)
		assert(playerLearnInstantSpell == doPlayerLearnInstantSpell)
	`)
	show("Alice", false, false)
	show("Bob", false, true)

	const verifyLesson = `
		local before = getPlayerInstantSpellCount(cid)
		assert(playerLearnInstantSpell(cid, "fOoD"))
		assert(getPlayerLearnedInstantSpell(cid, "FOOD"))
		assert(doPlayerLearnInstantSpell(cid, "food"))
		assert(getPlayerInstantSpellCount(cid) == before + 1)
		local previous, found = "", false
		for index = 0, before do
			local spell = getPlayerInstantSpellInfo(cid, index)
			assert(previous < spell.words)
			previous = spell.words
			if spell.name == "Food" then
				assert(spell.words == "exevo pan" and spell.level == 14 and spell.mlevel == 0)
				assert(spell.mana == 120 and spell.manapercent == 0)
				found = true
			end
		end
		assert(found)
	`
	run(alice, "teach the druid", verifyLesson)
	run(bob, "teach the knight", verifyLesson)
	show("Alice", true, false)
	show("Bob", true, true)

	if err := alice.Logout(); err != nil {
		t.Fatal(err)
	}
	if err := alice.ExpectClosed(5 * time.Second); err != nil {
		t.Fatal(err)
	}
	var name string
	var count int
	if err := w.db.QueryRow(`SELECT MIN(name), COUNT(*) FROM player_spells WHERE player_id=11`).Scan(&name, &count); err != nil {
		t.Fatal(err)
	}
	if name != "Food" || count != 1 {
		t.Fatalf("persisted spell = %q, lines = %d", name, count)
	}
	alice = w.login("Alice")
	run(alice, "after logging back in", `assert(getPlayerLearnedInstantSpell(cid, "food"))`)
	show("Alice", true, false)
}
