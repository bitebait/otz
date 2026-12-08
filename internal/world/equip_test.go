// SPDX-License-Identifier: GPL-3.0-or-later

package world

import (
	"fmt"
	"testing"

	"github.com/bitebait/otz/internal/datapack"
	"github.com/bitebait/otz/internal/enums"
	"github.com/bitebait/otz/internal/items"
)

func TestDefaultPlayerStatsSubtractCurrentModifiers(t *testing.T) {
	var p Player
	p.healthMax, p.manaMax, p.soul, p.magLevel, p.level = 100, 100, 100, 100, 80

	for _, tc := range []struct {
		stat enums.Stats
		want int32
	}{
		{enums.STAT_MAXHEALTH, 121},
		{enums.STAT_MAXMANA, 120},
		{enums.STAT_SOUL, 120},
		{enums.STAT_MAGICLEVEL, 120},
		{enums.STAT_LEVEL, 0},
	} {
		p.varStats[tc.stat] = -120
		if got := p.defaultStat(tc.stat); got != tc.want {
			t.Errorf("%d stat: %d base, expected %d", tc.stat, got, tc.want)
		}
	}
}

func TestPercentStatsEquipment(t *testing.T) {
	s, _ := combatScenario(t, "", cfx{"Alice", pos(110, 105, 7), 4})
	s.must(func() {
		p := s.pl("Alice")
		p.health, p.healthMax = 100, 100
		var it items.ItemType
		it.Abilities.Stats[enums.STAT_MAXHEALTH] = -120
		it.Abilities.StatsPercent[enums.STAT_MAXHEALTH] = 150

		s.g.applyEquipAbilities(p, &it, SLOT_RING, false)
		if got := p.maxHealth(); got != 40 {
			t.Errorf("maximum equipment: %d, expected 40", got)
		}

		// Recalculate the percentage after removing the fixed adjustment.
		s.g.applyEquipAbilities(p, &it, SLOT_RING, true)
		if got := p.maxHealth(); got != 110 {
			t.Errorf("maximum when unequipped: %d, expected 110", got)
		}
	})
}

func TestEquipSlotBounds(t *testing.T) {
	for _, tc := range []struct {
		name string
		slot Slot
	}{
		{"negative", -1},
		{"above_last", SLOT_LAST + 1},
	} {
		t.Run("equip_"+tc.name, func(t *testing.T) {
			s, _ := combatScenario(t, useCfg, cfx{"Alice", pos(110, 105, 7), 4})
			s.must(func() {
				g, alice := s.g, s.pl("Alice")
				boots := mustItem(t, g, 2643, 1)
				if g.EquipItem(alice.id, boots, tc.slot, false, WieldReq{}) {
					t.Errorf("EquipItem accepted slot %d", tc.slot)
				}
			})
		})
		t.Run("deequip_"+tc.name, func(t *testing.T) {
			s, _ := combatScenario(t, useCfg, cfx{"Alice", pos(110, 105, 7), 4})
			s.must(func() {
				g, alice := s.g, s.pl("Alice")
				boots := mustItem(t, g, 2643, 1)
				if g.DeEquipItem(alice.id, boots, tc.slot, true) {
					t.Errorf("DeEquipItem accepted %d slot", tc.slot)
				}
			})
		})
	}
	t.Run("valid", func(t *testing.T) {
		s, _ := combatScenario(t, useCfg, cfx{"Alice", pos(110, 105, 7), 4})
		s.must(func() {
			g, alice := s.g, s.pl("Alice")
			boots := mustItem(t, g, 2643, 1)
			for slot := SLOT_WHEREEVER; slot <= SLOT_LAST; slot++ {
				if !g.EquipItem(alice.id, boots, slot, false, WieldReq{}) || !alice.abilityEnabled[slot] {
					t.Errorf("EquipItem did not enable %d slot", slot)
				}
				if !g.DeEquipItem(alice.id, boots, slot, true) || alice.abilityEnabled[slot] {
					t.Errorf("DeEquipItem did not disable %d slot", slot)
				}
			}
		})
	})
}

func TestBootsToSlotAndBack(t *testing.T) {
	s, cl := moveScenario(t)
	s.must(func() {
		g := s.g
		clockAt(g, 10000)
		alice := s.pl("Alice")
		alice.level = 8
		alice.updateBaseSpeed()
		cl["Alice"].verbose = true
		cl["Bob"].verbose = true
		base := alice.StepSpeed()
		boots := placeItem(t, g, pos(111, 105, 7), bootsID)
		am, bm := len(cl["Alice"].events()), len(cl["Bob"].events())
		g.PlayerMoveThing(alice.id, pos(111, 105, 7), bootsSpr, 1, slotPos(SLOT_FEET), 1)
		if boots.parentPlayer() != alice || alice.inventory[SLOT_FEET] != boots {
			t.Fatalf("boots were not equipped in the slot: %v", cl["Alice"].events()[am:])
		}
		sp := fmt.Sprintf("speed:Alice:%d", base+40)
		wantEvents(t, "owner", only(since(cl["Alice"], am), "remtile", "addinv", "speed", "stats"),
			[]string{"remtile@111,105,7#1", "addinv:8:2195", sp, "stats"})
		wantEvents(t, "observer", only(since(cl["Bob"], bm), "remtile", "addinv", "speed", "stats"),
			[]string{"remtile@111,105,7#1", sp})

		am = len(cl["Alice"].events())
		g.setNextActionNow(alice)
		g.PlayerMoveThing(alice.id, slotPos(SLOT_FEET), bootsSpr, 0, pos(111, 105, 7), 1)
		wantEvents(t, "unequip the boots", only(since(cl["Alice"], am), "reminv", "addtile", "speed", "stats"),
			[]string{"reminv:8", "addtile:2195@111,105,7#1", fmt.Sprintf("speed:Alice:%d", base), "stats"})
	})
}

func TestEquipRequirementsUnsignedWhenActive(t *testing.T) {
	requireReference(t)
	catalog := loadIsolatedTestCatalog(t)
	catalog.Get(2169).Abilities.Speed = 40
	for _, tc := range []struct {
		name           string
		w              WieldReq
		vocation       uint32
		override, want bool
	}{
		{name: "negative level enforced by magic requirement", w: WieldReq{Level: -1, MagLevel: 3}},
		{name: "negative magic level enforced by vocation requirement", w: WieldReq{MagLevel: -1, Vocations: map[int32]bool{5: true}}, vocation: 5},
		{name: "negative level without an active requirement", w: WieldReq{Level: -1}, want: true},
		{name: "negative magic level without an active requirement", w: WieldReq{MagLevel: -1}, want: true},
		{name: "exact level and magic level", w: WieldReq{Level: 7, MagLevel: 3}, want: true},
		{name: "promoted vocation", w: WieldReq{Level: 7, Vocations: map[int32]bool{1: true, 5: true}}, vocation: 5, want: true},
		{name: "different vocation", w: WieldReq{Level: 7, Vocations: map[int32]bool{1: true, 5: true}}, vocation: 2},
		{name: "ignore active requirement", w: WieldReq{Level: -1, MagLevel: 3}, override: true, want: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, clients := moveScenario(t)
			s.must(func() {
				g, p := s.g, s.pl("Alice")
				g.Items = catalog
				s.scripts.equipItems = nil
				p.level, p.magLevel, p.vocationID = 7, 3, tc.vocation
				p.group = nil
				if tc.override {
					p.group = &datapack.Group{Flags: flagBits(enums.PlayerFlag_IgnoreEquipCheck)}
				}
				ring := mustItem(t, g, 2169, 1)
				if !g.addThing(nil, cyl{p: p}, int32(SLOT_RING), ring) {
					t.Fatal("did not insert the ring")
				}
				client := clients["Alice"]
				mark, speed := len(client.events()), p.StepSpeed()
				expectUnchanged := func() {
					t.Helper()
					if ring.ID != 2169 || p.inventory[SLOT_RING] != ring || p.abilityEnabled[SLOT_RING] ||
						p.StepSpeed() != speed || len(since(client, mark)) != 0 {
						t.Errorf("there was change in ring, skill or shipments: id=%d, events=%v", ring.ID, since(client, mark))
					}
				}
				if got := g.EquipItem(p.id, ring, SLOT_RING, true, tc.w); got != tc.want {
					t.Errorf("check=%t, expected=%t", got, tc.want)
				}
				expectUnchanged()
				if got := g.EquipItem(p.id, ring, SLOT_RING, false, tc.w); got != tc.want {
					t.Errorf("equip=%t, expected=%t", got, tc.want)
				}
				if !tc.want {
					expectUnchanged()
				} else if p.inventory[SLOT_RING].ID != 2206 || !p.abilityEnabled[SLOT_RING] || p.StepSpeed() != speed+40 {
					t.Errorf("team accepted: id=%d, skill=%t, delta=%d",
						p.inventory[SLOT_RING].ID, p.abilityEnabled[SLOT_RING], p.StepSpeed()-speed)
				}
			})
		})
	}
}

func TestBootEquipAndRemovalApplyMovementEffects(t *testing.T) {
	s, cl := combatScenario(t, useCfg, cfx{"Alice", pos(110, 105, 7), 4}, cfx{"Bob", pos(112, 105, 7), 4})
	wireActions(s)
	s.do(func() {
		g := s.g
		alice := s.pl("Alice")
		alice.level = 8
		alice.updateBaseSpeed()
		cl["Alice"].verbose, cl["Bob"].verbose = true, true
		if alice.StepSpeed() != 234 {
			t.Fatalf("base speed %d, expected 234", alice.StepSpeed())
		}
		boots := mustItem(t, g, 2195, 1)
		mark, markB := len(cl["Alice"].events()), len(cl["Bob"].events())
		if rv, _ := g.AddPlayerItem(alice, boots, true, SLOT_FEET); rv != enums.RET_NOERROR {
			t.Fatalf("AddPlayerItem: %d", rv)
		}
		wantEvents(t, "equip", only(since(cl["Alice"], mark), "addinv:", "speed:", "stats"), []string{"addinv:8:2195", "speed:Alice:274", "stats"})
		wantEvents(t, "viewer", only(since(cl["Bob"], markB), "speed:"), []string{"speed:Alice:274"})
		mark = len(cl["Alice"].events())
		g.RemoveItem(boots, -1)
		wantEvents(t, "take it off", only(since(cl["Alice"], mark), "reminv:", "speed:", "stats"), []string{"reminv:8", "speed:Alice:234", "stats"})
		if alice.abilityEnabled[SLOT_FEET] || alice.StepSpeed() != 234 {
			t.Error("the skill should have been turned off")
		}
	})
}

func TestRingEquipAndRemovalApplyRegeneration(t *testing.T) {
	s, cl := combatScenario(t, useCfg, cfx{"Alice", pos(110, 105, 7), 4})
	wireActions(s)
	s.do(func() {
		g := s.g
		g.Now = func() int64 { return 10000 }
		alice := s.pl("Alice")
		alice.level = 8
		alice.updateBaseSpeed()
		cl["Alice"].verbose = true
		ring := mustItem(t, g, 2169, 1)
		mark := len(cl["Alice"].events())
		g.AddPlayerItem(alice, ring, true, SLOT_RING)
		wantEvents(t, "ring", only(since(cl["Alice"], mark), "addinv:", "updinv:", "speed:", "stats"),
			[]string{"addinv:9:2169", "stats", "updinv:9:2206:1", "speed:Alice:294", "stats", "stats"})
		if ring.ID != 2206 || !alice.abilityEnabled[SLOT_RING] || ring.Duration() != 600000 || ring.Decaying() != DECAYING_TRUE {
			t.Errorf("%d ring, %v skill, duration %d, decay %d", ring.ID, alice.abilityEnabled[SLOT_RING], ring.Duration(), ring.Decaying())
		}
		if alice.StepSpeed() != 294 {
			t.Errorf("%d speed, expected 294", alice.StepSpeed())
		}
		g.RemoveItem(ring, -1)
		if alice.StepSpeed() != 234 {
			t.Errorf("speed after taking: %d", alice.StepSpeed())
		}
		_ = fmt.Sprint
	})
}

func TestRelogRestoresEquipmentEffects(t *testing.T) {
	s := newScenario(t, "loginProtectionPeriod = 0\n"+useCfg)
	wireActions(s)
	rec := s.record(1, pos(110, 105, 7))
	rec.Level = 8
	boots := mustItem(t, s.g, 2195, 1)
	rec.Inventory = append(rec.Inventory, itemToRecord(int32(SLOT_FEET), boots))
	s.store.add("Alice", rec)
	c := s.login("Alice", 10)
	if c.accepted == 0 {
		t.Fatalf("login: %v", c.events())
	}
	s.do(func() {
		alice := s.pl("Alice")
		if alice.StepSpeed() != 274 || !alice.abilityEnabled[SLOT_FEET] {
			t.Errorf("%d speed, expected 274", alice.StepSpeed())
		}
	})
}

func TestEquipMagicLevelAndSoul(t *testing.T) {
	s, cl := combatScenario(t, "", cfx{"Alice", pos(110, 105, 7), 1})
	s.do(func() {
		g := s.g
		alice := s.pl("Alice")
		cl["Alice"].verbose = true
		var mlItem, soulItem uint16
		g.Items.ForEach(func(it *items.ItemType) {
			if mlItem == 0 && it.ID >= 100 && it.Abilities.Stats[enums.STAT_MAGICLEVEL] > 0 && it.WieldPosition != uint16(enums.SLOT_HAND) {
				mlItem = it.ID
			}
			if soulItem == 0 && it.ID >= 100 && it.Abilities.Stats[enums.STAT_SOUL] > 0 && it.WieldPosition != uint16(enums.SLOT_HAND) {
				soulItem = it.ID
			}
		})
		if mlItem == 0 {
			t.Fatal("the catalog should have an item with magiclevelpoints")
		}
		baseML := alice.MagicLevel()
		it := mustItem(t, g, mlItem, 1)
		ab := g.Items.Get(int32(mlItem)).Abilities
		mark := len(cl["Alice"].events())
		if !g.EquipItem(alice.id, it, SlotOf(g, it), false, WieldReq{}) {
			t.Fatal("EquipItem")
		}
		slot := SlotOf(g, it)
		_ = slot
		if got, want := alice.MagicLevel(), uint32(int32(baseML)+ab.Stats[enums.STAT_MAGICLEVEL]); got != want {
			t.Errorf("magic level %d, expected %d", got, want)
		}
		if n := len(only(since(cl["Alice"], mark), "stats")); n != 1 {
			t.Errorf("team 0xA0: %d, expected 1", n)
		}
		rules := SpellRules{Enabled: true, MagicLevel: int32(alice.MagicLevel()), Range: -1}
		if !g.CheckSelfSpell(alice.id, rules) {
			t.Error("the magic requirement should count the equipment bonus")
		}
		alice.abilityEnabled[SlotOf(g, it)] = false
		g.DeEquipItem(alice.id, it, SlotOf(g, it), true)
		if soulItem != 0 {
			base := alice.Soul()
			si := mustItem(t, g, soulItem, 1)
			g.EquipItem(alice.id, si, SlotOf(g, si), false, WieldReq{})
			if alice.Soul() != base+g.Items.Get(int32(soulItem)).Abilities.Stats[enums.STAT_SOUL] {
				t.Errorf("soul %d, expected %d", alice.Soul(), base+g.Items.Get(int32(soulItem)).Abilities.Stats[enums.STAT_SOUL])
			}
		}
		alice.varStats[enums.STAT_SOUL], alice.varStats[enums.STAT_MAGICLEVEL] = -10000, -10000
		if alice.Soul() != 0 || alice.MagicLevel() != 0 {
			t.Errorf("negative: soul %d, magic %d", alice.Soul(), alice.MagicLevel())
		}
	})
}

func TestEquipSkillFloorAndMaxHealthShrink(t *testing.T) {
	s, cl := combatScenario(t, "", cfx{"Alice", pos(110, 105, 7), 4})
	s.do(func() {
		alice := s.pl("Alice")
		cl["Alice"].verbose = true
		setSkill(alice, enums.SKILL_SHIELD, 10)
		alice.varSkills[enums.SKILL_SHIELD] = -15
		if got := alice.skillLevel(enums.SKILL_SHIELD); got != 0 {
			t.Errorf("%d skill, expected 0", got)
		}
		if alice.Skill(enums.SKILL_SHIELD, SKILL_LEVEL) != 0 {
			t.Error("the exported getter also")
		}
		alice.health = 390
		mark := len(cl["Alice"].events())
		alice.setVarStats(enums.STAT_MAXHEALTH, -100)
		if alice.health != 300 {
			t.Errorf("health %d, expected 300", alice.health)
		}
		wantEvents(t, "shrink", only(since(cl["Alice"], mark), "health:", "stats"), []string{"health:Alice:300"})
		mark = len(cl["Alice"].events())
		alice.setVarStats(enums.STAT_MAXHEALTH, 100)
		wantEvents(t, "grow", only(since(cl["Alice"], mark), "health:", "stats"), []string{"health:Alice:300"})
	})
}
