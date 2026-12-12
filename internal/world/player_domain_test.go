// SPDX-License-Identifier: GPL-3.0-or-later

package world

import (
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/bitebait/otz/internal/config"
	"github.com/bitebait/otz/internal/datapack"
	"github.com/bitebait/otz/internal/enums"
	"github.com/bitebait/otz/internal/items"
	"github.com/bitebait/otz/internal/persist"
	"github.com/bitebait/otz/internal/position"
	"github.com/bitebait/otz/internal/tools"
)

// prepareVictim sets a level-20 knight just above the level-loss threshold.
func prepareVictim(v *Player) {
	v.level, v.experience = 20, 98800
	v.magLevel, v.manaSpent = 2, 0
	for i := range v.skills {
		v.skills[i] = [3]uint32{10, 0, 0}
	}
	v.skills[enums.SKILL_SWORD] = [3]uint32{10, 25, 50}
	v.lossPercent = [5]uint32{100, 100, 100, 100, 100}
	v.sex = 1
	v.healthMax, v.manaMax, v.capacity = 330, 95, 600 // Capacity in ounces. The protocol encodes hundredths.
	v.health, v.mana = 0, 90
}

func wantEventsPrefix(t *testing.T, what string, got, want []string) {
	t.Helper()
	if fmt.Sprint(got) != fmt.Sprint(want) {
		t.Errorf("%s:\n got %q\nwant %q", what, got, want)
	}
}

var _ = position.Position{}

func TestApiAddPremiumDays(t *testing.T) {
	s, _, st := apiScenario(t, "", "Alice")
	s.must(func() {
		g := s.g
		p := s.pl("Alice")
		acct := p.accountID
		st.accounts[acct] = persist.Account{Number: acct, PremiumDays: 7}
		p.premiumDays = 5
		g.AddPremiumDays(p, 3)
		if p.premiumDays != 8 || st.accounts[acct].PremiumDays != 10 || len(st.saved) != 1 {
			t.Fatalf("+ 3: player %d (8), %d (10) account, %d recordings", p.premiumDays, st.accounts[acct].PremiumDays, len(st.saved))
		}
		g.AddPremiumDays(p, 70000)
		if p.premiumDays != 65534 || st.accounts[acct].PremiumDays != 65534 {
			t.Fatalf("The cut is 65534 in both: %d %d", p.premiumDays, st.accounts[acct].PremiumDays)
		}
		p.premiumDays = 5
		st.accounts[acct] = persist.Account{Number: acct, PremiumDays: 7}
		g.AddPremiumDays(p, -10)
		if p.premiumDays != 0 || st.accounts[acct].PremiumDays != 0 {
			t.Fatalf("-10: player %d (0), account %d (0)", p.premiumDays, st.accounts[acct].PremiumDays)
		}
		g.AddPremiumDays(p, 3)
		if p.premiumDays != 3 || st.accounts[acct].PremiumDays != 3 {
			t.Fatalf("+ 3 after zeroing: player %d (3), %d account (3)", p.premiumDays, st.accounts[acct].PremiumDays)
		}
		p.premiumDays = 65535
		n := len(st.saved)
		g.AddPremiumDays(p, -100)
		if p.premiumDays != 65535 || len(st.saved) != n {
			t.Fatalf("65535 is infinite: %d, %d new recordings", p.premiumDays, len(st.saved)-n)
		}
	})
}

func TestApiExperienceStage(t *testing.T) {
	s, _, _ := apiScenario(t, "", "Alice")
	stages, _, err := datapack.LoadStages(filepath.Join(dataRoot, "XML", "stages.xml"), true, 0)
	if err != nil {
		t.Fatalf("stages.xml: %v", err)
	}
	s.must(func() {
		g := s.g
		g.Config = testConfig(t, "experienceStages = false\nrateExperience = 3.0\n")
		if got := g.ExperienceStage(10, 2); got != 6 {
			t.Fatalf("rateExperience 3 × divider 2: %g", got)
		}
		g.Config = testConfig(t, "experienceStages = true\n")
		g.Stages = stages
		for _, tc := range []struct {
			level uint32
			div   float64
			want  float64
		}{{1, 1, 7}, {8, 2, 14}, {9, 1, 6}, {50, 1, 5}, {75, 0.5, 2}, {101, 1, 5}, {5000, 1, 5}} {
			if got := g.ExperienceStage(tc.level, tc.div); got != tc.want {
				t.Errorf("ExperienceStage (%d, %g)=%g, expected %g", tc.level, tc.div, got, tc.want)
			}
		}
		if len(g.StageZeroLevels()) != 0 {
			t.Fatalf("Stage levels do not include anything: %v", g.StageZeroLevels())
		}
		if got := g.ExperienceStage(0, 1); got != 0 || !slices.Equal(g.StageZeroLevels(), []uint32{0}) {
			t.Fatalf("0 level: %g, inserted %v", got, g.StageZeroLevels())
		}
	})
}

func TestApiPlayerAccessors(t *testing.T) {
	s, cl, st := apiScenario(t, "", "Alice", "Bob")
	s.must(func() {
		g := s.g
		alice, bob := s.pl("Alice"), s.pl("Bob")
		if alice.Creature.Target() != nil {
			t.Fatal("targetless")
		}
		alice.attacked = &bob.Creature
		if alice.Creature.Target() != &bob.Creature || bob.Creature.Target() != nil {
			t.Fatal("Target = getAttackedCreature")
		}
		alice.currentOutfit = enums.Outfit{LookType: 77, LookHead: 3}
		if alice.Creature.Outfit() != alice.currentOutfit {
			t.Fatal("Outfit = getCurrentOutfit")
		}

		if alice.Balance() != 0 {
			t.Fatalf("record balance: %d", alice.Balance())
		}
		alice.setBalance(1234)
		if alice.Balance() != 1234 {
			t.Fatal("balance")
		}

		alice.magLevel = 10
		alice.varStats[enums.STAT_MAGICLEVEL] = 5
		if alice.MagLevel(true) != 10 || alice.MagLevel(false) != 15 {
			t.Fatalf("MagLevel: %d, %d", alice.MagLevel(true), alice.MagLevel(false))
		}
		alice.skills[enums.SKILL_SWORD][SKILL_LEVEL] = 60
		alice.varSkills[enums.SKILL_SWORD] = 10
		if v, ok := alice.SkillLevel(uint32(enums.SKILL_SWORD)); !ok || v != 60 {
			t.Fatalf("SkillLevel (sword)=%d %t, want 10 without equipment", v, ok)
		}
		if _, ok := alice.SkillLevel(uint32(enums.SKILL_LAST)); !ok {
			t.Fatal("SKILL_LAST should be valid")
		}
		if _, ok := alice.SkillLevel(uint32(enums.SKILL_LAST) + 1); ok {
			t.Fatal("id > SKILL_LAST → false")
		}

		equip(t, g, alice, SLOT_AMMO, arrowsID, 3)
		bag := equip(t, g, alice, SLOT_BACKPACK, bagID, 1)
		if rv, _ := g.AddContainerItem(bag, mustItem(t, g, arrowsID, 7)); rv != enums.RET_NOERROR {
			t.Fatalf("arrows in the backpack: %d", rv)
		}
		if n := alice.ItemCount(arrowsID, -1); n != 10 {
			t.Fatalf("ItemCount(arrows) = %d (10)", n)
		}
		if n := alice.ItemCount(arrowsID, 3); n != 3 {
			t.Fatalf("ItemCount(arrows, subType 3) = %d (3)", n)
		}
		inner := mustItem(t, g, bagID, 1)
		g.AddContainerItem(bag, inner)
		g.AddContainerItem(inner, mustItem(t, g, arrowsID, 5))
		if n := alice.ItemCount(arrowsID, -1); n != 15 {
			t.Fatalf("nested backpack arrows: %d (3 + 7 + 5)", n)
		}
		if n := alice.ItemCount(bagID, -1); n != 2 {
			t.Fatalf("ItemCount=%d, expected the equipped and nested", n)
		}

		m := len(cl["Alice"].events())
		alice.SendFYIBox("olá")
		wantEvents(t, "FYI", only(since(cl["Alice"], m), "fyi:"), []string{"fyi:olá"})

		before := alice.windowTextID
		m = len(cl["Alice"].events())
		alice.ShowTextDialog(2160, "texto")
		alice.ShowTextDialog(2160, "outro")
		want := []string{
			"textraw:" + itoa(before+1) + ":2160:texto",
			"textraw:" + itoa(before+2) + ":2160:outro",
		}
		wantEvents(t, "doShowTextDialog", only(since(cl["Alice"], m), "textraw:"), want)
		if it, _, maxLen := alice.getWriteItem(); it != nil || maxLen != 0 {
			t.Fatal("doShowTextDialog window has maxLen 0 and no items")
		}

		alice.outfits = nil
		alice.SetSex(0)
		if alice.sex != 0 {
			t.Fatal("sexo 0")
		}
		var defaults int
		for _, o := range g.Outfits.ForSex(0) {
			if o.IsDefault {
				defaults++
				if _, ok := alice.outfits[o.OutfitID]; !ok {
					t.Fatalf("%d sex outfit pattern 0 has not been released", o.OutfitID)
				}
			}
		}
		if defaults == 0 {
			t.Fatal("the original outfits.xml has default outputs")
		}

		alice.loginPos = pos(1, 1, 7)
		if !alice.Save(true) || alice.loginPos != alice.Position() {
			t.Fatalf("Save: loginPosition %v ≠ %v", alice.loginPos, alice.Position())
		}
		if last := st.saveCalls[len(st.saveCalls)-1]; last != "pre=false shallow=true guid="+itoa(alice.guid) {
			t.Fatalf("savePlayer(player, false, shallow): %q", last)
		}
		if got := st.fakeStore.get(alice.guid).LoginPos; got != alice.Position() {
			t.Fatalf("recorded record leads to current position: %v", got)
		}
		st.failSaves = 1
		alice.loginPos = pos(2, 2, 7)
		if alice.Save(false) || alice.loginPos != alice.Position() {
			t.Fatal("Bank failure → false, but loginPosition has already been replaced")
		}
	})
}

func TestNativeAddSkill(t *testing.T) {
	s, cl, _ := apiScenario(t, "", "Alice", "Bob")
	s.must(func() {
		g := s.g
		alice, bob := s.pl("Alice"), s.pl("Bob")
		run := func(param string) []string {
			m := len(cl["Alice"].events())
			if !g.TalkFunction("addSkill", &alice.Creature, "/addskill", param) {
				t.Fatalf("addSkill %q consumes speech", param)
			}
			return texts(cl["Alice"], m)
		}
		wantEvents(t, "one parameter", run("bob"), []string{msg(enums.MSG_STATUS_SMALL, "Command requires at least 2 parameters.")})
		wantEvents(t, "offline target", run("nobody, sword"), []string{"cancel:A player with this name is not online."})
		wantEvents(t, "ambiguous target", run("~, sword"), []string{"cancel:Name is too ambiguous."})

		bob.skills[enums.SKILL_SWORD] = [3]uint32{60, 500, 30}
		mb := len(cl["Bob"].events())
		run("bo~, sword, 3")
		if bob.skills[enums.SKILL_SWORD] != [3]uint32{63, 0, 0} {
			t.Fatalf("sword: %v (63, 0, 0)", bob.skills[enums.SKILL_SWORD])
		}
		advMsg := "You advanced in " + skillName(int(enums.SKILL_SWORD))
		if g.cfgBool(config.AdvancingSkillLevel) {
			advMsg += " [63]"
		}
		wantEvents(t, "message to the target", only(since(cl["Bob"], mb), "text:"), []string{msg(enums.MSG_EVENT_ADVANCE, advMsg+".")})
		fist := bob.skills[enums.SKILL_FIST][SKILL_LEVEL]
		run("bob, zzz, -7")
		if bob.skills[enums.SKILL_FIST][SKILL_LEVEL] != fist+1 {
			t.Fatalf("Unknown skill=fist, +max(1, -7): %d → %d", fist, bob.skills[enums.SKILL_FIST][SKILL_LEVEL])
		}
		bob.magLevel, bob.manaSpent, bob.magLevelPct = 10, 999, 40
		mb = len(cl["Bob"].events())
		run("bob, magic, 2")
		if bob.magLevel != 12 || bob.manaSpent != 0 || bob.magLevelPct != 0 {
			t.Fatalf("Magic: %d %d %d", bob.magLevel, bob.manaSpent, bob.magLevelPct)
		}
		wantEvents(t, "magic level", only(since(cl["Bob"], mb), "text:"), []string{msg(enums.MSG_EVENT_ADVANCE, "You advanced to magic level 12.")})

		bob.level, bob.experience = 20, expForLevel(20)+5
		healthMax, manaMax, capacity := bob.healthMax, bob.manaMax, bob.capacity
		mb = len(cl["Bob"].events())
		run("bob, level, 2")
		gh, gm, gc := int32(bob.vocation.Gain[0]), int32(bob.vocation.Gain[1]), float64(bob.vocation.GainCap)
		if bob.level != 22 || bob.experience != expForLevel(22) || bob.healthMax != healthMax+2*gh || bob.manaMax != manaMax+2*gm || bob.capacity != capacity+2*gc {
			t.Fatalf("level + 2: %d level, exp %d (%d), %d life, mana %d, cap %g", bob.level, bob.experience, expForLevel(22), bob.healthMax, bob.manaMax, bob.capacity)
		}
		wantEvents(t, "level", only(since(cl["Bob"], mb), "text:"), []string{msg(enums.MSG_EVENT_ADVANCE, "You advanced from Level 20 to Level 22.")})
		run("bob, exp")
		if bob.level != 23 {
			t.Fatalf("The Experience 'e' is also level, standard quantity 1: %d", bob.level)
		}
	})
}

func TestStateReloadStagesClearsZeroLevels(t *testing.T) {
	e := stateScenario(t, "experienceStages = true\n", time.Date(2026, 11, 23, 6, 0, 0, 0, time.UTC))
	e.s.must(func() {
		g := e.s.g
		old := &datapack.Stages{}
		g.Stages = old
		if got := g.ExperienceStage(0, 1); got != 0 || !slices.Equal(g.StageZeroLevels(), []uint32{0}) {
			t.Fatalf("the query should insert the 0 key: %v multiplier, %v keys", got, g.StageZeroLevels())
		}
		for _, ok := range []bool{true, false} {
			g.Reloader = &fakeReloader{sOK: ok}
			if done := g.reloadInfo(RELOAD_STAGES, 0); done != ok || g.Stages != old ||
				!slices.Equal(g.StageZeroLevels(), []uint32{0}) {
				t.Errorf("reload nil (ok=%v): %v result, preserved table %v, %v keys",
					ok, done, g.Stages == old, g.StageZeroLevels())
			}
		}
		fresh := &datapack.Stages{}
		g.Reloader = &fakeReloader{stages: fresh, sOK: true}
		if !g.reloadInfo(RELOAD_STAGES, 0) || g.Stages != fresh || len(g.StageZeroLevels()) != 0 {
			t.Errorf("the new table should discard the old key: published table %v, %v keys",
				g.Stages == fresh, g.StageZeroLevels())
		}
	})
}

func TestStateReloadVocationsReassociatesOnline(t *testing.T) {
	// The original invalidates active vocation pointers during reload. The port preserves the loaded vocation.
	e := stateScenario(t, "", time.Date(2026, 11, 23, 6, 0, 0, 0, time.UTC))
	s := e.s
	s.must(func() {
		g := s.g
		alice := g.PlayerByName("Alice")
		old := alice.vocation
		if alice.VocationID() != 4 || old == nil {
			t.Fatalf("fixture: %d vocation", alice.VocationID())
		}
		full := vocationsXML(t, 0, 1, 4)
		g.Reloader = &fakeReloader{vocs: full, vOK: true}
		before := len(e.logs.lines())
		if !g.reloadInfo(RELOAD_VOCATIONS, 0) || g.Vocations != full || alice.vocation != full.Get(4) || alice.vocation == old {
			t.Error("reassociation by id")
		}
		if len(e.logs.lines()) != before {
			t.Errorf("without warning when id exists: %q", e.logs.lines()[before:])
		}
		small := vocationsXML(t, 0, 1)
		g.Reloader = &fakeReloader{vocs: small, vOK: true}
		if !g.reloadInfo(RELOAD_VOCATIONS, 0) || alice.vocation != small.Get(4) || alice.VocationID() != 4 {
			t.Error("the id is gone: standard vocation")
		}
		if !e.logHas("[Warning - Vocations::getVocation] Vocation 4 not found.") {
			t.Errorf("getVocation warning: %q", e.logs.lines())
		}
		keep := alice.vocation
		g.Reloader = &fakeReloader{vocs: nil, vOK: false}
		if g.reloadInfo(RELOAD_VOCATIONS, 0) || g.Vocations != small || alice.vocation != keep || !e.logHas("[Notice - Game::reloadInfo] Reload type is not supported.") {
			t.Error("nil failure keeps vocations")
		}
	})
}

func TestStateAdvanceEvents(t *testing.T) {
	e := stateScenario(t, "", time.Date(2026, 11, 23, 6, 0, 0, 0, time.UTC))
	s := e.s
	s.must(func() {
		g := s.g
		alice := g.PlayerByName("Alice")
		e.h.advanceProbe = func(*Player) string {
			n := 0
			for _, ev := range e.cl["Alice"].events() {
				if strings.Contains(ev, "You advanced") {
					n++
				}
			}
			return fmt.Sprint(n)
		}
		e.h.calls = nil
		alice.addSkillAdvance(enums.SKILL_SWORD, 1_000_000)
		if len(e.h.calls) == 0 || !strings.HasPrefix(e.h.calls[0], "advance:Alice:2:60>61:1") {
			t.Errorf("skill: the message has already left (1) when the event runs: %v", e.h.calls)
		}
		e.h.calls = nil
		alice.addCombatManaSpent(1 << 40)
		if len(e.h.calls) == 0 || !strings.HasPrefix(e.h.calls[0], "advance:Alice:7:10>11:") {
			t.Errorf("Magic (SKILL__MAGLEVEL=7, u 32): %v", e.h.calls)
		}
	})
}

type storageOrderHooks struct {
	*stateHooks
	order *[]string
}

func (h storageOrderHooks) LoadGlobalStorage() bool {
	*h.order = append(*h.order, "load storage")
	return true
}

func (h storageOrderHooks) GlobalStartup() {
	*h.order = append(*h.order, "startup hook")
}

func (h storageOrderHooks) SaveGlobalStorage() bool {
	*h.order = append(*h.order, "save storage")
	return false
}

type storageOrderStore struct {
	*spyStore
	order *[]string
}

func (s storageOrderStore) LoadMotd() (int32, string, bool) {
	*s.order = append(*s.order, "load motd")
	return s.spyStore.LoadMotd()
}

func (s storageOrderStore) LoadRecord() (uint32, bool) {
	*s.order = append(*s.order, "load record")
	return s.spyStore.LoadRecord()
}

func (s storageOrderStore) ClearTemporials() bool {
	*s.order = append(*s.order, "clear temporials")
	return s.spyStore.ClearTemporials()
}

func (s storageOrderStore) UpdatePremiumDays() bool {
	*s.order = append(*s.order, "update premium")
	return s.spyStore.UpdatePremiumDays()
}

func (s storageOrderStore) SaveHouses([]persist.HouseRecord) bool {
	*s.order = append(*s.order, "save houses")
	return true
}

func (s storageOrderStore) SaveHouseData(uint32, []persist.HouseBlob) bool {
	*s.order = append(*s.order, "save house items")
	return true
}

func TestStateLoadsGlobalStorageBeforeMotdAndStartup(t *testing.T) {
	e := stateScenario(t, "updatePremiumStateAtStartup = true\n", time.Unix(0, 0).UTC())
	e.s.must(func() {
		g := e.s.g
		g.Scripts = storageOrderHooks{e.h, &e.order}
		g.SetPersistence(storageOrderStore{e.store, &e.order})
		g.SetGameStateNow(GAMESTATE_INIT)
		e.wantOrder(t, "INIT", "state:2", "load storage", "load motd", "load record",
			"init:loadGameState", "startup hook", "init:startup", "clear temporials",
			"init:temporials", "init:premium", "update premium")
	})
}

func TestStateSavesGlobalStorageAfterMap(t *testing.T) {
	e := stateScenario(t, "useHouseDataStorage = true\n", time.Unix(0, 0).UTC())
	e.s.must(func() {
		g := e.s.g
		g.Scripts = storageOrderHooks{e.h, &e.order}
		g.SetPersistence(storageOrderStore{e.store, &e.order})
		g.SaveServer(true)
		e.vs.drain()
		e.wantOrder(t, "save", "state:4", "save:players", "save houses", "save house items",
			"save:map", "save storage", "state:3")
	})
}

func TestHuntingStaminaAtSaveAcrossFirstTick(t *testing.T) {
	const start = 10_000
	const corpseID = 1
	catalog := &items.Catalog{}
	corpse, err := tools.ParseXML("test corpse", []byte(`<item name="corpse"/>`))
	if err != nil {
		t.Fatal(err)
	}
	if warnings := catalog.ParseModItem(corpse.Root, 20_000+corpseID); len(warnings) != 0 {
		t.Fatal(warnings)
	}
	g := NewGame(catalog, nil)
	g.Config = testConfig(t, "huntingDuration = 5000\nrateStaminaLoss = 1\n")
	scheduler := &vsched{now: start}
	g.sched, g.Now = scheduler, func() int64 { return scheduler.now }
	store := newFakeStore()
	g.SetPersistence(store)
	alice := g.newPlayer("Alice", nil)
	alice.guid = 1
	monster := g.newMonster(&datapack.MonsterType{Health: 20, HealthMax: 20, Experience: 10, LookCorpse: corpseID})
	playerTile, monsterTile := g.tileOrCreate(pos(110, 105, 7)), g.tileOrCreate(pos(109, 105, 7))
	if !g.placeCreature(&alice.Creature, playerTile.pos, true) || !g.placeCreature(monster, monsterTile.pos, true) {
		t.Fatal("could not place player and monster")
	}

	// r3777 checks bucket 1 at 500 ms, bucket 0 at 950 ms, then bucket 1 at 1000 ms.
	alice.checkVector, monster.checkVector = 1, 0
	initial := alice.Stamina()
	g.Start()
	scheduler.advance(600)
	monster.drainHealth(&alice.Creature, enums.COMBAT_PHYSICALDAMAGE, 20)

	for _, cut := range []struct {
		at   int64
		used uint64
	}{{999, 0}, {1000, 500}, {1050, 500}} {
		scheduler.advance(start + cut.at - scheduler.now)
		g.SaveServerNow(false)
		if got, want := store.get(alice.guid).Stamina, initial-cut.used; got != want {
			t.Errorf("saved stamina at %d ms = %d, want %d", cut.at, got, want)
		}
	}
}

func staminaKill(t *testing.T, g *Game, killer *Player, corpseID uint16) (gained uint64, monster *Creature) {
	t.Helper()
	typ := &datapack.MonsterType{Health: 20, HealthMax: 20, Experience: 100, LookCorpse: int32(corpseID)}
	monster = g.newMonster(typ)
	if !g.placeNewMonster(monster, pos(109, 105, 7), false, false, false) {
		t.Fatal("Monster placement failed")
	}
	before := killer.experience
	monster.addDamagePoints(&killer.Creature, 20)
	monster.lastHitID, monster.health = killer.id, 0
	if !g.creatureOnDeath(monster) {
		t.Fatal("Monster's death failed")
	}
	return killer.experience - before, monster
}

type gateFollowScripts struct {
	*recScripts
	actor, target *Creature
	allowed       bool
	calls         int
}

func (s *gateFollowScripts) OnFollow(actor, target *Creature) bool {
	s.actor, s.target = actor, target
	s.calls++
	return s.allowed
}

func TestPlayerGetters(t *testing.T) {
	g, _ := newTestGame(t)
	p := barePlayer(g, "Ana", 2, 0, 0)
	p.capacity, p.inventoryWt, p.stamina, p.soul = 400, 100.5, 3*STAMINA_MULTIPLIER+5, -3
	p.skills[enums.SKILL_SWORD] = [3]uint32{55, 1000, 42}
	p.sex, p.premiumDays = 3, 0
	if p.FreeCapacity() != 299.5 || p.StaminaMinutes() != 3 || p.Soul() != 0 {
		t.Errorf("cap=%v stamina=%d soul=%d", p.FreeCapacity(), p.StaminaMinutes(), p.Soul())
	}
	if p.Skill(enums.SKILL_SWORD, SKILL_LEVEL) != 55 || p.Skill(enums.SKILL_SWORD, SKILL_PERCENT) != 42 ||
		p.Skill(enums.SKILL_FISH+1, SKILL_LEVEL) != 0 || p.Skill(enums.SKILL_SWORD, 9) != 0 {
		t.Error("Skill")
	}
	if p.Sex(true) != 3 || p.Sex(false) != 1 {
		t.Error("Sex")
	}
	if p.IsPremium() {
		t.Error("No days and no flag is not premium")
	}
	g.Config = testConfig(t, "freePremium = true\n")
	if !p.IsPremium() {
		t.Error("freePremium")
	}
	g.Config = nil
	p.group.Flags = 1<<uint(enums.PlayerFlag_HasInfiniteCapacity) | 1<<uint(enums.PlayerFlag_HasInfiniteStamina) | 1<<uint(enums.PlayerFlag_IsAlwaysPremium)
	if p.FreeCapacity() != 10000 || p.StaminaMinutes() != STAMINA_MAX/STAMINA_MULTIPLIER || !p.IsPremium() {
		t.Error("group flags")
	}
	p.group.Flags |= 1 << uint(enums.PlayerFlag_CannotPickupItem)
	if p.FreeCapacity() != 0 {
		t.Error("CannotPickupItem")
	}
	p.group = nil
	if p.HasFlag(enums.PlayerFlag_CannotUseCombat) || p.Access() != 0 || p.GhostAccess() != 0 {
		t.Error("no group")
	}

	it := mustItem(t, g, pick(t, g).plain, 0)
	p.inventory[SLOT_HEAD] = it
	if p.InventoryItem(SLOT_HEAD) != it || p.InventoryItem(SLOT_WHEREEVER) != nil || p.InventoryItem(SLOT_LAST) != nil || p.InventoryItem(SLOT_LAST+1) != nil {
		t.Error("InventoryItem")
	}
	p.vipList = []uint32{3, 9}
	cp := p.VIPList()
	cp[0] = 99
	if p.VIPList()[0] != 3 {
		t.Error("VIPList returns copy")
	}
	p.loginPos, p.lossPercent[2] = position.New(5, 6, 7), 100
	if p.LoginPosition() != position.New(5, 6, 7) || p.LossPercent(2) != 100 || p.LossPercent(5) != 0 || p.LossPercent(-1) != 0 {
		t.Error("LoginPosition/LossPercent")
	}
}
