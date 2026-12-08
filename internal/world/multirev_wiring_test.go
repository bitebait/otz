// SPDX-License-Identifier: GPL-3.0-or-later

package world

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"testing"
	"time"

	"github.com/bitebait/otz/internal/config"
	"github.com/bitebait/otz/internal/datapack"
	"github.com/bitebait/otz/internal/enums"
	"github.com/bitebait/otz/internal/position"
	"github.com/bitebait/otz/internal/tools"
)

type mrTileStore struct {
	*houseStore
	tileBased bool
}

func (s *mrTileStore) TileBasedHouseStorage() bool { return s.tileBased }

func TestMRWiringWorldTileStore(t *testing.T) {
	s, _, store, _, _ := newHouseScenario(t, "useHouseDataStorage = true\n")
	s.must(func() {
		g := s.g
		storage := &mrTileStore{houseStore: store}
		g.SetPersistence(storage)
		clearSerializableHouseTileItems(g, g.Map.TileAt(pos(111, 105, 7)))
		seedHouseTileWithNestedItems(t, s)
		first := g.Map.TileAt(pos(111, 106, 7))
		second := g.Map.TileAt(pos(112, 106, 7))
		placeItem(t, g, second.pos, s.ids.plain)
		g.Houses.Get(2, true)

		if !g.saveHouseItems() || len(store.savedBlobs) != 2 ||
			store.savedBlobs[0].HouseID != 1 || store.savedBlobs[1].HouseID != 2 || len(store.savedBlobs[1].Data) != 0 {
			t.Fatalf("house_data: blobs=%v", store.savedBlobs)
		}
		grouped := store.savedBlobs[0].Data

		storage.tileBased = true
		if !g.saveHouseItems() || len(store.savedBlobs) != 2 || store.saveTilesN != 0 {
			t.Fatalf("tile store: blobs=%v relational calls=%d", store.savedBlobs, store.saveTilesN)
		}
		var joined []byte
		tiles := []*Tile{first, second}
		var snapshots []string
		for i, tile := range tiles {
			blob := store.savedBlobs[i]
			if blob.HouseID != 1 || len(blob.Data) < 9 ||
				binary.LittleEndian.Uint16(blob.Data[:2]) != tile.pos.X ||
				binary.LittleEndian.Uint16(blob.Data[2:4]) != tile.pos.Y ||
				blob.Data[4] != byte(tile.pos.Z) || binary.LittleEndian.Uint32(blob.Data[5:9]) != uint32(2-i) {
				t.Fatalf("record %d of house %d for %v: %x", i, blob.HouseID, tile.pos, blob.Data)
			}
			joined = append(joined, blob.Data...)
			snapshots = append(snapshots, serializableHouseTileSnapshot(tile))
			clearSerializableHouseTileItems(g, tile)
		}
		if !bytes.Equal(joined, grouped) {
			t.Fatal("the concatenation of records by tile changed the binary format")
		}
		store.blobs, store.blobsOK = store.savedBlobs, true
		if !g.LoadHouseItems() {
			t.Fatal("failure to load records by tile")
		}
		for i, tile := range tiles {
			if got := serializableHouseTileSnapshot(tile); got != snapshots[i] {
				t.Errorf("Tile %v: %q, expected %q", tile.pos, got, snapshots[i])
			}
		}

		cfg, err := g.cfg().WithBool(config.HouseStorage, false)
		if err != nil {
			t.Fatal(err)
		}
		g.Config = cfg
		if !g.saveHouseItems() || store.saveDataN != 2 || store.saveTilesN != 1 {
			t.Fatalf("save relacional: SaveHouseData=%d SaveTiles=%d", store.saveDataN, store.saveTilesN)
		}
	})
}

func TestMRWiringWorldDestinationFlags(t *testing.T) {
	s, _ := moveScenario(t)
	s.must(func() {
		g, p := s.g, s.pl("Alice")
		incoming := mustItem(t, g, goldCoin, 5)
		front := mustItem(t, g, goldCoin, 10)
		back := mustItem(t, g, goldCoin, 90)
		bag := giveBackpackWithItems(t, g, p, back, front)
		p.capacity = 0

		for _, tc := range []struct {
			flags uint32
			want  cyl
			stack *Item
		}{
			{0, cyl{p: p}, nil},
			{FLAG_NOLIMIT, cyl{c: bag}, front},
			{FLAG_NOLIMIT | FLAG_IGNOREAUTOSTACK, cyl{c: bag}, nil},
		} {
			index, flags := indexWhereever, tc.flags
			var stack *Item
			got := p.playerQueryDestination(&index, incoming, &stack, &flags)
			if got != tc.want || stack != tc.stack || flags != tc.flags {
				t.Errorf("flags=%#x: cilindro=%+v index=%d pilha=%p flags devolvidas=%#x", tc.flags, got, index, stack, flags)
			}
		}

		index, flags := indexWhereever, uint32(FLAG_NOLIMIT)
		var stack *Item
		if got := containerQueryDestination(bag, &index, incoming, &stack, &flags, true); got.c != bag || stack != back || index != 1 {
			t.Errorf("reverse auto-stack: cylinder=%+v index=%d stack=%p, expected %p stack with 1 index", got, index, stack, back)
		}
	})
}

func TestMRWiringWorldCapacityOverride(t *testing.T) {
	g, _ := newTestGame(t)
	p := g.newPlayer("Alice", nil)
	item := mustItem(t, g, 2376, 1)
	p.capacity = 0
	cfg := testConfig(t, "useCapacity = true")
	if p.hasCapacity(item, 1) {
		t.Fatal("active limit accepted item above capacity")
	}
	override, err := cfg.WithBool(config.UseCapacity, false)
	if err != nil {
		t.Fatal(err)
	}
	g.Config = override
	if !p.hasCapacity(item, 1) {
		t.Error("Weight checking ignored the typed option")
	}
}

func TestMRWiringWorldWideLootRoll(t *testing.T) {
	g, _ := newTestGame(t)
	for _, tc := range []struct {
		random int32
		limit  uint32
		want   uint16
	}{
		{65_535, 65_536, 65_535%100 + 1},
		{65_536, 65_536, 0},
		{95_000, 25_000, 0},
		{95_000, 100_000, 1},
		{100_000, 100_000, 0},
	} {
		var calls int
		g.MonsterRandom = func(lo, hi int32) int32 {
			calls++
			switch {
			case lo == 0 && hi == 100_000:
				return tc.random
			case lo == 0 && hi == 1:
				return 1
			default:
				t.Fatalf("Unexpected draw interval: %d .. %d", lo, hi)
				return lo
			}
		}
		bag := mustItem(t, g, bagID, 1)
		g.fillMonsterLoot(bag, []datapack.MonsterLoot{{
			IDs: []uint16{2376, goldCoin}, Chance: tc.limit, Count: 100, SubType: -1, ActionID: -1, UniqueID: -1,
		}})
		if calls != 2 {
			t.Errorf("Draws for %d / %d: %d", tc.random, tc.limit, calls)
		}
		contents := bag.Contents()
		if tc.want == 0 {
			if len(contents) != 0 {
				t.Errorf("%d roll and %d chance: expected lack of loot", tc.random, tc.limit)
			}
		} else if len(contents) != 1 || contents[0].ID != goldCoin || contents[0].ItemCount() != tc.want {
			t.Errorf("%d roll and %d chance: Expected %d coins", tc.random, tc.limit, tc.want)
		}
	}
}

func TestMRWiringWorldItemReflectInclusive(t *testing.T) {
	catalog := houseDoorCatalog(t, `<item id="2376">
		<attribute key="reflectpercentfire" value="50"/>
		<attribute key="reflectchancefire" value="100"/>
	</item><item id="2512">
		<attribute key="reflectpercentfire" value="50"/>
		<attribute key="reflectchancefire" value="40"/>
	</item>`)
	s, _ := moveScenario(t)
	s.must(func() {
		g, alice, bob := s.g, s.pl("Alice"), s.pl("Bob")
		g.Items = catalog
		bob.vocation = nil
		for _, tc := range []struct {
			id     uint16
			roll   int32
			damage int32
		}{
			{2512, 40, 10},
			{2512, 41, 0},
			{2376, 100, 10},
		} {
			bob.inventory[SLOT_LEFT] = mustItem(t, g, tc.id, 1)
			bob.inventory[SLOT_LEFT].setParentPlayer(bob)
			before := alice.health
			check := expectRolls(t, g, rs(1, 100, tools.DistroUniform, tc.roll))
			incoming := int32(20)
			bob.blockHitPlayer(enums.BLOCK_NONE, &alice.Creature, enums.COMBAT_FIREDAMAGE, &incoming, true)
			check()
			if got := before - alice.health; got != tc.damage || incoming != 20 {
				t.Errorf("item %d roll %d: reflecto=%d, expected %d, received=%d", tc.id, tc.roll, got, tc.damage, incoming)
			}
		}
	})
}

func TestMRWiringWorldBedSendsStats(t *testing.T) {
	s, clients, _, _, _ := newHouseScenario(t, "")
	s.must(func() {
		g, bob := s.g, s.pl("Bob")
		bed := placeItem(t, g, pos(112, 106, 7), s.ids.bed)
		bed.ext.sleeper = bob.guid
		bed.attrs.SetInt("sleepstart", int32(houseScenarioEpoch-900))
		bob.health, bob.mana, bob.soul = 100, 20, 50
		bob.SetMaxHealth(300)
		bob.SetMaxMana(100)
		if _, ok := bob.addCondition(ConditionSpec{Type: conditionRegeneration, ID: enums.CONDITIONID_DEFAULT, Ticks: -1}); !ok {
			t.Fatal("Regeneration condition refused")
		}
		client := clients["Bob"]
		mark := len(client.events())
		g.wakeUpBed(bed)
		if bob.health != 130 || bob.mana != 50 || bob.soul != 51 || bed.Sleeper() != 0 {
			t.Errorf("health=%d mana=%d soul=%d sleeper=%d", bob.health, bob.mana, bob.soul, bed.Sleeper())
		}
		wantEvents(t, "stats do despertar", only(since(client, mark), "stats"), []string{"stats", "stats", "stats"})
	})
}

func TestMRWiringWorldMailDeliversLiveItem(t *testing.T) {
	requireReference(t)
	catalog := loadIsolatedTestCatalog(t)
	catalog.Get(int32(enums.ITEM_LETTER_STAMPED)).AlwaysOnTop = !catalog.Get(int32(enums.ITEM_LETTER)).AlwaysOnTop
	s, _ := moveScenario(t)
	s.must(func() {
		g, alice, bob := s.g, s.pl("Alice"), s.pl("Bob")
		g.Items = catalog
		g.AddTown(2, "Porto", bob.Position())
		locker := bob.depot(2)
		bob.addContainer(3, locker)
		hooks := &mailHooks{recScripts: s.scripts}
		g.Scripts = hooks

		for _, tc := range []struct {
			id, delivered uint16
			replaced      bool
		}{
			{uint16(enums.ITEM_LETTER), uint16(enums.ITEM_LETTER_STAMPED), true},
			{2376, 2376, false},
		} {
			original := mailItem(t, g, tc.id, "item enviado")
			var events []string
			check := func(phase string, sender, receiver *Player, it *Item, opened bool) {
				events = append(events, phase)
				if sender != alice || receiver != bob || !opened || it.parentContainer() != locker ||
					it.ID != tc.delivered || (it != original) != tc.replaced || it.Text() != "item enviado" {
					t.Errorf("%s: ID=%d item vivo=%t trocou objeto=%t aberto=%t", phase, it.ID, it.parentContainer() == locker, it != original, opened)
				}
			}
			hooks.receive = func(receiver, sender *Player, it *Item, opened bool) bool {
				check("receive", sender, receiver, it, opened)
				return true
			}
			hooks.send = func(sender, receiver *Player, it *Item, opened bool) bool {
				check("send", sender, receiver, it, opened)
				return true
			}
			if !g.PlayerMail(&alice.Creature, "Bob", 2, original) {
				t.Fatalf("sending %d refused", tc.id)
			}
			wantEvents(t, "eventos de correio", events, []string{"receive", "send"})
		}
	})
}

func TestMRWiringWorldSteerSummonTakesOneStep(t *testing.T) {
	s, _ := combatScenario(t, "", cfx{"Alice", pos(110, 107, 7), 4})
	s.must(func() {
		g := s.g
		clock := &vsched{now: g.now()}
		g.sched, g.Now = clock, func() int64 { return clock.now }
		m := g.newMonster(&datapack.MonsterType{Health: 200, HealthMax: 200, BaseSpeed: 220})
		m.setMaster(&s.pl("Alice").Creature)
		start, dest := pos(110, 105, 7), pos(114, 105, 7)
		if !g.placeNewMonster(m, start, false, false, false) {
			t.Fatal("Failure to place summon")
		}
		m.monster.setIdle(false)
		if !g.SteerCreature(m.id, dest, 0) {
			t.Fatal("summon path refused")
		}
		first := m.Position()
		if first == start || !position.AreInRange3(1, 1, 0, start, first) {
			t.Fatalf("First step of summon: %v from %v", first, start)
		}
		delay := max(schedulerMinTicks, time.Duration(m.stepDuration())*time.Millisecond)
		clock.advance(10 * delay.Milliseconds())
		if m.Position() != first || len(m.walkDirs) != 0 {
			t.Errorf("summon received automatic continuation: position=%v route=%v", m.Position(), m.walkDirs)
		}
	})
}

func TestMRWiringWorldZeroLight(t *testing.T) {
	s, _ := moveScenario(t)
	s.must(func() {
		g, p := s.g, s.pl("Alice")
		clockAt(g, 10_000)
		zero := activeCondition{ConditionSpec: ConditionSpec{Type: conditionLight, Ticks: 60_000}}
		if p.startCondition(&zero, 0) {
			t.Error("light condition with zero level initiated")
		}
		if _, ok := p.addCondition(zero.ConditionSpec); ok {
			t.Error("light condition with zero level accepted")
		}
		a, ok := p.addCondition(ConditionSpec{Type: conditionLight, Ticks: 30_000, LightLevel: 6, LightColor: 215})
		if !ok || a.lightInterval != 5_000 {
			t.Fatalf("valid light: %+v", a)
		}
		before, light := *a, p.CreatureLight()
		p.mergeCondition(a, &zero)
		if a.LightLevel != before.LightLevel || a.lightInterval != before.lightInterval ||
			a.end != before.end || p.CreatureLight() != light {
			t.Error("invalid renewal has altered the already active light")
		}
		next := activeCondition{ConditionSpec: ConditionSpec{Type: conditionLight, Ticks: 60_000, LightLevel: 10, LightColor: 210}}
		p.mergeCondition(a, &next)
		if a.lightInterval != 6_000 || a.end != g.now()+60_000 || p.CreatureLight().Level != 10 {
			t.Errorf("Valid renewal: %+v", a)
		}
	})
}

func TestMRWiringWorldThrowFloorLimit(t *testing.T) {
	g, _ := newTestGame(t)
	for _, tc := range []struct {
		from, to uint16
		want     bool
	}{
		{4, 6, true}, {4, 7, false}, {8, 10, true}, {8, 11, false}, {7, 8, false},
	} {
		from, to := pos(200, 200, tc.from), pos(201, 200, tc.to)
		for _, checkSight := range []bool{false, true} {
			asc := g.canThrowObjectTo(from, to, checkSight, maxClientRangeX, maxClientRangeY)
			desc := g.canThrowObjectTo(to, from, checkSight, maxClientRangeX, maxClientRangeY)
			if asc != tc.want || desc != tc.want {
				t.Errorf("%d ↔ %d, line of view=%t: %t / %t, expected %t", tc.from, tc.to, checkSight, asc, desc, tc.want)
			}
		}
	}
}

func TestMRWiringWorldWeaponManaTraining(t *testing.T) {
	s, _ := moveScenario(t)
	s.must(func() {
		g, p := s.g, s.pl("Alice")
		p.vocation = nil
		tile := p.tile
		for _, tc := range []struct {
			hardcore, enabled bool
			want              uint64
		}{
			{true, true, 7}, {true, false, 0}, {false, false, 7},
		} {
			if tc.hardcore {
				tile.SetFlag(TILESTATE_HARDCOREZONE)
			} else {
				tile.ResetFlag(TILESTATE_HARDCOREZONE)
			}
			cfg, err := g.cfg().WithBool(config.PvpzoneAddmanaspent, tc.enabled)
			if err != nil {
				t.Fatal(err)
			}
			g.Config = cfg
			p.mana, p.manaSpent = 30, 0
			g.onUsedWeapon(p, &WeaponSpec{Kind: WeaponWand, Mana: 7}, nil)
			if p.mana != 23 || p.manaSpent != tc.want {
				t.Errorf("Gun on PvP=%t option=%t: mana=%d training=%d, expected %d", tc.hardcore, tc.enabled, p.mana, p.manaSpent, tc.want)
			}
			p.mana, p.manaSpent = 30, 0
			g.paySpellCost(p, 7, 0)
			if p.mana != 23 || p.manaSpent != tc.want {
				t.Errorf("PvP spell=%t option=%t: mana=%d training=%d, expected %d", tc.hardcore, tc.enabled, p.mana, p.manaSpent, tc.want)
			}
		}
	})
}

func TestMRWiringWorldGuildJoinFailure(t *testing.T) {
	s, clients, store := guildScenario(t, "", gfx{"Alice", pos(110, 105, 7), 4, nil})
	s.must(func() {
		g, p := s.g, s.pl("Alice")
		const guildID = 2
		store.addGuild(guildID, "Clan", 7)
		p.guild.invites = []uint32{guildID}
		memberRank := store.ranks[21]
		delete(store.ranks, 21) // Make the first JoinGuild call fail.
		client := clients["Alice"]
		mark := len(client.events())
		if !g.TalkFunction("guildJoin", &p.Creature, "!joinguild", "Clan") {
			t.Fatal("the speech should be consumed in case of error")
		}
		if p.guildID != 0 || !p.isGuildInvited(guildID) {
			t.Fatal("SQL failed to change the guild or invitation")
		}
		cancel, _ := CancelMessage(enums.RET_NOTPOSSIBLE)
		wantEvents(t, "response to the failure", only(since(client, mark), "text:", "cancel:"), []string{cancelText(cancel)})

		store.ranks[21] = memberRank
		mark = len(client.events())
		if !g.TalkFunction("guildJoin", &p.Creature, "!joinguild", "Clan") || p.guildID != guildID || p.isGuildInvited(guildID) {
			t.Fatalf("New attempt: guild=%d invitations=%v", p.guildID, p.guild.invites)
		}
		wantEvents(t, "resposta ao ingresso", only(since(client, mark), "text:", "cancel:"), []string{infoText("You have joined the guild.")})
	})
}

func TestMRWiringWorldPercentLevel(t *testing.T) {
	const maxUint64 = ^uint64(0)
	for _, tc := range []struct {
		count, next uint64
		want        int32
	}{
		{maxUint64, 0, 0},
		{maxUint64 - 1, maxUint64, 99},
		{maxUint64, maxUint64, 100},
		{1<<63 + 1, 2, 50},
		{1<<32 + 50, 100, 50},
	} {
		if got := percentLevel(tc.count, tc.next); got != tc.want {
			t.Errorf("percentLevel (%d, %d)=%d, expected %d", tc.count, tc.next, got, tc.want)
		}
	}
}

func TestMRWiringWorldOfflineStamina(t *testing.T) {
	const (
		now = 1_700_000_000_000
		top = 100 * STAMINA_MULTIPLIER
	)
	for _, tc := range []struct {
		name            string
		gain, threshold int
		start, want     uint64
	}{
		{"ganho geral zero", 0, 12, top - 5000, top - 5000},
		{"ganho geral negativo", -3, 12, top + 5000, top + 5000},
		{"ganho premium zero", 3, 0, top + 5000, top + 5000},
		{"ganho premium negativo", 3, -12, top - 5000, top},
		{"ganho premium positivo", 3, 12, top - 5000, top + 3750},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := newScenario(t, fmt.Sprintf("staminaRatingLimitTop = 100\nrateStaminaGain = %d\nrateStaminaThresholdGain = %d\n", tc.gain, tc.threshold))
			rec := s.record(1, pos(110, 105, 7))
			rec.LastLogout = now/1000 - 660
			rec.Stamina = tc.start
			s.store.add("Alice", rec)
			s.must(func() { clockAt(s.g, now) })
			s.login("Alice", rec.AccountID)
			s.must(func() {
				if got := s.pl("Alice").Stamina(); got != tc.want {
					t.Errorf("Stamina=%d ms, expected %d ms", got, tc.want)
				}
			})
		})
	}
}

func TestMRWiringWorldDeEquipDecay(t *testing.T) {
	s, _ := moveScenario(t)
	catalog := loadIsolatedTestCatalog(t)
	s.must(func() {
		g, p := s.g, s.pl("Alice")
		g.Items = catalog
		const equippedID, normalID, decayedID = 2206, 2169, 2050
		equipped, normal := catalog.Get(equippedID), catalog.Get(normalID)
		equipped.TransformDeEquipTo = normalID
		normal.AlwaysOnTop = !equipped.AlwaysOnTop
		normal.DecayTime, normal.DecayTo = 1, decayedID
		tile := g.Map.TileAt(pos(112, 106, 7))
		// CreateItem converts 2206 to 2169. Equip the transformed ring directly.
		item := g.newItem(equippedID, 0, kindItem)
		tile.InternalAddItem(item)
		p.abilityEnabled[SLOT_RING] = true
		if !g.DeEquipItem(p.id, item, SLOT_RING, true) || !item.IsRemoved() {
			t.Fatal("the equipped ring should be replaced")
		}
		// Changing layers clears the duration. The new item must decay immediately.
		if len(tile.items) != 1 || tile.items[0].ID != decayedID {
			t.Fatalf("items on the tile after disequip and decay: %v", tile.items)
		}
	})
}

func TestMRWiringWorldMonsterCombatRates(t *testing.T) {
	s, _ := combatScenario(t, "rateMonsterAttack = 2\nrateMonsterDefense = 3\n", cfx{"Alice", pos(110, 105, 7), 4})
	s.must(func() {
		g, target := s.g, &s.pl("Alice").Creature
		heal := datapack.MonsterSpell{
			Chance: 100, MinCombatValue: 10, MaxCombatValue: 10,
			IsCombatSpell: true, CombatType: enums.COMBAT_HEALING,
		}
		attack := datapack.MonsterSpell{
			Chance: 100, MinCombatValue: -10, MaxCombatValue: -10, Range: 3,
			IsCombatSpell: true, CombatType: enums.COMBAT_FIREDAMAGE, Aggressive: true,
		}
		typ := &datapack.MonsterType{
			Name: "Rat", Health: 50, HealthMax: 100,
			Attacks: []datapack.MonsterSpell{attack}, Defenses: []datapack.MonsterSpell{heal},
		}
		c := placeMonsterFromType(t, g, typ, pos(108, 105, 7))
		m := c.monster
		before := c.health
		m.defend(1)
		if got := c.health - before; got != 30 {
			t.Fatalf("Defense cure=%d, expected 30", got)
		}
		before = target.health
		m.attacked = target
		m.attack(1)
		if got := before - target.health; got != 40 {
			t.Errorf("damage after healing=%d, expected 40", got)
		}
	})
}
