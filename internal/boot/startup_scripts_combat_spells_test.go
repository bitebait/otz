// SPDX-License-Identifier: GPL-3.0-or-later

package boot

import (
	"database/sql"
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
)

func advanceBootGameTime(g *world.Game, ms int64) {
	now := g.Now
	if now == nil {
		now = func() int64 { return time.Now().UnixMilli() }
	}
	g.Now = func() int64 { return now() + ms }
}

func syncCombatClient(t *testing.T, c *testclient.Game) {
	t.Helper()
	if err := c.RequestQuests(); err != nil {
		t.Fatal(err)
	}
	if _, err := c.WaitOp(0xF0, 3*time.Second); err != nil {
		t.Fatalf("client sync: %v", err)
	}
}

func TestSupportSpellsAndAttackCancellation860(t *testing.T) {
	env := newGameplayEnv(t, "spellNameInsteadOfWords = false\nemoteSpells = false\n")
	d, err := sql.Open("sqlite", env.dbFile)
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	seedAlice(t, d)
	if _, err := d.Exec(`UPDATE players SET mana=100, manamax=100 WHERE name='Alice'`); err != nil {
		t.Fatal(err)
	}

	s, done := startRun(t, env)
	defer func() {
		s.Shutdown()
		select {
		case err := <-done:
			if err != nil {
				t.Error(err)
			}
		case <-time.After(10 * time.Second):
			t.Error("server did not stop")
		}
	}()

	c := dialAlice(t, s, env.ports[1])
	if _, err := c.WaitOp(0x64, 3*time.Second); err != nil {
		t.Fatal(err)
	}
	syncCombatClient(t, c)

	cast := func(words string, change byte, mana uint16) {
		t.Helper()
		start := len(c.Hist)
		if err := c.Say(enums.SPEAK_SAY, words); err != nil {
			t.Fatal(err)
		}
		if _, err := c.Wait(func(e testclient.Event) bool {
			return e.Op == 0xAA && e.Text == words
		}, 3*time.Second); err != nil {
			t.Fatalf("%q speech: %v", words, err)
		}
		changed, cost := -1, -1
		var impacts []int
		for i, e := range c.Hist[start:] {
			switch {
			case e.Op == change && e.ID == c.V.Self:
				if change == 0x8D && (e.Value != 6 || e.Color != 215) {
					t.Fatalf("light: level %d color %d", e.Value, e.Color)
				}
				changed = i
			case e.Op == 0x83 && e.Value == 12 && e.Pos == c.V.Pos:
				impacts = append(impacts, i)
			case e.Op == 0xA0 && e.Stats.Mana == mana:
				cost = i
			}
		}
		if changed < 0 || len(impacts) != 2 || changed >= impacts[0] || impacts[1] >= cost {
			t.Fatalf("%q: change=%d impacts=%v cost=%d", words, changed, impacts, cost)
		}
	}
	cast("utevo lux", 0x8D, 80)
	if err := c.Say(enums.SPEAK_SAY, "utani hur"); err != nil {
		t.Fatal(err)
	}
	if _, err := c.Wait(func(e testclient.Event) bool {
		return e.Op == 0xB4 && strings.Contains(e.Text, "exhausted")
	}, 3*time.Second); err != nil {
		t.Fatalf("exhaustion: %v", err)
	}
	if got := c.V.Stats.Mana; got != 80 {
		t.Fatalf("refusal changed mana: %d", got)
	}
	removedOnQueue(t, s, func() bool {
		advanceBootGameTime(s.Game, 1100)
		return true
	})
	cast("utani hur", 0x8F, 20)
	if c.V.Icons&uint16(enums.ICON_HASTE) == 0 {
		t.Fatal("Missing Haste icon")
	}

	payload := make([]byte, 13)
	payload[0] = 0xA1
	binary.LittleEndian.PutUint32(payload[1:], c.V.Self)
	if err := c.Raw(payload...); err != nil {
		t.Fatal(err)
	}
	if ev, err := c.WaitOp(0xA3, 3*time.Second); err != nil || ev.ID != 0 {
		t.Fatalf("Autoattack cancellation: ID=%d error=%v", ev.ID, err)
	}
	if err := c.Logout(); err != nil {
		t.Fatal(err)
	}
	if err := c.ExpectClosed(5 * time.Second); err != nil {
		t.Fatal(err)
	}
}

// Place the caster facing north to make the spell's area deterministic.
// Carol=(x+1,y-3) and Bob=(x,y-1) are in the wave; Dave=(x+2,y-2) is outside.
func TestFireWaveTargetsDirectionalArea860(t *testing.T) {
	var c position.Position
	w := startGameSessionFixture(t, map[combatRollKey]int32{{-16, -24, tools.DistroNormal}: -20}, func(s *Server) []gameTestCharacter {
		clean := unoccupiedCombatTile(s)
		x, y, z, ok := findCombatFixtureTile(s, func(x, y, z int32) bool {
			if !clean(x, y, z) || !clean(x+2, y-2, z) {
				return false
			}
			rows := [][2]int32{{-4, 2}, {-3, 1}, {-2, 1}, {-1, 0}} // dy, half-width
			for _, r := range rows {
				for dx := -r[1]; dx <= r[1]; dx++ {
					if !clean(x+dx, y+r[0], z) {
						return false
					}
				}
			}
			return true
		})
		if !ok {
			return nil
		}
		c = gameTestPosition(x, y, z)
		return []gameTestCharacter{
			{voc: 1, level: 20, mana: 100, maglevel: 10, pos: c},
			{id: 21, name: "Bob", voc: 4, level: 20, mana: 50, pos: gameTestPosition(x, y-1, z)},
			{id: 22, name: "Carol", voc: 4, level: 20, mana: 50, pos: gameTestPosition(x+1, y-3, z)},
			{id: 23, name: "Dave", voc: 4, level: 20, mana: 50, pos: gameTestPosition(x+2, y-2, z)},
		}
	})
	alice, bob, carol, dave := w.clients["Alice"], w.clients["Bob"], w.clients["Carol"], w.clients["Dave"]
	if err := alice.Turn(position.NORTH); err != nil {
		t.Fatal(err)
	}
	syncCombatClient(t, alice)
	startA, startD := len(alice.Hist), len(dave.Hist)
	w.dice.arm()
	if err := alice.Say(enums.SPEAK_SAY, "exevo flam hur"); err != nil {
		t.Fatal(err)
	}
	waitForGameText(t, carol, healthLossMessage(10))
	waitForGameText(t, bob, healthLossMessage(10))
	waitForGameText(t, alice, "You deal 10 damage to Bob.")
	syncCombatClient(t, alice)
	syncCombatClient(t, dave)

	rolls := w.dice.seen()
	wantRolls := []combatRollKey{{-16, -24, tools.DistroNormal}, {0, 100, tools.DistroUniform}, {0, 100, tools.DistroUniform}}
	if fmt.Sprint(rolls) != fmt.Sprint(wantRolls) {
		t.Fatalf("rolls %v, want %v", rolls, wantRolls)
	}
	ha := alice.Hist[startA:]
	dealCarol := firstMatchingGameEvent(ha, func(e testclient.Event) bool { return e.Op == 0xB4 && e.Text == "You deal 10 damage to Carol." })
	dealBob := firstMatchingGameEvent(ha, func(e testclient.Event) bool { return e.Op == 0xB4 && e.Text == "You deal 10 damage to Bob." })
	if dealCarol < 0 || dealBob < dealCarol {
		t.Fatalf("order of 'You deal': Carol %d, Bob %d", dealCarol, dealBob)
	}
	// CONST_ME_HITBYFIRE (wire 0x10) follows getList from y-4 through y-1, west to east.
	// On victims, combatChangeHealth's fire damage effect precedes combatTileEffects:
	// 12 tile effects plus two victim effects.
	x, y, z := int32(c.X), int32(c.Y), int32(c.Z)
	carolPos, bobPos := gameTestPosition(x+1, y-3, z), gameTestPosition(x, y-1, z)
	var wantImpacts []position.Position
	for _, r := range [][3]int32{{-4, -2, 2}, {-3, -1, 1}, {-2, -1, 1}, {-1, 0, 0}} {
		for dx := r[1]; dx <= r[2]; dx++ {
			p := gameTestPosition(x+dx, y+r[0], z)
			if p == carolPos || p == bobPos {
				wantImpacts = append(wantImpacts, p)
			}
			wantImpacts = append(wantImpacts, p)
		}
	}
	var gotImpacts []position.Position
	lastImpact := -1
	for i, e := range ha {
		if e.Op == 0x83 && e.Value == 15 {
			gotImpacts = append(gotImpacts, e.Pos)
			lastImpact = i
		}
	}
	if fmt.Sprint(gotImpacts) != fmt.Sprint(wantImpacts) {
		t.Fatalf("fire impacts\n got %v\nwant %v", gotImpacts, wantImpacts)
	}
	// postCombatEffects sends 0x85 from C to the wave center after the last impact.
	shot := firstMatchingGameEvent(ha, func(e testclient.Event) bool {
		return e.Op == 0x85 && e.Old == c && e.Pos == bobPos && e.Value == 3
	})
	if shot < lastImpact {
		t.Fatalf("Projectile 0x85 in %d, last impact on %d", shot, lastImpact)
	}
	// Each victim receives 0x84 color 192 "10" after the damage effect and before the tile effect.
	for _, v := range []position.Position{carolPos, bobPos} {
		hitDmg := firstMatchingGameEvent(ha, func(e testclient.Event) bool { return e.Op == 0x83 && e.Value == 15 && e.Pos == v })
		text := firstMatchingGameEvent(ha, func(e testclient.Event) bool { return e.Op == 0x84 && e.Pos == v && e.Color == 192 && e.Text == "10" })
		hitTile := -1
		for i := hitDmg + 1; i < len(ha); i++ {
			if ha[i].Op == 0x83 && ha[i].Value == 15 && ha[i].Pos == v {
				hitTile = i
				break
			}
		}
		if hitDmg < 0 || text < hitDmg || hitTile < text {
			t.Fatalf("victim %v: damage impact %d, 0x84 192 \"10\" %d, Tile impact %d", v, hitDmg, text, hitTile)
		}
	}
	// Each victim receives 0x86 over Alice before "You lose".
	aliceID := alice.V.Self
	for name, cl := range map[string]*testclient.Game{"Bob": bob, "Carol": carol} {
		sq := firstMatchingGameEvent(cl.Hist, func(e testclient.Event) bool { return e.Op == 0x86 && e.ID == aliceID })
		lose := firstMatchingGameEvent(cl.Hist, func(e testclient.Event) bool { return e.Op == 0xB4 && e.Text == healthLossMessage(10) })
		if sq < 0 || lose < sq {
			t.Fatalf("%s: 0x86 in %d, \"You lose\" in %d", name, sq, lose)
		}
	}
	if got := alice.V.Stats.Mana; got != 75 {
		t.Fatalf("mana of Alice %d, want 75", got)
	}
	for _, e := range dave.Hist[startD:] {
		if e.Op == 0xB4 && strings.HasPrefix(e.Text, "You lose") {
			t.Fatalf("Dave outside the area received %q", e.Text)
		}
	}
	if got := dave.V.Stats.Health; got != 400 {
		t.Fatalf("HP of Dave %d, want 400", got)
	}
	for name, cl := range map[string]*testclient.Game{"Bob": bob, "Carol": carol} {
		if got := cl.V.Stats.Health; got != 390 {
			t.Fatalf("HP of %s %d, want 390", name, got)
		}
	}
	// Shutdown saves manaSpent += 25 * rateMagic 3.0 (config.lua.dist).
	if spent, _ := w.readSavedSkillProgress(t, enums.SKILL_FIST); spent != 75 {
		t.Fatalf("Manaspent of Alice %d, want 75", spent)
	}
}

// Use the battle window to target the second player four tiles away.
// A fixed damage roll of 150 produces 75 PvP damage.
func TestSuddenDeathRuneConsumesChargeAndDamagesTarget860(t *testing.T) {
	w := startGameSessionFixture(t, map[combatRollKey]int32{{-129, -174, tools.DistroNormal}: -150}, placeCombatTestPair(4,
		gameTestCharacter{voc: 1, level: 45, mana: 100, maglevel: 15, items: [][3]int{{int(world.SLOT_LEFT), 2268, 3}}},
		gameTestCharacter{voc: 4, level: 20, mana: 50}))
	alice, bob := w.clients["Alice"], w.clients["Bob"]
	startA := len(alice.Hist)
	w.dice.arm()
	if err := alice.UseBattleWindow(testclient.InventoryPos(int(world.SLOT_LEFT)), gameTestItemSprite(w, 2268), 0, bob.V.Self); err != nil {
		t.Fatal(err)
	}
	waitForGameText(t, bob, healthLossMessage(75))
	waitForGameText(t, alice, "You deal 75 damage to Bob.")
	syncCombatClient(t, alice)
	want := []combatRollKey{{-129, -174, tools.DistroNormal}, {0, 100, tools.DistroUniform}}
	if got := w.dice.seen(); fmt.Sprint(got) != fmt.Sprint(want) {
		t.Fatalf("rolls %v, want %v", got, want)
	}
	ha, bobPos := alice.Hist[startA:], bob.V.Pos
	// SMALLCLOUDS (38) and 0x84 108 "75" for damage, then MORTAREA (17), then 0x85 SUDDENDEATH (31).
	text := checkCombatHitOrder(t, ha, bobPos, bob.V.Self, 38, 108, "75")
	area := firstGameEventAfter(ha, text, func(e testclient.Event) bool { return e.Op == 0x83 && e.Pos == bobPos && e.Value == 17 })
	shot := firstGameEventAfter(ha, area, func(e testclient.Event) bool {
		return e.Op == 0x85 && e.Old == alice.V.Pos && e.Pos == bobPos && e.Value == 31
	})
	if area < 0 || shot < 0 {
		t.Fatalf("MORTAREA in %d and 0x85 SUDDENDEATH in %d after 0x84 (%d)", area, shot, text)
	}
	// PostSpell sends 0xA2 with 2000 COMBAT exhaustion after the projectile.
	if firstGameEventAfter(ha, shot, func(e testclient.Event) bool { return e.Op == 0xA2 }) < 0 {
		t.Fatal("missing 0xA2 exhaustion packet after 0x85")
	}
	// Bob receives 0x86 over Alice before "You lose".
	sq := firstMatchingGameEvent(bob.Hist, func(e testclient.Event) bool { return e.Op == 0x86 && e.ID == alice.V.Self })
	lose := firstMatchingGameEvent(bob.Hist, func(e testclient.Event) bool { return e.Op == 0xB4 && e.Text == healthLossMessage(75) })
	if sq < 0 || lose < sq {
		t.Fatalf("Bob: 0x86 in %d, \"You lose\" in %d", sq, lose)
	}
	// Slot 6 charges fall from 3 to 2.
	if firstMatchingGameEvent(ha, func(e testclient.Event) bool {
		return e.Op == 0x78 && e.Slot == int(world.SLOT_LEFT) && e.Item != nil && e.Item.Count == 2
	}) < 0 {
		t.Fatal("Rune did not fall to 2 loads on slot 6")
	}
	if got := bob.V.Stats.Health; got != 325 {
		t.Fatalf("HP of Bob %d, want 325", got)
	}
}

// Start the target at half health to observe the full healing roll without reaching the cap.
// Normal roll (159,189) gives 170, so Bob reaches 370 with MAGIC_BLUE (12),
// no 0x84 or 0x85, and the rune is consumed.
func TestUltimateHealingRestoresHealth860(t *testing.T) {
	w := startGameSessionFixture(t, map[combatRollKey]int32{{159, 189, tools.DistroNormal}: 170}, placeCombatTestPair(2,
		gameTestCharacter{voc: 2, level: 45, mana: 100, maglevel: 15, items: [][3]int{{int(world.SLOT_LEFT), 2273, 1}}},
		gameTestCharacter{voc: 4, level: 20, mana: 50, hp: 200}))
	alice, bob := w.clients["Alice"], w.clients["Bob"]
	startA := len(alice.Hist)
	w.dice.arm()
	if err := alice.UseBattleWindow(testclient.InventoryPos(int(world.SLOT_LEFT)), gameTestItemSprite(w, 2273), 0, bob.V.Self); err != nil {
		t.Fatal(err)
	}
	if _, err := bob.Wait(func(e testclient.Event) bool { return e.Op == 0xA0 && e.Stats != nil && e.Stats.Health == 370 }, 6*time.Second); err != nil {
		t.Fatalf("Bob did not reach 370: %v", err)
	}
	syncCombatClient(t, alice)
	want := []combatRollKey{{159, 189, tools.DistroNormal}}
	if got := w.dice.seen(); fmt.Sprint(got) != fmt.Sprint(want) {
		t.Fatalf("rolls %v, want %v", got, want)
	}
	ha, bobPos := alice.Hist[startA:], bob.V.Pos
	if firstMatchingGameEvent(ha, func(e testclient.Event) bool { return e.Op == 0x83 && e.Pos == bobPos && e.Value == 12 }) < 0 {
		t.Fatal("without MAGIC_BLUE in Bob")
	}
	for _, e := range ha {
		if e.Op == 0x84 || e.Op == 0x85 || e.Op == 0x86 {
			t.Fatalf("healing issued 0x%02X", e.Op)
		}
	}
	if firstMatchingGameEvent(ha, func(e testclient.Event) bool { return e.Op == 0x79 && e.Slot == int(world.SLOT_LEFT) }) < 0 {
		t.Fatal("Rune of 1 load did not exit slot 6")
	}
}

// Aim Great Fireball at a player four tiles away, with the caster outside its area.
// Roll the damage once before applying it across the area.
// before the loop; uniform (0,100) for Bob, who loses 27. Of 37 HITBY_FIRE impacts,
// Bob's damage 0x83 precedes his tile effect. 0x85 FIRE (3) comes last.
func TestGreatFireballRuneHitsArea860(t *testing.T) {
	widths := []int32{1, 2, 3, 3, 3, 2, 1} // row half-widths for dy -3..3 (AREA_CIRCLE3X3)
	w := startGameSessionFixture(t, map[combatRollKey]int32{{-40, -70, tools.DistroNormal}: -55}, func(s *Server) []gameTestCharacter {
		clean := unoccupiedCombatTile(s)
		open := walkableCombatTile(s)
		x, y, z, ok := findCombatFixtureTile(s, func(x, y, z int32) bool {
			if !clean(x, y, z) || !clean(x+4, y, z) {
				return false
			}
			for i, hw := range widths {
				for dx := -hw; dx <= hw; dx++ {
					if !open(x+4+dx, y+int32(i)-3, z) {
						return false
					}
				}
			}
			return true
		})
		if !ok {
			return nil
		}
		return []gameTestCharacter{
			{voc: 1, level: 30, mana: 100, maglevel: 4, pos: gameTestPosition(x, y, z), items: [][3]int{{int(world.SLOT_LEFT), 2304, 4}}},
			{id: 21, name: "Bob", voc: 4, level: 20, mana: 50, pos: gameTestPosition(x+4, y, z)},
		}
	})
	alice, bob := w.clients["Alice"], w.clients["Bob"]
	startA := len(alice.Hist)
	w.dice.arm()
	if err := alice.UseItemEx(testclient.InventoryPos(int(world.SLOT_LEFT)), gameTestItemSprite(w, 2304), 0, bob.V.Pos, 0x63, 1); err != nil {
		t.Fatal(err)
	}
	waitForGameText(t, bob, healthLossMessage(27))
	waitForGameText(t, alice, "You deal 27 damage to Bob.")
	syncCombatClient(t, alice)
	want := []combatRollKey{{-40, -70, tools.DistroNormal}, {0, 100, tools.DistroUniform}}
	if got := w.dice.seen(); fmt.Sprint(got) != fmt.Sprint(want) {
		t.Fatalf("rolls %v, want %v", got, want)
	}
	ha, c, bobPos := alice.Hist[startA:], bob.V.Pos, bob.V.Pos
	var wantImpacts []position.Position
	for i, hw := range widths {
		for dx := -hw; dx <= hw; dx++ {
			p := gameTestPosition(int32(c.X)+dx, int32(c.Y)+int32(i)-3, int32(c.Z))
			if p == bobPos {
				wantImpacts = append(wantImpacts, p)
			}
			wantImpacts = append(wantImpacts, p)
		}
	}
	var gotImpacts []position.Position
	last := -1
	for i, e := range ha {
		if e.Op == 0x83 && e.Value == 15 {
			gotImpacts = append(gotImpacts, e.Pos)
			last = i
		}
	}
	if fmt.Sprint(gotImpacts) != fmt.Sprint(wantImpacts) {
		t.Fatalf("fire impacts (%d, want %d)\n got %v\nwant %v", len(gotImpacts), len(wantImpacts), gotImpacts, wantImpacts)
	}
	checkCombatHitOrder(t, ha, bobPos, bob.V.Self, 15, 192, "27")
	if shot := firstGameEventAfter(ha, last, func(e testclient.Event) bool {
		return e.Op == 0x85 && e.Old == alice.V.Pos && e.Pos == bobPos && e.Value == 3
	}); shot < 0 {
		t.Fatal("without 0x85 FIRE after last impact")
	}
	if firstMatchingGameEvent(ha, func(e testclient.Event) bool {
		return e.Op == 0x78 && e.Slot == int(world.SLOT_LEFT) && e.Item != nil && e.Item.Count == 3
	}) < 0 {
		t.Fatal("Rune didn't fall to 3 loads")
	}
}

// Target a player outside melee range with a knight already wielding a sword.
// The spell uses the equipped weapon to determine the damage range.
// (35, 10, 14, 1.0) gives (-31,-15); normal roll -24 and uniform (0,100) make
// Bob lose 12. Splash, DRAW_BLOOD and 0x84 180 "12", then 0x85 WHIRLWINDSWORD (24); mana 60.
func TestWhirlwindThrowUsesEquippedWeapon860(t *testing.T) {
	w := startGameSessionFixture(t, map[combatRollKey]int32{{-31, -15, tools.DistroNormal}: -24}, placeCombatTestPair(3,
		gameTestCharacter{voc: 4, level: 35, mana: 100, items: [][3]int{{int(world.SLOT_RIGHT), 2376, 1}}},
		gameTestCharacter{voc: 4, level: 20, mana: 50}))
	alice, bob := w.clients["Alice"], w.clients["Bob"]
	payload := []byte{0xA1, 0, 0, 0, 0}
	id := bob.V.Self
	payload[1], payload[2], payload[3], payload[4] = byte(id), byte(id>>8), byte(id>>16), byte(id>>24)
	if err := alice.Raw(append(payload, 0, 0, 0, 0, 0, 0, 0, 0)...); err != nil {
		t.Fatal(err)
	}
	syncCombatClient(t, alice)
	startA := len(alice.Hist)
	w.dice.arm()
	if err := alice.Say(enums.SPEAK_SAY, "exori hur"); err != nil {
		t.Fatal(err)
	}
	waitForGameText(t, bob, healthLossMessage(12))
	waitForGameText(t, alice, "You deal 12 damage to Bob.")
	if _, err := alice.Wait(func(e testclient.Event) bool { return e.Op == 0xAA && e.Text == "exori hur" }, 3*time.Second); err != nil {
		t.Fatalf("exori hur speech: %v", err)
	}
	// At 3 sqm the sword cannot reach Bob, so no auto-attack roll enters the window.
	want := []combatRollKey{{-31, -15, tools.DistroNormal}, {0, 100, tools.DistroUniform}}
	if got := w.dice.seen(); fmt.Sprint(got) != fmt.Sprint(want) {
		t.Fatalf("rolls %v, want %v", got, want)
	}
	ha, bobPos := alice.Hist[startA:], bob.V.Pos
	text := checkCombatHitOrder(t, ha, bobPos, bob.V.Self, 0, 180, "12")
	checkBloodSplashBeforeHit(t, ha, bobPos, firstMatchingGameEvent(ha, func(e testclient.Event) bool { return e.Op == 0x83 && e.Pos == bobPos }))
	if firstGameEventAfter(ha, text, func(e testclient.Event) bool {
		return e.Op == 0x85 && e.Old == alice.V.Pos && e.Pos == bobPos && e.Value == 24
	}) < 0 {
		t.Fatal("without 0x85 WHIRLWINDSWORD after damage")
	}
	if got := alice.V.Stats.Mana; got != 60 {
		t.Fatalf("mana of Alice %d, want 60", got)
	}
	// The projectile and mana update precede the spell speech.
	say := firstMatchingGameEvent(ha, func(e testclient.Event) bool { return e.Op == 0xAA && e.Text == "exori hur" })
	mana := firstMatchingGameEvent(ha, func(e testclient.Event) bool { return e.Op == 0xA0 && e.Stats != nil && e.Stats.Mana == 60 })
	shot := firstMatchingGameEvent(ha, func(e testclient.Event) bool { return e.Op == 0x85 && e.Value == 24 })
	if say < mana || say < shot || mana < 0 || shot < 0 {
		t.Fatalf("Order: 0x85 %d, mana update 0xA0 %d, 0xAA %d", shot, mana, say)
	}
	// manaSpent += 40 * rateMagic 3.0.
	if spent, _ := w.readSavedSkillProgress(t, enums.SKILL_FIST); spent != 120 {
		t.Fatalf("Manaspent of Alice %d, want 120", spent)
	}
}

// Place the door and lever before login so the client sees their initial states.
// Only Alice logs in with persisted boots of haste equipped.
// Bob has none. Door 0x6C removes 1213 and 0x6A adds 1214, reversed on close.
// Lever 0x6B switches to 1946 and back. Alice is 40 speed points faster.
func TestDoorLeverAndMovementBoots860(t *testing.T) {
	var door, lever position.Position
	w := startGameSessionFixture(t, nil, func(s *Server) []gameTestCharacter {
		clean := unoccupiedCombatTile(s)
		x, y, z, ok := findCombatFixtureTile(s, func(x, y, z int32) bool {
			return clean(x, y, z) && clean(x, y+1, z) && clean(x+1, y+1, z) && clean(x-1, y+1, z)
		})
		if !ok {
			return nil
		}
		door, lever = gameTestPosition(x, y, z), gameTestPosition(x+1, y+1, z)
		s.Game.Map.GetTile(x, y, z).InternalAddItem(s.Game.CreateItem(1213, 1))
		s.Game.Map.GetTile(x+1, y+1, z).InternalAddItem(s.Game.CreateItem(1945, 1))
		return []gameTestCharacter{
			{voc: 4, level: 8, mana: 50, pos: gameTestPosition(x, y+1, z), items: [][3]int{{int(world.SLOT_FEET), 2195, 1}}},
			{id: 21, name: "Bob", voc: 4, level: 8, mana: 50, pos: gameTestPosition(x-1, y+1, z)},
		}
	})
	alice, bob := w.clients["Alice"], w.clients["Bob"]
	self, other := alice.V.Creatures[alice.V.Self], alice.V.Creatures[bob.V.Self]
	// The boots add 40 points to a level-eight character's base speed of 234.
	if self == nil || other == nil || self.Speed != 274 || other.Speed != 234 {
		t.Fatalf("speeds Alice %v and Bob %v: want 274 with boots and 234 without", self, other)
	}

	use := func(pos position.Position, id int32, removed, added int32, op byte) {
		t.Helper()
		sprite := gameTestItemSprite(w, id)
		stack, ok := alice.V.FindItem(pos, sprite)
		if !ok {
			t.Fatalf("item %d is not at %v in client", id, pos)
		}
		start := len(alice.Hist)
		if err := alice.UseItem(pos, sprite, stack, 0); err != nil {
			t.Fatal(err)
		}
		wantSprite := gameTestItemSprite(w, added)
		got := func(e testclient.Event) bool {
			return (e.Op == 0x6A || e.Op == 0x6B) && e.Pos == pos && e.Thing != nil && e.Thing.Item != nil && e.Thing.Item.ClientID == wantSprite
		}
		if _, err := alice.Wait(got, 3*time.Second); err != nil {
			t.Fatalf("Use of %d in %v: without the %d: %v", id, pos, added, err)
		}
		h := alice.Hist[start:]
		at := firstMatchingGameEvent(h, got)
		if h[at].Op != op {
			t.Fatalf("Use of %d: 0x%02X, want 0x%02X", id, h[at].Op, op)
		}
		if op == 0x6A {
			rm := firstMatchingGameEvent(h, func(e testclient.Event) bool { return e.Op == 0x6C && e.Pos == pos && e.Stack == int(stack) })
			if rm < 0 || rm > at {
				t.Fatalf("use of %d: 0x6C of %d in %d, 0x6A of %d in %d", id, removed, rm, added, at)
			}
		}
		for _, e := range h {
			if e.Op == 0xB4 && !strings.HasPrefix(e.Text, "New record:") { // login record notice
				t.Fatalf("use of %d with text %q", id, e.Text)
			}
		}
		removedOnQueue(t, w.s, func() bool {
			advanceBootGameTime(w.s.Game, 500)
			return true
		})
	}
	use(door, 1213, 1213, 1214, 0x6A)
	use(door, 1214, 1214, 1213, 0x6A)
	use(lever, 1945, 1945, 1946, 0x6B)
	use(lever, 1946, 1946, 1945, 0x6B)
}
