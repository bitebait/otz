// SPDX-License-Identifier: GPL-3.0-or-later

package boot

import (
	"database/sql"
	"testing"

	"github.com/bitebait/otz/internal/enums"
	"github.com/bitebait/otz/internal/position"
	"github.com/bitebait/otz/internal/script"
	"github.com/bitebait/otz/internal/testclient"
	"github.com/bitebait/otz/internal/tools"
	"github.com/bitebait/otz/internal/world"
)

func TestOriginalModsRegisterRuneSpells860(t *testing.T) {
	const bag, bagSlot, window = 1988, int(world.SLOT_BACKPACK), 3
	cases := []struct {
		id, index int32
		file      string
	}{
		{2270, 1, "polymorph.lua"},
		{2276, 2, "combustion.lua"},
		{2281, 3, "energy wave.lua"},
		{2272, 4, "magic prison.lua"},
		{2267, 6, "drunk.lua"},
		{2283, 5, "invisible.lua"},
	}
	// Magic Prison needs all eight surrounding tiles.
	extra := [][2]int32{{1, 0}}
	for dx := int32(2); dx <= 4; dx++ {
		for dy := int32(-1); dy <= 1; dy++ {
			extra = append(extra, [2]int32{dx, dy})
		}
	}
	caster := gameTestCharacter{voc: 1, level: 50, maglevel: 20, mana: 1500, items: [][3]int{{bagSlot, bag, 1}}}
	target := gameTestCharacter{voc: 4, level: 50, mana: 1500}
	w := startObservedGame(t, observedGameConfig{
		config:          "removeRuneCharges = true\n",
		want:            map[combatRollKey]int32{{0, 17, tools.DistroUniform}: 1}, // Polymorph chooses 231, the look present in the OTB.
		noAmbientSpawns: true,
		place:           placeObservedGameCharacters(caster, target, extra, nil),
		seed: func(t *testing.T, db *sql.DB) {
			for i, tc := range cases {
				if _, err := db.Exec(`INSERT INTO player_items (player_id,sid,pid,itemtype,count,attributes) VALUES (11,?,101,?,1,X'')`, 201+i, tc.id); err != nil {
					t.Fatal(err)
				}
			}
		},
	})
	alice, bob := w.clients["Alice"], w.clients["Bob"]
	sprite := func(id int32) uint16 { return gameTestItemSprite(w.gameSessionFixture, id) }
	w.sendAndObserveGameAction(alice, func() error {
		return alice.UseItem(testclient.InventoryPos(bagSlot), sprite(bag), 0, window)
	}, func(e testclient.Event) bool { return e.Op == 0x6E && e.CID == window })

	var observed []script.AuditCall
	w.onQueue(func(*world.Game) {
		w.s.Scripts.SetAuditObserver(func(call script.AuditCall) {
			if call.Registration.Mechanism == "spells" && call.Registration.Selector.Kind == "runeid" {
				observed = append(observed, call)
			}
		})
	})
	for _, tc := range cases {
		t.Logf("No. XML %d, rune %d, %s", tc.index, tc.id, tc.file)
		runeSprite := sprite(tc.id)
		bagView := alice.V.Containers[window]
		if bagView == nil {
			t.Fatal("backpack window closed")
		}
		slot := -1
		for i, item := range bagView.Items {
			if item.ClientID == runeSprite {
				slot = i
				if !item.HasCount || item.Count != 1 {
					t.Fatalf("initial rune load %d: %+v", tc.id, item)
				}
				break
			}
		}
		if slot == -1 {
			t.Fatalf("rune %d absent", tc.id)
		}

		at := bob.V.Pos
		switch tc.index {
		case 2, 3:
			at = gameTestPosition(int32(alice.V.Pos.X)+1, int32(alice.V.Pos.Y), int32(alice.V.Pos.Z))
		case 4:
			at = gameTestPosition(int32(alice.V.Pos.X)+3, int32(alice.V.Pos.Y), int32(alice.V.Pos.Z))
		}
		tile := alice.V.Tiles[at]
		if len(tile) == 0 || tile[0].Item == nil {
			t.Fatalf("absent floor at %v", at)
		}
		w.advance(2500) // ms, past the XML's 2000 ms exhaustion.
		beforeMana := alice.V.Stats.Mana
		hist := w.sendAndObserveGameAction(alice, func() error {
			return alice.UseItemEx(testclient.ContainerPos(window, slot), runeSprite, int8(slot), at, tile[0].Item.ClientID, 0)
		}, func(e testclient.Event) bool {
			return e.Op == 0x72 && e.CID == window && e.Slot == slot
		})
		for _, item := range alice.V.Containers[window].Items {
			if item.ClientID == runeSprite {
				t.Fatalf("Rune %d still in the backpack after using the last load", tc.id)
			}
		}
		if alice.V.Stats.Mana != beforeMana {
			t.Fatalf("Rune %d charged mana: before %d, then %d", tc.id, beforeMana, alice.V.Stats.Mana)
		}

		require := func(what, name string, pred func(testclient.Event) bool) {
			t.Helper()
			if firstMatchingGameEvent(hist[name], pred) < 0 {
				t.Fatalf("%s missing in yarn of %s\n%s", what, name, formatGameEventHistory(hist[name]))
			}
		}
		projectile := func(effect enums.ShootEffect) {
			require("projectile", "Alice", func(e testclient.Event) bool {
				return e.Op == 0x85 && e.Old == alice.V.Pos && e.Pos == at && e.Value == uint32(effect)
			})
		}
		switch tc.index {
		case 1:
			require("efeito verde", "Alice", matchesMagicEffectAt(at, enums.MAGIC_EFFECT_WRAPS_GREEN))
			require("visual de item escolhido por Polymorph", "Alice", func(e testclient.Event) bool {
				return e.Op == 0x8E && e.ID == bob.V.Self && e.Current != nil &&
					e.Current.LookType == 0 && e.Current.LookTypeEx == sprite(231)
			})
		case 2:
			projectile(enums.SHOOT_EFFECT_FIRE)
			require("fire area", "Alice", matchesMagicEffectAt(at, enums.MAGIC_EFFECT_FIRE_AREA))
		case 3:
			projectile(enums.SHOOT_EFFECT_ENERGY)
			require("energy area in the center of the wave", "Alice", matchesMagicEffectAt(at, enums.MAGIC_EFFECT_ENERGY_AREA))
		case 4:
			projectile(enums.SHOOT_EFFECT_ENERGY)
			wall := sprite(1498)
			for dx := int32(-1); dx <= 1; dx++ {
				for dy := int32(-1); dy <= 1; dy++ {
					pos := gameTestPosition(int32(at.X)+dx, int32(at.Y)+dy, int32(at.Z))
					_, found := alice.V.FindItem(pos, wall)
					if found != (dx != 0 || dy != 0) {
						t.Fatalf("Magic Prison ring: wall at %v = %t (center %v)", pos, found, at)
					}
					if found {
						require("wall creation", "Alice", func(e testclient.Event) bool {
							return e.Op == 0x6A && e.Pos == pos && e.Thing != nil && e.Thing.Item != nil && e.Thing.Item.ClientID == wall
						})
					}
				}
			}
		case 5:
			require("efeito vermelho", "Alice", matchesMagicEffectAt(at, enums.MAGIC_EFFECT_WRAPS_RED))
			require("Invisible target visual", "Alice", func(e testclient.Event) bool {
				return e.Op == 0x8E && e.ID == bob.V.Self && e.Flag
			})
		case 6:
			require("efeito vermelho", "Alice", matchesMagicEffectAt(at, enums.MAGIC_EFFECT_WRAPS_RED))
			require("drunkenness icon", "Bob", func(e testclient.Event) bool {
				return e.Op == 0xA2 && e.Value&uint32(enums.ICON_DRUNK) != 0
			})
		}

		var calls []script.AuditCall
		w.onQueue(func(*world.Game) { calls, observed = observed, nil })
		checkScriptCallEnterExit(t, calls, script.AuditRegistration{
			Mechanism: "spells", Selector: script.AuditSelector{Kind: "runeid", ID: tc.id},
			XMLFile: "mods/customspells.xml", XMLLine: int(tc.index) + 3, XMLIndex: int(tc.index),
			ScriptFile: "mods/scripts/customspells/" + tc.file, Callback: "onCastSpell", Mode: script.AuditScript,
		}, true)
	}
}

func matchesMagicEffectAt(at position.Position, effect enums.MagicEffect) func(testclient.Event) bool {
	return func(e testclient.Event) bool {
		return e.Op == 0x83 && e.Pos == at && e.Value == uint32(effect)
	}
}

// Stock spells list promoted IDs separately. showInDescription="0" leaves vocation 6
// eligible for the Wild Growth rune.
func TestSpellVocationsIncludePromotions860(t *testing.T) {
	const (
		blank, growthRune, plant, combustion = 2260, 2269, 1499, 2276
		left, right, ammo                    = int(world.SLOT_LEFT), int(world.SLOT_RIGHT), int(world.SLOT_AMMO)
	)
	cases := []struct {
		name          string
		voc, ml       int
		haste, growth bool
	}{
		{"Alice", 6, 20, true, true},   // Elder Druid
		{"Bob", 5, 20, true, false},    // Master Sorcerer
		{"Carol", 7, 20, false, false}, // Royal Paladin
		{"Dave", 8, 20, false, false},  // Elite Knight
		{"Eve", 8, 19, false, false},   // Combustion magic level control.
	}
	players := make([]gameTestCharacter, 0, len(cases))
	for i, tc := range cases {
		players = append(players, gameTestCharacter{name: tc.name, id: 20 + i, voc: tc.voc, level: 50, maglevel: tc.ml, mana: 1500,
			items: [][3]int{{left, blank, 1}, {right, growthRune, 2}, {ammo, combustion, 1}},
		})
	}
	players[0].id = 11
	// Each session has its own two targets, one on either side. A Wild Growth plant
	// never occupies the Combustion target.
	columns := [...]int32{0, -1, 1, 2, 3}
	var extras [][2]int32
	for _, x := range columns {
		extras = append(extras, [2]int32{x, -1}, [2]int32{x, 0}, [2]int32{x, 1})
	}
	w := startObservedGame(t, observedGameConfig{
		config:          "removeRuneCharges = true\n",
		noAmbientSpawns: true,
		place: func(s *Server) []gameTestCharacter {
			pair := placeObservedGameCharacters(players[0], players[1], extras, nil)(s)
			if pair == nil {
				return nil
			}
			at := pair[0].pos
			for i, x := range columns {
				players[i].pos = gameTestPosition(int32(at.X)+x, int32(at.Y), int32(at.Z))
			}
			return players
		},
		seed: func(t *testing.T, db *sql.DB) {
			execFixtureSQL(t, db, "UPDATE players SET soul=40 WHERE id IN (11,21,22,23,24)")
		},
	})
	sprite := func(id int32) uint16 { return gameTestItemSprite(w.gameSessionFixture, id) }
	vocationRefusal := matchesGameText(enums.MSG_STATUS_SMALL, "Your vocation cannot use this spell.")
	magicRefusal := matchesGameText(enums.MSG_STATUS_SMALL, "You do not have enough magic level.")
	for _, tc := range cases {
		t.Logf("vocation %d, magical level %d", tc.voc, tc.ml)
		c := w.clients[tc.name]
		var voc uint32
		w.onQueue(func(g *world.Game) { voc = g.PlayerByName(tc.name).VocationID() })
		if voc != uint32(tc.voc) || c.V.Stats.MagicLevel != uint8(tc.ml) || c.V.Stats.Mana != 1500 || c.V.Stats.Soul != 40 {
			t.Fatalf("%s: vocation=%d, attributes=%+v", tc.name, voc, c.V.Stats)
		}
		mana, soul := c.V.Stats.Mana, c.V.Stats.Soul
		cost := func(manaCost uint16, soulCost uint8) func(testclient.Event) bool {
			mana, soul = mana-manaCost, soul-soulCost
			return func(e testclient.Event) bool {
				return e.Op == 0xA0 && e.Stats != nil && e.Stats.Mana == mana && e.Stats.Soul == soul
			}
		}
		resources := func() {
			t.Helper()
			if c.V.Stats.Mana != mana || c.V.Stats.Soul != soul {
				t.Fatalf("%s: mana/soul=%d/%d, expected %d/%d", tc.name, c.V.Stats.Mana, c.V.Stats.Soul, mana, soul)
			}
		}
		slot := func(where int, itemID int32, count uint8) {
			t.Helper()
			item := c.V.Inventory[where]
			if item == nil || item.ClientID != sprite(itemID) || item.Count != count {
				t.Fatalf("%s: slot %d = %+v, expected item %d × %d", tc.name, where, item, itemID, count)
			}
		}
		cast := func(words string, expect func(testclient.Event) bool) []testclient.Event {
			t.Helper()
			return w.sendAndObserveGameAction(c, func() error { return c.Say(enums.SPEAK_SAY, words) }, expect)[tc.name]
		}
		use := func(where int, id int32, at position.Position, expect func(testclient.Event) bool) []testclient.Event {
			t.Helper()
			tile := c.V.Tiles[at]
			if len(tile) == 0 || tile[0].Item == nil {
				t.Fatalf("%s: absent floor in %v", tc.name, at)
			}
			return w.sendAndObserveGameAction(c, func() error {
				return c.UseItemEx(testclient.InventoryPos(where), sprite(id), 0, at, tile[0].Item.ClientID, 0)
			}, expect)[tc.name]
		}
		projectile := func(at position.Position, effect enums.ShootEffect) func(testclient.Event) bool {
			return func(e testclient.Event) bool {
				return e.Op == 0x85 && e.Old == c.V.Pos && e.Pos == at && e.Value == uint32(effect)
			}
		}
		poff := matchesMagicEffectAt(c.V.Pos, enums.MAGIC_EFFECT_POFF)
		blue := matchesMagicEffectAt(c.V.Pos, enums.MAGIC_EFFECT_WRAPS_BLUE)
		red := matchesMagicEffectAt(c.V.Pos, enums.MAGIC_EFFECT_WRAPS_RED)
		slot(left, blank, 1)
		slot(right, growthRune, 2)
		slot(ammo, combustion, 1)

		// Only Elder Druid can cast among promoted vocations (spells.xml:535-538).
		if tc.growth {
			debit := cost(600, 5)
			hist := cast("adevo grav vita", matchesInventorySlotItem(left, sprite(growthRune), 2))
			requireGameEventSequence(t, tc.name+" conjuration", hist, red)
			requireGameEventSequence(t, tc.name+" cost of conjuring", hist, debit)
			slot(left, growthRune, 2)
		} else {
			hist := cast("adevo grav vita", vocationRefusal)
			requireGameEventSequence(t, tc.name+" Conjuration refused", hist, poff)
			rejectMatchingGameEvents(t, "refused conjuring showed success effect", hist, red)
			slot(left, blank, 1)
		}
		resources()

		w.advance(2500) // ms, past the XML action cooldown and exhaustion.
		// Both magical promotions qualify (spells.xml:287-292).
		beforeSpeed := c.V.Creatures[c.V.Self].Speed
		faster := func(e testclient.Event) bool {
			return e.Op == 0x8F && e.ID == c.V.Self && e.Value > uint32(beforeSpeed)
		}
		if tc.haste {
			debit := cost(100, 0)
			hist := cast("utani gran hur", debit)
			requireGameEventSequence(t, tc.name+" velocidade de Strong Haste", hist, faster)
			requireGameEventSequence(t, tc.name+" efeito azul de Strong Haste", hist, blue)
		} else {
			hist := cast("utani gran hur", vocationRefusal)
			requireGameEventSequence(t, tc.name+" rejected Strong Haste cast", hist, poff)
			rejectMatchingGameEvents(t, "rejected Strong Haste cast increased speed", hist, faster)
			rejectMatchingGameEvents(t, "rejected Strong Haste cast showed the blue effect", hist, blue)
		}
		resources()

		w.advance(2500)
		north := gameTestPosition(int32(c.V.Pos.X), int32(c.V.Pos.Y)-1, int32(c.V.Pos.Z))
		earth := projectile(north, enums.SHOOT_EFFECT_EARTH)
		placed := func(e testclient.Event) bool {
			return e.Op == 0x6A && e.Pos == north && e.Thing != nil && e.Thing.Item != nil && e.Thing.Item.ClientID == sprite(plant)
		}
		// spells.xml:44-47 and wild growth rune.lua:1-7.
		if tc.growth {
			hist := use(right, growthRune, north, matchesInventorySlotItem(right, sprite(growthRune), 1))
			requireGameEventSequence(t, tc.name+" Wild Growth projectile", hist, earth)
			requireGameEventSequence(t, tc.name+" planta de Wild Growth", hist, placed)
			slot(right, growthRune, 1)
		} else {
			hist := use(right, growthRune, north, vocationRefusal)
			requireGameEventSequence(t, tc.name+" rejected Wild Growth rune use", hist, poff)
			rejectMatchingGameEvents(t, "rejected rune use launched a projectile or created a plant", hist, func(e testclient.Event) bool { return earth(e) || placed(e) })
			slot(right, growthRune, 2)
		}
		resources()

		w.advance(2500)
		south := gameTestPosition(int32(c.V.Pos.X), int32(c.V.Pos.Y)+1, int32(c.V.Pos.Z))
		fire := projectile(south, enums.SHOOT_EFFECT_FIRE)
		fireArea := matchesMagicEffectAt(south, enums.MAGIC_EFFECT_FIRE_AREA)
		// customspells.xml:5 sets maglv=20 and omits the vocation list.
		if tc.ml >= 20 {
			hist := use(ammo, combustion, south, matchesInventorySlotItem(ammo, 0, 0))
			requireGameEventSequence(t, tc.name+" Fuel projectile", hist, fire)
			requireGameEventSequence(t, tc.name+" efeito de Combustion", hist, fireArea)
			if c.V.Inventory[ammo] != nil {
				t.Fatalf("%s: Fuel load remained in the inventory", tc.name)
			}
		} else {
			hist := use(ammo, combustion, south, magicRefusal)
			requireGameEventSequence(t, tc.name+" rejected Combustion cast", hist, poff)
			rejectMatchingGameEvents(t, "rejected Combustion cast launched fire", hist, func(e testclient.Event) bool { return fire(e) || fireArea(e) })
			slot(ammo, combustion, 1)
		}
		resources()
	}
}

// Both players meet the other cast requirements so outcomes depend on vocation restrictions.
func TestDefaultSpellVocationRules860(t *testing.T) {
	const (
		blank, runeID, growth = 2260, 2269, 1499
		left, right           = int(world.SLOT_LEFT), int(world.SLOT_RIGHT)
	)
	alice := gameTestCharacter{voc: 2, level: 30, maglevel: 8, mana: 1500, items: [][3]int{{left, blank, 1}}}
	bob := alice
	bob.voc = 4
	bob.items = [][3]int{{left, blank, 1}, {right, runeID, 2}}
	var at position.Position
	w := startObservedGame(t, observedGameConfig{
		config:          "removeRuneCharges = true\n",
		noAmbientSpawns: true,
		place: placeObservedGameCharacters(alice, bob, [][2]int32{{0, -1}}, func(_ *Server, x, y, z int32) {
			at = gameTestPosition(x, y-1, z)
		}),
		seed: func(t *testing.T, db *sql.DB) {
			execFixtureSQL(t, db, "UPDATE players SET soul=40 WHERE id IN (11,21)")
		},
	})
	druid, knight := w.clients["Alice"], w.clients["Bob"]
	sprite := func(id int32) uint16 { return gameTestItemSprite(w.gameSessionFixture, id) }
	vocationRefusal := matchesGameText(enums.MSG_STATUS_SMALL, "Your vocation cannot use this spell.")
	magicAt := func(c *testclient.Game, magic enums.MagicEffect) func(testclient.Event) bool {
		return func(e testclient.Event) bool {
			return e.Op == 0x83 && e.Pos == c.V.Pos && e.Value == uint32(magic)
		}
	}
	require := func(what string, hist []testclient.Event, pred func(testclient.Event) bool) {
		t.Helper()
		if firstMatchingGameEvent(hist, pred) < 0 {
			t.Fatalf("%s missing in yarn\n%s", what, formatGameEventHistory(hist))
		}
	}
	say := func(c *testclient.Game, words string, expect func(testclient.Event) bool) []testclient.Event {
		t.Helper()
		w.advance(2500) // ms, past the longest exhaustion of these spells.
		name := "Bob"
		if c == druid {
			name = "Alice"
		}
		return w.sendAndObserveGameAction(c, func() error { return c.Say(enums.SPEAK_SAY, words) }, expect)[name]
	}

	const conjure = "adevo grav vita"
	hist := say(knight, conjure, vocationRefusal)
	require("POFF for rejected conjuration", hist, magicAt(knight, enums.MAGIC_EFFECT_POFF))
	rejectMatchingGameEvents(t, "rejected conjuration changed the reagent", hist, func(e testclient.Event) bool {
		return (e.Op == 0x78 || e.Op == 0x79) && e.Slot == left
	})
	if item := knight.V.Inventory[left]; item == nil || item.ClientID != sprite(blank) || item.Count != 1 ||
		knight.V.Stats.Mana != 1500 || knight.V.Stats.Soul != 40 {
		t.Fatalf("rejected conjuration changed the reagent or resources: item=%+v stats=%+v", item, knight.V.Stats)
	}
	hist = say(druid, conjure, matchesInventorySlotItem(left, sprite(runeID), 2))
	require("red effect of conjuring", hist, magicAt(druid, enums.MAGIC_EFFECT_WRAPS_RED))
	require("Conjuration debt (600 de mana, 5 de soul)", hist, func(e testclient.Event) bool {
		return e.Op == 0xA0 && e.Stats != nil && e.Stats.Mana == 900 && e.Stats.Soul == 35
	})

	const instant = "utani gran hur"
	beforeSpeed := druid.V.Creatures[druid.V.Self].Speed
	hist = say(knight, instant, vocationRefusal)
	require("POFF for rejected Strong Haste cast", hist, magicAt(knight, enums.MAGIC_EFFECT_POFF))
	rejectMatchingGameEvents(t, "rejected Strong Haste cast sped up the Knight", hist, func(e testclient.Event) bool {
		return e.Op == 0x8F && e.ID == knight.V.Self
	})
	if knight.V.Stats.Mana != 1500 || knight.V.Icons&uint16(enums.ICON_HASTE) != 0 {
		t.Fatalf("rejected Strong Haste cast changed mana or icons: mana=%d icons=%#x", knight.V.Stats.Mana, knight.V.Icons)
	}
	hist = say(druid, instant, func(e testclient.Event) bool {
		return e.Op == 0xA0 && e.Stats != nil && e.Stats.Mana == 800
	})
	require("Strong Haste aumentou a velocidade", hist, func(e testclient.Event) bool {
		return e.Op == 0x8F && e.ID == druid.V.Self && e.Value > uint32(beforeSpeed)
	})
	require("efeito azul de Strong Haste", hist, magicAt(druid, enums.MAGIC_EFFECT_WRAPS_BLUE))

	useRune := func(c *testclient.Game, slot int) error {
		t.Helper()
		tile := c.V.Tiles[at]
		if len(tile) == 0 || tile[0].Item == nil {
			t.Fatalf("without visible floor for rune at %v", at)
		}
		return c.UseItemEx(testclient.InventoryPos(slot), sprite(runeID), 0, at, tile[0].Item.ClientID, 0)
	}
	projectile := func(c *testclient.Game) func(testclient.Event) bool {
		return func(e testclient.Event) bool {
			return e.Op == 0x85 && e.Old == c.V.Pos && e.Pos == at && e.Value == uint32(enums.SHOOT_EFFECT_EARTH)
		}
	}
	w.advance(2500)
	hist = w.sendAndObserveGameAction(knight, func() error { return useRune(knight, right) }, vocationRefusal)["Bob"]
	require("POFF of the rejected rune", hist, magicAt(knight, enums.MAGIC_EFFECT_POFF))
	rejectMatchingGameEvents(t, "rejected rune use launched a projectile", hist, projectile(knight))
	if _, found := knight.V.FindItem(at, sprite(growth)); found {
		t.Fatal("rejected rune use created a plant")
	}
	if item := knight.V.Inventory[right]; item == nil || item.ClientID != sprite(runeID) || item.Count != 2 ||
		knight.V.Stats.Mana != 1500 {
		t.Fatalf("rejected rune use changed charges or mana: item=%+v mana=%d", item, knight.V.Stats.Mana)
	}
	hist = w.sendAndObserveGameAction(druid, func() error { return useRune(druid, left) }, matchesInventorySlotItem(left, sprite(runeID), 1))["Alice"]
	require("Rune earth projectile", hist, projectile(druid))
	require("planta criada no tile", hist, func(e testclient.Event) bool {
		return e.Op == 0x6A && e.Pos == at && e.Thing != nil && e.Thing.Item != nil && e.Thing.Item.ClientID == sprite(growth)
	})
	if druid.V.Stats.Mana != 800 || druid.V.Stats.Soul != 35 {
		t.Fatalf("Rune Wild Growth charged beyond the charge: %+v", druid.V.Stats)
	}
}
