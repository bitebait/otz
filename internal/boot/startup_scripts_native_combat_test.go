// SPDX-License-Identifier: GPL-3.0-or-later

package boot

import (
	"encoding/binary"
	"encoding/json"
	"fmt"
	"slices"
	"strconv"
	"testing"
	"time"

	"github.com/bitebait/otz/internal/enums"
	"github.com/bitebait/otz/internal/position"
	"github.com/bitebait/otz/internal/script"
	"github.com/bitebait/otz/internal/testclient"
	"github.com/bitebait/otz/internal/tools"
	"github.com/bitebait/otz/internal/world"
	lua "github.com/yuin/gopher-lua"
)

// Player::doAttacking uses the ammunition registration selected by getWeapon(false).
// The bow is consulted only by playerWeaponCheck.
func TestNativeDistanceWeaponsDispatchHandlers860(t *testing.T) {
	for _, tc := range []struct {
		name                            string
		weapon, weaponLine, weaponIndex int
		ammo, ammoLine, ammoIndex       int
		level                           int
		effect                          enums.ShootEffect
	}{
		{"assassin_star", 7368, 398, 206, 0, 0, 0, 80, enums.SHOOT_EFFECT_REDSTAR},
		{"modified_crossbow", 8849, 346, 186, 7363, 401, 209, 45, enums.SHOOT_EFFECT_PIERCINGBOLT},
		{"silkweaver_bow", 8857, 366, 191, 7365, 400, 208, 40, enums.SHOOT_EFFECT_ONYXARROW},
		{"launcher_8850", 8850, 350, 187, 7363, 401, 209, 60, enums.SHOOT_EFFECT_PIERCINGBOLT},
		{"launcher_8853", 8853, 354, 188, 7363, 401, 209, 80, enums.SHOOT_EFFECT_PIERCINGBOLT},
		{"launcher_8852", 8852, 358, 189, 7363, 401, 209, 100, enums.SHOOT_EFFECT_PIERCINGBOLT},
		{"launcher_8851", 8851, 362, 190, 7363, 401, 209, 130, enums.SHOOT_EFFECT_PIERCINGBOLT},
		{"launcher_8855", 8855, 370, 192, 7365, 400, 208, 50, enums.SHOOT_EFFECT_ONYXARROW},
		{"launcher_8856", 8856, 374, 193, 7365, 400, 208, 60, enums.SHOOT_EFFECT_ONYXARROW},
		{"launcher_8858", 8858, 378, 194, 7365, 400, 208, 70, enums.SHOOT_EFFECT_ONYXARROW},
		{"launcher_8854", 8854, 382, 195, 7365, 400, 208, 80, enums.SHOOT_EFFECT_ONYXARROW},
	} {
		t.Run(tc.name, func(t *testing.T) {
			const timeout = 4 * time.Second
			var from, target position.Position
			equip := [][3]int{{int(world.SLOT_RIGHT), tc.weapon, 5}}
			if tc.ammo != 0 {
				equip = [][3]int{{int(world.SLOT_RIGHT), tc.weapon, 1}, {int(world.SLOT_AMMO), tc.ammo, 5}}
			}
			w := startObservedGame(t, observedGameConfig{
				noAmbientSpawns: true,
				want:            map[combatRollKey]int32{{1, 100, tools.DistroUniform}: 1},
				place: func(s *Server) []gameTestCharacter {
					clean := unoccupiedCombatTile(s)
					x, y, z, ok := findCombatFixtureTile(s, func(x, y, z int32) bool {
						return clean(x, y, z) && clean(x+1, y, z) && clean(x+2, y, z)
					})
					if !ok {
						return nil
					}
					from, target = gameTestPosition(x, y, z), gameTestPosition(x+2, y, z)
					return []gameTestCharacter{{voc: 3, level: tc.level, mana: 100, pos: from, items: equip}}
				},
			})
			reg := func(id, line, index int) script.AuditRegistration {
				return script.AuditRegistration{
					Mechanism: "weapons", Selector: script.AuditSelector{Kind: "itemid", ID: int32(id)},
					XMLFile: "data/weapons/weapons.xml", XMLLine: line, XMLIndex: index,
					Callback: "default", Mode: script.AuditNative,
				}
			}
			weaponReg := reg(tc.weapon, tc.weaponLine, tc.weaponIndex)
			want := weaponReg
			if tc.ammo != 0 {
				want = reg(tc.ammo, tc.ammoLine, tc.ammoIndex)
			}
			var uid uint32
			var calls []script.AuditCall
			var launched, dispatched bool
			w.onQueue(func(g *world.Game) {
				for _, r := range w.s.Scripts.AuditRegistrations() {
					launched = launched || r == weaponReg
					dispatched = dispatched || r == want
				}
				w.s.Scripts.SetAuditObserver(func(call script.AuditCall) {
					if call.Registration.Mechanism == "weapons" {
						calls = append(calls, call)
					}
				})
				var result world.MonsterCreateResult
				uid, result = g.CreateMonster("Rat", target, false, false)
				if result == world.MonsterPlaced {
					g.CreatureByID(uid).SetNoMove(true)
				}
			})
			if !launched || !dispatched || uid == 0 {
				t.Fatalf("weapon record=%v shooting record=%v Rat=%d", launched, dispatched, uid)
			}
			c := w.clients["Alice"]
			if it := c.V.Inventory[int(world.SLOT_RIGHT)]; it == nil || it.ClientID != gameTestItemSprite(w.gameSessionFixture, int32(tc.weapon)) {
				t.Fatalf("absent launcher in right slot: %+v", it)
			}
			if _, err := c.Wait(func(testclient.Event) bool { return c.V.Creatures[uid] != nil }, timeout); err != nil {
				t.Fatal(err)
			}
			if err := c.Raw(0xA0, 1, 0, 0); err != nil {
				t.Fatal(err)
			}
			if err := c.Raw(binary.LittleEndian.AppendUint32([]byte{0xA1}, uid)...); err != nil {
				t.Fatal(err)
			}
			if _, err := c.Wait(func(e testclient.Event) bool {
				return e.Op == 0x85 && e.Old == from && e.Pos == target && e.Value == uint32(tc.effect)
			}, timeout); err != nil {
				t.Fatalf("Projectile %v: %v\n%s", tc.effect, err, formatGameEventHistory(c.Hist))
			}
			if err := c.Raw(binary.LittleEndian.AppendUint32([]byte{0xA1}, 0)...); err != nil {
				t.Fatal(err)
			}
			if _, err := c.WaitOp(0xA3, timeout); err != nil {
				t.Fatal(err)
			}
			if tc.ammo != 0 {
				if it := c.V.Inventory[int(world.SLOT_AMMO)]; it == nil || it.Count != 4 || it.ClientID != gameTestItemSprite(w.gameSessionFixture, int32(tc.ammo)) {
					t.Errorf("ammunition after firing: %+v", it)
				}
			}
			var observed []script.AuditCall
			w.onQueue(func(*world.Game) { observed = calls })
			if len(observed) != 2 || observed[0].Phase != script.AuditEnter || observed[1].Phase != script.AuditExit ||
				observed[0].ID == 0 || observed[0].ID != observed[1].ID {
				t.Fatalf("expected an Enter/Exit pair of %+v, received %+v", want, observed)
			}
			for _, call := range observed {
				if call.Registration != want || call.Position != target || call.Result != nil || call.Error != "" {
					t.Fatalf("Arms dispatch: %+v, expected %+v in %v", call, want, target)
				}
				data, err := json.Marshal(call)
				if err != nil {
					t.Fatal(err)
				}
				t.Logf("Script call: %s", data)
			}
		})
	}
}

// Cover the candidate's spells and native rune over the live session.
func TestLevitateAndChameleonRunThroughClient860(t *testing.T) {
	const sword, chameleon = 2376, 2291
	right := int(world.SLOT_RIGHT)
	var east, illusion position.Position
	w := startObservedGame(t, observedGameConfig{
		noAmbientSpawns: true,
		place: placeObservedGameCharacters(
			gameTestCharacter{voc: 2, level: 80, maglevel: 20, mana: 1500, items: [][3]int{{right, chameleon, 1}}},
			gameTestCharacter{voc: 4, level: 80, hp: 100},
			[][2]int32{{1, 0}, {2, 0}}, func(s *Server, x, y, z int32) {
				east, illusion = gameTestPosition(x+1, y, z), gameTestPosition(x+2, y, z)
				s.Game.Map.TileAt(illusion).InternalAddItem(s.Game.CreateItem(sword, 1))
			}),
	})
	alice, bob := w.clients["Alice"], w.clients["Bob"]
	from := alice.V.Pos
	say := func(words string) func() error { return func() error { return alice.Say(enums.SPEAK_SAY, words) } }
	w.sendAndObserveGameAction(alice, func() error { return alice.Turn(position.EAST) }, nil)
	mana := alice.V.Stats.Mana
	mort := w.sendAndObserveGameAction(alice, say("exori mort"), matchesCombatImpactAt(east, uint32(enums.MAGIC_EFFECT_MORT_AREA)))
	requireGameEventSequence(t, "exori mort mana cost", mort["Alice"], matchesPlayerMana(mana-20))

	w.advance(2000)
	hp, mana := bob.V.Stats.Health, alice.V.Stats.Mana
	heal := w.sendAndObserveGameAction(alice, say(`exura sio "Bob"`), matchesCombatImpactAt(bob.V.Pos, uint32(enums.MAGIC_EFFECT_WRAPS_BLUE)))
	requireGameEventSequence(t, "exura sio mana cost", heal["Alice"], matchesPlayerMana(mana-140))
	if bob.V.Stats.Health <= hp {
		t.Fatalf("exura sio: Bob's health is %d, was %d", bob.V.Stats.Health, hp)
	}
	w.advance(2000)
	w.sendAndObserveGameAction(alice, say(`exura sio "Missing Player"`), matchesGameText(enums.MSG_STATUS_SMALL, "A player with this name is not online."))
	if alice.V.Stats.Mana != mana-140 {
		t.Fatalf("rejected exura sio consumed mana: %d", alice.V.Stats.Mana)
	}

	mana = alice.V.Stats.Mana
	search := w.sendAndObserveGameAction(alice, say(`exiva "Bob"`), matchesGameText(enums.MSG_INFO_DESCR, "Bob is standing next to you."))
	requireGameEventSequence(t, "native exiva effect and mana cost", search["Alice"], matchesCombatImpactAt(from, uint32(enums.MAGIC_EFFECT_WRAPS_BLUE)), matchesPlayerMana(mana-20))
	t.Log("Native exori mort followed the facing direction, exura sio handled online and offline targets, and exiva found Bob")

	w.advance(1000)
	runeSprite, swordSprite := gameTestItemSprite(w.gameSessionFixture, chameleon), gameTestItemSprite(w.gameSessionFixture, sword)
	stack, ok := alice.V.FindItem(illusion, swordSprite)
	if !ok {
		t.Fatalf("sword missing from the illusion target tile %v", illusion)
	}
	useRune := func(to position.Position) func() error {
		return func() error {
			return alice.UseItemEx(testclient.InventoryPos(right), runeSprite, 0, to, swordSprite, stack)
		}
	}
	far := position.New(illusion.X+32, illusion.Y, illusion.Z)
	w.sendAndObserveGameAction(alice, useRune(far), matchesGameText(enums.MSG_STATUS_SMALL, "There is no way."))
	if item := alice.V.Inventory[right]; item == nil || item.ClientID != runeSprite {
		t.Fatal("Chameleon lost a charge on the out-of-range attempt")
	}
	removed := matchesInventorySlotItem(right, 0, 0)
	cast := w.sendAndObserveGameAction(alice, useRune(illusion), removed)
	requireGameEventSequence(t, "Chameleon outfit and last charge", cast["Alice"], func(e testclient.Event) bool {
		return e.Op == 0x8E && e.ID == alice.V.Self && e.Current != nil && e.Current.LookTypeEx == swordSprite
	}, matchesCombatImpactAt(from, uint32(enums.MAGIC_EFFECT_WRAPS_RED)), removed)
	t.Log("Chameleon enforced range, took the sword's appearance, and consumed its last charge")
}

func TestWeaponRequirementsAndElementalDamage860(t *testing.T) {
	type shot struct {
		weapon, ammo, mana int
		xmlLine, xmlIndex  int
		projectile         enums.ShootEffect
		roll               combatRollKey
		rolled, damage     int32
		effect             enums.MagicEffect
		color              enums.Color
	}
	// The original Orc XML sets 70 HP, earthPercent=-20 and deathPercent=-5.
	// Round damage up after applying the monster's elemental modifier.
	earth := shot{2182, 0, 2, 4, 1, enums.SHOOT_EFFECT_SMALLEARTH,
		combatRollKey{-8, -18, tools.DistroNormal}, -15, 18, enums.MAGIC_EFFECT_POISON_RINGS, enums.COLOR_LIGHTGREEN}
	ice := shot{2186, 0, 3, 7, 2, enums.SHOOT_EFFECT_SMALLICE,
		combatRollKey{-13, -25, tools.DistroNormal}, -16, 16, enums.MAGIC_EFFECT_ICEATTACK, enums.COLOR_TEAL}
	fire := shot{2191, 0, 3, 33, 10, enums.SHOOT_EFFECT_FIRE,
		combatRollKey{-13, -25, tools.DistroNormal}, -16, 16, enums.MAGIC_EFFECT_HITBY_FIRE, enums.COLOR_ORANGE}
	death := shot{2188, 0, 5, 36, 11, enums.SHOOT_EFFECT_DEATH,
		combatRollKey{-27, -33, tools.DistroNormal}, -30, 32, enums.MAGIC_EFFECT_SMALLCLOUDS, enums.COLOR_DARKRED}
	// The equipped bow supplies the vocation restriction, while the ammunition supplies the attack behavior.
	bow := shot{weapon: 8857, ammo: 7365, xmlLine: 400, xmlIndex: 208,
		projectile: enums.SHOOT_EFFECT_ONYXARROW, roll: combatRollKey{1, 100, tools.DistroUniform}, rolled: 1}
	for _, tc := range []struct {
		name       string
		shot       shot
		level, voc int
		refused    bool
	}{
		{"level_refused", earth, 6, 2, true},
		{"launcher_vocation_refused", bow, 40, 4, true},
		{"earth_exact_level", earth, 7, 2, false},
		{"ice", ice, 13, 2, false},
		{"fire_promoted_vocation", fire, 13, 5, false},
		{"death", death, 19, 1, false},
		{"launcher_promoted_vocation", bow, 40, 7, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			const (
				timeout  = 4 * time.Second
				slot     = int(world.SLOT_RIGHT)
				ammoSlot = int(world.SLOT_AMMO)
			)
			shot := tc.shot
			mana := 2*shot.mana - 1 // enough for one shot, less than two
			items := [][3]int{{slot, shot.weapon, 1}}
			if shot.ammo != 0 {
				items = append(items, [3]int{ammoSlot, shot.ammo, 1})
				mana = 100
			}
			var from, to position.Position
			w := startObservedGame(t, observedGameConfig{
				noAmbientSpawns: true,
				want:            map[combatRollKey]int32{shot.roll: shot.rolled},
				place: func(s *Server) []gameTestCharacter {
					clean := unoccupiedCombatTile(s)
					x, y, z, ok := findCombatFixtureTile(s, func(x, y, z int32) bool {
						return clean(x, y, z) && clean(x+1, y, z) && clean(x+2, y, z)
					})
					if !ok {
						return nil
					}
					from, to = gameTestPosition(x, y, z), gameTestPosition(x+2, y, z)
					return []gameTestCharacter{{level: tc.level, voc: tc.voc, mana: mana, pos: from, items: items}}
				},
			})
			c := w.clients["Alice"]
			for _, equipped := range items {
				if it := c.V.Inventory[equipped[0]]; it == nil || it.ClientID != gameTestItemSprite(w.gameSessionFixture, int32(equipped[1])) {
					t.Fatalf("item %d in slot %d: %+v", equipped[1], equipped[0], it)
				}
			}
			if stats := c.V.Stats; int(stats.Level) != tc.level || int(stats.Mana) != mana {
				t.Fatalf("initial level/mana=%d/%d, expected %d/%d", stats.Level, stats.Mana, tc.level, mana)
			}
			var uid, vocation uint32
			var placed world.MonsterCreateResult
			var calls []script.AuditCall
			w.onQueue(func(g *world.Game) {
				vocation = g.PlayerByID(c.V.Self).VocationID()
				uid, placed = g.CreateMonster("Orc", to, false, false)
				if placed == world.MonsterPlaced {
					g.CreatureByID(uid).SetNoMove(true)
				}
				w.s.Scripts.SetAuditObserver(func(call script.AuditCall) {
					if call.Registration.Mechanism == "weapons" {
						calls = append(calls, call)
					}
				})
			})
			if placed != world.MonsterPlaced || vocation != uint32(tc.voc) {
				t.Fatalf("Orc: %v, vocation=%d, expected %d", placed, vocation, tc.voc)
			}
			if _, err := c.Wait(func(testclient.Event) bool {
				return c.V.Creatures[uid] != nil && c.V.CreaturePos[uid] == to
			}, timeout); err != nil {
				t.Fatalf("Orc not visible at %v: %v", to, err)
			}
			if err := c.Raw(0xA0, 1, 0, 0); err != nil {
				t.Fatal(err)
			}
			start := len(c.Hist)
			if err := c.Raw(binary.LittleEndian.AppendUint32([]byte{0xA1}, uid)...); err != nil {
				t.Fatal(err)
			}
			if _, err := c.Wait(func(e testclient.Event) bool {
				return e.Op == 0xA2 && e.Value&uint32(enums.ICON_SWORDS) != 0
			}, timeout); err != nil {
				t.Fatalf("Orc selection did not go into combat: %v", err)
			}
			// Target selection sends the icon and queues an attack attempt. The barrier waits
			// for selection so the cancel 0xA1 follows that attempt.
			w.onQueue(func(*world.Game) {})
			if err := c.Raw(binary.LittleEndian.AppendUint32([]byte{0xA1}, 0)...); err != nil {
				t.Fatal(err)
			}
			if _, err := c.WaitOp(0xA3, timeout); err != nil {
				t.Fatalf("Target cancellation: %v", err)
			}
			history := c.Hist[start:]
			projectile := firstMatchingGameEvent(history, func(e testclient.Event) bool {
				return e.Op == 0x85 && e.Old == from
			})
			var observed []script.AuditCall
			var hp int32
			w.onQueue(func(g *world.Game) {
				observed = append(observed, calls...)
				if orc := g.CreatureByID(uid); orc != nil {
					hp = orc.Health()
				}
			})
			if tc.refused {
				if projectile >= 0 || hp != 70 || int(c.V.Stats.Mana) != mana || len(observed) != 0 ||
					(shot.ammo != 0 && c.V.Inventory[ammoSlot] == nil) {
					t.Fatalf("rejected attack changed state: HP=%d, mana=%d, audit=%+v\n%s", hp, c.V.Stats.Mana, observed, formatGameEventHistory(history))
				}
				return
			}
			if projectile < 0 || history[projectile].Pos != to || history[projectile].Value != uint32(shot.projectile) {
				t.Fatalf("Projectile %v from %v to %v absent\n%s", shot.projectile, from, to, formatGameEventHistory(history))
			}
			dispatch := shot.weapon
			if shot.ammo != 0 {
				dispatch = shot.ammo
				if c.V.Inventory[ammoSlot] != nil {
					t.Fatal("the only arrow was not consumed")
				}
			} else {
				requireGameEventSequence(t, "elemental damage", history, func(e testclient.Event) bool {
					return e.Op == 0x83 && e.Pos == to && e.Value == uint32(shot.effect)
				}, func(e testclient.Event) bool {
					return e.Op == 0x84 && e.Pos == to && e.Color == uint8(shot.color) && e.Text == strconv.Itoa(int(shot.damage))
				})
				if hp != 70-shot.damage || int(c.V.Stats.Mana) != mana-shot.mana {
					t.Fatalf("HP/mana after shooting=%d/%d, expected %d/%d", hp, c.V.Stats.Mana, 70-shot.damage, mana-shot.mana)
				}
			}
			want := script.AuditRegistration{
				Mechanism: "weapons", Selector: script.AuditSelector{Kind: "itemid", ID: int32(dispatch)},
				XMLFile: "data/weapons/weapons.xml", XMLLine: shot.xmlLine, XMLIndex: shot.xmlIndex,
				Callback: "default", Mode: script.AuditNative,
			}
			if len(observed) != 2 || observed[0].Phase != script.AuditEnter || observed[1].Phase != script.AuditExit ||
				observed[0].ID == 0 || observed[0].ID != observed[1].ID {
				t.Fatalf("expected an Enter/Exit pair of %+v, received %+v", want, observed)
			}
			for _, call := range observed {
				if call.Registration != want || call.Position != to || call.Result != nil || call.Error != "" {
					t.Fatalf("Order: %+v, expected %+v in %v", call, want, to)
				}
			}
			t.Logf("weapon=%d ammunition=%d dispatched node=%d XML line/index=%d/%d", shot.weapon, shot.ammo, dispatch, shot.xmlLine, shot.xmlIndex)
		})
	}
}

func TestFollowEventCanVetoMovement860(t *testing.T) {
	w := startObservedGame(t, observedGameConfig{place: placeObservedGameCharacters(levelEightKnight, levelEightKnight, nil, nil), noAmbientSpawns: true})
	alice, bob := w.clients["Alice"], w.clients["Bob"]
	actorID, targetID := alice.V.Self, bob.V.Self
	doc, err := tools.ParseXML("follow-fixture.xml", []byte(`<creaturescripts>
		<event type="follow" name="GateFollowFirst" event="script"><![CDATA[
			function onFollow(cid, target)
				followTrace = followTrace .. string.format("first:%d:%d;", cid, target)
				return followAllowed
			end
		]]></event>
		<event type="follow" name="GateFollowSecond" event="buffer"><![CDATA[
			followTrace = followTrace .. string.format("second:%d:%d;", cid, target)
			_result = true
		]]></event>
	</creaturescripts>`))
	if err != nil {
		t.Fatal(err)
	}
	w.onQueue(func(g *world.Game) {
		for _, node := range doc.Root.Children {
			if node.Type == tools.ElementNode && !w.s.Scripts.CreatureEvents.ParseEventNode(node, "", false) {
				t.Error("the follow-up event did not load")
			}
		}
		p := g.PlayerByName("Alice")
		for _, name := range []string{"GateFollowFirst", "GateFollowSecond"} {
			if !p.RegisterEvent(name) {
				t.Errorf("the event %s was not registered in Alice", name)
			}
		}
	})
	if t.Failed() {
		return
	}
	barrier := func() {
		t.Helper()
		if err := alice.RequestChannels(); err != nil {
			t.Fatal(err)
		}
		if _, err := alice.WaitOp(0xAB, 5*time.Second); err != nil {
			t.Fatal(err)
		}
	}
	barrier()
	trace := fmt.Sprintf("first:%d:%d;second:%d:%d;", actorID, targetID, actorID, targetID)
	for _, tc := range []struct {
		id      uint32
		allowed bool
		trace   string
		packets []byte
	}{
		{id: targetID, trace: trace, packets: []byte{0xA3}},
		{id: targetID, allowed: true, trace: trace},
		{id: 0x1fffffff},
	} {
		w.onQueue(func(_ *world.Game) {
			state := w.s.Scripts.CreatureEvents.Interface().State()
			state.SetGlobal("followTrace", lua.LString(""))
			state.SetGlobal("followAllowed", lua.LBool(tc.allowed))
		})
		mark := len(alice.Hist)
		var request [5]byte
		request[0] = 0xA2
		binary.LittleEndian.PutUint32(request[1:], tc.id)
		if err := alice.Raw(request[:]...); err != nil {
			t.Fatal(err)
		}
		barrier()
		var packets []byte
		for _, event := range alice.Hist[mark:] {
			if event.Op == 0xB4 || event.Op == 0xA3 {
				packets = append(packets, event.Op)
			}
		}
		if !slices.Equal(packets, tc.packets) {
			t.Errorf("target %d allowed=%t: packets %x, expected %x", tc.id, tc.allowed, packets, tc.packets)
		}
		w.onQueue(func(_ *world.Game) {
			state := w.s.Scripts.CreatureEvents.Interface().State()
			if got := state.GetGlobal("followTrace").String(); got != tc.trace {
				t.Errorf("Track Lua %q, expected %q", got, tc.trace)
			}
		})
	}
}
