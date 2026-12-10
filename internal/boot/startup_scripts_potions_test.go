// SPDX-License-Identifier: GPL-3.0-or-later

package boot

import (
	"database/sql"
	"strconv"
	"strings"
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

func TestOriginalPotionsRestoreHealthAndMana860(t *testing.T) {
	const healthPotion, berserk, mastermind, bullseye = 7588, 7439, 7440, 7443
	const healthVial = 7634
	var at position.Position
	knight := gameTestCharacter{voc: 4, level: 80, hp: 100, mana: 1500}
	sorcerer := gameTestCharacter{voc: 1, level: 80, maglevel: 20, mana: 1500}
	w := startObservedGame(t, observedGameConfig{
		noAmbientSpawns: true,
		place: placeObservedGameCharacters(knight, sorcerer, [][2]int32{{0, -1}}, func(_ *Server, x, y, z int32) {
			at = gameTestPosition(x, y-1, z)
		}),
		seed: func(t *testing.T, db *sql.DB) {
			execFixtureSQL(t, db, `UPDATE player_skills SET value=30 WHERE player_id IN (11,21) AND skillid IN (2,4,5)`)
		},
	})
	alice, bob := w.clients["Alice"], w.clients["Bob"]
	sprite := func(id int32) uint16 { return gameTestItemSprite(w.gameSessionFixture, id) }
	var observed []script.AuditCall
	var draws int
	w.onQueue(func(*world.Game) {
		w.s.Scripts.SetAuditObserver(func(call script.AuditCall) {
			if call.Registration.Mechanism == "actions" {
				observed = append(observed, call)
			}
		})
		L := w.s.Scripts.Actions.Interface().State()
		L.SetField(L.GetGlobal("math"), "random", L.NewFunction(func(L *lua.LState) int {
			if L.GetTop() != 2 || L.Get(1) != lua.LNumber(200) || L.Get(2) != lua.LNumber(400) {
				L.RaiseError("unexpected healing range for potion 7588")
				return 0
			}
			draws++
			L.Push(lua.LNumber(200))
			return 1
		}))
	})
	place := func(id uint16) int8 {
		t.Helper()
		var item *world.Item
		var result world.CreateItemResult
		w.sendAndObserveGameAction(alice, func() error {
			w.onQueue(func(g *world.Game) { item, result = g.CreateItemAt(id, 1, at) })
			return nil
		}, func(e testclient.Event) bool {
			return e.Op == 0x6A && e.Pos == at && e.Thing != nil && e.Thing.Item != nil &&
				e.Thing.Item.ClientID == sprite(int32(id))
		})
		stack, found := alice.V.FindItem(at, sprite(int32(id)))
		if item == nil || result != world.CreateItemPlaced || !found {
			t.Fatalf("potion %d absent in %v: %v", id, at, result)
		}
		return stack
	}
	use := func(c *testclient.Game, id int32, stack int8, targeted bool, pred func(testclient.Event) bool) []testclient.Event {
		t.Helper()
		w.advance(2000) // World clock in ms, beyond the action and potion cooldowns.
		name := "Alice"
		if c == bob {
			name = "Bob"
		}
		return w.sendAndObserveGameAction(c, func() error {
			if !targeted {
				return c.UseItem(at, sprite(id), stack, 0)
			}
			for i, thing := range c.V.Tiles[c.V.Pos] {
				if thing.Creature == c.V.Self {
					return c.UseItemEx(at, sprite(id), stack, c.V.Pos, 0, int8(i))
				}
			}
			t.Fatalf("self absent from tile for use of potion %d", id)
			return nil
		}, pred)[name]
	}
	require := func(what string, hist []testclient.Event, pred func(testclient.Event) bool) {
		t.Helper()
		if firstMatchingGameEvent(hist, pred) < 0 {
			t.Fatalf("%s missing in yarn\n%s", what, formatGameEventHistory(hist))
		}
	}
	takeCalls := func() []script.AuditCall {
		var calls []script.AuditCall
		w.onQueue(func(*world.Game) { calls, observed = observed, nil })
		return calls
	}
	reg := func(index int, id int32, file string) script.AuditRegistration {
		return script.AuditRegistration{
			Mechanism: "actions", Selector: script.AuditSelector{Kind: "itemid", ID: id},
			XMLFile: "data/actions/actions.xml", XMLIndex: index, XMLLine: index + 10,
			ScriptFile: "data/actions/scripts/liquids/" + file + ".lua", Callback: "onUse", Mode: script.AuditScript,
		}
	}
	refused := func(c *testclient.Game, id int32, stack int8, targeted bool, text string) {
		t.Helper()
		before := c.V.Stats
		hist := use(c, id, stack, targeted, matchesCreatureSpeech(text))
		rejectMatchingGameEvents(t, "Rejection consumed potion", hist, matchesTileItemEvent(0x6C, at, int(stack), 0))
		rejectMatchingGameEvents(t, "rejected action produced an effect", hist, func(e testclient.Event) bool { return e.Op == 0x83 })
		if _, found := c.V.FindItem(at, sprite(id)); !found || c.V.Stats != before {
			t.Fatalf("Potion refusal %d changed item or attributes: before %+v, then %+v", id, before, c.V.Stats)
		}
	}

	stack := place(healthPotion)
	refused(bob, healthPotion, stack, true, "Only knights and paladins of level 50 or above may drink this fluid.")
	checkScriptCallEnterExit(t, takeCalls(), reg(50, healthPotion, "potions"), true)
	hist := use(alice, healthPotion, stack, true, matchesTileItemEvent(0x6C, at, int(stack), 0))
	require("heal for 200 HP", hist, func(e testclient.Event) bool { return e.Op == 0xA0 && e.Stats != nil && e.Stats.Health == 300 })
	// When several equipment slots can hold the empty vial, automatic placement chooses the first free compatible slot.
	require("empty bottle 7634", hist, matchesInventorySlotItem(int(world.SLOT_RIGHT), sprite(healthVial), 1))
	require("blue magic effect", hist, matchesMagicEffectAt(alice.V.Pos, enums.MAGIC_EFFECT_WRAPS_BLUE))
	require("speech when drinking", hist, matchesCreatureSpeech("Aaaah..."))
	checkScriptCallEnterExit(t, takeCalls(), reg(50, healthPotion, "potions"), true)
	var healthDraws int
	w.onQueue(func(*world.Game) { healthDraws = draws })
	if healthDraws != 1 {
		t.Fatalf("healing potion: %d rolls; expected one after acceptance", healthDraws)
	}

	stack = place(berserk)
	hist = use(alice, berserk, stack, false, matchesTileItemEvent(0x6C, at, int(stack), 0))
	require("red magic effect", hist, matchesMagicEffectAt(at, enums.MAGIC_EFFECT_WRAPS_RED))
	require("sword +5 and shielding -10", hist, func(e testclient.Event) bool {
		return e.Op == 0xA1 && e.Skills != nil && e.Skills[enums.SKILL_SWORD][0] == 35 && e.Skills[enums.SKILL_SHIELD][0] == 20
	})
	checkScriptCallEnterExit(t, takeCalls(), reg(51, berserk, "berserk_potion"), true)

	stack = place(mastermind)
	refused(alice, mastermind, stack, false, "Only sorcerers and druids may drink this fluid.")
	checkScriptCallEnterExit(t, takeCalls(), reg(52, mastermind, "mastermind_potion"), true)
	hist = use(bob, mastermind, stack, false, matchesTileItemEvent(0x6C, at, int(stack), 0))
	require("red magic effect", hist, matchesMagicEffectAt(at, enums.MAGIC_EFFECT_WRAPS_RED))
	require("Magic level +3", hist, func(e testclient.Event) bool {
		return e.Op == 0xA0 && e.Stats != nil && e.Stats.MagicLevel == 23
	})
	require("Mastermind potion speech", hist, matchesCreatureSpeech("You feel smarter."))
	checkScriptCallEnterExit(t, takeCalls(), reg(52, mastermind, "mastermind_potion"), true)

	stack = place(bullseye)
	hist = use(alice, bullseye, stack, false, matchesTileItemEvent(0x6C, at, int(stack), 0))
	require("red magic effect", hist, matchesMagicEffectAt(at, enums.MAGIC_EFFECT_WRAPS_RED))
	require("distance +5 and shield -10", hist, func(e testclient.Event) bool {
		return e.Op == 0xA1 && e.Skills != nil && e.Skills[enums.SKILL_DIST][0] == 35 && e.Skills[enums.SKILL_SHIELD][0] == 20
	})
	checkScriptCallEnterExit(t, takeCalls(), reg(53, bullseye, "bullseye_potion"), true)

}

// Cover the second outcome, potion 7589. The inventory test covers 6558 turning into 7588.
func TestDemonicBloodManaPotion860(t *testing.T) {
	var at position.Position
	w := startObservedGame(t, observedGameConfig{
		noAmbientSpawns: true,
		login:           []string{"Alice"},
		place: placeObservedGameCharacters(levelEightKnight, levelEightKnight, [][2]int32{{1, 0}}, func(s *Server, x, y, z int32) {
			at = gameTestPosition(x+1, y, z)
			s.Game.Map.TileAt(at).InternalAddItem(s.Game.CreateItem(demonicBloodItemID, 1))
		}),
	})
	c := w.clients["Alice"]
	sprite := gameTestItemSprite(w.gameSessionFixture, demonicBloodItemID)
	stack, found := c.V.FindItem(at, sprite)
	if !found {
		t.Fatalf("Demonic blood not visible in %v", at)
	}
	shakeDemonicBloodAndCheckOutcome(t, w, c, at, sprite, stack, 2, 7589)
}

func offsetSpellPosition(at position.Position, dx, dy int) position.Position {
	return gameTestPosition(int32(at.X)+int32(dx), int32(at.Y)+int32(dy), int32(at.Z))
}

func placePlayersInSpellArena(alice, bob gameTestCharacter) func(*Server) []gameTestCharacter {
	alice.pos = position.New(20000, 20000, 7)
	bob.id, bob.name, bob.pos = 21, "Bob", offsetSpellPosition(alice.pos, -1, 0)
	return func(s *Server) []gameTestCharacter {
		for dy := -6; dy <= 6; dy++ {
			for dx := -6; dx <= 6; dx++ {
				at := offsetSpellPosition(alice.pos, dx, dy)
				if s.Game.Map.TileAt(at) != nil || loadScriptTestGround(s.Game, at, 0) != nil {
					return nil
				}
			}
		}
		return []gameTestCharacter{alice, bob}
	}
}

func expectedSpellArea(at position.Position, x, y int, rows ...string) map[position.Position]int {
	set := map[position.Position]int{}
	for dy, row := range rows {
		for dx, cell := range row {
			if cell == '1' {
				set[offsetSpellPosition(at, x+dx, y+dy)] = 1
			}
		}
	}
	return set
}

func spellEffectsByTile(hist []testclient.Event, effect enums.MagicEffect) map[position.Position]int {
	got := map[position.Position]int{}
	for _, e := range hist {
		if e.Op == 0x83 && e.Value == uint32(effect) {
			got[e.Pos]++
		}
	}
	return got
}

func requireSpellTileEffects(t *testing.T, got, want map[position.Position]int) {
	t.Helper()
	for at, n := range want {
		if got[at] != n {
			t.Errorf("Tile %v: received %d events, want %d", at, got[at], n)
		}
	}
	for at := range got {
		if want[at] == 0 {
			t.Errorf("Tile out of the area at %v: %d events", at, got[at])
		}
	}
}

func matchesSpellDamageAt(at position.Position, amount int) func(testclient.Event) bool {
	return func(e testclient.Event) bool {
		return e.Op == 0x84 && e.Pos == at && e.Text == strconv.Itoa(amount)
	}
}

func TestModRuneCasting860(t *testing.T) {
	const bag, bagSlot, window = 1988, int(world.SLOT_BACKPACK), 3
	const level, magic = 8, 20
	const initialHP = 1500
	// Keep the fractional level contribution through the formula, then truncate the final damage bounds toward zero.
	value := float64(level)/5 + magic
	fireRoll := combatRollKey{int32(-1.3*value - 30), int32(-1.7 * value), tools.DistroNormal}
	waveRoll := combatRollKey{int32(-1.4 * value), int32(-1.9 * value), tools.DistroNormal}
	const fireDamage, waveDamage = 46, 38 // Interior samples; direct player combat halves damage.
	runes := []uint16{2270, 2281, 2272, 2267, 2283, 2276}
	w := startObservedGame(t, observedGameConfig{
		manualTime:      true,
		config:          "removeRuneCharges = true\n",
		want:            map[combatRollKey]int32{{0, 17, tools.DistroUniform}: 1, fireRoll: -fireDamage, waveRoll: -waveDamage},
		noAmbientSpawns: true,
		place: placePlayersInSpellArena(
			gameTestCharacter{voc: 4, level: level, maglevel: magic - 1, mana: 100, items: [][3]int{{bagSlot, bag, 1}}},
			gameTestCharacter{voc: 4, level: 50},
		),
		seed: func(t *testing.T, db *sql.DB) {
			if _, err := db.Exec("UPDATE players SET health = ?, healthmax = ? WHERE id = 21", initialHP, initialHP); err != nil {
				t.Fatal(err)
			}
			for i, id := range runes {
				count := 1
				if id == 2281 {
					count = 2 // One charge per wave direction.
				}
				if _, err := db.Exec(`INSERT INTO player_items (player_id,sid,pid,itemtype,count,attributes) VALUES (11,?,101,?,?,X'')`, 201+i, id, count); err != nil {
					t.Fatal(err)
				}
			}
		},
	})
	alice, bob := w.clients["Alice"], w.clients["Bob"]
	center, target := alice.V.Pos, bob.V.Pos
	sprite := func(id uint16) uint16 { return gameTestItemSprite(w.gameSessionFixture, int32(id)) }
	bagAt := testclient.InventoryPos(bagSlot)
	w.sendAndObserveGameAction(alice, func() error {
		return alice.UseItem(bagAt, sprite(bag), 0, window)
	}, func(e testclient.Event) bool { return e.Op == 0x6E && e.CID == window })

	var castCalls int
	var wrongRules []uint16
	w.onQueue(func(g *world.Game) {
		g.PlayerSetFightModes(alice.V.Self, world.FIGHTMODE_BALANCED, world.CHASEMODE_STANDSTILL, world.SECUREMODE_OFF)
		w.s.Scripts.SetAuditObserver(func(call script.AuditCall) {
			if call.Phase == script.AuditEnter && call.Registration.Selector.Kind == "runeid" {
				castCalls++
			}
		})
		for _, id := range runes {
			r := w.s.Scripts.Spells.GetRuneSpell(uint32(id))
			if r == nil || r.MagicLevel() != magic || r.Level() != 0 || len(r.VocationMap()) != 0 || r.NeedTarget() || !r.BlockingSolid() {
				wrongRules = append(wrongRules, id)
			}
		}
	})
	if len(wrongRules) != 0 {
		t.Fatalf("requirements of the original XML divergent for %v", wrongRules)
	}

	slotOf := func(id uint16) (int, int) {
		t.Helper()
		for slot, item := range alice.V.Containers[window].Items {
			if item.ClientID == sprite(id) {
				if !item.HasCount || item.Count == 0 {
					t.Fatalf("rune %d has no charge count: %+v", id, item)
				}
				return slot, int(item.Count)
			}
		}
		return -1, 0
	}
	use := func(id uint16, at position.Position, dest uint16, wait func(testclient.Event) bool) []testclient.Event {
		t.Helper()
		slot, _ := slotOf(id)
		if slot < 0 {
			t.Fatalf("rune %d absent", id)
		}
		return w.sendAndObserveGameAction(alice, func() error {
			return alice.UseItemEx(testclient.ContainerPos(window, slot), sprite(id), int8(slot), at, dest, 0)
		}, wait)["Alice"]
	}
	ground := func(at position.Position) uint16 {
		t.Helper()
		if tile := alice.V.Tiles[at]; len(tile) != 0 && tile[0].Item != nil {
			return tile[0].Item.ClientID
		}
		t.Fatalf("floor %v did not reach the client", at)
		return 0
	}
	empty := offsetSpellPosition(center, 3, 0)
	checkRefusals := func(at position.Position, dest uint16, reason enums.ReturnValue) {
		t.Helper()
		message, _ := world.CancelMessage(reason)
		for _, id := range runes {
			w.advance(1000) // Let the next extended item use reach its own validation.
			_, before := slotOf(id)
			hist := use(id, at, dest, func(e testclient.Event) bool { return e.Op == 0xB4 && e.Text == message })
			rejectMatchingGameEvents(t, "consumption or projectile in refusal", hist, func(e testclient.Event) bool {
				return e.Op == 0x71 || e.Op == 0x72 || e.Op == 0x85
			})
			if _, after := slotOf(id); after != before || bob.V.Stats.Health != initialHP {
				t.Fatalf("Rune %d had effects after refusal %q", id, message)
			}
		}
	}
	checkRefusals(empty, ground(empty), enums.RET_NOTENOUGHMAGICLEVEL)
	w.onQueue(func(g *world.Game) {
		g.PlayerByID(alice.V.Self).SetMagicLevel(magic)
		g.Map.TileAt(center).SetFlag(world.TILESTATE_PROTECTIONZONE)
	})
	checkRefusals(empty, ground(empty), enums.RET_ACTIONNOTPERMITTEDINPROTECTIONZONE)
	w.onQueue(func(g *world.Game) {
		g.Map.TileAt(center).ResetFlag(world.TILESTATE_PROTECTIONZONE)
		g.Map.TileAt(empty).SetFlag(world.TILESTATE_PROTECTIONZONE)
	})
	checkRefusals(empty, ground(empty), enums.RET_ACTIONNOTPERMITTEDINPROTECTIONZONE)
	w.onQueue(func(g *world.Game) { g.Map.TileAt(empty).ResetFlag(world.TILESTATE_PROTECTIONZONE) })
	checkRefusals(bagAt, sprite(bag), enums.RET_NOTENOUGHROOM)

	var beforeControl int
	w.onQueue(func(*world.Game) { beforeControl = castCalls })
	if beforeControl != 0 {
		t.Fatalf("refusals reached %d rune callsbacks", beforeControl)
	}
	if s := alice.V.Stats; s.Level != level || s.MagicLevel != magic {
		t.Fatalf("Control: Knight of Level %d / ML %d, want %d / %d", s.Level, s.MagicLevel, level, magic)
	}
	// Run Combustion last so the next clock steps only check its damage sequence.
	for i, id := range []uint16{2270, 2281, 2281, 2272, 2267, 2283, 2276} {
		diagonal := i == 2
		if diagonal {
			target = offsetSpellPosition(center, -1, -1)
			var ret enums.ReturnValue
			w.onQueue(func(g *world.Game) {
				ret = g.TeleportThing(&g.PlayerByID(bob.V.Self).Creature, nil, target, false, true)
			})
			w.settle()
			if ret != enums.RET_NOERROR || bob.V.Pos != target {
				t.Fatalf("diagonal control: destination %v, client %v, return %d", target, bob.V.Pos, ret)
			}
		}
		at := target
		if id == 2272 {
			at = empty // The ring can form with no creature at its center.
		}
		if id == 2283 {
			at = offsetSpellPosition(center, 0, -3) // empty tile outside the Magic Prison ring
		}
		hp, mana, bobStart := bob.V.Stats.Health, alice.V.Stats.Mana, len(bob.Hist)
		w.advance(2500) // Allow the next use after the XML's 2000 ms exhaustion.
		w.dice.arm()
		slot, charges := slotOf(id)
		wantOp := byte(0x72)
		if charges > 1 {
			wantOp = 0x71
		}
		hist := use(id, at, ground(at), func(e testclient.Event) bool {
			return e.Op == wantOp && e.CID == window && e.Slot == slot
		})
		if _, left := slotOf(id); left != charges-1 || alice.V.Stats.Mana != mana {
			t.Fatalf("rune %d: different cargo or mana consumption", id)
		}
		effectArea := func(effect enums.MagicEffect, want map[position.Position]int) {
			t.Helper()
			requireSpellTileEffects(t, spellEffectsByTile(hist, effect), want)
		}
		projectile := func(effect enums.ShootEffect) {
			t.Helper()
			if firstMatchingGameEvent(hist, func(e testclient.Event) bool {
				return e.Op == 0x85 && e.Old == center && e.Pos == at && e.Value == uint32(effect)
			}) < 0 {
				t.Errorf("rune %d: projectile %d from %v to %v absent", id, effect, center, at)
			}
		}
		wantDamage := func(amount int, roll combatRollKey) {
			t.Helper()
			if got := bob.V.Stats.Health; hp-got != uint16(amount) || firstMatchingGameEvent(hist, matchesSpellDamageAt(target, amount)) < 0 {
				t.Errorf("Rune %d: HP %d→%d, want %d damage in 8.60", id, hp, got, amount)
			}
			n := 0
			for _, got := range w.dice.seen() {
				if got == roll {
					n++
				}
			}
			if n != 1 {
				t.Errorf("rune %d: roll %v occurred %d times; obtained %v", id, roll, n, w.dice.seen())
			}
		}
		switch id {
		case 2270: // Polymorph covers a 3x3 square centered on the target.
			effectArea(enums.MAGIC_EFFECT_WRAPS_GREEN, expectedSpellArea(at, -1, -1, "111", "111", "111"))
			if firstMatchingGameEvent(hist, func(e testclient.Event) bool {
				return e.Op == 0x8E && e.ID == bob.V.Self && e.Current != nil && e.Current.LookTypeEx == sprite(231)
			}) < 0 {
				t.Error("Polymorph: missing drawn look")
			}
		case 2281: // Both Energy Wave patterns use the target as their origin.
			projectile(enums.SHOOT_EFFECT_ENERGY)
			if diagonal {
				effectArea(enums.MAGIC_EFFECT_ENERGY_AREA, expectedSpellArea(at, -4, -4, "11100", "11100", "11100", "00010", "00001"))
			} else {
				effectArea(enums.MAGIC_EFFECT_ENERGY_AREA, expectedSpellArea(at, -4, -1, "11100", "11111", "11100"))
			}
			wantDamage(waveDamage/2, waveRoll)
		case 2272: // Magic Prison: mark 2 on the center tile, with no wall.
			projectile(enums.SHOOT_EFFECT_ENERGY)
			walls := map[position.Position]int{}
			for _, e := range hist {
				if e.Op == 0x6A && e.Thing != nil && e.Thing.Item != nil && e.Thing.Item.ClientID == sprite(1498) {
					walls[e.Pos]++
				}
			}
			requireSpellTileEffects(t, walls, expectedSpellArea(at, -1, -1, "111", "101", "111"))
		case 2267: // Drunk.
			effectArea(enums.MAGIC_EFFECT_WRAPS_RED, expectedSpellArea(at, -1, -1, "111", "111", "111"))
			if firstMatchingGameEvent(bob.Hist[bobStart:], func(e testclient.Event) bool {
				return e.Op == 0xA2 && e.Value&uint32(enums.ICON_DRUNK) != 0
			}) < 0 {
				t.Error("Drunk: missing icon in target client")
			}
		case 2283: // Invisible: effect on a single unoccupied tile.
			effectArea(enums.MAGIC_EFFECT_WRAPS_RED, expectedSpellArea(at, 0, 0, "1"))
		case 2276: // Combustion: direct damage and delayed fire.
			projectile(enums.SHOOT_EFFECT_FIRE)
			effectArea(enums.MAGIC_EFFECT_FIRE_AREA, expectedSpellArea(at, 0, 0, "1"))
			wantDamage(fireDamage/2, fireRoll)
		}
		if id != 2281 && id != 2276 && bob.V.Stats.Health != hp {
			t.Errorf("Rune %d without damage formula changed HP from %d to %d", id, hp, bob.V.Stats.Health)
		}
	}

	var n int
	w.onQueue(func(*world.Game) { n = castCalls })
	if n != len(runes)+1 {
		t.Errorf("Wanted %d callbacks after the controls, received %d", len(runes)+1, n)
	}

	// combustion.lua: five -25 ticks (3000 ms) and one -666 (5000 ms).
	// Periodic damage from a condition uses the full tick value in PvP.
	hp := bob.V.Stats.Health
	for i, tick := range []struct{ damage, ms int }{{25, 3000}, {25, 3000}, {25, 3000}, {25, 3000}, {25, 3000}, {666, 5000}} {
		hp -= uint16(tick.damage)
		w.advance(int64(tick.ms))
		if _, err := bob.Wait(func(e testclient.Event) bool {
			return e.Op == 0xA0 && e.Stats != nil && e.Stats.Health == hp
		}, 4*time.Second); err != nil {
			t.Fatalf("Fuel, tick %d damage %d: HP %d, expected %d: %v", i+1, tick.damage, bob.V.Stats.Health, hp, err)
		}
	}
}

func TestOriginalAntidoteCuresPoison860(t *testing.T) {
	const antidote, vial = 8474, 7636
	var at position.Position
	w := startObservedGame(t, observedGameConfig{
		noAmbientSpawns: true,
		login:           []string{"Alice"},
		place: placeObservedGameCharacters(levelEightKnight, levelEightKnight, [][2]int32{{1, 0}}, func(s *Server, x, y, z int32) {
			at = gameTestPosition(x+1, y, z)
			s.Game.Map.TileAt(at).InternalAddItem(s.Game.CreateItem(antidote, 1))
		}),
	})
	c := w.clients["Alice"]
	sprite, vialSprite := gameTestItemSprite(w.gameSessionFixture, antidote), gameTestItemSprite(w.gameSessionFixture, vial)
	stack, found := c.V.FindItem(at, sprite)
	if !found || stack == 0 || c.V.Tiles[at][0].Item == nil {
		t.Fatalf("floor or antidote absent in %v", at)
	}
	selfStack := -1
	for i, thing := range c.V.Tiles[c.V.Pos] {
		if thing.Creature == c.V.Self {
			selfStack = i
			break
		}
	}
	if selfStack < 0 {
		t.Fatal("Alice absent from the tile itself")
	}
	poison := func(e testclient.Event) bool { return e.Op == 0xA2 && e.Value&uint32(enums.ICON_POISON) != 0 }
	cured := func(e testclient.Event) bool { return e.Op == 0xA2 && e.Value&uint32(enums.ICON_POISON) == 0 }
	var calls []script.AuditCall
	var poisoned, exhausted, missingConstant bool
	const exhaustName = "CONDITION_EXHAUST_HEAL"
	w.sendAndObserveGameAction(c, func() error {
		w.onQueue(func(g *world.Game) {
			w.s.Scripts.SetAuditObserver(func(call script.AuditCall) {
				if call.Registration.Mechanism == "actions" {
					calls = append(calls, call)
				}
			})
			L := w.s.Scripts.Actions.Interface().State()
			missingConstant = L.GetGlobal(exhaustName) == lua.LNil
			g.ApplyCondition(c.V.Self, world.ConditionSpec{
				Type: uint32(enums.ConditionPoison), ID: enums.CONDITIONID_COMBAT, Ticks: 60000, Delayed: true,
				Damage: &world.DamageSpec{Period: -1, TickInterval: 60000},
			})
			g.ApplyCondition(c.V.Self, world.ConditionSpec{
				Type: uint32(enums.ConditionExhaust), ID: enums.CONDITIONID_DEFAULT, Ticks: 60000,
			})
			p := g.PlayerByName("Alice")
			poisoned = p.HasCondition(uint32(enums.ConditionPoison), 0)
			exhausted = p.HasCondition(uint32(enums.ConditionExhaust), 0)
		})
		return nil
	}, poison)
	if !missingConstant || !poisoned || !exhausted {
		t.Fatalf("initial status: absent constant=%t, poisoned=%t, exhausted=%t", missingConstant, poisoned, exhausted)
	}
	reg := script.AuditRegistration{
		Mechanism: "actions", Selector: script.AuditSelector{Kind: "itemid", ID: antidote},
		XMLFile: "data/actions/actions.xml", XMLIndex: 54, XMLLine: 64,
		ScriptFile: "data/actions/scripts/liquids/antidote_potion.lua", Callback: "onUse", Mode: script.AuditScript,
	}
	fallback := script.AuditRegistration{
		Mechanism: "actions", Selector: script.AuditSelector{Kind: "default"},
		XMLFile: "data/actions/actions.xml", XMLIndex: 1, XMLLine: 3,
		ScriptFile: "data/actions/scripts/default.lua", Callback: "onUse", Mode: script.AuditScript,
	}
	use := func(target position.Position, targetSprite uint16, targetStack int8, result string) ([]testclient.Event, []script.AuditCall) {
		t.Helper()
		w.advance(2000) // ms, past targeted use cooldown. The fixture condition lasts 60 s.
		hist := w.sendAndObserveGameAction(c, func() error {
			return c.UseItemEx(at, sprite, stack, target, targetSprite, targetStack)
		}, matchesGameText(enums.MSG_STATUS_SMALL, result))["Alice"]
		var current []script.AuditCall
		w.onQueue(func(*world.Game) { current, calls = calls, nil })
		return hist, current
	}
	removed := matchesTileItemEvent(0x6C, at, int(stack), 0)
	intact := func(hist []testclient.Event) {
		t.Helper()
		rejectMatchingGameEvents(t, "refusal consumed antidote", hist, removed)
		rejectMatchingGameEvents(t, "rejected action removed poison", hist, cured)
		rejectMatchingGameEvents(t, "rejected action applied an effect", hist, func(e testclient.Event) bool { return e.Op == 0x83 })
		if _, found := c.V.FindItem(at, sprite); !found || c.V.Icons&uint16(enums.ICON_POISON) == 0 {
			t.Fatalf("refusal changed potion or poison: antidote=%t, icons=%#x", found, c.V.Icons)
		}
	}
	const cannotUse = "You cannot use this object."
	// The datapack action and its default fallback both decline ground targets, so the client receives a refusal.
	hist, trace := use(at, c.V.Tiles[at][0].Item.ClientID, 0, cannotUse)
	intact(hist)
	if len(trace) != 4 || trace[0].ID == trace[2].ID {
		t.Fatalf("goal without player: expected antidote and fallback in the same use: %+v", trace)
	}
	checkScriptCallEnterExit(t, trace[:2], reg, false)
	checkScriptCallEnterExit(t, trace[2:], fallback, false)

	// Define the missing exhaustion constant only for this control, using the default condition sub-ID.
	w.onQueue(func(*world.Game) {
		w.s.Scripts.Actions.Interface().State().SetGlobal(exhaustName, lua.LNumber(enums.ConditionExhaust))
	})
	hist, trace = use(c.V.Pos, 0, int8(selfStack), "You are exhausted.")
	intact(hist)
	checkScriptCallEnterExit(t, trace, reg, true)
	w.onQueue(func(g *world.Game) {
		w.s.Scripts.Actions.Interface().State().SetGlobal(exhaustName, lua.LNil)
		exhausted = g.PlayerByName("Alice").HasCondition(uint32(enums.ConditionExhaust), 0)
	})
	if !exhausted {
		t.Fatal("the exhaust condition needs to remain active in stock execution")
	}

	// A nil dispel type is read as zero. Dispel, speech, and consumption can occur before the empty-potion callback reports failure.
	// consumption precede the failure in potion.empty (lines 1-7,22-30).
	hist, trace = use(c.V.Pos, 0, int8(selfStack), cannotUse)
	requireGameEventSequence(t, "Stock antidote", hist, matchesMagicEffectAt(c.V.Pos, enums.MAGIC_EFFECT_WRAPS_BLUE),
		matchesCreatureSpeech("Aaaah..."), removed, matchesGameText(enums.MSG_STATUS_SMALL, cannotUse))
	if firstMatchingGameEvent(hist, cured) < 0 {
		// The item-use cooldown delays the condition's end notification until the cooldown expires.
		w.advance(1000)
		if _, err := c.Wait(cured, 3*time.Second); err != nil {
			t.Fatalf("Poison icon still active after cooldown: %v", err)
		}
	}
	if _, found := c.V.FindItem(at, sprite); found || c.V.Icons&uint16(enums.ICON_POISON) != 0 {
		t.Fatalf("final status: antidote=%t, icons=%#x", found, c.V.Icons)
	}
	rejectMatchingGameEvents(t, "antidote added vial after error", hist, func(e testclient.Event) bool {
		return e.Op == 0x78 && e.Item != nil && e.Item.ClientID == vialSprite
	})
	var stillPoisoned, hasVial bool
	w.onQueue(func(g *world.Game) {
		p := g.PlayerByName("Alice")
		stillPoisoned = p.HasCondition(uint32(enums.ConditionPoison), 0)
		hasVial = g.FindItemOfType(p, vial, true, -1) != nil
	})
	if stillPoisoned || hasVial {
		t.Fatalf("World state: poison=%t, vial=%t", stillPoisoned, hasVial)
	}
	// A Lua action error counts as a failed callback, so item use continues through its fallback before sending a refusal.
	if len(trace) != 4 || trace[0].Phase != script.AuditEnter || trace[1].Phase != script.AuditExit ||
		trace[0].ID == 0 || trace[0].ID != trace[1].ID || trace[0].ID == trace[2].ID ||
		trace[0].Registration != reg || trace[1].Registration != reg || trace[0].Error != "" || trace[1].Result != false ||
		!strings.Contains(trace[1].Error, "antidote_potion.lua:30: attempt to index global 'potion' (a nil value)") {
		t.Fatalf("antidote did not end with stock error before fallback: %+v", trace)
	}
	_, _ = splitParentAndTimerCalls(t, trace[:2])
	checkScriptCallEnterExit(t, trace[2:], fallback, false)
}
